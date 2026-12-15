package teaching

import (
	"fmt"
	"strings"
	"sync"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"tui-workspace/internal/contracts"
	"tui-workspace/internal/ui"
	"tui-workspace/internal/ui/components"
)

var (
	// Garantias em tempo de compilação de que Module satisfaz os contratos necessários.
	_ contracts.WorkspaceModule     = (*Module)(nil)
	_ contracts.SubTabsProvider     = (*Module)(nil)
	_ contracts.InputCaptureChecker = (*Module)(nil)
)

// Config agrupa as dependências e serviços opcionais injetados no módulo de Docência (Alt+5).
type Config struct {
	// Styles define a paleta e os estilos compartilhados da TUI (fallback para ui.NewStyles(nil) se nil).
	Styles *ui.Styles
	// Bus permite publicar e assinar contracts.EvtLessonCompleted no barramento global (RF-CORE-04).
	Bus contracts.EventBus
	// Teaching persiste hierarquia acadêmica, planos, diário, notas e materiais em core.db (RF-DOC-01 a RF-DOC-05).
	Teaching contracts.TeachingStore
	// AI integra o assistente pedagógico local Ollama com degradação graciosa se nil/offline (RF-DOC-06, RNF-06).
	AI contracts.AIService
	// Search indexa planos de aula e materiais didáticos na busca global Ctrl+K (RF-CORE-02).
	Search contracts.SearchRegistry
	// Links permite registrar vínculos cruzados entre entidades do módulo (RF-CORE-03).
	Links contracts.LinkGraph
}

// Module implementa o módulo Docência & Planejamento Acadêmico (RF-DOC-01 a RF-DOC-06),
// mantendo em memória o estado da árvore acadêmica, sub-abas [1..4], célula da
// planilha de notas (RF-CORE-01) e filas seguras de eventos/respostas assíncronas (RNF-05).
type Module struct {
	styles   *ui.Styles
	bus      contracts.EventBus
	teaching contracts.TeachingStore
	ai       contracts.AIService
	search   contracts.SearchRegistry
	links    contracts.LinkGraph

	width  int
	height int

	focusPane    focusPane
	activeSubTab subTab
	modal        modalKind
	modalField   int

	// Hierarquia acadêmica na barra lateral (RF-DOC-01).
	academicNodes   []contracts.AcademicNode
	treeRows        []treeRow
	treeCursor      int
	collapsedNodes  map[int64]bool
	activeClassID   int64
	activeSubjectID int64
	dataLoadSeq     int
	dataLoadedOnce  bool
	localSeq        int64

	// Estado do modal de criação de nó acadêmico.
	nodeTargetLevel   string
	nodeParentID      *int64
	nodeNameInput     lineInput
	nodeSemesterInput lineInput

	// Estado de planos de aula e diário pós-aula (RF-DOC-02, RF-DOC-03).
	plans                  []contracts.LessonPlan
	planCursor             int
	planScroll             int
	editingPlanID          int64
	lessonStatusIdx        int
	lessonTopicInput       lineInput
	lessonDateInput        lineInput
	lessonObjectivesInput  lineInput
	lessonMethodologyInput lineInput
	lessonResourcesInput   lineInput
	diaryActivePlan        contracts.LessonPlan
	hasDiaryPlan           bool
	diaryEditing           bool
	diaryField             int
	diaryDeliveredInput    lineInput
	diaryStopInput         lineInput
	diaryPendingInput      lineInput
	pendingDiaryTarget     *contracts.LessonCompletedPayload

	// Estado da planilha TUI de notas e frequência (RF-DOC-04).
	grades                []contracts.StudentGrade
	gradeCols             []gradeEvalCol
	gradeRows             []gradeRowData
	gradeRow              int
	gradeCol              int
	gradeEditRow          int
	gradeEditCol          int
	gradeCellInput        lineInput
	addGradeStudentInput  lineInput
	addGradeEvalInput     lineInput
	addGradeWeightInput   lineInput
	addGradeScoreInput    lineInput
	addGradeAbsencesInput lineInput

	// Estado do repositório de materiais didáticos (RF-DOC-05).
	materials      []contracts.TeachingMaterial
	materialCursor int
	matTitleInput  lineInput
	matPathInput   lineInput
	matTagsInput   lineInput

	// Estado do assistente local Ollama e busca RAG híbrida/lexical (RF-DOC-06).
	ollamaOnline          bool
	ollamaModels          []string
	selectedModelIdx      int
	currentModel          string
	aiBusy                bool
	modelsBusy            bool
	spinnerTick           int
	aiDraftKind           aiDraftKind
	aiPromptInput         lineInput
	ragQueryInput         lineInput
	lastAIPrompt          string
	lastAIDraftKind       aiDraftKind
	aiResultTitle         string
	aiResultBody          string
	aiResultScroll        int
	aiResultCanCreatePlan bool

	statusMsg string

	evMu              sync.Mutex
	pendingLessonEvts []contracts.LessonCompletedPayload
}

