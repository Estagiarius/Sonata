package files

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"tui-workspace/internal/contracts"
	"tui-workspace/internal/ui"
	"tui-workspace/internal/ui/components"
)

// New constrói um módulo Arquivos & Discos configurado com cfg, aplicando tema, ponto
// de montagem padrão do cofre clínico e diretório inicial seguros (RF-ARQ-01 a RF-ARQ-05, RNF-06).
func New(cfg Config) *Module {
	if cfg.Styles == nil {
		cfg.Styles = ui.NewStyles(nil)
	}
	if strings.TrimSpace(cfg.VaultMountPoint) == "" {
		cfg.VaultMountPoint = defaultVaultMountPoint
	} else {
		cfg.VaultMountPoint = filepath.Clean(cfg.VaultMountPoint)
	}
	if strings.TrimSpace(cfg.MountsFile) == "" {
		cfg.MountsFile = defaultMountsFile
	}

	startDir := strings.TrimSpace(cfg.StartDir)
	if startDir == "" {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			startDir = home
		} else if cwd, err := os.Getwd(); err == nil && cwd != "" {
			startDir = cwd
		} else {
			startDir = string(filepath.Separator)
		}
	}
	startDir = filepath.Clean(startDir)

	m := &Module{
		cfg:             cfg,
		styles:          cfg.Styles,
		width:           100,
		height:          28,
		focus:           focusLeft,
		rightMode:       rightModeDir,
		modal:           modalNone,
		lsblkRunner:     defaultLsblkRunner,
		pdftotextRunner: defaultPdftotextRunner,
		udisksRunner:    defaultUdisksRunner,
		left: paneState{
			dir:      startDir,
			selected: make(map[string]bool),
		},
		right: paneState{
			dir:      startDir,
			selected: make(map[string]bool),
		},
	}
	return m
}

// ID retorna o identificador único do módulo Arquivos (contracts.ModFiles).
func (m *Module) ID() contracts.ModuleID {
	return contracts.ModFiles
}

// Title retorna o título do módulo exibido no cabeçalho em ASCII compatível com RNF-02.
func (m *Module) Title() string {
	return "ARQUIVOS & DISCOS"
}

// ContextColorToken retorna o token de cor semântica do módulo ("ctx_files").
func (m *Module) ContextColorToken() string {
	return "ctx_files"
}

// IsCapturingText informa ao roteador global se há entrada textual capturando atalhos simples (RNF-03).
func (m *Module) IsCapturingText() bool {
	return false
}

// Init agenda o carregamento assíncrono inicial de discos, painéis esquerdo/direito e favoritos (RNF-05).
func (m *Module) Init() tea.Cmd {
	cmds := []tea.Cmd{
		m.loadDisksCmd(),
		m.reloadPaneCmd(focusLeft, ""),
		m.reloadPaneCmd(focusRight, ""),
	}
	if cmd := m.loadBookmarksCmd(); cmd != nil {
		cmds = append(cmds, cmd)
	}
	return tea.Batch(cmds...)
}

// OnFocus atualiza discos, painéis e favoritos preservando os itens sob os cursores atuais (RF-CORE-01, RNF-05).
func (m *Module) OnFocus() tea.Cmd {
	leftFocus := ""
	if cur, ok := m.left.currentEntry(); ok {
		leftFocus = cur.Name
	}
	rightFocus := ""
	if cur, ok := m.right.currentEntry(); ok {
		rightFocus = cur.Name
	}

	cmds := []tea.Cmd{
		m.loadDisksCmd(),
		m.reloadPaneCmd(focusLeft, leftFocus),
		m.reloadPaneCmd(focusRight, rightFocus),
	}
	if cmd := m.loadBookmarksCmd(); cmd != nil {
		cmds = append(cmds, cmd)
	}
	return tea.Batch(cmds...)
}

// OnBlur preserva diretórios, cursores e seleção ao alternar entre módulos (RF-CORE-01).
func (m *Module) OnBlur() tea.Cmd {
	return nil
}

