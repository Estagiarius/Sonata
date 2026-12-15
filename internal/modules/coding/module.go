package coding

import (
	"fmt"
	"io"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"tui-workspace/internal/contracts"
	"tui-workspace/internal/ui"
	"tui-workspace/internal/ui/components"
)

// Config reúne as dependências e raízes de repositórios injetadas no módulo
// de Programação (Alt+6) para operar Kanban, snapshots, manuais, snippets e
// inspeção Git sem acoplamento direto a outros módulos (RF-DEV-01 a RF-DEV-05).
type Config struct {
	// Styles define os tokens visuais e estilos Lipgloss adaptados a TrueColor ou ANSI 16 (RNF-01).
	Styles *ui.Styles
	// Bus recebe eventos de captura rápida (EvtQuickCaptureCreated) e navegação (RF-CORE-04).
	Bus contracts.EventBus
	// Coding persiste os cards Kanban e os snippets do cofre técnico no SQLite (RF-DEV-01, RF-DEV-04).
	Coding contracts.CodingStore
	// Search indexa cards e snippets na busca global Ctrl+K (RF-CORE-02).
	Search contracts.SearchRegistry
	// Links consulta vínculos cruzados entre cards técnicos e outras entidades (RF-CORE-03).
	Links contracts.LinkGraph
	// RepoRoots lista os diretórios raiz escaneados pelo painel de repositórios Git (RF-DEV-05).
	RepoRoots []string
	// TerminalOut define o escritor thread-safe usado no fallback OSC 52 (io.Discard quando nil, RNF-07).
	TerminalOut io.Writer
}

// subTabKind identifica a sub-aba ativa dentro do módulo de Programação.
type subTabKind int

// Sub-abas navegáveis por teclas 1, 2 e 3 quando não há captura de texto (RNF-03).
const (
	// subTabBoard exibe o quadro Kanban, o Context Snapshot e a busca rápida de manuais (RF-DEV-01 a RF-DEV-03).
	subTabBoard subTabKind = iota
	// subTabManuals exibe os manuais offline (cheat sheets, tldr/man) e o cofre de snippets (RF-DEV-03, RF-DEV-04).
	subTabManuals
	// subTabRepos exibe o scanner de repositórios Git locais com status detalhado (RF-DEV-05).
	subTabRepos
)

// modalKind identifica qual modal interativo está sobreposto ao módulo.
type modalKind int

// Modais suportados pelo módulo de Programação para edição sem mouse (RNF-03).
const (
	// modalNone indica ausência de modal aberto.
	modalNone modalKind = iota
	// modalNewCard exibe o formulário de criação de cartão Kanban (RF-DEV-01).
	modalNewCard
	// modalSnapshot exibe o formulário de captura do Context Snapshot para retomada rápida (RF-DEV-02).
	modalSnapshot
	// modalConfirmDelete solicita confirmação antes de remover o cartão Kanban selecionado (RF-DEV-01).
	modalConfirmDelete
	// modalNewSnippet exibe o formulário de criação de novo snippet no cofre técnico (RF-DEV-04).
	modalNewSnippet
)

// Module implementa contracts.WorkspaceModule, contracts.SubTabsProvider e
// contracts.InputCaptureChecker para o domínio de Programação (Alt+6),
// preservando estado entre trocas de aba (RF-CORE-01) e executando I/O via tea.Cmd (RNF-05).
type Module struct {
	styles       *ui.Styles
	bus          contracts.EventBus
	coding       contracts.CodingStore
	search       contracts.SearchRegistry
	links        contracts.LinkGraph
	repoRoots    []string
	clipboardOut io.Writer

	width       int
	height      int
	subTab      subTabKind
	modal       modalKind
	spinnerTick int
	statusMsg   string
	statusErr   bool
	tempSeq     int64

	// Estado da sub-aba 1: Kanban, Context Snapshot e consulta rápida (RF-DEV-01 a RF-DEV-03).
	cards              []contracts.DevCard
	activeCol          int
	colRow             [4]int
	selectedCardID     int64
	cardLinks          map[int64][]contracts.SearchItem
	quickSearchActive  bool
	quickSearchInput   textInput
	quickLookupLoading bool
	quickLookupResult  manualLookupMsg

	// Estado do modal de criação de card Kanban (RF-DEV-01).
	newCardField     int
	newCardTargetCol string
	newCardTitle     textInput
	newCardRepo      textInput
	newCardBranch    textInput
	newCardPriority  textInput

	// Estado do modal de Context Snapshot para retomada rápida (RF-DEV-02).
	snapCardID       int64
	snapField        int
	snapBranchEdited bool
	snapDir          textInput
	snapBranch       textInput
	snapFile         textInput
	snapLine         textInput
	snapNextStep     textInput

	// Estado da sub-aba 2: Manuais/TLDR e Cofre de Snippets em ZenView (RF-DEV-03, RF-DEV-04).
	manualTabMode       manualsTabMode
	manualFilterActive  bool
	manualFilterInput   textInput
	manualIdx           int
	systemManualLoading bool
	systemManualResult  manualLookupMsg
	snippets            []contracts.CodeSnippet
	snippetIdx          int
	zenScroll           int
	zenFullWidth        bool

	// Estado do modal de criação de snippet técnico (RF-DEV-04).
	snippetField int
	snipTitle    textInput
	snipLang     textInput
	snipTags     textInput
	snipSummary  textInput
	snipCode     string

	// Estado da sub-aba 3: scanner de repositórios Git locais (RF-DEV-05).
	repos        []RepoStatus
	repoIdx      int
	reposLoading bool

	// Ponte assíncrona do EventBus protegida por busMu (RF-CORE-04).
	busMu           sync.Mutex
	pendingCaptures []contracts.QuickCapturePayload
	pendingNavs     []contracts.NavigateModulePayload
	deletedTempIDs  map[int64]bool
	dirtyTempCols   map[int64]string
}