// New constrói uma instância do módulo de Docência com valores iniciais seguros,
// inicializa todos os campos de entrada ASCII e assina contracts.EvtLessonCompleted
// no EventBus para abrir o Diário de Classe ao concluir aulas (RF-CORE-04, RF-DOC-03).
func New(cfg Config) *Module {
	styles := cfg.Styles
	if styles == nil {
		styles = ui.NewStyles(nil)
	}

	m := &Module{
		styles:                 styles,
		bus:                    cfg.Bus,
		teaching:               cfg.Teaching,
		ai:                     cfg.AI,
		search:                 cfg.Search,
		links:                  cfg.Links,
		width:                  100,
		height:                 28,
		focusPane:              paneSidebar,
		activeSubTab:           subTabPlanos,
		collapsedNodes:         make(map[int64]bool),
		nodeNameInput:          newLineInput("Nome: "),
		nodeSemesterInput:      newLineInput("Semestre: "),
		lessonTopicInput:       newLineInput("Tema: "),
		lessonDateInput:        newLineInput("Data: "),
		lessonObjectivesInput:  newLineInput("Objetivos: "),
		lessonMethodologyInput: newLineInput("Metodologia: "),
		lessonResourcesInput:   newLineInput("Recursos: "),
		diaryDeliveredInput:    newLineInput("> "),
		diaryStopInput:         newLineInput("> "),
		diaryPendingInput:      newLineInput("> "),
		gradeCellInput:         newLineInput("Valor: "),
		addGradeStudentInput:   newLineInput("Aluno: "),
		addGradeEvalInput:      newLineInput("Avaliacao: "),
		addGradeWeightInput:    newLineInput("Peso: "),
		addGradeScoreInput:     newLineInput("Nota: "),
		addGradeAbsencesInput:  newLineInput("Faltas: "),
		matTitleInput:          newLineInput("Titulo: "),
		matPathInput:           newLineInput("Caminho: "),
		matTagsInput:           newLineInput("Tags: "),
		aiPromptInput:          newLineInput("Prompt: "),
		ragQueryInput:          newLineInput("Topico: "),
	}
	m.matPathInput.preserveUTF8 = true

	if cfg.Bus != nil {
		cfg.Bus.Subscribe(contracts.EvtLessonCompleted, func(ev contracts.DomainEvent) {
			if ev.Source == contracts.ModTeaching {
				return
			}
			payload, ok := ev.Payload.(contracts.LessonCompletedPayload)
			if !ok {
				return
			}
			m.evMu.Lock()
			m.pendingLessonEvts = append(m.pendingLessonEvts, payload)
			m.evMu.Unlock()
		})
	}

	return m
}

// ID retorna o identificador único do módulo de Docência (contracts.ModTeaching).
func (m *Module) ID() contracts.ModuleID {
	return contracts.ModTeaching
}

// Title retorna o título do módulo exibido no cabeçalho em ASCII compatível com RNF-02.
func (m *Module) Title() string {
	return "DOCENCIA"
}

// ContextColorToken retorna o token semântico de cor deste domínio ("ctx_doc").
func (m *Module) ContextColorToken() string {
	return "ctx_doc"
}

// SubTabsHeader retorna a barra textual das sub-abas [1..4] destacando a sub-aba ativa (RNF-02).
func (m *Module) SubTabsHeader() string {
	tabs := []struct {
		id    subTab
		label string
	}{
		{subTabPlanos, "[1]Planos"},
		{subTabDiario, "[2]Diario"},
		{subTabNotas, "[3]Notas"},
		{subTabMateriais, "[4]Materiais"},
	}

	parts := make([]string, 0, len(tabs))
	for _, t := range tabs {
		if t.id == m.activeSubTab {
			parts = append(parts, ">"+t.label)
		} else {
			parts = append(parts, t.label)
		}
	}
	return strings.Join(parts, "  ")
}

// IsCapturingText retorna true quando há modal de entrada textual aberto ou edição
// ativa no Diário de Classe, protegendo teclas como 1..4 e '?' de atalhos globais (RNF-03).
func (m *Module) IsCapturingText() bool {
	if m.modal != modalNone && m.modal != modalAIResult {
		return true
	}
	if m.activeSubTab == subTabDiario && m.diaryEditing {
		return true
	}
	return false
}

// Init dispara de forma assíncrona o carregamento da hierarquia acadêmica e a
// sondagem inicial do serviço local Ollama com degradação graciosa (RNF-05, RNF-06).
func (m *Module) Init() tea.Cmd {
	return tea.Batch(
		m.loadAcademicNodesCmd(),
		m.checkOllamaCmd(),
	)
}