// ContextualHints retorna de 2 a 5 atalhos principais para o rodapé dinâmico conforme modal, foco ou preview (RNF-02, RNF-03).
func (m *Module) ContextualHints() []contracts.KeyHint {
	switch m.modal {
	case modalConfirmDelete:
		return []contracts.KeyHint{
			{Key: "y", Desc: "Confirmar Remocao"},
			{Key: "n/Esc", Desc: "Cancelar"},
		}
	case modalDisks:
		return []contracts.KeyHint{
			{Key: "j/k", Desc: "Selecionar Disco"},
			{Key: "m/Enter", Desc: "Montar/Desmontar"},
			{Key: "r", Desc: "Atualizar"},
			{Key: "Esc", Desc: "Fechar"},
		}
	case modalBookmarks:
		return []contracts.KeyHint{
			{Key: "j/k", Desc: "Navegar"},
			{Key: "Enter", Desc: "Abrir Path"},
			{Key: "d", Desc: "Remover"},
			{Key: "B/Esc", Desc: "Fechar"},
		}
	}

	if m.focus == focusDisks {
		return []contracts.KeyHint{
			{Key: "j/k", Desc: "Disco"},
			{Key: "m/Enter", Desc: "Montar/Desm"},
			{Key: "r", Desc: "Atualizar"},
			{Key: "Tab", Desc: "Paineis"},
		}
	}

	if m.focus == focusRight && m.rightMode == rightModePreview {
		return []contracts.KeyHint{
			{Key: "j/k", Desc: "Rolar"},
			{Key: "Tab", Desc: "Painel Esq"},
			{Key: "p", Desc: "Diretorio"},
			{Key: "b", Desc: "Favorito"},
		}
	}

	return []contracts.KeyHint{
		{Key: "Tab", Desc: "Trocar Painel"},
		{Key: "Space", Desc: "Selecionar"},
		{Key: "p", Desc: "Preview"},
		{Key: "c/v/d", Desc: "Cop/Mov/Del"},
		{Key: "m/b/B", Desc: "Disco/Fav"},
	}
}