// New constrói um módulo de Programação a partir de cfg, configurando estilos
// padrão, raízes de repositórios ('.' por padrão) e assinaturas no EventBus
// para capturas rápidas [DEV] e navegação direcionada (RF-CORE-04, RF-DEV-01).
func New(cfg Config) *Module {
	styles := cfg.Styles
	if styles == nil {
		styles = ui.NewStyles(nil)
	}

	var roots []string
	for _, r := range cfg.RepoRoots {
		if t := strings.TrimSpace(r); t != "" {
			roots = append(roots, t)
		}
	}
	if len(roots) == 0 {
		roots = []string{"."}
	}

	m := &Module{
		styles:            styles,
		bus:               cfg.Bus,
		coding:            cfg.Coding,
		search:            cfg.Search,
		links:             cfg.Links,
		repoRoots:         roots,
		clipboardOut:      cfg.TerminalOut,
		width:             100,
		height:            28,
		cardLinks:         make(map[int64][]contracts.SearchItem),
		deletedTempIDs:    make(map[int64]bool),
		dirtyTempCols:     make(map[int64]string),
		quickSearchInput:  textInput{},
		manualFilterInput: textInput{},
	}
	m.newCardRepo.preserveUTF8 = true
	m.snapDir.preserveUTF8 = true
	m.snapFile.preserveUTF8 = true

	if m.bus != nil {
		m.bus.Subscribe(contracts.EvtQuickCaptureCreated, func(ev contracts.DomainEvent) {
			payload, ok := ev.Payload.(contracts.QuickCapturePayload)
			if !ok || strings.ToUpper(strings.TrimSpace(payload.Context)) != contracts.CtxDEV {
				return
			}
			m.busMu.Lock()
			m.pendingCaptures = append(m.pendingCaptures, payload)
			m.busMu.Unlock()
		})
		m.bus.Subscribe(contracts.EvtNavigateModule, func(ev contracts.DomainEvent) {
			payload, ok := ev.Payload.(contracts.NavigateModulePayload)
			if !ok || payload.Target != contracts.ModCoding {
				return
			}
			m.busMu.Lock()
			m.pendingNavs = append(m.pendingNavs, payload)
			m.busMu.Unlock()
		})
	}

	return m
}

// ID retorna contracts.ModCoding, identificando o módulo no núcleo (RF-CORE-01).
func (m *Module) ID() contracts.ModuleID {
	return contracts.ModCoding
}

// Title retorna o título ASCII do módulo exibido no cabeçalho em conformidade com RNF-02.
func (m *Module) Title() string {
	return "PROGRAMACAO"
}

// ContextColorToken retorna o token semântico "ctx_dev" definido no tema (Seção 4.2.B).
func (m *Module) ContextColorToken() string {
	return "ctx_dev"
}

// SubTabsHeader implementa contracts.SubTabsProvider exibindo as sub-abas do módulo.
func (m *Module) SubTabsHeader() string {
	return "[1]Board  [2]Manuais/TLDR  [3]Repos"
}

// IsCapturingText implementa contracts.InputCaptureChecker para impedir que atalhos
// globais capturem texto enquanto um modal ou filtro inline estiver focado (RNF-03).
func (m *Module) IsCapturingText() bool {
	return m.modal != modalNone || m.quickSearchActive || m.manualFilterActive
}

// Init inicia o carregamento assíncrono de cards Kanban, snippets e repositórios
// Git locais via tea.Batch (RNF-05).
func (m *Module) Init() tea.Cmd {
	m.reposLoading = true
	return tea.Batch(
		loadCardsCmd(m.coding, m.search),
		loadSnippetsCmd(m.coding, m.search, ""),
		scanReposCmd(m.repoRoots),
	)
}