// OnFocus drena eventos pendentes de aulas concluídas (EvtLessonCompleted) e garante
// carga inicial da hierarquia sem perder a posição de cursor ou célula em memória (RF-CORE-01).
func (m *Module) OnFocus() tea.Cmd {
	var cmds []tea.Cmd
	if cmd := m.drainPendingLessonEvents(); cmd != nil {
		cmds = append(cmds, cmd)
	}
	if !m.dataLoadedOnce && m.teaching != nil && len(m.academicNodes) == 0 {
		cmds = append(cmds, m.loadAcademicNodesCmd())
	}
	return tea.Batch(cmds...)
}

// OnBlur preserva integralmente o estado da árvore, sub-aba ativa, planilha de notas
// e inputs em andamento ao alternar abas ou abrir Captura Rápida Ctrl+Space (RF-CORE-01).
func (m *Module) OnBlur() tea.Cmd {
	return nil
}

// ContextualHints retorna de 4 a 5 atalhos principais adequados ao painel focado,
// sub-aba ativa ou modal aberto para exibição no rodapé estilo which-key (RNF-03).
func (m *Module) ContextualHints() []contracts.KeyHint {
	if m.IsCapturingText() {
		return []contracts.KeyHint{
			{Key: "Enter", Desc: "Confirmar"},
			{Key: "Tab", Desc: "Campo"},
			{Key: "Ctrl+S", Desc: "Salvar"},
			{Key: "Esc", Desc: "Cancelar"},
		}
	}
	if m.modal == modalAIResult {
		return []contracts.KeyHint{
			{Key: "j/k", Desc: "Rolar"},
			{Key: "Esc", Desc: "Fechar"},
			{Key: "a", Desc: "Criar Plano"},
			{Key: "?", Desc: "Ajuda"},
		}
	}
	if m.focusPane == paneSidebar {
		return []contracts.KeyHint{
			{Key: "Tab", Desc: "Painel"},
			{Key: "j/k", Desc: "Arvore"},
			{Key: "a", Desc: "Add No/Turma"},
			{Key: "1..4", Desc: "Sub-abas"},
			{Key: "g/r", Desc: "Ollama/RAG"},
		}
	}

	switch m.activeSubTab {
	case subTabPlanos:
		return []contracts.KeyHint{
			{Key: "Tab", Desc: "Sidebar"},
			{Key: "n", Desc: "Novo Plano"},
			{Key: "m", Desc: "Ministrada"},
			{Key: "g", Desc: "Ollama"},
			{Key: "r", Desc: "RAG"},
		}
	case subTabDiario:
		return []contracts.KeyHint{
			{Key: "Tab", Desc: "Sidebar"},
			{Key: "Enter", Desc: "Editar"},
			{Key: "[/]", Desc: "Trocar Aula"},
			{Key: "s", Desc: "Salvar"},
			{Key: "r", Desc: "RAG"},
		}
	case subTabNotas:
		return []contracts.KeyHint{
			{Key: "Tab", Desc: "Sidebar"},
			{Key: "h/j/k/l", Desc: "Celula"},
			{Key: "Enter", Desc: "Editar"},
			{Key: "n", Desc: "Add Nota"},
			{Key: "g/r", Desc: "Ollama/RAG"},
		}
	case subTabMateriais:
		return []contracts.KeyHint{
			{Key: "Tab", Desc: "Sidebar"},
			{Key: "j/k", Desc: "Selecionar"},
			{Key: "n", Desc: "Novo Material"},
			{Key: "r", Desc: "RAG"},
			{Key: "M", Desc: "Modelo IA"},
		}
	default:
		return []contracts.KeyHint{
			{Key: "Tab", Desc: "Painel"},
			{Key: "1..4", Desc: "Sub-abas"},
			{Key: "g", Desc: "Ollama"},
			{Key: "r", Desc: "RAG"},
		}
	}
}