// Update processa mensagens Bubble Tea (SIGWINCH, listagens assíncronas, discos, preview,
// progresso/término de operações em background, udisksctl, favoritos e teclado), descartando
// respostas fora de sequência por reqSeq/disksReqSeq/jobID (RNF-04, RNF-05).
func (m *Module) Update(msg tea.Msg) (contracts.WorkspaceModule, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		if msg.Width > 0 {
			m.width = msg.Width
		}
		if msg.Height > 0 {
			m.height = msg.Height
		}
		return m, nil

	case disksLoadedMsg:
		if msg.seq != m.disksReqSeq {
			return m, nil
		}
		m.disksLoading = false
		m.disksErr = msg.err
		if msg.disks != nil {
			m.disks = msg.disks
		}
		m.clampDiskCursor(4)
		return m, nil

	case dirLoadedMsg:
		p := m.paneByZone(msg.pane)
		if p == nil || msg.seq != p.reqSeq {
			return m, nil
		}
		p.loading = false
		p.loaded = true
		p.dir = msg.dir
		p.err = msg.err
		p.entries = msg.entries

		// Remove seleções obsoletas que não existem mais no diretório recarregado.
		if len(p.selected) > 0 {
			present := make(map[string]bool, len(p.entries))
			for _, e := range p.entries {
				if !e.IsParent {
					present[e.Path] = true
				}
			}
			for path := range p.selected {
				if !present[path] {
					delete(p.selected, path)
				}
			}
		}

		if msg.pendingFocus != "" {
			for i, e := range p.entries {
				if e.Name == msg.pendingFocus {
					p.cursor = i
					break
				}
			}
		}
		p.clampCursor(10)

		if msg.pane == focusLeft && m.rightMode == rightModePreview && m.preview.path == "" {
			if cmd := m.previewSelectedInLeft(); cmd != nil {
				return m, cmd
			}
		}
		return m, nil

	case previewLoadedMsg:
		if msg.seq != m.preview.reqSeq {
			return m, nil
		}
		m.preview.loading = false
		m.preview.path = msg.path
		m.preview.title = msg.title
		m.preview.kind = msg.kind
		m.preview.lines = msg.lines
		m.preview.notice = msg.notice
		m.preview.scrollOffset = 0
		return m, nil

	case fileOpProgressMsg:
		if !m.bgOp.active || msg.job.id != m.bgOp.jobID {
			return m, nil
		}
		m.bgOp.done = msg.done
		m.bgOp.total = msg.total
		m.bgOp.percent = msg.percent
		m.bgOp.current = msg.current
		return m, runFileOpStepCmd(msg.job, m.cfg.Search, m.cfg.VaultMountPoint)

	case fileOpDoneMsg:
		if msg.jobID == m.bgOp.jobID {
			m.bgOp.active = false
			m.bgOp.percent = 100
		}
		if msg.err != "" {
			m.setStatus(fmt.Sprintf("[ERRO] %s: %s", msg.kind, msg.err), true)
		} else {
			m.setStatus(fmt.Sprintf("[OK] %s concluido (%d item(ns))", opPastLabel(msg.kind), msg.count), false)
		}

		var cmds []tea.Cmd
		srcFocus := ""
		if p := m.paneByZone(msg.srcPane); p != nil {
			if cur, ok := p.currentEntry(); ok {
				srcFocus = cur.Name
			}
			cmds = append(cmds, m.reloadPaneCmd(msg.srcPane, srcFocus))
		}
		if msg.dstPane != msg.srcPane && msg.dstPane != focusDisks {
			if dst := m.paneByZone(msg.dstPane); dst != nil {
				dstFocus := ""
				if cur, ok := dst.currentEntry(); ok {
					dstFocus = cur.Name
				}
				cmds = append(cmds, m.reloadPaneCmd(msg.dstPane, dstFocus))
			}
		} else if msg.kind == opDelete && m.rightMode == rightModeDir {
			otherPane := focusRight
			if msg.srcPane == focusRight {
				otherPane = focusLeft
			}
			if other := m.paneByZone(otherPane); other != nil && filepath.Clean(other.dir) == filepath.Clean(msg.srcDir) {
				otherFocus := ""
				if cur, ok := other.currentEntry(); ok {
					otherFocus = cur.Name
				}
				cmds = append(cmds, m.reloadPaneCmd(otherPane, otherFocus))
			}
		}
		if (msg.kind == opDelete || msg.kind == opMove) && m.rightMode == rightModePreview && m.preview.path != "" {
			cleanPrev := filepath.Clean(m.preview.path)
			cleanSrcDir := filepath.Clean(msg.srcDir)
			if cleanPrev == cleanSrcDir || strings.HasPrefix(cleanPrev, cleanSrcDir+string(filepath.Separator)) {
				if _, statErr := os.Stat(cleanPrev); statErr != nil {
					m.preview.path = ""
					m.preview.title = ""
					m.preview.lines = nil
					m.preview.scrollOffset = 0
					if msg.srcPane != focusLeft {
						if cmd := m.previewSelectedInLeft(); cmd != nil {
							cmds = append(cmds, cmd)
						}
					}
				}
			}
		}
		return m, tea.Batch(cmds...)

	case udisksResultMsg:
		if msg.err != "" {
			m.setStatus(msg.err, true)
			return m, nil
		}
		action := "Desmontado"
		if msg.mount {
			action = "Montado"
		}
		m.setStatus(fmt.Sprintf("[OK] %s: %s", action, sanitizeSingleLine(msg.device)), false)
		return m, m.loadDisksCmd()

	case bookmarksLoadedMsg:
		if msg.err != "" {
			m.setStatus("Erro favoritos: "+msg.err, true)
			return m, nil
		}
		dedup := make([]contracts.FileBookmark, 0, len(msg.items))
		seen := make(map[string]bool, len(msg.items))
		for _, bm := range msg.items {
			cp := filepath.Clean(bm.Path)
			if seen[cp] {
				continue
			}
			seen[cp] = true
			dedup = append(dedup, bm)
		}
		m.bookmarks = dedup
		m.clampBookmarkCursor(8)
		return m, nil

	case bookmarkJumpMsg:
		return m, m.applyBookmarkJump(msg)

	case bookmarkAddedMsg:
		if msg.err != "" {
			m.setStatus("Erro ao favoritar: "+msg.err, true)
			return m, nil
		}
		if msg.item.ID == 0 {
			m.nextLocalBmID++
			msg.item.ID = m.nextLocalBmID
		}
		replaced := false
		for i := range m.bookmarks {
			if filepath.Clean(m.bookmarks[i].Path) == filepath.Clean(msg.item.Path) {
				m.bookmarks[i] = msg.item
				replaced = true
				break
			}
		}
		if !replaced {
			m.bookmarks = append(m.bookmarks, msg.item)
		}
		if msg.vaulted {
			m.setStatus("Favorito salvo (cofre isolado da busca global): "+sanitizeSingleLine(msg.item.Alias), false)
		} else if msg.indexed {
			m.setStatus("Favorito salvo e indexado: "+sanitizeSingleLine(msg.item.Alias), false)
		} else {
			m.setStatus("Favorito salvo: "+sanitizeSingleLine(msg.item.Alias), false)
		}
		return m, nil

	case bookmarkRemovedMsg:
		if msg.err != "" {
			m.setStatus("Erro ao remover favorito: "+msg.err, true)
			return m, nil
		}
		filtered := make([]contracts.FileBookmark, 0, len(m.bookmarks))
		for _, bm := range m.bookmarks {
			if msg.id > 0 && bm.ID == msg.id {
				continue
			}
			if filepath.Clean(bm.Path) == filepath.Clean(msg.path) {
				continue
			}
			filtered = append(filtered, bm)
		}
		m.bookmarks = filtered
		m.clampBookmarkCursor(8)
		m.setStatus("Favorito removido", false)
		return m, nil

	case tea.KeyMsg:
		return m.handleKey(msg)
	}

	return m, nil
}