// OnFocus drena eventos pendentes do EventBus e revalida cards, snippets e
// repositórios ao retornar à aba preservando seleções anteriores (RF-CORE-01, RNF-05).
func (m *Module) OnFocus() tea.Cmd {
	cmds := []tea.Cmd{
		m.drainBusEvents(),
		scanReposCmd(m.repoRoots),
	}
	if m.coding != nil {
		cmds = append(cmds,
			loadCardsCmd(m.coding, m.search),
			loadSnippetsCmd(m.coding, m.search, m.manualFilterInput.Value()),
		)
	}
	return tea.Batch(cmds...)
}

// OnBlur implementa contracts.WorkspaceModule preservando o estado atual em memória (RF-CORE-01).
func (m *Module) OnBlur() tea.Cmd {
	return nil
}

// ContextualHints retorna de 4 a 5 atalhos principais para o rodapé dinâmico
// conforme a sub-aba, modal ou campo de busca ativo (RNF-03, Seção 4.3).
func (m *Module) ContextualHints() []contracts.KeyHint {
	if m.modal != modalNone {
		return []contracts.KeyHint{
			{Key: "Tab", Desc: "Campo"},
			{Key: "Ctrl+S", Desc: "Salvar"},
			{Key: "Enter", Desc: "Avancar"},
			{Key: "Esc", Desc: "Cancelar"},
		}
	}

	switch m.subTab {
	case subTabManuals:
		if m.manualFilterActive {
			return []contracts.KeyHint{
				{Key: "Enter", Desc: "man/tldr"},
				{Key: "Tab", Desc: "Alternar"},
				{Key: "Esc", Desc: "Fechar Filtro"},
				{Key: "y", Desc: "Copiar"},
			}
		}
		if m.manualTabMode == manualsModeSnippets {
			return []contracts.KeyHint{
				{Key: "Tab", Desc: "Manuais"},
				{Key: "/", Desc: "Filtrar"},
				{Key: "a", Desc: "Novo Snippet"},
				{Key: "y", Desc: "Copiar"},
				{Key: "J/K", Desc: "Rolar"},
			}
		}
		return []contracts.KeyHint{
			{Key: "Tab", Desc: "Snippets"},
			{Key: "/", Desc: "Filtrar"},
			{Key: "Enter", Desc: "man/tldr"},
			{Key: "y", Desc: "Copiar"},
			{Key: "a", Desc: "Novo Snippet"},
		}

	case subTabRepos:
		return []contracts.KeyHint{
			{Key: "j/k", Desc: "Selecionar"},
			{Key: "r", Desc: "Escanear"},
			{Key: "o", Desc: "$EDITOR"},
			{Key: "n", Desc: "Novo Card"},
			{Key: "1..3", Desc: "Sub-abas"},
		}

	default:
		if m.quickSearchActive {
			return []contracts.KeyHint{
				{Key: "Enter", Desc: "Buscar man/tldr"},
				{Key: "Esc", Desc: "Voltar Board"},
				{Key: "Ctrl+O", Desc: "Abrir Aba 2"},
				{Key: "H/L", Desc: "Mover Card"},
			}
		}
		return []contracts.KeyHint{
			{Key: "H/L", Desc: "Mover Card"},
			{Key: "s", Desc: "Snapshot"},
			{Key: "/", Desc: "Manual"},
			{Key: "n", Desc: "Novo Card"},
			{Key: "o", Desc: "$EDITOR"},
		}
	}
}