// Update processa eventos pendentes do EventBus, redimensionamento SIGWINCH (RNF-04),
// respostas assíncronas de TeachingStore/AIService (RNF-05) e entrada de teclado.
func (m *Module) Update(msg tea.Msg) (contracts.WorkspaceModule, tea.Cmd) {
	var cmds []tea.Cmd

	if cmd := m.drainPendingLessonEvents(); cmd != nil {
		cmds = append(cmds, cmd)
	}

	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height

	case contracts.NavigateModulePayload:
		if msg.Target != contracts.ModTeaching {
			return m, tea.Batch(cmds...)
		}
		if strings.EqualFold(strings.TrimSpace(msg.SubAction), "diary") {
			m.activeSubTab = subTabDiario
			m.focusPane = paneMain
			if cmd := m.drainPendingLessonEvents(); cmd != nil {
				cmds = append(cmds, cmd)
			}
		}

	case academicNodesLoadedMsg:
		if msg.err != nil {
			m.statusMsg = "Erro ao carregar hierarquia: " + sanitizeRNF02(msg.err.Error())
			return m, tea.Batch(cmds...)
		}
		m.academicNodes = msg.nodes
		for _, n := range msg.nodes {
			if n.ID > m.localSeq {
				m.localSeq = n.ID
			}
		}
		if m.pendingDiaryTarget != nil && m.pendingDiaryTarget.ClassID > 0 {
			m.expandAncestors(m.pendingDiaryTarget.ClassID)
		}
		m.rebuildTreeRows()
		if m.pendingDiaryTarget != nil && m.pendingDiaryTarget.ClassID > 0 {
			m.selectNodeByID(m.pendingDiaryTarget.ClassID)
		}
		if m.pendingDiaryTarget != nil && m.pendingDiaryTarget.ClassID == 0 {
			target := *m.pendingDiaryTarget
			cmds = append(cmds, m.resolveLessonCompletedCmd(target))
		} else if len(m.treeRows) > 0 {
			if cmd := m.triggerClassDataLoad(true); cmd != nil {
				cmds = append(cmds, cmd)
			}
		}
		m.dataLoadedOnce = true

	case nodeCreatedMsg:
		if msg.err != nil {
			m.statusMsg = "Erro ao criar no: " + sanitizeRNF02(msg.err.Error())
			return m, tea.Batch(cmds...)
		}
		if msg.node.ID > m.localSeq {
			m.localSeq = msg.node.ID
		}
		m.academicNodes = append(m.academicNodes, msg.node)
		m.expandAncestors(msg.node.ID)
		m.rebuildTreeRows()
		m.selectNodeByID(msg.node.ID)
		m.statusMsg = fmt.Sprintf("Adicionado: %s", sanitizeRNF02(msg.node.Name))
		if cmd := m.triggerClassDataLoad(true); cmd != nil {
			cmds = append(cmds, cmd)
		}

	case lessonResolvedMsg:
		if cmd := m.handleLessonResolved(msg); cmd != nil {
			cmds = append(cmds, cmd)
		}

	case classDataLoadedMsg:
		if msg.seq != m.dataLoadSeq {
			return m, tea.Batch(cmds...)
		}
		if msg.err != nil {
			m.statusMsg = "Erro ao carregar turma: " + sanitizeRNF02(msg.err.Error())
		}
		sameClass := msg.classID == m.activeClassID
		m.plans = msg.plans
		if m.planCursor >= len(m.plans) {
			m.planCursor = maxInt(0, len(m.plans)-1)
		}
		m.grades = msg.grades
		m.rebuildGradeGrid(sameClass)
		m.materials = msg.materials
		if m.materialCursor >= len(m.materials) {
			m.materialCursor = maxInt(0, len(m.materials)-1)
		}
		m.dataLoadedOnce = true
		m.applyPendingDiaryTarget()

	case planSavedMsg:
		if msg.err != nil {
			m.statusMsg = "Erro ao salvar plano: " + sanitizeRNF02(msg.err.Error())
			return m, tea.Batch(cmds...)
		}
		if msg.plan.ClassID != 0 && m.activeClassID != 0 && msg.plan.ClassID != m.activeClassID {
			m.statusMsg = fmt.Sprintf("Plano salvo: %s", sanitizeRNF02(msg.plan.Topic))
			return m, tea.Batch(cmds...)
		}
		m.upsertPlanInMemory(msg.plan)
		if m.hasDiaryPlan && (m.diaryActivePlan.ID == msg.plan.ID || m.diaryActivePlan.ID == 0) {
			m.diaryActivePlan = msg.plan
			m.syncDiaryInputsFromPlan(msg.plan)
		}
		m.statusMsg = fmt.Sprintf("Plano salvo: %s", sanitizeRNF02(msg.plan.Topic))

	case lessonMarkedCompletedMsg:
		if msg.err != nil {
			m.statusMsg = "Erro ao marcar ministrada: " + sanitizeRNF02(msg.err.Error())
			return m, tea.Batch(cmds...)
		}
		if msg.plan.ClassID != 0 && m.activeClassID != 0 && msg.plan.ClassID != m.activeClassID {
			m.clearPendingDiaryEventForPlan(msg.plan.ID)
			m.statusMsg = fmt.Sprintf("Aula concluida: %s", sanitizeRNF02(msg.plan.Topic))
			return m, tea.Batch(cmds...)
		}
		m.upsertPlanInMemory(msg.plan)
		m.openPlanInDiary(msg.plan)
		// Descarta evento redundante enfileirado para o mesmo plano.
		m.clearPendingDiaryEventForPlan(msg.plan.ID)

	case gradeSavedMsg:
		if msg.err != nil {
			m.statusMsg = "Erro ao salvar nota: " + sanitizeRNF02(msg.err.Error())
			if msg.classID == m.activeClassID {
				if cmd := m.triggerClassDataLoad(true); cmd != nil {
					cmds = append(cmds, cmd)
				}
			}
			return m, tea.Batch(cmds...)
		}
		if msg.classID == m.activeClassID && len(msg.grades) > 0 {
			if msg.fullRefresh {
				m.grades = msg.grades
				m.rebuildGradeGrid(true)
			} else {
				m.applyGradeUpdatesInMemory(msg.grades)
			}
		}
		m.statusMsg = fmt.Sprintf("Nota salva em (%d,%d)", m.gradeRow, m.gradeCol)

	case materialSavedMsg:
		if msg.err != nil {
			m.statusMsg = "Erro ao salvar material: " + sanitizeRNF02(msg.err.Error())
			return m, tea.Batch(cmds...)
		}
		if msg.material.SubjectID != 0 && m.activeSubjectID != 0 && msg.material.SubjectID != m.activeSubjectID {
			m.statusMsg = fmt.Sprintf("Material salvo: %s", sanitizeRNF02(msg.material.Title))
			return m, tea.Batch(cmds...)
		}
		replaced := false
		for i := range m.materials {
			if m.materials[i].ID == msg.material.ID && msg.material.ID != 0 {
				m.materials[i] = msg.material
				m.materialCursor = i
				replaced = true
				break
			}
		}
		if !replaced {
			m.materials = append(m.materials, msg.material)
			m.materialCursor = len(m.materials) - 1
		}
		m.statusMsg = fmt.Sprintf("Material salvo: %s", sanitizeRNF02(msg.material.Title))

	case ollamaModelsMsg:
		m.modelsBusy = false
		if msg.err != nil {
			m.ollamaOnline = false
			if msg.cycle {
				m.statusMsg = "Ollama offline: " + sanitizeRNF02(msg.err.Error())
			}
			return m, tea.Batch(cmds...)
		}
		m.ollamaOnline = msg.online
		m.ollamaModels = msg.models
		if len(m.ollamaModels) == 0 {
			if msg.cycle {
				m.statusMsg = "Ollama online, nenhum modelo disponivel."
			}
			return m, tea.Batch(cmds...)
		}
		if msg.cycle {
			m.selectedModelIdx = (m.selectedModelIdx + 1) % len(m.ollamaModels)
			m.currentModel = m.ollamaModels[m.selectedModelIdx]
			m.statusMsg = "Modelo ativo: " + sanitizeRNF02(m.currentModel)
		} else if m.currentModel == "" {
			m.selectedModelIdx = 0
			m.currentModel = m.ollamaModels[0]
		}

	case aiGenerateResultMsg:
		m.aiBusy = false
		m.spinnerTick++
		m.closeModal()
		if msg.err != nil {
			m.ollamaOnline = false
			m.statusMsg = "Ollama offline: " + sanitizeRNF02(msg.err.Error())
			m.aiResultTitle = "ASSISTENTE OLLAMA (OFFLINE)"
			m.aiResultBody = fmt.Sprintf(
				"Nao foi possivel gerar %s via Ollama local.\n\n"+
					"Motivo: %s\n\n"+
					"Degradacao graciosa ativa: planos, diario, planilha de notas e busca lexical continuam operando normalmente.",
				msg.draftKind.label(),
				sanitizeRNF02(msg.err.Error()),
			)
			m.aiResultScroll = 0
			m.aiResultCanCreatePlan = false
			m.modal = modalAIResult
			return m, tea.Batch(cmds...)
		}
		m.ollamaOnline = true
		m.statusMsg = fmt.Sprintf("Rascunho gerado (%s)", msg.draftKind.label())
		m.aiResultTitle = fmt.Sprintf("OLLAMA - %s", strings.ToUpper(msg.draftKind.label()))
		m.aiResultBody = sanitizeRNF02(msg.text)
		m.aiResultScroll = 0
		m.aiResultCanCreatePlan = msg.draftKind == draftLessonPlan
		m.modal = modalAIResult

	case ragSearchResultMsg:
		m.aiBusy = false
		m.spinnerTick++
		if msg.err != nil {
			m.statusMsg = "Erro na busca RAG: " + sanitizeRNF02(msg.err.Error())
			return m, tea.Batch(cmds...)
		}
		m.closeModal()
		m.ollamaOnline = msg.online
		m.statusMsg = fmt.Sprintf("RAG (%s): %d hits", msg.mode, msg.matchCount)
		m.aiResultTitle = "CONSULTA RAG - PLANOS E MATERIAIS"
		m.aiResultBody = msg.resultText
		m.aiResultScroll = 0
		m.aiResultCanCreatePlan = false
		m.modal = modalAIResult

	case tea.KeyMsg:
		if cmd := m.handleKeyMsg(msg); cmd != nil {
			cmds = append(cmds, cmd)
		}
	}

	return m, tea.Batch(cmds...)
}