// opPastLabel converte opKind no substantivo amigável exibido na barra de status após concluir o job.
func opPastLabel(k opKind) string {
	switch k {
	case opCopy:
		return "Copia"
	case opMove:
		return "Movimentacao"
	case opDelete:
		return "Remocao"
	default:
		return "Operacao"
	}
}

// handleKey processa atalhos de teclado 100% sem mouse para troca de painéis, discos,
// preview, favoritos e operações de arquivos (RF-ARQ-01 a RF-ARQ-05, RNF-03).
func (m *Module) handleKey(msg tea.KeyMsg) (contracts.WorkspaceModule, tea.Cmd) {
	key := msg.String()

	if m.modal != modalNone {
		return m.handleModalKey(msg, key)
	}

	switch key {
	case "tab":
		if m.focus == focusLeft {
			m.focus = focusRight
		} else {
			m.focus = focusLeft
		}
		return m, nil

	case "shift+tab":
		if m.focus == focusDisks {
			m.focus = focusLeft
		} else {
			m.focus = focusDisks
		}
		return m, nil

	case "p":
		if m.rightMode == rightModeDir {
			m.rightMode = rightModePreview
			m.preview.scrollOffset = 0
			return m, m.triggerPreviewFromContext()
		}
		m.rightMode = rightModeDir
		return m, nil

	case "B":
		m.modal = modalBookmarks
		m.clampBookmarkCursor(8)
		if cmd := m.loadBookmarksCmd(); cmd != nil {
			return m, cmd
		}
		return m, nil

	case "b":
		targetPath := m.activeBookmarkTarget()
		if targetPath == "" {
			m.setStatus("Nenhum caminho valido para favoritar", true)
			return m, nil
		}
		return m, m.addBookmarkCmd(targetPath)

	case "m":
		if m.focus == focusDisks {
			return m, m.mountSelectedDiskCmd()
		}
		m.modal = modalDisks
		m.clampDiskCursor(8)
		if len(m.disks) == 0 && !m.disksLoading {
			return m, m.loadDisksCmd()
		}
		return m, nil

	case "r":
		leftName, rightName := "", ""
		if cur, ok := m.left.currentEntry(); ok {
			leftName = cur.Name
		}
		if cur, ok := m.right.currentEntry(); ok {
			rightName = cur.Name
		}
		m.setStatus("Atualizando discos e diretorios...", false)
		return m, tea.Batch(
			m.loadDisksCmd(),
			m.reloadPaneCmd(focusLeft, leftName),
			m.reloadPaneCmd(focusRight, rightName),
		)
	}

	if m.focus == focusDisks {
		switch key {
		case "j", "down":
			if len(m.disks) > 0 && m.diskCursor < len(m.disks)-1 {
				m.diskCursor++
			}
		case "k", "up":
			if m.diskCursor > 0 {
				m.diskCursor--
			}
		case "enter":
			return m, m.mountSelectedDiskCmd()
		case "esc":
			m.focus = focusLeft
		}
		return m, nil
	}

	if m.focus == focusRight && m.rightMode == rightModePreview {
		switch key {
		case "j", "down":
			m.preview.scrollOffset++
		case "k", "up":
			if m.preview.scrollOffset > 0 {
				m.preview.scrollOffset--
			}
		case "pgdown":
			m.preview.scrollOffset += 10
		case "pgup":
			m.preview.scrollOffset -= 10
			if m.preview.scrollOffset < 0 {
				m.preview.scrollOffset = 0
			}
		case "g", "home":
			m.preview.scrollOffset = 0
		case "G", "end":
			if len(m.preview.lines) > 0 {
				m.preview.scrollOffset = len(m.preview.lines) - 1
			}
		case "h", "backspace", "left", "esc":
			m.rightMode = rightModeDir
		}
		return m, nil
	}

	activePane := m.activeFilePane()
	if activePane == nil {
		return m, nil
	}

	switch key {
	case "j", "down":
		if activePane.moveCursor(1) && m.focus == focusLeft && m.rightMode == rightModePreview {
			return m, m.previewSelectedInLeft()
		}
	case "k", "up":
		if activePane.moveCursor(-1) && m.focus == focusLeft && m.rightMode == rightModePreview {
			return m, m.previewSelectedInLeft()
		}
	case "pgdown":
		if activePane.moveCursor(10) && m.focus == focusLeft && m.rightMode == rightModePreview {
			return m, m.previewSelectedInLeft()
		}
	case "pgup":
		if activePane.moveCursor(-10) && m.focus == focusLeft && m.rightMode == rightModePreview {
			return m, m.previewSelectedInLeft()
		}
	case "g", "home":
		if activePane.moveCursor(-len(activePane.entries)) && m.focus == focusLeft && m.rightMode == rightModePreview {
			return m, m.previewSelectedInLeft()
		}
	case "G", "end":
		if activePane.moveCursor(len(activePane.entries)) && m.focus == focusLeft && m.rightMode == rightModePreview {
			return m, m.previewSelectedInLeft()
		}
	case " ", "space":
		if !activePane.loading {
			activePane.toggleSelection()
		}
	case "enter", "l", "right":
		if !activePane.loading {
			return m, m.activateCurrentEntry(activePane)
		}
	case "h", "backspace", "left":
		if !activePane.loading {
			return m, m.goParentDir(activePane)
		}
	case "c", "f5":
		if !activePane.loading {
			return m, m.startTransferOp(opCopy)
		}
	case "v", "f6":
		if !activePane.loading {
			return m, m.startTransferOp(opMove)
		}
	case "d", "f8":
		if activePane.loading {
			return m, nil
		}
		targets := activePane.actionTargets()
		if len(targets) == 0 {
			m.setStatus("Selecione um arquivo ou diretorio para remover", true)
			return m, nil
		}
		m.pendingDelete = targets
		m.deletePane = m.focus
		m.modal = modalConfirmDelete
	}

	return m, nil
}