// Update implementa contracts.WorkspaceModule processando redimensionamentos
// (SIGWINCH), retornos assíncronos de banco/subprocessos e eventos de teclado (RNF-04, RNF-05).
func (m *Module) Update(msg tea.Msg) (contracts.WorkspaceModule, tea.Cmd) {
	var cmds []tea.Cmd
	if busCmd := m.drainBusEvents(); busCmd != nil {
		cmds = append(cmds, busCmd)
	}

	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height

	case contracts.NavigateModulePayload:
		if msg.Target == contracts.ModCoding {
			if navCmd := m.applyNavigatePayload(msg); navCmd != nil {
				cmds = append(cmds, navCmd)
			}
		}

	case cardsLoadedMsg:
		if msg.err != nil {
			m.setStatus("[!] Erro ao carregar cards: "+sanitizeRNF02(msg.err.Error()), true)
		} else if m.coding != nil {
			m.cards = make([]contracts.DevCard, len(msg.cards))
			copy(m.cards, msg.cards)
			m.clampBoardSelection()
			if linkCmd := m.refreshSelectedCardLinksCmd(); linkCmd != nil {
				cmds = append(cmds, linkCmd)
			}
		}

	case cardSavedMsg:
		if msg.tempID != 0 && m.deletedTempIDs[msg.tempID] {
			delete(m.deletedTempIDs, msg.tempID)
			delete(m.dirtyTempCols, msg.tempID)
			if msg.err == nil && msg.card.ID > 0 {
				cmds = append(cmds, deleteCardCmd(m.coding, m.search, msg.card.ID))
			}
			break
		}
		if msg.err != nil {
			delete(m.dirtyTempCols, msg.tempID)
			m.setStatus("[!] Erro ao salvar card: "+sanitizeRNF02(msg.err.Error()), true)
			break
		}
		savedCard := msg.card
		pendingCol, movedWhileSaving := m.dirtyTempCols[msg.tempID]
		if msg.tempID != 0 {
			delete(m.dirtyTempCols, msg.tempID)
		}
		if movedWhileSaving && pendingCol != "" {
			savedCard.Column = pendingCol
		}
		replaced := false
		for i := range m.cards {
			if (msg.tempID != 0 && m.cards[i].ID == msg.tempID) || (savedCard.ID > 0 && m.cards[i].ID == savedCard.ID) {
				m.cards[i] = savedCard
				replaced = true
				break
			}
		}
		if !replaced && savedCard.Title != "" {
			m.cards = append(m.cards, savedCard)
		}
		if msg.tempID != 0 && m.selectedCardID == msg.tempID {
			m.selectedCardID = savedCard.ID
		}
		m.clampBoardSelection()
		if movedWhileSaving && savedCard.ID > 0 {
			cmds = append(cmds, saveCardCmd(m.coding, m.search, savedCard, 0))
		}
		m.setStatus(fmt.Sprintf("[OK] Card %q salvo (%s)", sanitizeRNF02(savedCard.Title), kanbanColumns[columnIndexByKey(savedCard.Column)].Label), false)

	case cardDeletedMsg:
		if msg.err != nil {
			m.setStatus("[!] Erro ao remover card: "+sanitizeRNF02(msg.err.Error()), true)
			if m.coding != nil {
				cmds = append(cmds, loadCardsCmd(m.coding, m.search))
			}
		} else {
			m.setStatus("[OK] Card removido", false)
		}

	case snippetsLoadedMsg:
		if msg.err != nil {
			m.setStatus("[!] Erro ao carregar snippets: "+sanitizeRNF02(msg.err.Error()), true)
		} else if m.coding != nil {
			currFilter := strings.TrimSpace(m.manualFilterInput.Value())
			// Ignora respostas antigas de filtro caso o usuário tenha continuado digitando.
			if strings.TrimSpace(msg.query) == currFilter || strings.TrimSpace(msg.query) == "" && currFilter == "" {
				m.snippets = make([]contracts.CodeSnippet, len(msg.snippets))
				copy(m.snippets, msg.snippets)
				if m.snippetIdx >= len(m.snippets) {
					m.snippetIdx = maxInt(0, len(m.snippets)-1)
				}
			}
		}

	case snippetSavedMsg:
		if msg.err != nil {
			m.setStatus("[!] Erro ao salvar snippet: "+sanitizeRNF02(msg.err.Error()), true)
			break
		}
		replaced := false
		for i := range m.snippets {
			if (msg.tempID != 0 && m.snippets[i].ID == msg.tempID) || (msg.snippet.ID > 0 && m.snippets[i].ID == msg.snippet.ID) {
				m.snippets[i] = msg.snippet
				replaced = true
				break
			}
		}
		if !replaced && msg.snippet.Title != "" {
			m.snippets = append([]contracts.CodeSnippet{msg.snippet}, m.snippets...)
		}
		m.setStatus(fmt.Sprintf("[OK] Snippet %q salvo", sanitizeRNF02(msg.snippet.Title)), false)

	case cardLinksLoadedMsg:
		if msg.err == nil && msg.cardID > 0 {
			m.cardLinks[msg.cardID] = msg.links
		}

	case branchDetectedMsg:
		if msg.err == nil && msg.branch != "" && m.modal == modalSnapshot && !m.snapBranchEdited {
			if sameDirPath(msg.dir, m.snapDir.Value()) && strings.TrimSpace(m.snapBranch.Value()) == "" {
				m.snapBranch.SetValue(sanitizeRNF02(msg.branch))
			}
		}

	case manualLookupMsg:
		m.spinnerTick++
		switch msg.target {
		case lookupTargetQuick:
			m.quickLookupLoading = false
			m.quickLookupResult = msg
		default:
			m.systemManualLoading = false
			m.systemManualResult = msg
			m.manualIdx = 0
			m.zenScroll = 0
		}
		if msg.errMsg != "" {
			m.setStatus("[!] "+sanitizeRNF02(msg.errMsg), true)
		} else {
			m.setStatus(fmt.Sprintf("[OK] Consulta %q carregada", sanitizeRNF02(msg.query)), false)
		}

	case clipboardCopiedMsg:
		if msg.err != nil {
			m.setStatus("[!] Clipboard: "+sanitizeRNF02(msg.err.Error()), true)
		} else if msg.method == "osc52" {
			m.setStatus("[OK] Codigo copiado via OSC 52 (fallback SSH)", false)
		} else {
			m.setStatus(fmt.Sprintf("[OK] Codigo copiado via %s", sanitizeRNF02(msg.method)), false)
		}

	case editorFeedbackMsg:
		m.setStatus(sanitizeRNF02(msg.message), !msg.ok)

	case launchEditorMsg:
		execCmd := buildEditorExecCmd(msg)
		cmds = append(cmds, tea.ExecProcess(execCmd, func(err error) tea.Msg {
			return editorFinishedMsg{err: err}
		}))

	case editorFinishedMsg:
		if msg.err != nil {
			m.setStatus("[!] $EDITOR retornou erro: "+sanitizeRNF02(msg.err.Error()), true)
		} else {
			m.setStatus("[OK] Edicao externa concluida", false)
			cmds = append(cmds, scanReposCmd(m.repoRoots))
		}

	case reposScannedMsg:
		m.reposLoading = false
		m.spinnerTick++
		if msg.err != nil {
			m.setStatus("[!] Erro ao escanear repositorios: "+sanitizeRNF02(msg.err.Error()), true)
		} else {
			m.repos = msg.repos
			if m.repoIdx >= len(m.repos) {
				m.repoIdx = maxInt(0, len(m.repos)-1)
			}
			if m.subTab == subTabRepos {
				m.setStatus(fmt.Sprintf("[OK] %d repositorios verificados", len(m.repos)), false)
			}
		}

	case tea.KeyMsg:
		if cmd := m.handleKeyMsg(msg); cmd != nil {
			cmds = append(cmds, cmd)
		}
	}

	return m, tea.Batch(cmds...)
}