// drainPendingLessonEvents consome eventos EvtLessonCompleted acumulados fora da UI
// e abre o Diário de Classe na turma/aula correspondente sem sobrescrever edições em curso (RF-CORE-04, RF-DOC-03).
func (m *Module) drainPendingLessonEvents() tea.Cmd {
	m.evMu.Lock()
	if len(m.pendingLessonEvts) == 0 {
		m.evMu.Unlock()
		return nil
	}
	evts := make([]contracts.LessonCompletedPayload, len(m.pendingLessonEvts))
	copy(evts, m.pendingLessonEvts)
	m.pendingLessonEvts = m.pendingLessonEvts[:0]
	m.evMu.Unlock()

	latest := evts[len(evts)-1]
	// Evita sobrescrever edições ativas do usuário se o mesmo plano já estiver em edição.
	if m.hasDiaryPlan && m.diaryEditing && m.diaryActivePlan.ID == latest.PlanID && latest.PlanID != 0 {
		return nil
	}

	m.activeSubTab = subTabDiario
	m.focusPane = paneMain
	target := latest
	m.pendingDiaryTarget = &target

	if latest.ClassID == 0 {
		return m.resolveLessonCompletedCmd(latest)
	}

	m.expandAncestors(latest.ClassID)
	m.selectNodeByID(latest.ClassID)
	subjID := m.subjectForClass(latest.ClassID)
	if latest.ClassID != m.activeClassID || !m.dataLoadedOnce {
		m.resetDiaryState()
		m.activeClassID = latest.ClassID
		if subjID > 0 {
			m.activeSubjectID = subjID
		}
		m.dataLoadSeq++
		return m.loadClassDataCmd(m.dataLoadSeq, latest.ClassID, m.activeSubjectID)
	}
	if subjID > 0 {
		m.activeSubjectID = subjID
	}

	m.applyPendingDiaryTarget()
	return nil
}