// handleModalKey trata eventos de teclado nos modais de confirmação de remoção, discos e favoritos (RNF-03).
func (m *Module) handleModalKey(msg tea.KeyMsg, key string) (contracts.WorkspaceModule, tea.Cmd) {
	_ = msg
	switch m.modal {
	case modalConfirmDelete:
		switch key {
		case "y", "Y":
			targets := m.pendingDelete
			srcPane := m.deletePane
			m.pendingDelete = nil
			m.modal = modalNone
			return m, m.startDeleteOp(srcPane, targets)
		case "n", "N", "esc", "q":
			m.pendingDelete = nil
			m.modal = modalNone
			m.setStatus("Remocao cancelada", false)
			return m, nil
		}

	case modalDisks:
		switch key {
		case "esc", "q":
			m.modal = modalNone
		case "j", "down":
			if len(m.disks) > 0 && m.diskCursor < len(m.disks)-1 {
				m.diskCursor++
			}
		case "k", "up":
			if m.diskCursor > 0 {
				m.diskCursor--
			}
		case "r":
			return m, m.loadDisksCmd()
		case "m", "enter":
			return m, m.mountSelectedDiskCmd()
		}

	case modalBookmarks:
		switch key {
		case "esc", "q", "B":
			m.modal = modalNone
		case "j", "down":
			if len(m.bookmarks) > 0 && m.bookmarkCursor < len(m.bookmarks)-1 {
				m.bookmarkCursor++
			}
		case "k", "up":
			if m.bookmarkCursor > 0 {
				m.bookmarkCursor--
			}
		case "enter":
			if len(m.bookmarks) > 0 && m.bookmarkCursor >= 0 && m.bookmarkCursor < len(m.bookmarks) {
				bm := m.bookmarks[m.bookmarkCursor]
				m.modal = modalNone
				return m, m.jumpToBookmark(bm)
			}
		case "d", "x", "delete":
			if len(m.bookmarks) > 0 && m.bookmarkCursor >= 0 && m.bookmarkCursor < len(m.bookmarks) {
				bm := m.bookmarks[m.bookmarkCursor]
				return m, m.removeBookmarkCmd(bm)
			}
		}
	}
	return m, nil
}

// paneByZone devolve o ponteiro para paneState correspondente à zona de foco (esquerdo ou direito).
func (m *Module) paneByZone(z focusZone) *paneState {
	switch z {
	case focusLeft:
		return &m.left
	case focusRight:
		return &m.right
	default:
		return nil
	}
}

// activeFilePane devolve o painel navegador atualmente ativo para comandos de arquivo, ou nil se em discos/preview.
func (m *Module) activeFilePane() *paneState {
	if m.focus == focusRight && m.rightMode == rightModeDir {
		return &m.right
	}
	if m.focus == focusLeft {
		return &m.left
	}
	return nil
}

// reloadPaneCmd incrementa reqSeq do painel e dispara loadDirCmd assíncrono via tea.Cmd (RNF-05).
func (m *Module) reloadPaneCmd(zone focusZone, pendingFocus string) tea.Cmd {
	p := m.paneByZone(zone)
	if p == nil {
		return nil
	}
	p.reqSeq++
	p.loading = true
	return loadDirCmd(zone, p.dir, p.reqSeq, pendingFocus)
}

