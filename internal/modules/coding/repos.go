package coding

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"tui-workspace/internal/ui/components"
)

// RepoStatus resume o estado Git de um repositório local descoberto pelo
// scanner de diretórios do painel de repositórios (RF-DEV-05).
type RepoStatus struct {
	// Name é o nome do diretório do repositório sanitizado conforme RNF-02.
	Name string
	// Path é o caminho absoluto do repositório no sistema de arquivos local.
	Path string
	// Branch indica o branch atual ou estado detached HEAD.
	Branch string
	// Upstream indica o branch remoto rastreado quando configurado.
	Upstream string
	// Ahead contabiliza commits locais à frente do upstream.
	Ahead int
	// Behind contabiliza commits no upstream ainda não integrados localmente.
	Behind int
	// Gone indica que o branch remoto rastreado foi removido no servidor.
	Gone bool
	// DirtyCount soma total de alterações staged, modificadas e não rastreadas.
	DirtyCount int
	// StagedCount contabiliza arquivos preparados no índice Git.
	StagedCount int
	// ModifiedCount contabiliza arquivos rastreados com modificações locais na árvore de trabalho.
	ModifiedCount int
	// UntrackedCount contabiliza arquivos novos ainda não rastreados pelo Git.
	UntrackedCount int
	// DirtyFiles lista até 40 entradas de arquivos alterados no formato porcelain v1.
	DirtyFiles []string
	// Err registra eventual mensagem de erro ao inspecionar o repositório (RNF-06).
	Err string
}

// findEnclosingGitRepo sobe a árvore de diretórios a partir de dir procurando um
// repositório Git ancestral (.git) para o caso de o workspace ser aberto em um
// subdiretório interno (RF-DEV-05).
func findEnclosingGitRepo(dir string) (string, bool) {
	cur, err := filepath.Abs(dir)
	if err != nil {
		cur = filepath.Clean(dir)
	}
	for {
		if _, err := os.Stat(filepath.Join(cur, ".git")); err == nil {
			return cur, true
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return "", false
		}
		cur = parent
	}
}

// scanGitRepos percorre roots até maxDepth níveis de profundidade em busca de
// diretórios contendo .git, seguindo symlinks com guarda contra ciclos e
// retornando os repositórios inspecionados em ordem determinística (RF-DEV-05, RNF-05).
func scanGitRepos(roots []string, maxDepth int) ([]RepoStatus, error) {
	if maxDepth < 0 {
		maxDepth = 0
	}

	seenRepos := make(map[string]bool)
	visitedDirs := make(map[string]bool)
	var repoPaths []string

	var walkDir func(dir string, depth int)
	walkDir = func(dir string, depth int) {
		abs, err := filepath.Abs(dir)
		if err != nil {
			abs = filepath.Clean(dir)
		}
		canon := abs
		if resolved, err := filepath.EvalSymlinks(abs); err == nil {
			canon = resolved
		}
		if visitedDirs[canon] {
			return
		}
		visitedDirs[canon] = true

		gitMarker := filepath.Join(abs, ".git")
		if _, err := os.Stat(gitMarker); err == nil {
			if !seenRepos[canon] {
				seenRepos[canon] = true
				repoPaths = append(repoPaths, abs)
			}
			// Evita descer para dentro de repositórios já descobertos (subtrees/vendor/build).
			return
		}

		if depth >= maxDepth {
			return
		}

		entries, err := os.ReadDir(abs)
		if err != nil {
			return
		}
		for _, ent := range entries {
			name := ent.Name()
			if shouldSkipScanDir(name) {
				continue
			}
			isDir := ent.IsDir()
			if !isDir && ent.Type()&os.ModeSymlink != 0 {
				if info, err := os.Stat(filepath.Join(abs, name)); err == nil && info.IsDir() {
					isDir = true
				}
			}
			if !isDir {
				continue
			}
			walkDir(filepath.Join(abs, name), depth+1)
		}
	}

	for _, r := range roots {
		expanded := expandHome(r)
		if expanded == "" {
			continue
		}
		info, err := os.Stat(expanded)
		if err != nil || !info.IsDir() {
			continue
		}
		before := len(repoPaths)
		walkDir(expanded, 0)
		if len(repoPaths) == before {
			if enclosing, ok := findEnclosingGitRepo(expanded); ok {
				canon := enclosing
				if resolved, err := filepath.EvalSymlinks(enclosing); err == nil {
					canon = resolved
				}
				if !seenRepos[canon] {
					seenRepos[canon] = true
					repoPaths = append(repoPaths, enclosing)
				}
			}
		}
	}

	out := make([]RepoStatus, 0, len(repoPaths))
	for _, p := range repoPaths {
		out = append(out, inspectGitRepo(p))
	}

	sort.Slice(out, func(i, j int) bool {
		li := strings.ToLower(out[i].Name)
		lj := strings.ToLower(out[j].Name)
		if li != lj {
			return li < lj
		}
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].Path < out[j].Path
	})

	return out, nil
}