// handleKeyMsg direciona teclas para o modal ativo, troca de sub-abas (1..3)
// quando não há captura de texto ou controlador específico da sub-aba (RNF-03).
func (m *Module) handleKeyMsg(msg tea.KeyMsg) tea.Cmd {
	switch m.modal {
	case modalNewCard:
		return m.updateNewCardModalKey(msg)
	case modalSnapshot:
		return m.updateSnapshotModalKey(msg)
	case modalConfirmDelete:
		return m.updateConfirmDeleteModalKey(msg)
	case modalNewSnippet:
		return m.updateNewSnippetModalKey(msg)
	}

	if !m.IsCapturingText() {
		switch msg.String() {
		case "1":
			m.subTab = subTabBoard
			m.clearStatus()
			return nil
		case "2":
			m.subTab = subTabManuals
			m.clearStatus()
			return loadSnippetsCmd(m.coding, m.search, m.manualFilterInput.Value())
		case "3":
			m.subTab = subTabRepos
			m.reposLoading = true
			m.clearStatus()
			return scanReposCmd(m.repoRoots)
		}
	}

	switch m.subTab {
	case subTabManuals:
		return m.updateManualsKey(msg)
	case subTabRepos:
		return m.updateReposKey(msg)
	default:
		return m.updateBoardKey(msg)
	}
}

// drainBusEvents consome de forma thread-safe capturas rápidas [DEV] (convertendo-as
// em cards no Backlog) e pedidos de navegação vindos da Paleta ou Dashboard (RF-CORE-04).
func (m *Module) drainBusEvents() tea.Cmd {
	m.busMu.Lock()
	captures := append([]contracts.QuickCapturePayload(nil), m.pendingCaptures...)
	m.pendingCaptures = m.pendingCaptures[:0]
	navs := append([]contracts.NavigateModulePayload(nil), m.pendingNavs...)
	m.pendingNavs = m.pendingNavs[:0]
	m.busMu.Unlock()

	var cmds []tea.Cmd
	for _, capPayload := range captures {
		title := strings.TrimSpace(sanitizeRNF02(capPayload.Title))
		if title == "" {
			continue
		}
		m.tempSeq--
		tempID := m.tempSeq
		card := contracts.DevCard{
			ID:        tempID,
			Title:     title,
			Column:    colBacklog,
			Priority:  1,
			CreatedAt: time.Now(),
		}
		m.cards = append(m.cards, card)
		m.clampBoardSelection()
		cmds = append(cmds, saveCardCmd(m.coding, m.search, card, tempID))
	}

	for _, nav := range navs {
		if navCmd := m.applyNavigatePayload(nav); navCmd != nil {
			cmds = append(cmds, navCmd)
		}
	}

	return tea.Batch(cmds...)
}