// resolveLessonCompletedCmd procura assincronamente a turma de destino quando um
// evento EvtLessonCompleted chega sem ClassID explícito (RF-CORE-04, RF-DOC-03).
func (m *Module) resolveLessonCompletedCmd(payload contracts.LessonCompletedPayload) tea.Cmd {
	store := m.teaching
	cachedNodes := append([]contracts.AcademicNode(nil), m.academicNodes...)
	preferredClassID := m.activeClassID
	return func() tea.Msg {
		nodes := cachedNodes
		if store != nil {
			if loaded, err := store.ListAcademicNodes(); err == nil && len(loaded) > 0 {
				nodes = loaded
			}
		}

		var classes []contracts.AcademicNode
		for _, n := range nodes {
			if strings.EqualFold(strings.TrimSpace(n.Level), "CLASS") {
				classes = append(classes, n)
			}
		}
		if len(classes) == 0 {
			return lessonResolvedMsg{
				payload: payload,
				found:   false,
				warning: "[!] Nenhuma turma cadastrada para abrir aula no Diario.",
			}
		}

		var fallbackClassID int64
		for _, cls := range classes {
			if cls.ID == preferredClassID && preferredClassID > 0 {
				fallbackClassID = cls.ID
			}
			if store == nil {
				continue
			}
			plans, err := store.ListLessonPlans(cls.ID)
			if err != nil {
				continue
			}
			for _, p := range plans {
				if payload.PlanID > 0 && p.ID == payload.PlanID {
					return lessonResolvedMsg{payload: payload, classID: cls.ID, found: true}
				}
			}
			if strings.TrimSpace(payload.Topic) != "" {
				for _, p := range plans {
					if strings.EqualFold(strings.TrimSpace(p.Topic), strings.TrimSpace(payload.Topic)) {
						if payload.Date.IsZero() || p.Date == payload.Date.Format("2006-01-02") {
							return lessonResolvedMsg{payload: payload, classID: cls.ID, found: true}
						}
						if fallbackClassID == 0 {
							fallbackClassID = cls.ID
						}
					}
				}
			}
		}

		if fallbackClassID == 0 {
			fallbackClassID = classes[0].ID
		}
		return lessonResolvedMsg{
			payload: payload,
			classID: fallbackClassID,
			found:   true,
		}
	}
}

// handleLessonResolved aplica no módulo a turma resolvida por resolveLessonCompletedCmd (RF-DOC-03).
func (m *Module) handleLessonResolved(msg lessonResolvedMsg) tea.Cmd {
	if !msg.found {
		m.pendingDiaryTarget = nil
		m.statusMsg = sanitizeRNF02(msg.warning)
		return nil
	}
	target := msg.payload
	target.ClassID = msg.classID
	m.pendingDiaryTarget = &target
	m.activeSubTab = subTabDiario
	m.focusPane = paneMain
	m.expandAncestors(msg.classID)
	m.selectNodeByID(msg.classID)
	subjID := m.subjectForClass(msg.classID)
	if msg.classID != m.activeClassID || !m.dataLoadedOnce {
		m.resetDiaryState()
		m.activeClassID = msg.classID
		if subjID > 0 {
			m.activeSubjectID = subjID
		}
		m.dataLoadSeq++
		return m.loadClassDataCmd(m.dataLoadSeq, msg.classID, m.activeSubjectID)
	}
	if subjID > 0 {
		m.activeSubjectID = subjID
	}
	m.applyPendingDiaryTarget()
	return nil
}

