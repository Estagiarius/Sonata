package files

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"tui-workspace/internal/contracts"
	"tui-workspace/internal/ui/components"
)

// loadDirCmd executa a leitura assíncrona de diretório via tea.Cmd para não travar o loop da UI (RF-ARQ-01, RNF-05).
func loadDirCmd(pane focusZone, dir string, seq uint64, pendingFocus string) tea.Cmd {
	cleanDir := filepath.Clean(dir)
	return func() tea.Msg {
		entries, err := readDirectoryEntries(cleanDir)
		errStr := ""
		if err != nil {
			errStr = sanitizeSingleLine(err.Error())
		}
		return dirLoadedMsg{
			pane:         pane,
			seq:          seq,
			dir:          cleanDir,
			entries:      entries,
			err:          errStr,
			pendingFocus: pendingFocus,
		}
	}
}

// readDirectoryEntries lista entradas do diretório ordenando diretórios antes de arquivos
// (sem distinção de maiúsculas/minúsculas), incluindo ".." fora da raiz e resolvendo symlinks.
func readDirectoryEntries(dir string) ([]fileEntry, error) {
	dirEntries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}

	var dirs []fileEntry
	var files []fileEntry

	for _, de := range dirEntries {
		name := de.Name()
		fullPath := filepath.Join(dir, name)

		isDir := de.IsDir()
		var size int64
		if info, infoErr := de.Info(); infoErr == nil {
			size = info.Size()
			if info.Mode()&os.ModeSymlink != 0 {
				if targetInfo, statErr := os.Stat(fullPath); statErr == nil {
					isDir = targetInfo.IsDir()
					size = targetInfo.Size()
				}
			}
		}

		if isDir {
			dirs = append(dirs, fileEntry{
				Name:  name,
				Path:  fullPath,
				IsDir: true,
				Badge: "[DIR]",
			})
		} else {
			ext := strings.ToLower(filepath.Ext(name))
			files = append(files, fileEntry{
				Name:  name,
				Path:  fullPath,
				IsDir: false,
				Size:  size,
				Ext:   ext,
				Badge: badgeForExtension(ext),
			})
		}
	}

	sortEntries := func(s []fileEntry) {
		sort.Slice(s, func(i, j int) bool {
			li := strings.ToLower(s[i].Name)
			lj := strings.ToLower(s[j].Name)
			if li != lj {
				return li < lj
			}
			return s[i].Name < s[j].Name
		})
	}
	sortEntries(dirs)
	sortEntries(files)

	out := make([]fileEntry, 0, 1+len(dirs)+len(files))
	if dir != string(filepath.Separator) {
		out = append(out, fileEntry{
			Name:     "..",
			Path:     filepath.Dir(dir),
			IsDir:    true,
			IsParent: true,
		})
	}
	out = append(out, dirs...)
	out = append(out, files...)
	return out, nil
}

// badgeForExtension mapeia a extensão do arquivo para o selo ASCII exibido na listagem (RNF-02).
func badgeForExtension(ext string) string {
	switch ext {
	case ".md", ".markdown":
		return "[MD]"
	case ".pdf":
		return "[PDF]"
	case ".csv":
		return "[CSV]"
	case ".go":
		return "[GO]"
	default:
		return "[FILE]"
	}
}

// formatFileSize formata o tamanho em bytes para unidades legíveis (B, KB, MB, GB).
func formatFileSize(bytes int64) string {
	if bytes < 0 {
		bytes = 0
	}
	if bytes < 1024 {
		return fmt.Sprintf("%d B", bytes)
	}
	kb := float64(bytes) / 1024.0
	if kb < 1024 {
		return fmt.Sprintf("%.1f KB", kb)
	}
	mb := kb / 1024.0
	if mb < 1024 {
		return fmt.Sprintf("%.1f MB", mb)
	}
	gb := mb / 1024.0
	return fmt.Sprintf("%.1f GB", gb)
}