// applyNavigatePayload aplica sub-aba ou entidade alvo solicitada por EvtNavigateModule (RF-CORE-04).
func (m *Module) applyNavigatePayload(nav contracts.NavigateModulePayload) tea.Cmd {
	switch strings.ToLower(strings.TrimSpace(nav.SubAction)) {
	case "board", "kanban":
		m.subTab = subTabBoard
	case "manuals":
		m.subTab = subTabManuals
		m.manualTabMode = manualsModeSheets
	case "snippets":
		m.subTab = subTabManuals
		m.manualTabMode = manualsModeSnippets
		if m.coding != nil {
			return loadSnippetsCmd(m.coding, m.search, m.manualFilterInput.Value())
		}
	case "repos":
		m.subTab = subTabRepos
		m.reposLoading = true
		return scanReposCmd(m.repoRoots)
	}

	if strings.HasPrefix(nav.EntityID, "snippet:") {
		m.subTab = subTabManuals
		m.manualTabMode = manualsModeSnippets
		if id, err := strconv.ParseInt(strings.TrimPrefix(nav.EntityID, "snippet:"), 10, 64); err == nil {
			for i, s := range m.snippets {
				if s.ID == id {
					m.snippetIdx = i
					break
				}
			}
		}
	} else if strings.HasPrefix(nav.EntityID, "devcard:") {
		m.subTab = subTabBoard
		if id, err := strconv.ParseInt(strings.TrimPrefix(nav.EntityID, "devcard:"), 10, 64); err == nil {
			for _, c := range m.cards {
				if c.ID == id {
					m.activeCol = columnIndexByKey(c.Column)
					m.selectedCardID = id
					m.clampBoardSelection()
					break
				}
			}
		}
	}
	return nil
}

// sameDirPath compara dois diretórios após expansão de '~' e limpeza com filepath.Clean.
func sameDirPath(a, b string) bool {
	pa := filepath.Clean(expandHome(strings.TrimSpace(a)))
	pb := filepath.Clean(expandHome(strings.TrimSpace(b)))
	return pa == pb
}

// View renderiza a sub-aba ativa e eventual modal sobreposto respeitando
// exatamente width x height células e as restrições de RNF-02 e RNF-04.
func (m *Module) View(width, height int) string {
	if width <= 0 || height <= 0 {
		return ""
	}

	var base string
	switch m.subTab {
	case subTabManuals:
		base = m.viewManuals(width, height)
	case subTabRepos:
		base = m.viewRepos(width, height)
	default:
		base = m.viewBoard(width, height)
	}

	base = fitExactBox(base, width, height)
	if m.modal != modalNone {
		base = m.renderModalOverlay(base, width, height)
		base = fitExactBox(base, width, height)
	}
	return base
}

// setStatus registra a mensagem de rodapé sanitizada conforme RNF-02 e marca se é alerta.
func (m *Module) setStatus(msg string, isErr bool) {
	m.statusMsg = sanitizeRNF02(msg)
	m.statusErr = isErr
}

// clearStatus limpa a mensagem de status local exibida na parte inferior do módulo.
func (m *Module) clearStatus() {
	m.statusMsg = ""
	m.statusErr = false
}

// renderStatusLine formata a linha de status truncada e preenchida exatamente até width.
func (m *Module) renderStatusLine(width int) string {
	txt := components.Truncate(sanitizeRNF02(m.statusMsg), width)
	txt = padRightCells(txt, width)
	if m.statusErr {
		return m.styles.StateWarn.Render(txt)
	}
	return m.styles.StateOK.Render(txt)
}

// blurAllModalInputs remove o foco de todos os buffers de entrada dos modais do módulo.
func (m *Module) blurAllModalInputs() {
	m.newCardTitle.Blur()
	m.newCardRepo.Blur()
	m.newCardBranch.Blur()
	m.newCardPriority.Blur()
	m.snapDir.Blur()
	m.snapBranch.Blur()
	m.snapFile.Blur()
	m.snapLine.Blur()
	m.snapNextStep.Blur()
	m.snipTitle.Blur()
	m.snipLang.Blur()
	m.snipTags.Blur()
	m.snipSummary.Blur()
}

// textInput implementa um buffer de entrada textual de linha única compatível
// estritamente com RNF-02 (transliterando acentos ou preservando UTF-8 em caminhos).
type textInput struct {
	runes        []rune
	pos          int
	focused      bool
	preserveUTF8 bool
}

// Focus ativa o foco de digitação no campo de texto.
func (ti *textInput) Focus() { ti.focused = true }