// clearPendingDiaryEventForPlan descarta eventos redundantes publicados pelo próprio módulo ao concluir um plano (RF-DOC-03).
func (m *Module) clearPendingDiaryEventForPlan(planID int64) {
	if planID == 0 {
		return
	}
	m.evMu.Lock()
	defer m.evMu.Unlock()
	kept := m.pendingLessonEvts[:0]
	for _, ev := range m.pendingLessonEvts {
		if ev.PlanID != planID {
			kept = append(kept, ev)
		}
	}
	m.pendingLessonEvts = kept
}

// closeModal fecha qualquer modal ativo e remove o foco de todos os inputs de texto.
func (m *Module) closeModal() {
	m.modal = modalNone
	m.modalField = 0
	m.nodeNameInput.Blur()
	m.nodeSemesterInput.Blur()
	m.lessonTopicInput.Blur()
	m.lessonDateInput.Blur()
	m.lessonObjectivesInput.Blur()
	m.lessonMethodologyInput.Blur()
	m.lessonResourcesInput.Blur()
	m.gradeCellInput.Blur()
	m.addGradeStudentInput.Blur()
	m.addGradeEvalInput.Blur()
	m.addGradeWeightInput.Blur()
	m.addGradeScoreInput.Blur()
	m.addGradeAbsencesInput.Blur()
	m.matTitleInput.Blur()
	m.matPathInput.Blur()
	m.matTagsInput.Blur()
	m.aiPromptInput.Blur()
	m.ragQueryInput.Blur()
}

// handleKeyMsg direciona teclas para modais, edição ativa do Diário, atalhos
// globais do módulo (Tab, 1..4, g, r, M, a) ou painel/sub-aba focado (RNF-03).
func (m *Module) handleKeyMsg(msg tea.KeyMsg) tea.Cmd {
	switch m.modal {
	case modalAddNode:
		return m.handleAddNodeModalKey(msg)
	case modalLessonForm:
		return m.handleLessonFormModalKey(msg)
	case modalGradeCell:
		return m.handleGradeCellModalKey(msg)
	case modalAddGrade:
		return m.handleAddGradeModalKey(msg)
	case modalAddMaterial:
		return m.handleAddMaterialModalKey(msg)
	case modalAIGenerate:
		return m.handleAIGenerateModalKey(msg)
	case modalRAGQuery:
		return m.handleRAGQueryModalKey(msg)
	case modalAIResult:
		return m.handleAIResultModalKey(msg)
	}

	// Mantém teclas dentro do editor do Diário para que dígitos 1..4 e atalhos não capturem digitação livre.
	if m.activeSubTab == subTabDiario && m.diaryEditing {
		return m.handleDiarioKey(msg)
	}

	// Atalhos globais internos do módulo quando não há captura de texto.
	switch msg.String() {
	case "tab":
		if m.focusPane == paneSidebar {
			m.focusPane = paneMain
		} else {
			m.focusPane = paneSidebar
		}
		return nil
	case "1":
		m.activeSubTab = subTabPlanos
		return nil
	case "2":
		m.activeSubTab = subTabDiario
		return nil
	case "3":
		m.activeSubTab = subTabNotas
		return nil
	case "4":
		m.activeSubTab = subTabMateriais
		return nil
	case "g":
		m.openAIGenerateModal()
		return nil
	case "r":
		m.openRAGQueryModal()
		return nil
	case "M":
		m.modelsBusy = true
		m.statusMsg = "Listando modelos Ollama..."
		return m.fetchOllamaModelsCmd(true)
	case "a":
		if m.focusPane == paneSidebar || len(m.treeRows) == 0 {
			m.openAddNodeModal()
			return nil
		}
	case "I":
		if m.focusPane == paneSidebar || len(m.treeRows) == 0 {
			m.openAddInstModal()
			return nil
		}
	}

	if m.focusPane == paneSidebar {
		return m.handleSidebarKey(msg)
	}

	switch m.activeSubTab {
	case subTabPlanos:
		return m.handlePlansKey(msg)
	case subTabDiario:
		return m.handleDiarioKey(msg)
	case subTabNotas:
		return m.handleGradesKey(msg)
	case subTabMateriais:
		return m.handleMaterialsKey(msg)
	}
	return nil
}

