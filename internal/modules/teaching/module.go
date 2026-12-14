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
	_ contracts.WorkspaceModule     = (*Module)(nil)
	_ contracts.SubTabsProvider     = (*Module)(nil)
	_ contracts.InputCaptureChecker = (*Module)(nil)
)

// Config wires dependencies required by the Teaching module (Alt+5).
type Config struct {
	Styles   *ui.Styles
	Bus      contracts.EventBus
	Teaching contracts.TeachingStore
	AI       contracts.AIService
	Search   contracts.SearchRegistry
	Links    contracts.LinkGraph
}

// Module implements the Docencia & Planejamento Academico workspace module (RF-DOC-01..06).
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

	// Academic hierarchy (RF-DOC-01)
	academicNodes   []contracts.AcademicNode
	treeRows        []treeRow
	treeCursor      int
	collapsedNodes  map[int64]bool
	activeClassID   int64
	activeSubjectID int64
	dataLoadSeq     int
	dataLoadedOnce  bool
	localSeq        int64

	// Add node modal state
	nodeTargetLevel   string
	nodeParentID      *int64
	nodeNameInput     lineInput
	nodeSemesterInput lineInput

	// Lesson plans & Diary (RF-DOC-02, RF-DOC-03)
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

	// Grades spreadsheet (RF-DOC-04)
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

	// Materials repository (RF-DOC-05)
	materials      []contracts.TeachingMaterial
	materialCursor int
	matTitleInput  lineInput
	matPathInput   lineInput
	matTagsInput   lineInput

	// Ollama local assistant & RAG (RF-DOC-06)
	ollamaOnline          bool
	ollamaModels          []string
	selectedModelIdx      int
	currentModel          string
	aiBusy                bool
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

// New constructs a new Teaching Module instance.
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

	if cfg.Bus != nil {
		cfg.Bus.Subscribe(contracts.EvtLessonCompleted, func(ev contracts.DomainEvent) {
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

func (m *Module) ID() contracts.ModuleID {
	return contracts.ModTeaching
}

func (m *Module) Title() string {
	return "DOCENCIA"
}

func (m *Module) ContextColorToken() string {
	return "ctx_doc"
}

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

func (m *Module) IsCapturingText() bool {
	if m.modal != modalNone && m.modal != modalAIResult {
		return true
	}
	if m.activeSubTab == subTabDiario && m.diaryEditing {
		return true
	}
	return false
}

func (m *Module) Init() tea.Cmd {
	return tea.Batch(
		m.loadAcademicNodesCmd(),
		m.checkOllamaCmd(),
	)
}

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

func (m *Module) OnBlur() tea.Cmd {
	return nil
}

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

func (m *Module) Update(msg tea.Msg) (contracts.WorkspaceModule, tea.Cmd) {
	var cmds []tea.Cmd

	if cmd := m.drainPendingLessonEvents(); cmd != nil {
		cmds = append(cmds, cmd)
	}

	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height

	case academicNodesLoadedMsg:
		if msg.err != nil {
			m.statusMsg = "Erro ao carregar hierarquia: " + sanitizeRNF02(msg.err.Error())
			return m, tea.Batch(cmds...)
		}
		m.academicNodes = msg.nodes
		m.rebuildTreeRows()
		if len(m.treeRows) > 0 {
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
		m.academicNodes = append(m.academicNodes, msg.node)
		m.rebuildTreeRows()
		m.selectNodeByID(msg.node.ID)
		m.statusMsg = fmt.Sprintf("Adicionado: %s", sanitizeRNF02(msg.node.Name))
		if cmd := m.triggerClassDataLoad(true); cmd != nil {
			cmds = append(cmds, cmd)
		}

	case classDataLoadedMsg:
		if msg.seq != 0 && msg.seq != m.dataLoadSeq && msg.classID != m.activeClassID {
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
		m.upsertPlanInMemory(msg.plan)
		m.openPlanInDiary(msg.plan)
		// Clear redundant self-published pending event for the same plan ID.
		m.clearPendingDiaryEventForPlan(msg.plan.ID)

	case gradeSavedMsg:
		if msg.err != nil {
			m.statusMsg = "Erro ao salvar nota: " + sanitizeRNF02(msg.err.Error())
			return m, tea.Batch(cmds...)
		}
		if msg.classID == m.activeClassID && len(msg.grades) > 0 {
			m.grades = msg.grades
			m.rebuildGradeGrid(true)
		}
		m.statusMsg = fmt.Sprintf("Nota salva em (%d,%d)", m.gradeRow, m.gradeCol)

	case materialSavedMsg:
		if msg.err != nil {
			m.statusMsg = "Erro ao salvar material: " + sanitizeRNF02(msg.err.Error())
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
		m.aiBusy = false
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
	// Avoid overwriting active user edits if already editing this exact plan.
	if m.hasDiaryPlan && m.diaryEditing && m.diaryActivePlan.ID == latest.PlanID && latest.PlanID != 0 {
		return nil
	}

	m.activeSubTab = subTabDiario
	m.focusPane = paneMain
	target := latest
	m.pendingDiaryTarget = &target

	if latest.ClassID > 0 && latest.ClassID != m.activeClassID {
		m.activeClassID = latest.ClassID
		m.selectNodeByID(latest.ClassID)
		m.dataLoadSeq++
		return m.loadClassDataCmd(m.dataLoadSeq, latest.ClassID, m.activeSubjectID)
	}

	m.applyPendingDiaryTarget()
	return nil
}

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

	// If editing post-class diary, keep keys inside Diario editor so digits 1..4 / shortcuts don't hijack text input.
	if m.activeSubTab == subTabDiario && m.diaryEditing {
		return m.handleDiarioKey(msg)
	}

	// Global module-level shortcuts (when not typing text).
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
		m.aiBusy = true
		m.statusMsg = "Listando modelos Ollama..."
		return m.fetchOllamaModelsCmd(true)
	case "a":
		if m.focusPane == paneSidebar || len(m.treeRows) == 0 {
			m.openAddNodeModal()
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