// Blur desativa o foco de digitação no campo de texto.
func (ti *textInput) Blur() { ti.focused = false }

// Reset esvazia o buffer textual e reposiciona o cursor no início.
func (ti *textInput) Reset() {
	ti.runes = nil
	ti.pos = 0
}

// Value retorna o conteúdo textual atual do buffer.
func (ti *textInput) Value() string { return string(ti.runes) }

// SetValue substitui o conteúdo do buffer (mantendo UTF-8 em caminhos ou
// sanitizando para RNF-02) e move o cursor ao final.
func (ti *textInput) SetValue(s string) {
	flat := strings.ReplaceAll(strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", " "), "\n", " "), "\t", " ")
	flat = strings.ReplaceAll(flat, "\r", " ")
	if ti.preserveUTF8 {
		cleaned := make([]rune, 0, len(flat))
		for _, r := range flat {
			if r >= 0x20 && r != 0x7f && unicode.IsPrint(r) {
				cleaned = append(cleaned, r)
			}
		}
		ti.runes = cleaned
		ti.pos = len(ti.runes)
		return
	}
	ti.runes = []rune(sanitizeRNF02(flat))
	ti.pos = len(ti.runes)
}

// Update processa eventos de teclado (setas, Home/End, Backspace, Delete, Ctrl+U/Ctrl+W e runas).
func (ti *textInput) Update(msg tea.KeyMsg) {
	if !ti.focused {
		return
	}
	switch msg.Type {
	case tea.KeyLeft, tea.KeyCtrlB:
		if ti.pos > 0 {
			ti.pos--
		}
	case tea.KeyRight, tea.KeyCtrlF:
		if ti.pos < len(ti.runes) {
			ti.pos++
		}
	case tea.KeyHome, tea.KeyCtrlA:
		ti.pos = 0
	case tea.KeyEnd, tea.KeyCtrlE:
		ti.pos = len(ti.runes)
	case tea.KeyBackspace, tea.KeyCtrlH:
		if ti.pos > 0 {
			ti.runes = append(ti.runes[:ti.pos-1], ti.runes[ti.pos:]...)
			ti.pos--
		}
	case tea.KeyDelete, tea.KeyCtrlD:
		if ti.pos < len(ti.runes) {
			ti.runes = append(ti.runes[:ti.pos], ti.runes[ti.pos+1:]...)
		}
	case tea.KeyCtrlU:
		if ti.pos > 0 {
			ti.runes = append([]rune{}, ti.runes[ti.pos:]...)
			ti.pos = 0
		}
	case tea.KeyCtrlW:
		if ti.pos > 0 {
			i := ti.pos
			for i > 0 && unicode.IsSpace(ti.runes[i-1]) {
				i--
			}
			for i > 0 && !unicode.IsSpace(ti.runes[i-1]) {
				i--
			}
			ti.runes = append(ti.runes[:i], ti.runes[ti.pos:]...)
			ti.pos = i
		}
	case tea.KeySpace:
		ti.insertRunes([]rune{' '})
	case tea.KeyRunes:
		if len(msg.Runes) > 0 {
			ti.insertRunes(msg.Runes)
		}
	}
}

// insertRunes filtra e translitera runas recebidas (ou preserva UTF-8 imprimível)
// antes de inseri-las na posição atual.
func (ti *textInput) insertRunes(in []rune) {
	cleaned := make([]rune, 0, len(in))
	for _, r := range in {
		if r == '\n' || r == '\r' || r == '\t' {
			cleaned = append(cleaned, ' ')
			continue
		}
		if r < 0x20 || r == 0x7f {
			continue
		}
		if ti.preserveUTF8 {
			if unicode.IsPrint(r) {
				cleaned = append(cleaned, r)
			}
			continue
		}
		if r >= 0x20 && r <= 0x7E {
			cleaned = append(cleaned, r)
		} else if mapped, ok := asciiTranslit[r]; ok {
			cleaned = append(cleaned, []rune(mapped)...)
		}
	}
	if len(cleaned) == 0 {
		return
	}
	head := make([]rune, ti.pos)
	copy(head, ti.runes[:ti.pos])
	tail := make([]rune, len(ti.runes)-ti.pos)
	copy(tail, ti.runes[ti.pos:])
	ti.runes = append(append(head, cleaned...), tail...)
	ti.pos += len(cleaned)
}

// View renderiza o campo de texto dentro de maxWidth com janela deslizante de cursor, placeholder e sanitização RNF-02.
func (ti *textInput) View(styles *ui.Styles, maxWidth int, placeholder string) string {
	avail := maxWidth
	if avail < 4 {
		avail = 4
	}
	cursorStyle := lipgloss.NewStyle().Reverse(true)

	if len(ti.runes) == 0 {
		ph := components.Truncate(sanitizeRNF02(placeholder), avail-1)
		if ph == "" {
			return cursorStyle.Render(" ")
		}
		return cursorStyle.Render(" ") + styles.TextMuted.Render(ph)
	}

	start := 0
	if ti.pos >= avail {
		start = ti.pos - avail + 1
	}
	end := start + avail
	if end > len(ti.runes) {
		end = len(ti.runes)
	}
	vis := ti.runes[start:end]
	cur := ti.pos - start

	var b strings.Builder
	if cur > 0 {
		b.WriteString(styles.TextPrimary.Render(sanitizeRNF02(string(vis[:cur]))))
	}
	if cur < len(vis) {
		b.WriteString(cursorStyle.Render(sanitizeRNF02(string(vis[cur : cur+1]))))
		if cur+1 < len(vis) {
			b.WriteString(styles.TextPrimary.Render(sanitizeRNF02(string(vis[cur+1:]))))
		}
	} else {
		b.WriteString(cursorStyle.Render(" "))
	}
	return b.String()
}

// fitExactBox garante que a saída final ocupe exatamente width x height células
// sem estourar o viewport nem deixar linhas faltantes após SIGWINCH (RNF-04).
func fitExactBox(s string, width, height int) string {
	if width <= 0 || height <= 0 {
		return ""
	}
	lines := strings.Split(strings.TrimSuffix(s, "\n"), "\n")
	if len(lines) > height {
		lines = lines[:height]
	}
	for i := range lines {
		lines[i] = padRightCells(lines[i], width)
	}
	blank := strings.Repeat(" ", width)
	for len(lines) < height {
		lines = append(lines, blank)
	}
	return strings.Join(lines, "\n")
}

// padRightCells trunca ou preenche s com espaços à direita até atingir targetWidth células visuais.
func padRightCells(s string, targetWidth int) string {
	if targetWidth <= 0 {
		return ""
	}
	w := lipgloss.Width(s)
	if w > targetWidth {
		s = components.Truncate(s, targetWidth)
		w = lipgloss.Width(s)
	}
	if w < targetWidth {
		return s + strings.Repeat(" ", targetWidth-w)
	}
	return s
}

// sanitizeRNF02 mantém apenas ASCII imprimível, Box-Drawing (U+2500..U+257F) e
// Block Elements (U+2580..U+259F), transliterando acentos comuns e evitando
// emojis/Nerd Fonts quebrados em TTYs puros (RNF-01, RNF-02).
func sanitizeRNF02(s string) string {
	if s == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case (r >= 0x20 && r <= 0x7E) || r == '\n' || r == '\t':
			b.WriteRune(r)
		case r >= 0x2500 && r <= 0x257F:
			b.WriteRune(r)
		case r >= 0x2580 && r <= 0x259F:
			b.WriteRune(r)
		default:
			if ascii, ok := asciiTranslit[r]; ok {
				b.WriteString(ascii)
			} else {
				b.WriteByte(' ')
			}
		}
	}
	return b.String()
}