// View renderiza a barra lateral (hierarquia + Ollama) e o painel principal com
// suas sub-abas em width x height, sobrepondo o modal ativo quando houver (RNF-02, RNF-04).
func (m *Module) View(width, height int) string {
	if width <= 0 || height <= 0 {
		return ""
	}

	sidebarW := clampInt(width*30/100, 25, 32)
	if width < 52 {
		sidebarW = maxInt(8, width/3)
	}
	mainW := width - sidebarW - 1
	if mainW < 8 {
		mainW = maxInt(4, width-sidebarW-1)
	}
	if sidebarW+1+mainW > width {
		sidebarW = maxInt(1, width-mainW-1)
	}

	leftPane := m.renderSidebar(sidebarW, height)
	rightPane := m.renderMainPanel(mainW, height)
	base := lipgloss.JoinHorizontal(lipgloss.Top, leftPane, " ", rightPane)

	if m.modal == modalNone {
		return base
	}

	modalW := clampInt(68, 28, maxInt(28, width-4))
	if modalW > width {
		modalW = width
	}
	contentW := maxInt(10, modalW-4)
	maxBodyLines := maxInt(6, height-6)

	var modalTitle, modalBody string
	switch m.modal {
	case modalAddNode:
		modalTitle = "NOVO NO ACADEMICO"
		modalBody = m.renderAddNodeModalBody(contentW)
	case modalLessonForm:
		if m.editingPlanID > 0 {
			modalTitle = "EDITAR PLANO DE AULA"
		} else {
			modalTitle = "NOVO PLANO DE AULA"
		}
		modalBody = m.renderLessonFormModalBody(contentW)
	case modalGradeCell:
		modalTitle = "EDITAR CELULA DE NOTA"
		modalBody = m.renderGradeCellModalBody(contentW)
	case modalAddGrade:
		modalTitle = "LANCAR NOTA / ALUNO"
		modalBody = m.renderAddGradeModalBody(contentW)
	case modalAddMaterial:
		modalTitle = "NOVO MATERIAL DIDATICO"
		modalBody = m.renderAddMaterialModalBody(contentW)
	case modalAIGenerate:
		modalTitle = "OLLAMA - GERAR RASCUNHO"
		modalBody = m.renderAIGenerateModalBody(contentW)
	case modalRAGQuery:
		modalTitle = "OLLAMA - BUSCA RAG LOCAL"
		modalBody = m.renderRAGQueryModalBody(contentW)
	case modalAIResult:
		modalTitle = m.aiResultTitle
		modalBody = m.renderAIResultModalBody(contentW, maxBodyLines)
	}

	return components.OverlayModal(m.styles, base, modalTitle, modalBody, width, height, modalW)
}

// renderMainPanel renderiza o cartão principal à direita com o título da turma/disciplina,
// a barra inline das sub-abas [1..4] e o conteúdo da sub-aba ativa (RF-DOC-01 a RF-DOC-05).
func (m *Module) renderMainPanel(width, height int) string {
	if width <= 0 || height <= 0 {
		return ""
	}

	var title string
	switch m.activeSubTab {
	case subTabPlanos:
		title = "PLANOS DE AULA - " + m.selectedClassLabel()
	case subTabDiario:
		title = "DIARIO DE CONTEUDO - " + m.selectedClassLabel()
	case subTabNotas:
		title = "PLANILHA DE NOTAS - " + m.selectedClassLabel()
	case subTabMateriais:
		title = "MATERIAIS - " + m.selectedSubjectLabel()
	default:
		title = "DOCENCIA"
	}

	innerW := maxInt(1, width-4)
	innerH := maxInt(1, height-2)

	var body string
	if innerH >= 5 {
		tabBar := m.renderInlineSubTabs(innerW)
		divider := m.styles.BorderMuted.Render(strings.Repeat("┄", innerW))
		subBodyH := innerH - 2
		subBody := m.renderSubTabBody(innerW, subBodyH)
		body = tabBar + "\n" + divider + "\n" + subBody
	} else {
		body = m.renderSubTabBody(innerW, innerH)
	}

	return components.RenderCard(
		m.styles,
		title,
		body,
		width,
		height,
		m.focusPane == paneMain && m.modal == modalNone,
		"ctx_doc",
	)
}

// renderInlineSubTabs renderiza a barra horizontal de navegação entre as sub-abas [1..4] em ASCII (RNF-02).
func (m *Module) renderInlineSubTabs(width int) string {
	tabs := []struct {
		id    subTab
		label string
	}{
		{subTabPlanos, "[1]Planos"},
		{subTabDiario, "[2]Diario"},
		{subTabNotas, "[3]Notas"},
		{subTabMateriais, "[4]Materiais"},
	}

	parts := make([]string, 0, len(tabs))
	for _, t := range tabs {
		if t.id == m.activeSubTab {
			parts = append(parts, m.styles.SelectedRow.Render("*"+t.label))
		} else {
			parts = append(parts, m.styles.TextMuted.Render(" "+t.label))
		}
	}
	return components.Truncate(strings.Join(parts, " "), width)
}

// renderSubTabBody delega a renderização do corpo à sub-aba atualmente selecionada.
func (m *Module) renderSubTabBody(width, height int) string {
	switch m.activeSubTab {
	case subTabPlanos:
		return m.renderPlanosView(width, height)
	case subTabDiario:
		return m.renderDiarioView(width, height)
	case subTabNotas:
		return m.renderNotasView(width, height)
	case subTabMateriais:
		return m.renderMateriaisView(width, height)
	default:
		return ""
	}
}