// activateCurrentEntry entra no diretório selecionado ou abre o arquivo em preview assíncrono no painel direito (RF-ARQ-01, RF-ARQ-02).
func (m *Module) activateCurrentEntry(p *paneState) tea.Cmd {
	cur, ok := p.currentEntry()
	if !ok {
		return nil
	}
	if cur.IsParent {
		return m.goParentDir(p)
	}
	if cur.IsDir {
		p.dir = filepath.Clean(cur.Path)
		p.entries = nil
		p.err = ""
		p.cursor = 0
		p.scrollOffset = 0
		p.selected = make(map[string]bool)
		return m.reloadPaneCmd(m.focus, "")
	}

	m.rightMode = rightModePreview
	m.preview.scrollOffset = 0
	return m.loadPreviewCmd(cur.Path)
}

// goParentDir sobe ao diretório pai mantendo o foco no nome do subdiretório anterior após recarregar (RF-ARQ-01).
func (m *Module) goParentDir(p *paneState) tea.Cmd {
	cleanCur := filepath.Clean(p.dir)
	parent := filepath.Dir(cleanCur)
	if parent == cleanCur {
		return nil
	}
	prevName := filepath.Base(cleanCur)
	p.dir = parent
	p.entries = nil
	p.err = ""
	p.cursor = 0
	p.scrollOffset = 0
	p.selected = make(map[string]bool)
	return m.reloadPaneCmd(m.focus, prevName)
}

// triggerPreviewFromContext dispara o preview assíncrono para a entrada selecionada ao ativar o modo preview (RF-ARQ-02).
func (m *Module) triggerPreviewFromContext() tea.Cmd {
	if cur, ok := m.left.currentEntry(); ok && !cur.IsParent {
		return m.loadPreviewCmd(cur.Path)
	}
	if cur, ok := m.right.currentEntry(); ok && !cur.IsParent {
		return m.loadPreviewCmd(cur.Path)
	}
	return nil
}

// previewSelectedInLeft atualiza automaticamente o preview ao mover o cursor no painel esquerdo (RF-ARQ-02).
func (m *Module) previewSelectedInLeft() tea.Cmd {
	cur, ok := m.left.currentEntry()
	if !ok {
		return nil
	}
	target := cur.Path
	if cur.IsParent {
		target = m.left.dir
	}
	if target == m.preview.path {
		return nil
	}
	m.preview.scrollOffset = 0
	return m.loadPreviewCmd(target)
}

// activeBookmarkTarget escolhe o arquivo/diretório sob o cursor ou o diretório atual como alvo de favorito (RF-ARQ-04).
func (m *Module) activeBookmarkTarget() string {
	p := m.activeFilePane()
	if p == nil {
		p = &m.left
	}
	if cur, ok := p.currentEntry(); ok && !cur.IsParent {
		return cur.Path
	}
	return p.dir
}

// mountSelectedDiskCmd inicia assincronamente via udisksctl a montagem ou desmontagem do disco selecionado (RF-ARQ-03, RNF-05).
func (m *Module) mountSelectedDiskCmd() tea.Cmd {
	if len(m.disks) == 0 || m.diskCursor < 0 || m.diskCursor >= len(m.disks) {
		m.setStatus("Nenhum dispositivo selecionado", true)
		return nil
	}
	d := m.disks[m.diskCursor]
	m.setStatus(fmt.Sprintf("Executando udisksctl em %s...", sanitizeSingleLine(d.Device)), false)
	return m.udisksMountCmd(!d.Mounted, d.Device)
}

// startTransferOp valida origem/destino e inicia uma fila em background (opCopy ou opMove) entre painéis (RF-ARQ-01, RF-ARQ-05).
func (m *Module) startTransferOp(kind opKind) tea.Cmd {
	if m.bgOp.active {
		m.setStatus("Aguarde operacao em background concluir", true)
		return nil
	}

	srcPane := m.focus
	if srcPane != focusLeft && srcPane != focusRight {
		return nil
	}
	dstPane := focusRight
	if srcPane == focusRight {
		dstPane = focusLeft
	}

	src := m.paneByZone(srcPane)
	dst := m.paneByZone(dstPane)
	if src == nil || dst == nil {
		return nil
	}

	targets := src.actionTargets()
	if len(targets) == 0 {
		m.setStatus("Selecione um arquivo ou diretorio primeiro", true)
		return nil
	}

	sameDir := filepath.Clean(src.dir) == filepath.Clean(dst.dir)
	if !sameDir {
		if srcInfo, errS := os.Stat(src.dir); errS == nil {
			if dstInfo, errD := os.Stat(dst.dir); errD == nil && os.SameFile(srcInfo, dstInfo) {
				sameDir = true
			}
		}
	}
	if sameDir {
		m.setStatus("Origem e destino sao o mesmo diretorio (use Tab para navegar no outro painel)", true)
		return nil
	}

	m.nextJobID++
	job := fileOpJob{
		id:      m.nextJobID,
		kind:    kind,
		targets: targets,
		srcDir:  src.dir,
		destDir: dst.dir,
		srcPane: srcPane,
		dstPane: dstPane,
		nextIdx: 0,
	}

	src.selected = make(map[string]bool)
	m.bgOp = bgOpState{
		active:  true,
		jobID:   job.id,
		kind:    kind,
		done:    0,
		total:   len(targets),
		percent: 0,
		current: sanitizeSingleLine(targets[0].Name),
	}
	return runFileOpStepCmd(job, m.cfg.Search, m.cfg.VaultMountPoint)
}