// runFileOpStepCmd executa um passo da fila de background (cópia, movimentação ou remoção) via tea.Cmd,
// emitindo progresso percentual até concluir e removendo do SearchRegistry itens movidos/apagados
// fora do Cofre Clínico (RF-ARQ-05, RF-PSI-06, RNF-05).
func runFileOpStepCmd(job fileOpJob, search contracts.SearchRegistry, vaultMount string) tea.Cmd {
	return func() tea.Msg {
		if job.nextIdx < 0 || job.nextIdx >= len(job.targets) {
			return fileOpDoneMsg{
				jobID:   job.id,
				kind:    job.kind,
				srcDir:  job.srcDir,
				destDir: job.destDir,
				srcPane: job.srcPane,
				dstPane: job.dstPane,
				count:   len(job.targets),
			}
		}

		target := job.targets[job.nextIdx]
		var opErr error

		switch job.kind {
		case opCopy:
			opErr = executeCopyTarget(target, job.destDir)
		case opMove:
			opErr = executeMoveTarget(target, job.destDir)
			if opErr == nil && search != nil && !isInsideVault(target.Path, vaultMount) {
				_ = search.Delete("file:" + filepath.Clean(target.Path))
			}
		case opDelete:
			opErr = os.RemoveAll(target.Path)
			if opErr == nil && search != nil && !isInsideVault(target.Path, vaultMount) {
				_ = search.Delete("file:" + filepath.Clean(target.Path))
			}
		}

		if opErr != nil {
			return fileOpDoneMsg{
				jobID:   job.id,
				kind:    job.kind,
				srcDir:  job.srcDir,
				destDir: job.destDir,
				srcPane: job.srcPane,
				dstPane: job.dstPane,
				count:   job.nextIdx,
				err:     sanitizeSingleLine(opErr.Error()),
			}
		}

		done := job.nextIdx + 1
		total := len(job.targets)
		if done < total {
			nextJob := job
			nextJob.nextIdx = done
			pct := (float64(done) / float64(total)) * 100.0
			return fileOpProgressMsg{
				job:     nextJob,
				done:    done,
				total:   total,
				percent: pct,
				current: sanitizeSingleLine(job.targets[done].Name),
			}
		}

		return fileOpDoneMsg{
			jobID:   job.id,
			kind:    job.kind,
			srcDir:  job.srcDir,
			destDir: job.destDir,
			srcPane: job.srcPane,
			dstPane: job.dstPane,
			count:   total,
		}
	}
}

// executeCopyTarget copia recursivamente target para destDir impedindo autoinclusão de diretórios (RF-ARQ-01).
func executeCopyTarget(target fileOpTarget, destDir string) error {
	src := filepath.Clean(target.Path)
	dst := filepath.Join(filepath.Clean(destDir), target.Name)
	if src == dst {
		return fmt.Errorf("origem e destino identicos: %s", target.Name)
	}
	if target.IsDir && checkPrefixPath(dst, src) {
		return fmt.Errorf("nao e possivel copiar diretorio para dentro de si mesmo")
	}
	return copyRecursive(src, dst)
}