// shouldSkipScanDir ignora diretórios ocultos e pastas pesadas de dependências
// (node_modules, vendor, venv, target) para manter o scan rápido (RNF-05).
func shouldSkipScanDir(name string) bool {
	if name == "" || name == ".git" || name == "node_modules" || name == "vendor" ||
		name == ".venv" || name == "venv" || name == "target" || name == ".cache" {
		return true
	}
	return strings.HasPrefix(name, ".")
}

// inspectGitRepo executa `git status --porcelain=v1 --branch` com timeout de 3s
// e prompts desabilitados para extrair o estado do repositório dir preservando
// o caminho bruto UTF-8 (RF-DEV-05, RNF-06).
func inspectGitRepo(dir string) RepoStatus {
	st := RepoStatus{
		Name: filepath.Base(dir),
		Path: dir,
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, "git", "-C", dir, "status", "--porcelain=v1", "--branch")
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "LC_ALL=C")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		st.Branch = "?"
		st.Err = sanitizeRNF02(msg)
		return st
	}

	parsed := parseGitStatusPorcelain(stdout.String())
	parsed.Name = st.Name
	parsed.Path = st.Path
	return parsed
}

// parseGitStatusPorcelain interpreta a saída de `git status --porcelain=v1 --branch`,
// contabilizando arquivos staged, modificados e untracked (RF-DEV-05).
func parseGitStatusPorcelain(raw string) RepoStatus {
	st := RepoStatus{Branch: "HEAD"}
	lines := strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n")
	for _, line := range lines {
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "## ") {
			parseBranchHeader(line[3:], &st)
			continue
		}
		if len(line) < 3 {
			continue
		}
		st.DirtyCount++
		x := line[0]
		y := line[1]
		switch {
		case x == '?' && y == '?':
			st.UntrackedCount++
		default:
			if x != ' ' && x != '?' {
				st.StagedCount++
			}
			if y != ' ' && y != '?' {
				st.ModifiedCount++
			}
		}
		if len(st.DirtyFiles) < 40 {
			st.DirtyFiles = append(st.DirtyFiles, sanitizeRNF02(line))
		}
	}
	return st
}

// parseBranchHeader extrai branch local, upstream, ahead, behind e estado [gone]
// da linha de cabeçalho `## ...` do formato porcelain v1 (RF-DEV-05).
func parseBranchHeader(header string, st *RepoStatus) {
	h := strings.TrimSpace(header)
	if strings.HasPrefix(h, "HEAD (no branch)") {
		st.Branch = "HEAD (detached)"
		return
	}
	if strings.HasPrefix(h, "No commits yet on ") {
		st.Branch = sanitizeRNF02(strings.TrimSpace(strings.TrimPrefix(h, "No commits yet on ")))
		return
	}
	if strings.HasPrefix(h, "Initial commit on ") {
		st.Branch = sanitizeRNF02(strings.TrimSpace(strings.TrimPrefix(h, "Initial commit on ")))
		return
	}

	// Extrai o bloco opcional no sufixo: " [ahead 2, behind 1]" ou " [gone]".
	if idx := strings.LastIndex(h, " ["); idx >= 0 && strings.HasSuffix(h, "]") {
		meta := h[idx+2 : len(h)-1]
		h = strings.TrimSpace(h[:idx])
		for _, part := range strings.Split(meta, ",") {
			p := strings.TrimSpace(part)
			switch {
			case p == "gone":
				st.Gone = true
			case strings.HasPrefix(p, "ahead "):
				if n, err := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(p, "ahead "))); err == nil {
					st.Ahead = n
				}
			case strings.HasPrefix(p, "behind "):
				if n, err := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(p, "behind "))); err == nil {
					st.Behind = n
				}
			}
		}
	}

	if dotIdx := strings.Index(h, "..."); dotIdx >= 0 {
		st.Branch = sanitizeRNF02(strings.TrimSpace(h[:dotIdx]))
		st.Upstream = sanitizeRNF02(strings.TrimSpace(h[dotIdx+3:]))
	} else {
		st.Branch = sanitizeRNF02(h)
	}
	if st.Branch == "" {
		st.Branch = "HEAD"
	}
}