// startDeleteOp inicia a fila assíncrona de remoção confirmada via tea.Cmd (RF-ARQ-01, RF-ARQ-05).
func (m *Module) startDeleteOp(srcPane focusZone, targets []fileOpTarget) tea.Cmd {
	if m.bgOp.active {
		m.setStatus("Aguarde operacao em background concluir", true)
		return nil
	}
	src := m.paneByZone(srcPane)
	if src == nil || len(targets) == 0 {
		return nil
	}

	m.nextJobID++
	job := fileOpJob{
		id:      m.nextJobID,
		kind:    opDelete,
		targets: targets,
		srcDir:  src.dir,
		srcPane: srcPane,
		dstPane: srcPane,
		nextIdx: 0,
	}
	src.selected = make(map[string]bool)
	m.bgOp = bgOpState{
		active:  true,
		jobID:   job.id,
		kind:    opDelete,
		done:    0,
		total:   len(targets),
		percent: 0,
		current: sanitizeSingleLine(targets[0].Name),
	}
	return runFileOpStepCmd(job, m.cfg.Search, m.cfg.VaultMountPoint)
}

// setStatus atualiza a mensagem de status da barra inferior aplicando sanitização RNF-02.
func (m *Module) setStatus(msg string, isErr bool) {
	m.statusMsg = sanitizeSingleLine(msg)
	m.statusErr = isErr
}

// View renderiza o cartão de discos no topo, os dois painéis lado a lado (ou preview),
// a barra inferior de progresso/status e o modal ativo dentro das dimensões exatas
// width x height, em conformidade estrita com RNF-02 e RNF-04.
func (m *Module) View(width, height int) string {
	if width <= 0 || height <= 0 {
		return ""
	}

	statusH := 1
	if height < 6 {
		statusH = 0
	}
	availH := height - statusH

	disksH := 0
	if availH >= 10 {
		desired := len(m.disks) + 2
		if desired < 4 {
			desired = 4
		}
		if desired > 5 {
			desired = 5
		}
		if height >= 28 && len(m.disks) >= 4 {
			desired = 6
		}
		if availH-desired < 6 {
			desired = availH - 6
		}
		disksH = desired
	} else if availH >= 6 {
		disksH = 3
	}
	panesH := availH - disksH

	var sections []string
	if disksH > 0 {
		sections = append(sections, m.renderDisksCard(width, disksH))
	}

	if panesH > 0 {
		leftFocused := m.focus == focusLeft && m.modal == modalNone
		rightFocused := m.focus == focusRight && m.modal == modalNone

		if width >= 20 {
			leftW := (width - 1) / 2
			rightW := width - 1 - leftW

			leftCard := m.renderPaneCard(&m.left, leftFocused, leftW, panesH)
			var rightCard string
			if m.rightMode == rightModePreview {
				rightCard = m.renderPreviewCard(rightFocused, rightW, panesH)
			} else {
				rightCard = m.renderPaneCard(&m.right, rightFocused, rightW, panesH)
			}
			sections = append(sections, lipgloss.JoinHorizontal(lipgloss.Top, leftCard, " ", rightCard))
		} else {
			if m.focus == focusRight && m.rightMode == rightModePreview {
				sections = append(sections, m.renderPreviewCard(rightFocused, width, panesH))
			} else if m.focus == focusRight {
				sections = append(sections, m.renderPaneCard(&m.right, rightFocused, width, panesH))
			} else {
				sections = append(sections, m.renderPaneCard(&m.left, leftFocused, width, panesH))
			}
		}
	}

	if statusH > 0 {
		sections = append(sections, m.renderBottomBar(width))
	}

	base := fitModuleDimensions(strings.Join(sections, "\n"), width, height)

	switch m.modal {
	case modalConfirmDelete:
		modalW := min(62, max(28, width-6))
		return fitModuleDimensions(
			components.OverlayModal(m.styles, base, "CONFIRMAR REMOCAO", m.renderDeleteModalBody(modalW-4), width, height, modalW),
			width,
			height,
		)
	case modalDisks:
		modalW := min(74, max(32, width-4))
		return fitModuleDimensions(
			components.OverlayModal(m.styles, base, "DISCOS & MONTAGEM (udisksctl)", m.renderDisksModalBody(modalW-4), width, height, modalW),
			width,
			height,
		)
	case modalBookmarks:
		modalW := min(74, max(32, width-4))
		return fitModuleDimensions(
			components.OverlayModal(m.styles, base, "FAVORITOS / BOOKMARKS", m.renderBookmarksModalBody(modalW-4), width, height, modalW),
			width,
			height,
		)
	}

	return base
}