// executeMoveTarget move target para destDir via os.Rename e usa cópia + remoção quando cruzar dispositivos (RF-ARQ-01).
func executeMoveTarget(target fileOpTarget, destDir string) error {
	src := filepath.Clean(target.Path)
	dst := filepath.Join(filepath.Clean(destDir), target.Name)
	if src == dst {
		return fmt.Errorf("origem e destino identicos: %s", target.Name)
	}
	if target.IsDir && checkPrefixPath(dst, src) {
		return fmt.Errorf("nao e possivel mover diretorio para dentro de si mesmo")
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	// Fallback entre dispositivos distintos: copia recursivamente e remove a origem.
	if err := copyRecursive(src, dst); err != nil {
		return err
	}
	return os.RemoveAll(src)
}

// copyRecursive copia arquivos regulares, symlinks resolvidos e subdiretórios preservando permissões.
func copyRecursive(src, dst string) error {
	info, err := os.Lstat(src)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		realInfo, statErr := os.Stat(src)
		if statErr == nil {
			info = realInfo
		}
	}

	if info.IsDir() {
		if err := os.MkdirAll(dst, info.Mode().Perm()|0o755); err != nil {
			return err
		}
		entries, err := os.ReadDir(src)
		if err != nil {
			return err
		}
		for _, e := range entries {
			if err := copyRecursive(filepath.Join(src, e.Name()), filepath.Join(dst, e.Name())); err != nil {
				return err
			}
		}
		return nil
	}

	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	mode := info.Mode().Perm()
	if mode == 0 {
		mode = 0o644
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

// clampCursor ajusta cursor e scrollOffset de paneState para permanecerem dentro da janela visível.
func (p *paneState) clampCursor(visibleRows int) {
	if len(p.entries) == 0 {
		p.cursor = 0
		p.scrollOffset = 0
		return
	}
	if p.cursor < 0 {
		p.cursor = 0
	}
	if p.cursor >= len(p.entries) {
		p.cursor = len(p.entries) - 1
	}
	if visibleRows < 1 {
		visibleRows = 1
	}
	if p.cursor < p.scrollOffset {
		p.scrollOffset = p.cursor
	}
	if p.cursor >= p.scrollOffset+visibleRows {
		p.scrollOffset = p.cursor - visibleRows + 1
	}
	if p.scrollOffset < 0 {
		p.scrollOffset = 0
	}
}

// currentEntry retorna a entrada sob o cursor atual do painel, ou false se vazia.
func (p *paneState) currentEntry() (fileEntry, bool) {
	if len(p.entries) == 0 || p.cursor < 0 || p.cursor >= len(p.entries) {
		return fileEntry{}, false
	}
	return p.entries[p.cursor], true
}

// actionTargets coleta os itens marcados via Space (ou o item sob o cursor), ignorando ".." (RF-ARQ-01).
func (p *paneState) actionTargets() []fileOpTarget {
	if len(p.selected) > 0 {
		var out []fileOpTarget
		for _, e := range p.entries {
			if e.IsParent {
				continue
			}
			if p.selected[e.Path] {
				out = append(out, fileOpTarget{
					Path:  e.Path,
					Name:  e.Name,
					IsDir: e.IsDir,
				})
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	if cur, ok := p.currentEntry(); ok && !cur.IsParent {
		return []fileOpTarget{{
			Path:  cur.Path,
			Name:  cur.Name,
			IsDir: cur.IsDir,
		}}
	}
	return nil
}

// moveCursor desloca o cursor do painel em delta posições e informa se houve mudança efetiva.
func (p *paneState) moveCursor(delta int) bool {
	if len(p.entries) == 0 {
		return false
	}
	prev := p.cursor
	p.cursor += delta
	if p.cursor < 0 {
		p.cursor = 0
	}
	if p.cursor >= len(p.entries) {
		p.cursor = len(p.entries) - 1
	}
	return p.cursor != prev
}

// toggleSelection alterna a marcação múltipla (Space) do item atual, ignorando ".." (RF-ARQ-01).
func (p *paneState) toggleSelection() bool {
	cur, ok := p.currentEntry()
	if !ok || cur.IsParent {
		return false
	}
	if p.selected == nil {
		p.selected = make(map[string]bool)
	}
	if p.selected[cur.Path] {
		delete(p.selected, cur.Path)
	} else {
		p.selected[cur.Path] = true
	}
	return true
}

// renderPaneCard renderiza um painel navegador de diretório com título encurtado, rolagem e estados de erro/vazio (RF-ARQ-01, RNF-02).
func (m *Module) renderPaneCard(p *paneState, focused bool, width, height int) string {
	innerW := width - 4
	if innerW < 8 {
		innerW = 8
	}
	innerH := height - 2
	if innerH < 1 {
		innerH = 1
	}

	title := shortenPathForTitle(p.dir, width-9)
	var body string

	switch {
	case p.loading && !p.loaded:
		body = m.styles.TextMuted.Render("Carregando diretorio...")
	case p.err != "":
		body = m.styles.StateErr.Render("Erro: " + sanitizeSingleLine(p.err))
	case len(p.entries) == 0:
		body = m.styles.TextMuted.Render("(Diretorio vazio)")
	default:
		p.clampCursor(innerH)
		end := p.scrollOffset + innerH
		if end > len(p.entries) {
			end = len(p.entries)
		}

		rows := make([]string, 0, end-p.scrollOffset)
		for i := p.scrollOffset; i < end; i++ {
			e := p.entries[i]
			rows = append(rows, m.renderFileRow(e, i == p.cursor, p.selected[e.Path], focused, innerW))
		}
		body = strings.Join(rows, "\n")
	}

	return components.RenderCard(m.styles, title, body, width, height, focused, "ctx_files")
}

// renderFileRow formata uma entrada de arquivo/diretório sanitizada para RNF-02 com cursor, marcador '*', selo e tamanho alinhado.
func (m *Module) renderFileRow(e fileEntry, isCursor, isSelected, paneFocused bool, innerW int) string {
	prefix := "  "
	if isCursor {
		prefix = "> "
	}

	if e.IsParent {
		line := prefix + ".."
		if isCursor && paneFocused {
			return m.styles.SelectedRow.Render(components.Truncate(line, innerW))
		}
		if isCursor {
			return m.styles.TextPrimary.Bold(true).Render(components.Truncate(line, innerW))
		}
		return m.styles.CtxFiles.Render(components.Truncate(line, innerW))
	}

	selMark := ""
	if isSelected {
		selMark = "* "
	}

	badgeCol := fmt.Sprintf("%-6s", e.Badge)
	displayName := sanitizeSingleLine(e.Name)
	if e.IsDir {
		displayName += "/"
	}

	sizeStr := ""
	if !e.IsDir {
		sizeStr = formatFileSize(e.Size)
	}

	leadPlain := prefix + selMark + badgeCol + " "
	leadW := lipgloss.Width(leadPlain)

	var plainLine string
	showSize := sizeStr != "" && innerW >= leadW+len(sizeStr)+8
	if showSize {
		nameAvail := innerW - leadW - len(sizeStr) - 1
		if nameAvail < 4 {
			nameAvail = 4
		}
		truncName := components.Truncate(displayName, nameAvail)
		gap := innerW - leadW - lipgloss.Width(truncName) - len(sizeStr)
		if gap < 1 {
			gap = 1
		}
		plainLine = leadPlain + truncName + strings.Repeat(" ", gap) + sizeStr
	} else {
		nameAvail := innerW - leadW
		if nameAvail < 1 {
			nameAvail = 1
		}
		truncName := components.Truncate(displayName, nameAvail)
		plainLine = leadPlain + truncName
	}

	if isCursor && paneFocused {
		return m.styles.SelectedRow.Render(components.Truncate(plainLine, innerW))
	}
	if isCursor {
		return m.styles.TextPrimary.Bold(true).Render(components.Truncate(plainLine, innerW))
	}
	if isSelected {
		return m.styles.StateWarn.Render(components.Truncate(plainLine, innerW))
	}

	badgeStyle := m.badgeStyle(e.Badge)
	nameStyle := m.styles.TextPrimary
	if e.IsDir {
		nameStyle = m.styles.CtxFiles
	}

	// Renderiza segmentos estilizados respeitando a largura exata innerW.
	rest := strings.TrimPrefix(plainLine, prefix+badgeCol)
	if showSize {
		idx := strings.LastIndex(rest, sizeStr)
		if idx > 0 {
			mid := rest[:idx]
			return m.styles.TextMuted.Render(prefix) + badgeStyle.Render(badgeCol) + nameStyle.Render(mid) + m.styles.TextSecondary.Render(sizeStr)
		}
	}
	return m.styles.TextMuted.Render(prefix) + badgeStyle.Render(badgeCol) + nameStyle.Render(rest)
}

// badgeStyle seleciona a cor semântica do selo de tipo de arquivo a partir dos tokens do tema (RNF-01).
func (m *Module) badgeStyle(badge string) lipgloss.Style {
	switch badge {
	case "[DIR]":
		return m.styles.CtxFiles.Bold(true)
	case "[MD]":
		return m.styles.CtxDoc.Bold(true)
	case "[PDF]":
		return m.styles.StateWarn.Bold(true)
	case "[CSV]":
		return m.styles.StateOK.Bold(true)
	case "[GO]":
		return m.styles.CtxDev.Bold(true)
	default:
		return m.styles.TextSecondary
	}
}

// shortenPathForTitle encurta caminhos longos substituindo $HOME por "~" e aplicando reticências no início (RNF-02).
func shortenPathForTitle(dir string, maxLen int) string {
	clean := sanitizeSingleLine(filepath.Clean(dir))
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		cleanHome := sanitizeSingleLine(filepath.Clean(home))
		if clean == cleanHome {
			clean = "~"
		} else if strings.HasPrefix(clean, cleanHome+string(filepath.Separator)) {
			clean = "~" + clean[len(cleanHome):]
		}
	}
	if maxLen <= 6 || len(clean) <= maxLen {
		return clean
	}
	if maxLen <= 10 {
		return components.Truncate(clean, maxLen)
	}
	tailLen := maxLen - 3
	return "..." + clean[len(clean)-tailLen:]
}