// updateReposKey processa navegação, re-escaneamento (r), abertura no $EDITOR (o)
// e criação de card Kanban pré-preenchido (n) na sub-aba de Repositórios (RF-DEV-05, RNF-03).
func (m *Module) updateReposKey(msg tea.KeyMsg) tea.Cmd {
	switch msg.String() {
	case "j", "down":
		if len(m.repos) > 0 && m.repoIdx < len(m.repos)-1 {
			m.repoIdx++
		}
		return nil
	case "k", "up":
		if m.repoIdx > 0 {
			m.repoIdx--
		}
		return nil
	case "g", "home":
		m.repoIdx = 0
		return nil
	case "G", "end":
		if len(m.repos) > 0 {
			m.repoIdx = len(m.repos) - 1
		}
		return nil
	case "r":
		m.reposLoading = true
		m.setStatus("Escaneando repositorios git...", false)
		return scanReposCmd(m.repoRoots)
	case "o":
		if len(m.repos) == 0 {
			m.setStatus("[!] Nenhum repositorio selecionado", true)
			return nil
		}
		r := m.selectedRepo()
		return prepareEditorCmd(r.Path, "", 0)
	case "n":
		// Abre o modal de novo card Kanban preenchido com o repositório e branch selecionados.
		var repoPath, branch string
		if len(m.repos) > 0 {
			r := m.selectedRepo()
			repoPath = r.Path
			branch = r.Branch
		}
		m.openNewCardModal(repoPath, branch)
		return nil
	}
	return nil
}

// selectedRepo retorna o RepoStatus atualmente destacado na lista mantendo índice válido.
func (m *Module) selectedRepo() RepoStatus {
	if len(m.repos) == 0 {
		return RepoStatus{}
	}
	idx := m.repoIdx
	if idx < 0 {
		idx = 0
	}
	if idx >= len(m.repos) {
		idx = len(m.repos) - 1
	}
	return m.repos[idx]
}

// viewRepos renderiza o painel dividido com a lista de repositórios locais e o
// cartão lateral de detalhes Git e arquivos dirty (RF-DEV-05, RNF-04).
func (m *Module) viewRepos(width, height int) string {
	bodyH := height
	statusLine := ""
	if m.statusMsg != "" && height >= 8 {
		bodyH = height - 1
		statusLine = m.renderStatusLine(width)
	}

	leftW := width * 52 / 100
	if leftW < 28 {
		leftW = width / 2
	}
	if leftW > width-20 && width > 40 {
		leftW = width - 24
	}
	if leftW < 12 {
		leftW = width
	}
	rightW := width - 1 - leftW

	listTitle := fmt.Sprintf("REPOSITORIOS LOCAIS (%d)", len(m.repos))
	listBody := m.renderReposListBody(leftW-4, bodyH-2)
	leftCard := components.RenderCard(m.styles, listTitle, listBody, leftW, bodyH, true, "ctx_dev")

	var mainView string
	if rightW >= 18 {
		detailTitle := "STATUS GIT & ARQUIVOS"
		detailBody := m.renderRepoDetailBody(rightW-4, bodyH-2)
		rightCard := components.RenderCard(m.styles, detailTitle, detailBody, rightW, bodyH, false, "")
		mainView = lipgloss.JoinHorizontal(lipgloss.Top, leftCard, " ", rightCard)
	} else {
		mainView = leftCard
	}

	if statusLine != "" {
		return mainView + "\n" + statusLine
	}
	return mainView
}