// renderDeleteModalBody constrói o conteúdo do modal de confirmação listando até 5 alvos (RF-ARQ-01, RNF-02).
func (m *Module) renderDeleteModalBody(contentWidth int) string {
	if contentWidth < 18 {
		contentWidth = 18
	}
	lines := []string{
		m.styles.StateErr.Bold(true).Render(components.Truncate(fmt.Sprintf("Remover %d item(ns) permanentemente?", len(m.pendingDelete)), contentWidth)),
		"",
	}
	limit := 5
	for i, t := range m.pendingDelete {
		if i >= limit {
			lines = append(lines, m.styles.TextMuted.Render(fmt.Sprintf("  ... (+%d item(ns))", len(m.pendingDelete)-limit)))
			break
		}
		tag := "[FILE]"
		if t.IsDir {
			tag = "[DIR]"
		}
		row := fmt.Sprintf("  %s %s", tag, sanitizeSingleLine(t.Name))
		lines = append(lines, m.styles.TextPrimary.Render(components.Truncate(row, contentWidth)))
	}
	lines = append(lines, "", m.styles.StateWarn.Render(components.Truncate("[y] Confirmar remocao   [n / Esc] Cancelar", contentWidth)))
	return strings.Join(lines, "\n")
}

// renderBottomBar renderiza a barra de progresso de operações em background, o status atual ou o resumo dos painéis (RF-ARQ-05, RNF-02).
func (m *Module) renderBottomBar(width int) string {
	if m.bgOp.active {
		barW := 14
		if width < 60 {
			barW = 8
		}
		pctLabel := fmt.Sprintf("%3.0f%% (%d/%d) %s", m.bgOp.percent, m.bgOp.done, m.bgOp.total, m.bgOp.current)
		bar := components.RenderProgress(m.styles, m.bgOp.percent, barW, pctLabel)
		line := m.styles.StateAI.Bold(true).Render("[BG] "+string(m.bgOp.kind)+" ") + bar
		return padLineExact(line, width)
	}

	if m.statusMsg != "" {
		st := m.styles.StateOK
		if m.statusErr {
			st = m.styles.StateErr
		}
		selCount := len(m.left.selected) + len(m.right.selected)
		suffix := ""
		if selCount > 0 {
			suffix = fmt.Sprintf(" | Selecionados: %d", selCount)
		}
		line := st.Render(m.statusMsg) + m.styles.TextMuted.Render(suffix)
		return padLineExact(line, width)
	}

	paneLabel := "ESQ"
	active := &m.left
	if m.focus == focusRight {
		paneLabel = "DIR"
		active = &m.right
	} else if m.focus == focusDisks {
		paneLabel = "DISCOS"
	}

	modeLabel := "NAVEGADOR"
	if m.rightMode == rightModePreview {
		modeLabel = "PREVIEW"
	}

	selCount := len(m.left.selected) + len(m.right.selected)
	summary := fmt.Sprintf("Painel: %s | Dir: %s | Sel: %d | Direito: %s | Favs: %d",
		paneLabel,
		shortenPathForTitle(active.dir, 24),
		selCount,
		modeLabel,
		len(m.bookmarks),
	)
	return padLineExact(m.styles.TextSecondary.Render(summary), width)
}

// padLineExact trunca ou preenche s com espaços à direita até a largura visual exata width.
func padLineExact(s string, width int) string {
	if width <= 0 {
		return ""
	}
	if lipgloss.Width(s) > width {
		s = components.Truncate(s, width)
	}
	if w := lipgloss.Width(s); w < width {
		s += strings.Repeat(" ", width-w)
	}
	return s
}

// fitModuleDimensions ajusta o bloco renderizado exatamente para width colunas por height linhas (RNF-04).
func fitModuleDimensions(s string, width, height int) string {
	if width <= 0 || height <= 0 {
		return ""
	}
	lines := strings.Split(strings.TrimSuffix(s, "\n"), "\n")
	if len(lines) > height {
		lines = lines[:height]
	}
	for i := range lines {
		lines[i] = padLineExact(lines[i], width)
	}
	for len(lines) < height {
		lines = append(lines, strings.Repeat(" ", width))
	}
	return strings.Join(lines, "\n")
}