// asciiTranslit mapeia acentos pt-BR e pontuações tipográficas comuns para equivalentes ASCII (RNF-02).
var asciiTranslit = map[rune]string{
	'á': "a", 'à': "a", 'â': "a", 'ã': "a", 'ä': "a",
	'Á': "A", 'À': "A", 'Â': "A", 'Ã': "A", 'Ä': "A",
	'é': "e", 'è': "e", 'ê': "e", 'ë': "e",
	'É': "E", 'È': "E", 'Ê': "E", 'Ë': "E",
	'í': "i", 'ì': "i", 'î': "i", 'ï': "i",
	'Í': "I", 'Ì': "I", 'Î': "I", 'Ï': "I",
	'ó': "o", 'ò': "o", 'ô': "o", 'õ': "o", 'ö': "o",
	'Ó': "O", 'Ò': "O", 'Ô': "O", 'Õ': "O", 'Ö': "O",
	'ú': "u", 'ù': "u", 'û': "u", 'ü': "u",
	'Ú': "U", 'Ù': "U", 'Û': "U", 'Ü': "U",
	'ç': "c", 'Ç': "C",
	'ñ': "n", 'Ñ': "N",
	'‐': "-", '‑': "-", '‒': "-", '–': "-", '—': "-",
	'‘': "'", '’': "'", '“': "\"", '”': "\"",
	'•': "*", '…': "...", '▸': ">", '▶': ">", '✓': "v",
}

// clampInt restringe v ao intervalo fechado [minVal, maxVal].
func clampInt(v, minVal, maxVal int) int {
	if v < minVal {
		return minVal
	}
	if v > maxVal {
		return maxVal
	}
	return v
}

// maxInt retorna o maior entre a e b.
func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