// renderReposListBody constrói a lista rolável de repositórios encontrados com
// marcação semântica de limpo, dirty/desatualizado ou erro (RF-DEV-05, RNF-02).
func (m *Module) renderReposListBody(innerW, innerH int) string {
	if innerW < 6 || innerH < 1 {
		return ""
	}
	var lines []string
	rootsLabel := strings.Join(m.repoRoots, ", ")
	if rootsLabel == "" {
		rootsLabel = "."
	}
	lines = append(lines, m.styles.TextMuted.Render(components.Truncate("Roots: "+sanitizeRNF02(rootsLabel), innerW)))

	if m.reposLoading && len(m.repos) == 0 {
		lines = append(lines, m.styles.CtxDev.Render(components.SpinnerFrame(m.spinnerTick)+" Escaneando .git (ate 2 niveis)..."))
		return strings.Join(lines, "\n")
	}

	if len(m.repos) == 0 {
		lines = append(lines,
			"",
			m.styles.TextMuted.Render("Nenhum repositorio .git encontrado."),
			m.styles.TextSecondary.Render("[r] Re-escanear diretorios"),
		)
		return strings.Join(lines, "\n")
	}

	listSlots := innerH - 1
	if listSlots < 1 {
		listSlots = 1
	}
	start := 0
	if m.repoIdx >= listSlots {
		start = m.repoIdx - listSlots + 1
	}
	end := start + listSlots
	if end > len(m.repos) {
		end = len(m.repos)
	}

	for i := start; i < end; i++ {
		r := m.repos[i]
		prefix := "  "
		if i == m.repoIdx {
			prefix = "> "
		}

		stateMark := "[OK]"
		if r.Err != "" {
			stateMark = "[!]"
		} else if r.DirtyCount > 0 || r.Ahead > 0 || r.Behind > 0 {
			stateMark = fmt.Sprintf("*%d", r.DirtyCount)
		}

		syncTag := fmt.Sprintf("+%d/-%d", r.Ahead, r.Behind)
		branchPart := r.Branch
		if r.DirtyCount > 0 && r.Err == "" {
			branchPart += "*"
		}

		lineText := fmt.Sprintf("%s%-14s [%s] %-4s %s", prefix, components.Truncate(sanitizeRNF02(r.Name), 14), components.Truncate(sanitizeRNF02(branchPart), 14), stateMark, syncTag)
		lineText = components.Truncate(lineText, innerW)

		switch {
		case i == m.repoIdx:
			lines = append(lines, m.styles.SelectedRow.Render(padRightCells(lineText, innerW)))
		case r.Err != "":
			lines = append(lines, m.styles.StateErr.Render(lineText))
		case r.DirtyCount > 0 || r.Ahead > 0 || r.Behind > 0:
			lines = append(lines, m.styles.StateWarn.Render(lineText))
		default:
			lines = append(lines, m.styles.StateOK.Render(lineText))
		}
	}

	return strings.Join(lines, "\n")
}

// renderRepoDetailBody exibe branch, upstream, contadores staged/modified/untracked
// e a lista de arquivos alterados do repositório selecionado (RF-DEV-05).
func (m *Module) renderRepoDetailBody(innerW, innerH int) string {
	if innerW < 8 || innerH < 1 {
		return ""
	}
	if len(m.repos) == 0 {
		return m.styles.TextMuted.Render("Selecione um repositorio para ver status detalhado.")
	}
	r := m.selectedRepo()

	var lines []string
	lines = append(lines,
		m.styles.TitleFocused.Render(components.Truncate("Repo: "+sanitizeRNF02(r.Name), innerW)),
		m.styles.TextSecondary.Render(components.Truncate("Dir:  "+sanitizeRNF02(r.Path), innerW)),
	)

	branchStr := sanitizeRNF02(r.Branch)
	if r.Upstream != "" {
		branchStr += " -> " + sanitizeRNF02(r.Upstream)
	}
	if r.Gone {
		branchStr += " [gone]"
	}
	lines = append(lines, m.styles.CtxDev.Render(components.Truncate("Branch: "+branchStr, innerW)))
	lines = append(lines, m.styles.TextPrimary.Render(components.Truncate(
		fmt.Sprintf("Sync: +%d ahead / -%d behind | Dirty: %d (S:%d M:%d U:%d)",
			r.Ahead, r.Behind, r.DirtyCount, r.StagedCount, r.ModifiedCount, r.UntrackedCount),
		innerW,
	)))
	lines = append(lines, m.styles.BorderMuted.Render(strings.Repeat("┄", innerW)))

	if r.Err != "" {
		lines = append(lines, m.styles.StateErr.Render(components.Truncate("Erro: "+sanitizeRNF02(r.Err), innerW)))
	} else if len(r.DirtyFiles) == 0 {
		lines = append(lines, m.styles.StateOK.Render("[OK] Working tree limpo"))
	} else {
		avail := innerH - len(lines) - 1
		if avail < 1 {
			avail = 1
		}
		totalDirty := len(r.DirtyFiles)
		if r.DirtyCount > totalDirty {
			totalDirty = r.DirtyCount
		}
		if totalDirty > avail {
			shown := avail - 1
			for i := 0; i < shown && i < len(r.DirtyFiles); i++ {
				lines = append(lines, m.styles.StateWarn.Render(components.Truncate(r.DirtyFiles[i], innerW)))
			}
			lines = append(lines, m.styles.TextMuted.Render(fmt.Sprintf("... +%d arquivos", totalDirty-shown)))
		} else {
			for _, df := range r.DirtyFiles {
				lines = append(lines, m.styles.StateWarn.Render(components.Truncate(df, innerW)))
			}
		}
	}

	for len(lines) < innerH-1 {
		lines = append(lines, "")
	}
	if len(lines) >= innerH {
		lines = lines[:innerH-1]
	}
	lines = append(lines, m.styles.TextMuted.Render(components.Truncate("[r] Atualizar  [o] $EDITOR  [n] Novo Card", innerW)))
	return strings.Join(lines, "\n")
}
