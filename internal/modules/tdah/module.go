package tdah

import (
	"context"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"tui-workspace/internal/contracts"
	"tui-workspace/internal/ui"
)

// Parâmetros padrão da regra dos 3 focos, ciclos Pomodoro e limiar de tarefas zumbis (RF-TDAH-02, RF-TDAH-04, RF-TDAH-07).
const (
	// defaultFocusMinutes define a duração padrão do ciclo de foco Pomodoro (25 minutos).
	defaultFocusMinutes = 25
	// defaultBreakMinutes define a duração padrão da pausa curta Pomodoro (5 minutos).
	defaultBreakMinutes = 5
	// altFocusMinutes define o ciclo estendido alternativo de foco (50 minutos).
	altFocusMinutes = 50
	// altBreakMinutes define a pausa do ciclo estendido alternativo (10 minutos).
	altBreakMinutes = 10
	// maxDailyFocuses restringe a seleção visível diária a no máximo 3 tarefas prioritárias (RF-TDAH-02).
	maxDailyFocuses = 3
	// zombieThreshold define o número mínimo de adiamentos (>= 3) para sinalizar uma tarefa como zumbi [!] (RF-TDAH-07).
	zombieThreshold = 3
)

// panelKind identifica qual dos três painéis da visão principal está focado via Tab.
type panelKind int

// Painéis navegáveis da tela principal do módulo TDAH (RNF-03).
const (
	// panelFocus exibe os até 3 focos diários, seus micro-passos e o timer Pomodoro (RF-TDAH-02 a RF-TDAH-04).
	panelFocus panelKind = iota
	// panelRoutines exibe o checklist de rotinas diárias com reset automático (RF-TDAH-06).
	panelRoutines
	// panelZombies exibe tarefas adiadas >= 3 vezes para decomposição ou arquivamento (RF-TDAH-07).
	panelZombies
)

// uiMode controla qual fluxo modal ou captura de texto está ativo sobre a grade principal.
type uiMode int

// Modos de interação suportados pelo módulo TDAH.
const (
	// modeNormal representa a navegação padrão entre os três painéis.
	modeNormal uiMode = iota
	// modeFocusPicker abre o seletor/substituidor dos 3 focos diários (tecla v, RF-TDAH-02).
	modeFocusPicker
	// modeInboxTriage abre o modal de triagem dos itens capturados via Ctrl+Space (tecla i, RF-TDAH-01).
	modeInboxTriage
	// modeRitual abre o assistente guiado de encerramento do dia em 3 etapas (tecla r, RF-TDAH-08).
	modeRitual
	// modeAddSubtask abre entrada textual para adicionar um micro-passo manual (tecla a, RF-TDAH-03).
	modeAddSubtask
	// modeNewTask abre entrada textual para criar nova tarefa no foco ou backlog TODO (tecla n).
	modeNewTask
	// modeAddRoutine abre entrada textual para adicionar item recorrente de rotina diária (tecla n em Rotinas, RF-TDAH-06).
	modeAddRoutine
)

// focusPickerStep controla os dois passos do seletor de focos quando 3/3 já estão ocupados (RF-TDAH-02).
type focusPickerStep int

const (
	// pickerStepCandidate lista tarefas candidatas em TODO e INBOX para promoção.
	pickerStepCandidate focusPickerStep = iota
	// pickerStepReplace escolhe qual dos 3 focos atuais será rebaixado para TODO na troca.
	pickerStepReplace
)

// ritualStep identifica a etapa atual do Ritual Guiado de Encerramento (RF-TDAH-08).
type ritualStep int

const (
	// ritualStepReviewDone corresponde à etapa 1: revisar tarefas e rotinas concluídas no dia.
	ritualStepReviewDone ritualStep = iota
	// ritualStepTriageInbox corresponde à etapa 2: triar itens acumulados na Inbox Rápida.
	ritualStepTriageInbox
	// ritualStepTomorrowFocus corresponde à etapa 3: definir os 3 focos prioritários do dia seguinte.
	ritualStepTomorrowFocus
)

// Config reúne as dependências e durações padrão do timer configuradas para o
// módulo Organização & TDAH (Alt+7) (RF-TDAH-01 a RF-TDAH-08).
type Config struct {
	// Styles fornece os tokens semânticos Lipgloss adaptados para TrueColor ou ANSI 16 (RNF-01).
	Styles *ui.Styles
	// Bus recebe eventos de energia (EvtHealthEnergyLogged) e capturas rápidas, além de publicar EvtPomodoroUpdated (RF-CORE-04).
	Bus contracts.EventBus
	// Tasks persiste tarefas, micro-passos e rotinas recorrentes no core.db (RF-TDAH-01 a RF-TDAH-08).
	Tasks contracts.TaskStore
	// AI consulta o Ollama local para decomposição em micro-passos com fallback offline (RF-TDAH-03, RNF-06).
	AI contracts.AIService
	// Search sincroniza criações, atualizações e arquivamentos no índice global Ctrl+K (RF-CORE-02).
	Search contracts.SearchRegistry
	// FocusMinutes define a duração inicial do ciclo de foco em minutos (padrão 25, RF-TDAH-04).
	FocusMinutes int
	// BreakMinutes define a duração inicial do ciclo de pausa em minutos (padrão 5, RF-TDAH-04).
	BreakMinutes int
	// TerminalOut define o escritor thread-safe para emissão da campainha (\a - BEL) (io.Discard quando nil, RNF-07).
	TerminalOut io.Writer
}

// focusRow representa uma linha linearizada no painel de focos (tarefa-foco ou micro-passo filho).
type focusRow struct {
	isSubtask bool
	task      contracts.Task
	parentID  int64
}

// Module implementa contracts.WorkspaceModule, contracts.TunnelCapable e
// contracts.InputCaptureChecker para o domínio TDAH (Alt+7), operando via tea.Cmd
// assíncrono (RNF-05) e preservando estado entre trocas de aba (RF-CORE-01).
type Module struct {
	styles      *ui.Styles
	bus         contracts.EventBus
	tasks       contracts.TaskStore
	ai          contracts.AIService
	search      contracts.SearchRegistry
	terminalOut io.Writer

	baseFocusMins int
	baseBreakMins int
	longCycle     bool

	nowFn func() time.Time

	width  int
	height int

	tunnelMode  bool
	activePanel panelKind
	mode        uiMode

	// Coleções carregadas assincronamente da TaskStore.
	focusTasks     []contracts.Task
	subtasksByPID  map[int64][]contracts.Task
	todoTasks      []contracts.Task
	inboxTasks     []contracts.Task
	doneTasks      []contracts.Task
	zombieTasks    []contracts.Task
	routines       []contracts.RoutineItem
	lastRoutineDay string

	// Cursores de navegação nos três painéis.
	focusCursor   int
	routineCursor int
	zombieCursor  int

	// Estado do seletor de focos ('v', RF-TDAH-02).
	pickerStep        focusPickerStep
	pickerCursor      int
	replaceCursor     int
	selectedCandidate contracts.Task

	// Estado da triagem de Inbox ('i', RF-TDAH-01).
	inboxCursor int

	// Estado do ritual guiado de encerramento ('r', RF-TDAH-08).
	ritualStep    ritualStep
	ritualCursor  int
	ritualMessage string

	// Estado do campo de texto inline ('a', 'n').
	textInput     lineInput
	subtaskParent contracts.Task

	// Estado do cronômetro Pomodoro (RF-TDAH-04).
	timerPhase       string // "FOCUS" ou "BREAK"
	timerRunning     bool
	timerGen         int
	lastTickAt       time.Time
	remainingSecs    int
	totalSecs        int
	activeTimerID    int64
	activeTimerTitle string

	// Feedback assíncrono de IA e status na UI (RNF-06).
	aiLoading   bool
	spinnerTick int
	statusMsg   string
	statusIsErr bool

	// Estado compartilhado com listeners do EventBus protegido por busMu (RF-CORE-04).
	busMu           sync.RWMutex
	hasEnergy       bool
	energyPayload   contracts.HealthEnergyPayload
	pendingReload   bool
	pendingCaptures []contracts.QuickCapturePayload
}

// Garantias em tempo de compilação dos contratos implementados por Module.
var (
	_ contracts.WorkspaceModule     = (*Module)(nil)
	_ contracts.TunnelCapable       = (*Module)(nil)
	_ contracts.InputCaptureChecker = (*Module)(nil)
)

// dataLoadedMsg transporta tarefas, subtarefas e rotinas carregadas assincronamente da TaskStore (RNF-05).
type dataLoadedMsg struct {
	tasks      []contracts.Task
	subtasks   map[int64][]contracts.Task
	routines   []contracts.RoutineItem
	loadedDay  string
	resetErr   error
	loadErr    error
	routineErr error
}

// taskOpDoneMsg confirma a conclusão de uma mutação assíncrona de tarefa ou rotina na TaskStore (RNF-05).
type taskOpDoneMsg struct {
	status string
	err    error
}

// breakdownDoneMsg reporta a geração de 3 micro-passos (via Ollama ou fallback local)
// e eventual reativação de uma tarefa zumbi (RF-TDAH-03, RF-TDAH-07, RNF-06).
type breakdownDoneMsg struct {
	parentID    int64
	steps       []string
	created     []contracts.Task
	usedAI      bool
	reactivated bool
	err         error
}

// pomodoroTickMsg entrega o pulso de 1 segundo vinculado à geração gen para evitar ticks obsoletos (RF-TDAH-04).
type pomodoroTickMsg struct {
	gen int
	at  time.Time
}

// New constrói o módulo TDAH com padrões seguros (25/5 min), registra assinaturas
// thread-safe para EvtHealthEnergyLogged e EvtQuickCaptureCreated no EventBus e
// inicializa o cronômetro Pomodoro na fase FOCUS (RF-CORE-04, RF-TDAH-01, RF-TDAH-04).
func New(cfg Config) *Module {
	styles := cfg.Styles
	if styles == nil {
		styles = ui.NewStyles(nil)
	}
	focusMins := cfg.FocusMinutes
	if focusMins <= 0 {
		focusMins = defaultFocusMinutes
	}
	breakMins := cfg.BreakMinutes
	if breakMins <= 0 {
		breakMins = defaultBreakMinutes
	}
	termOut := cfg.TerminalOut
	if termOut == nil {
		termOut = io.Discard
	}

	m := &Module{
		styles:        styles,
		bus:           cfg.Bus,
		tasks:         cfg.Tasks,
		ai:            cfg.AI,
		search:        cfg.Search,
		terminalOut:   termOut,
		baseFocusMins: focusMins,
		baseBreakMins: breakMins,
		nowFn:         time.Now,
		width:         100,
		height:        28,
		subtasksByPID: make(map[int64][]contracts.Task),
		textInput:     newLineInput("> "),
		timerPhase:    "FOCUS",
		remainingSecs: focusMins * 60,
		totalSecs:     focusMins * 60,
	}

	if m.bus != nil {
		m.bus.Subscribe(contracts.EvtHealthEnergyLogged, func(ev contracts.DomainEvent) {
			switch p := ev.Payload.(type) {
			case contracts.HealthEnergyPayload:
				m.busMu.Lock()
				m.hasEnergy = true
				m.energyPayload = p
				m.busMu.Unlock()
			case *contracts.HealthEnergyPayload:
				if p != nil {
					m.busMu.Lock()
					m.hasEnergy = true
					m.energyPayload = *p
					m.busMu.Unlock()
				}
			}
		})

		m.bus.Subscribe(contracts.EvtQuickCaptureCreated, func(ev contracts.DomainEvent) {
			m.busMu.Lock()
			m.pendingReload = true
			switch p := ev.Payload.(type) {
			case contracts.QuickCapturePayload:
				m.pendingCaptures = append(m.pendingCaptures, p)
			case *contracts.QuickCapturePayload:
				if p != nil {
					m.pendingCaptures = append(m.pendingCaptures, *p)
				}
			}
			m.busMu.Unlock()
		})
	}

	return m
}

// ID retorna contracts.ModTDAH, identificando o módulo no Registry (RF-CORE-01).
func (m *Module) ID() contracts.ModuleID {
	return contracts.ModTDAH
}

// Title retorna o título ASCII do módulo em conformidade com RNF-02.
func (m *Module) Title() string {
	return "ORGANIZACAO & TDAH"
}

// ContextColorToken retorna o token semântico "ctx_tdah" do tema (Seção 4.2.B).
func (m *Module) ContextColorToken() string {
	return "ctx_tdah"
}

// IsTunnelMode implementa contracts.TunnelCapable indicando se o Modo Túnel está ativo (RF-TDAH-05).
func (m *Module) IsTunnelMode() bool {
	return m.tunnelMode
}

// SetTunnelMode implementa contracts.TunnelCapable ativando/desativando o Modo Túnel
// e encerrando qualquer entrada textual aberta para foco sem distrações (RF-TDAH-05).
func (m *Module) SetTunnelMode(active bool) {
	m.tunnelMode = active
	if active {
		m.mode = modeNormal
		m.textInput.Blur()
	}
}

// IsCapturingText implementa contracts.InputCaptureChecker para proteger a digitação
// nos modais de novo micro-passo, nova tarefa e nova rotina (RNF-03).
func (m *Module) IsCapturingText() bool {
	switch m.mode {
	case modeAddSubtask, modeNewTask, modeAddRoutine:
		return true
	default:
		return false
	}
}

// Init dispara a verificação de virada do dia das rotinas e o carregamento inicial
// assíncrono de tarefas, micro-passos e rotinas (RF-TDAH-06, RNF-05).
func (m *Module) Init() tea.Cmd {
	return m.resetAndLoadCmd()
}

// OnFocus revalida rotinas diárias e recarrega tarefas/Inbox capturadas via Ctrl+Space
// enquanto o usuário estava em outra aba (RF-CORE-01, RF-TDAH-01, RNF-05).
func (m *Module) OnFocus() tea.Cmd {
	return m.resetAndLoadCmd()
}

// OnBlur implementa contracts.WorkspaceModule preservando timer, painel e estado atual (RF-CORE-01).
func (m *Module) OnBlur() tea.Cmd {
	return nil
}

// ContextualHints retorna de 4 a 5 atalhos principais adaptados ao Modo Túnel,
// modal aberto ou painel ativo para exibição no rodapé dinâmico (RNF-03).
func (m *Module) ContextualHints() []contracts.KeyHint {
	if m.tunnelMode {
		return []contracts.KeyHint{
			{Key: "Space", Desc: "Pausar/Retomar"},
			{Key: "x", Desc: "Concluir"},
			{Key: "c", Desc: "Ciclo 25/50m"},
			{Key: "F11", Desc: "Sair do Tunel"},
		}
	}

	switch m.mode {
	case modeFocusPicker:
		return []contracts.KeyHint{
			{Key: "Up/Down", Desc: "Selecionar"},
			{Key: "Enter", Desc: "Confirmar"},
			{Key: "n", Desc: "Nova Tarefa"},
			{Key: "Esc", Desc: "Cancelar"},
		}
	case modeInboxTriage:
		return []contracts.KeyHint{
			{Key: "f/Enter", Desc: "Foco"},
			{Key: "t", Desc: "Backlog"},
			{Key: "x", Desc: "Arquivar"},
			{Key: "Esc", Desc: "Fechar"},
		}
	case modeRitual:
		return []contracts.KeyHint{
			{Key: "Enter/n", Desc: "Avancar"},
			{Key: "Space/f", Desc: "Selecionar"},
			{Key: "t/x", Desc: "Triar"},
			{Key: "Esc", Desc: "Fechar"},
		}
	case modeAddSubtask, modeNewTask, modeAddRoutine:
		return []contracts.KeyHint{
			{Key: "Enter", Desc: "Salvar"},
			{Key: "Esc", Desc: "Cancelar"},
			{Key: "Ctrl+U", Desc: "Limpar"},
			{Key: "Left/Right", Desc: "Cursor"},
		}
	}

	switch m.activePanel {
	case panelRoutines:
		return []contracts.KeyHint{
			{Key: "Space/Enter", Desc: "Marcar"},
			{Key: "n", Desc: "Nova Rotina"},
			{Key: "Tab", Desc: "Painel"},
			{Key: "i", Desc: "Inbox"},
			{Key: "r", Desc: "Ritual"},
		}
	case panelZombies:
		return []contracts.KeyHint{
			{Key: "k", Desc: "Quebrar/Reativar"},
			{Key: "x", Desc: "Arquivar"},
			{Key: "Tab", Desc: "Painel"},
			{Key: "i", Desc: "Inbox"},
			{Key: "r", Desc: "Ritual"},
		}
	default:
		return []contracts.KeyHint{
			{Key: "Space", Desc: "Concluir"},
			{Key: "t/Enter", Desc: "Timer"},
			{Key: "c", Desc: "Ciclo"},
			{Key: "b", Desc: "Micro-passos"},
			{Key: "F11", Desc: "Modo Tunel"},
		}
	}
}

// Update processa sinais do EventBus (capturas rápidas), redimensionamento (SIGWINCH),
// cargas assíncronas da TaskStore, decomposição via IA/fallback, ticks Pomodoro e teclado (RNF-04, RNF-05).
func (m *Module) Update(msg tea.Msg) (contracts.WorkspaceModule, tea.Cmd) {
	var cmds []tea.Cmd

	// Recarrega sempre que houver sinal pendente no EventBus (inclusive durante dataLoadedMsg em curso).
	if m.consumePendingReload() {
		cmds = append(cmds, m.loadDataCmd(false))
	}

	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		if msg.Width > 0 {
			m.width = msg.Width
		}
		if msg.Height > 0 {
			m.height = msg.Height
		}

	case contracts.NavigateModulePayload:
		if msg.Target == contracts.ModTDAH {
			switch strings.ToLower(strings.TrimSpace(msg.SubAction)) {
			case "toggle_timer":
				if cmd := m.toggleTimer(); cmd != nil {
					cmds = append(cmds, cmd)
				}
			case "triage":
				m.tunnelMode = false
				m.openInboxTriage()
				if m.tasks != nil {
					cmds = append(cmds, m.loadDataCmd(false))
				}
			}
		}

	case dataLoadedMsg:
		m.applyLoadedData(msg)

	case taskOpDoneMsg:
		if msg.err != nil {
			errText := fmt.Sprintf("Erro: %s", sanitizeRNF02(msg.err.Error()))
			m.setStatus(errText, true)
			if m.mode == modeRitual {
				m.ritualMessage = errText
			}
		} else if msg.status != "" {
			m.setStatus(msg.status, false)
		}
		cmds = append(cmds, m.loadDataCmd(false))

	case breakdownDoneMsg:
		m.aiLoading = false
		if msg.err != nil {
			m.setStatus(fmt.Sprintf("Erro ao decompor: %s", sanitizeRNF02(msg.err.Error())), true)
		} else {
			if m.tasks == nil && len(msg.created) > 0 {
				m.subtasksByPID[msg.parentID] = append(m.subtasksByPID[msg.parentID], msg.created...)
			}
			switch {
			case msg.reactivated && msg.usedAI:
				m.setStatus("Zumbi reativada com 3 micro-passos (Ollama).", false)
			case msg.reactivated:
				m.setStatus("Zumbi reativada com 3 micro-passos locais.", false)
			case msg.usedAI:
				m.setStatus("3 micro-passos sugeridos via Ollama.", false)
			default:
				m.setStatus("Ollama offline: 3 micro-passos locais criados.", false)
			}
		}
		if m.tasks != nil {
			cmds = append(cmds, m.loadDataCmd(false))
		}

	case pomodoroTickMsg:
		if m.lastRoutineDay != "" && m.todayStr() != m.lastRoutineDay {
			cmds = append(cmds, m.loadDataCmd(true))
		}
		if tickCmd := m.handlePomodoroTick(msg); tickCmd != nil {
			cmds = append(cmds, tickCmd)
		}

	case tea.KeyMsg:
		if cmd := m.handleKey(msg); cmd != nil {
			cmds = append(cmds, cmd)
		}
	}

	return m, tea.Batch(cmds...)
}

// handleKey roteia eventos de teclado respeitando Modo Túnel, modais ativos,
// atalhos globais internos do módulo (i, r, v, c, F11/Ctrl+F, Tab) e painel focado (RNF-03).
func (m *Module) handleKey(msg tea.KeyMsg) tea.Cmd {
	if m.tunnelMode {
		return m.handleTunnelKey(msg)
	}

	switch m.mode {
	case modeAddSubtask, modeNewTask, modeAddRoutine:
		return m.handleTextInputKey(msg)
	case modeFocusPicker:
		return m.handleFocusPickerKey(msg)
	case modeInboxTriage:
		return m.handleInboxTriageKey(msg)
	case modeRitual:
		return m.handleRitualKey(msg)
	}

	switch msg.String() {
	case "tab":
		m.activePanel = (m.activePanel + 1) % 3
		return nil
	case "shift+tab":
		m.activePanel = (m.activePanel + 2) % 3
		return nil
	case "i":
		m.openInboxTriage()
		return m.loadDataCmd(false)
	case "r":
		m.openRitual()
		return m.loadDataCmd(false)
	case "v":
		m.openFocusPicker()
		return m.loadDataCmd(false)
	case "c":
		m.toggleCycle()
		return nil
	case "f11", "ctrl+f":
		m.SetTunnelMode(true)
		return nil
	}

	switch m.activePanel {
	case panelFocus:
		return m.handleFocusPanelKey(msg)
	case panelRoutines:
		return m.handleRoutinesPanelKey(msg)
	case panelZombies:
		return m.handleZombiesPanelKey(msg)
	}

	return nil
}

// handleTunnelKey trata os comandos reduzidos disponíveis no Modo Túnel:
// pausar/retomar timer, concluir tarefa em foco, alternar ciclo e sair com F11/Ctrl+F (RF-TDAH-05).
func (m *Module) handleTunnelKey(msg tea.KeyMsg) tea.Cmd {
	switch msg.String() {
	case " ", "space", "t", "enter":
		return m.toggleTimer()
	case "x", "s":
		return m.concludeActiveFocus()
	case "c":
		m.toggleCycle()
		return nil
	case "f11", "ctrl+f":
		m.SetTunnelMode(false)
		return nil
	}
	return nil
}

// handleFocusPanelKey gerencia seleção, conclusão, adição manual de micro-passo (a),
// criação de tarefa (n), decomposição via Ollama/fallback (b), adiamento (p) e timer (t/Enter) (RF-TDAH-02 a RF-TDAH-04, RF-TDAH-07).
func (m *Module) handleFocusPanelKey(msg tea.KeyMsg) tea.Cmd {
	rows := m.visibleFocusRows()
	switch msg.String() {
	case "up", "k":
		if m.focusCursor > 0 {
			m.focusCursor--
		}
		return nil
	case "down", "j":
		if m.focusCursor < len(rows)-1 {
			m.focusCursor++
		}
		return nil
	case "t", "enter":
		return m.toggleTimer()
	case " ", "space", "s":
		if row, ok := m.selectedFocusRow(); ok {
			if row.isSubtask {
				return m.toggleSubtaskCmd(row.task)
			}
			m.clearTimerIfTarget(row.task.ID)
			return m.completeTaskCmd(row.task)
		}
		return nil
	case "a":
		if parent, ok := m.selectedParentFocus(); ok {
			m.subtaskParent = parent
			m.mode = modeAddSubtask
			m.textInput.Reset()
			m.textInput.Focus()
		} else {
			m.setStatus("Selecione um foco para adicionar sub-passo.", true)
		}
		return nil
	case "n":
		m.mode = modeNewTask
		m.textInput.Reset()
		m.textInput.Focus()
		return nil
	case "b":
		if parent, ok := m.selectedParentFocus(); ok {
			if m.aiLoading {
				return nil
			}
			m.aiLoading = true
			m.setStatus("Gerando 3 micro-passos...", false)
			return m.breakdownTaskCmd(parent, false)
		}
		m.setStatus("Nenhum foco selecionado para decompor.", true)
		return nil
	case "p":
		if parent, ok := m.selectedParentFocus(); ok {
			m.clearTimerIfTarget(parent.ID)
			return m.postponeTaskCmd(parent)
		}
		m.setStatus("Nenhum foco selecionado para adiar.", true)
		return nil
	}
	return nil
}

// handleRoutinesPanelKey navega pelas rotinas diárias, alterna conclusão (Space/Enter)
// e abre o formulário de nova rotina recorrente (n/a) (RF-TDAH-06, RNF-03).
func (m *Module) handleRoutinesPanelKey(msg tea.KeyMsg) tea.Cmd {
	switch msg.String() {
	case "up", "k":
		if m.routineCursor > 0 {
			m.routineCursor--
		}
		return nil
	case "down", "j":
		if m.routineCursor < len(m.routines)-1 {
			m.routineCursor++
		}
		return nil
	case " ", "space", "enter":
		if len(m.routines) == 0 || m.routineCursor < 0 || m.routineCursor >= len(m.routines) {
			return nil
		}
		item := m.routines[m.routineCursor]
		return m.toggleRoutineCmd(item)
	case "n", "a":
		m.mode = modeAddRoutine
		m.textInput.Reset()
		m.textInput.Focus()
		return nil
	}
	return nil
}

// handleZombiesPanelKey navega pelo painel de tarefas zumbis, quebra/reativa em 3
// micro-passos (k) ou arquiva sem penalidade (x) (RF-TDAH-07, RNF-03).
func (m *Module) handleZombiesPanelKey(msg tea.KeyMsg) tea.Cmd {
	switch msg.String() {
	case "up":
		if m.zombieCursor > 0 {
			m.zombieCursor--
		}
		return nil
	case "down", "j":
		if m.zombieCursor < len(m.zombieTasks)-1 {
			m.zombieCursor++
		}
		return nil
	case "k":
		if len(m.zombieTasks) == 0 || m.zombieCursor < 0 || m.zombieCursor >= len(m.zombieTasks) {
			return nil
		}
		if m.aiLoading {
			return nil
		}
		z := m.zombieTasks[m.zombieCursor]
		m.aiLoading = true
		m.setStatus("Quebrando tarefa zumbi em micro-passos...", false)
		return m.breakdownTaskCmd(z, true)
	case "x":
		if len(m.zombieTasks) == 0 || m.zombieCursor < 0 || m.zombieCursor >= len(m.zombieTasks) {
			return nil
		}
		z := m.zombieTasks[m.zombieCursor]
		return m.archiveTaskCmd(z, "Tarefa zumbi arquivada sem penalidade.")
	}
	return nil
}

// handleTextInputKey processa digitação e confirmação (Enter) ou cancelamento (Esc)
// dos modais de novo micro-passo, nova tarefa e nova rotina (RNF-03).
func (m *Module) handleTextInputKey(msg tea.KeyMsg) tea.Cmd {
	if msg.Type == tea.KeyEsc {
		m.mode = modeNormal
		m.textInput.Blur()
		m.textInput.Reset()
		return nil
	}
	if msg.Type == tea.KeyEnter {
		val := strings.TrimSpace(m.textInput.Value())
		if val == "" {
			return nil
		}
		curMode := m.mode
		m.mode = modeNormal
		m.textInput.Blur()
		m.textInput.Reset()

		switch curMode {
		case modeAddSubtask:
			return m.createSubtaskCmd(m.subtaskParent, val)
		case modeNewTask:
			targetStatus := contracts.TaskStatusTodo
			if len(m.focusTasks) < maxDailyFocuses {
				targetStatus = contracts.TaskStatusFocus
			}
			return m.createTaskCmd(val, contracts.CtxTDAH, targetStatus)
		case modeAddRoutine:
			return m.createRoutineCmd(val)
		}
		return nil
	}
	m.textInput.Update(msg)
	return nil
}

// openFocusPicker abre o seletor modal de focos reiniciando cursores na etapa de candidatura (RF-TDAH-02).
func (m *Module) openFocusPicker() {
	m.mode = modeFocusPicker
	m.pickerStep = pickerStepCandidate
	m.pickerCursor = 0
	m.replaceCursor = 0
}

// focusCandidates concatena tarefas do backlog TODO e da Inbox elegíveis para promoção a Foco (RF-TDAH-02).
func (m *Module) focusCandidates() []contracts.Task {
	out := make([]contracts.Task, 0, len(m.todoTasks)+len(m.inboxTasks))
	out = append(out, m.todoTasks...)
	out = append(out, m.inboxTasks...)
	return out
}

// handleFocusPickerKey controla a promoção direta para Foco quando há vaga (< 3)
// ou a troca explícita em duas etapas quando os 3 focos já estão ocupados (RF-TDAH-02).
func (m *Module) handleFocusPickerKey(msg tea.KeyMsg) tea.Cmd {
	if msg.Type == tea.KeyEsc {
		if m.pickerStep == pickerStepReplace {
			m.pickerStep = pickerStepCandidate
			return nil
		}
		m.mode = modeNormal
		return nil
	}

	if m.pickerStep == pickerStepCandidate {
		cands := m.focusCandidates()
		switch msg.String() {
		case "up", "k":
			if m.pickerCursor > 0 {
				m.pickerCursor--
			}
		case "down", "j":
			if m.pickerCursor < len(cands)-1 {
				m.pickerCursor++
			}
		case "q":
			m.mode = modeNormal
			return nil
		case "n":
			m.mode = modeNewTask
			m.textInput.Reset()
			m.textInput.Focus()
		case "enter", " ", "space":
			if len(cands) == 0 {
				m.mode = modeNormal
				m.setStatus("Nenhuma tarefa em TODO/INBOX para promover.", false)
				return nil
			}
			if m.pickerCursor < 0 || m.pickerCursor >= len(cands) {
				return nil
			}
			cand := cands[m.pickerCursor]
			if len(m.focusTasks) < maxDailyFocuses {
				m.mode = modeNormal
				return m.promoteTaskToFocusCmd(cand)
			}
			m.selectedCandidate = cand
			m.pickerStep = pickerStepReplace
			m.replaceCursor = 0
		}
		return nil
	}

	// Etapa 2: escolhe qual dos 3 focos atuais será substituído e rebaixado para TODO.
	switch msg.String() {
	case "up", "k":
		if m.replaceCursor > 0 {
			m.replaceCursor--
		}
	case "down", "j":
		if m.replaceCursor < len(m.focusTasks)-1 {
			m.replaceCursor++
		}
	case "enter", " ", "space":
		if len(m.focusTasks) == 0 || m.replaceCursor < 0 || m.replaceCursor >= len(m.focusTasks) {
			return nil
		}
		toDemote := m.focusTasks[m.replaceCursor]
		cand := m.selectedCandidate
		m.mode = modeNormal
		return m.swapFocusCmd(toDemote, cand)
	}
	return nil
}

// openInboxTriage abre o modal de triagem dos itens capturados via Ctrl+Space (RF-TDAH-01).
func (m *Module) openInboxTriage() {
	m.mode = modeInboxTriage
	m.inboxCursor = 0
}

// handleInboxTriageKey processa triagem rápida da Inbox (f/Enter promove a Foco
// respeitando o limite de 3, t/b move para TODO, x/a arquiva) (RF-TDAH-01, RF-TDAH-02).
func (m *Module) handleInboxTriageKey(msg tea.KeyMsg) tea.Cmd {
	items := m.effectiveInboxTasks()
	switch msg.String() {
	case "esc", "q", "i":
		m.mode = modeNormal
		return nil
	case "up", "k":
		if m.inboxCursor > 0 {
			m.inboxCursor--
		}
		return nil
	case "down", "j":
		if m.inboxCursor < len(items)-1 {
			m.inboxCursor++
		}
		return nil
	case "f", "enter":
		if len(items) == 0 || m.inboxCursor < 0 || m.inboxCursor >= len(items) {
			return nil
		}
		if len(m.focusTasks) >= maxDailyFocuses {
			m.setStatus("Max 3 focos atingido! Use [t] Backlog ou [v] para trocar.", true)
			return nil
		}
		item := items[m.inboxCursor]
		return m.triageTaskCmd(item, contracts.TaskStatusFocus, "Promovida para Foco de hoje.")
	case "t", "b":
		if len(items) == 0 || m.inboxCursor < 0 || m.inboxCursor >= len(items) {
			return nil
		}
		item := items[m.inboxCursor]
		return m.triageTaskCmd(item, contracts.TaskStatusTodo, "Movida para Backlog TODO.")
	case "x", "a":
		if len(items) == 0 || m.inboxCursor < 0 || m.inboxCursor >= len(items) {
			return nil
		}
		item := items[m.inboxCursor]
		return m.triageTaskCmd(item, contracts.TaskStatusArchived, "Item da Inbox arquivado.")
	}
	return nil
}

// openRitual inicia o Ritual Guiado de Encerramento na etapa 1 (RF-TDAH-08).
func (m *Module) openRitual() {
	m.mode = modeRitual
	m.ritualStep = ritualStepReviewDone
	m.ritualCursor = 0
	m.ritualMessage = ""
}

// ritualTomorrowCandidates reúne focos atuais e tarefas TODO para seleção na etapa 3 do ritual (RF-TDAH-08).
func (m *Module) ritualTomorrowCandidates() []contracts.Task {
	out := make([]contracts.Task, 0, len(m.focusTasks)+len(m.todoTasks))
	out = append(out, m.focusTasks...)
	out = append(out, m.todoTasks...)
	return out
}

// handleRitualKey conduz as 3 etapas do Ritual de Encerramento: revisão de concluídas,
// triagem de Inbox e seleção dos 3 focos do dia seguinte (RF-TDAH-08, RNF-03).
func (m *Module) handleRitualKey(msg tea.KeyMsg) tea.Cmd {
	if msg.Type == tea.KeyEsc || msg.String() == "q" {
		m.mode = modeNormal
		return nil
	}

	switch m.ritualStep {
	case ritualStepReviewDone:
		switch msg.String() {
		case "up", "k":
			if m.ritualCursor > 0 {
				m.ritualCursor--
			}
		case "down", "j":
			if m.ritualCursor < len(m.doneTasks)-1 {
				m.ritualCursor++
			}
		case "enter", "n", "right":
			m.ritualStep = ritualStepTriageInbox
			m.ritualCursor = 0
			m.ritualMessage = ""
		}
		return nil

	case ritualStepTriageInbox:
		items := m.effectiveInboxTasks()
		switch msg.String() {
		case "up", "k":
			if m.ritualCursor > 0 {
				m.ritualCursor--
			}
		case "down", "j":
			if m.ritualCursor < len(items)-1 {
				m.ritualCursor++
			}
		case "t":
			if m.ritualCursor >= 0 && m.ritualCursor < len(items) {
				item := items[m.ritualCursor]
				m.ritualMessage = "Item movido para Backlog TODO."
				return m.triageTaskCmd(item, contracts.TaskStatusTodo, "")
			}
		case "f":
			if m.ritualCursor >= 0 && m.ritualCursor < len(items) {
				if len(m.focusTasks) >= maxDailyFocuses {
					m.ritualMessage = "Ja existem 3 focos. Mova para TODO [t] ou ajuste na etapa 3."
					return nil
				}
				item := items[m.ritualCursor]
				m.ritualMessage = "Item promovido a Foco."
				return m.triageTaskCmd(item, contracts.TaskStatusFocus, "")
			}
		case "x":
			if m.ritualCursor >= 0 && m.ritualCursor < len(items) {
				item := items[m.ritualCursor]
				m.ritualMessage = "Item arquivado sem penalidade."
				return m.triageTaskCmd(item, contracts.TaskStatusArchived, "")
			}
		case "left", "backspace":
			m.ritualStep = ritualStepReviewDone
			m.ritualCursor = 0
			m.ritualMessage = ""
		case "n", "right", "enter":
			m.ritualStep = ritualStepTomorrowFocus
			m.ritualCursor = 0
			m.ritualMessage = ""
		}
		return nil

	case ritualStepTomorrowFocus:
		cands := m.ritualTomorrowCandidates()
		switch msg.String() {
		case "up", "k":
			if m.ritualCursor > 0 {
				m.ritualCursor--
			}
		case "down", "j":
			if m.ritualCursor < len(cands)-1 {
				m.ritualCursor++
			}
		case " ", "space", "f":
			if m.ritualCursor >= 0 && m.ritualCursor < len(cands) {
				item := cands[m.ritualCursor]
				if item.Status == contracts.TaskStatusFocus {
					m.ritualMessage = "Foco movido para Backlog TODO."
					return m.triageTaskCmd(item, contracts.TaskStatusTodo, "")
				}
				if len(m.focusTasks) >= maxDailyFocuses {
					m.ritualMessage = "Limite de 3 focos atingido! Desmarque um foco antes."
					return nil
				}
				m.ritualMessage = "Definido como foco de amanha."
				return m.triageTaskCmd(item, contracts.TaskStatusFocus, "")
			}
		case "left", "backspace":
			m.ritualStep = ritualStepTriageInbox
			m.ritualCursor = 0
			m.ritualMessage = ""
		case "enter", "c":
			m.mode = modeNormal
			m.setStatus("Ritual de encerramento concluido! Focos prontos.", false)
			return nil
		}
		return nil
	}

	return nil
}

// --- Helpers da árvore de focos e seleção ---

// visibleFocusRows lineariza os até 3 focos ativos intercalados com seus micro-passos
// filhos para navegação contínua por setas/j/k (RF-TDAH-02, RF-TDAH-03).
func (m *Module) visibleFocusRows() []focusRow {
	limit := len(m.focusTasks)
	if limit > maxDailyFocuses {
		limit = maxDailyFocuses
	}
	var rows []focusRow
	for i := 0; i < limit; i++ {
		ft := m.focusTasks[i]
		rows = append(rows, focusRow{isSubtask: false, task: ft, parentID: ft.ID})
		subs := m.subtasksByPID[ft.ID]
		for _, sub := range subs {
			rows = append(rows, focusRow{isSubtask: true, task: sub, parentID: ft.ID})
		}
	}
	return rows
}

// selectedFocusRow retorna a linha (foco principal ou micro-passo) apontada por m.focusCursor.
func (m *Module) selectedFocusRow() (focusRow, bool) {
	rows := m.visibleFocusRows()
	if len(rows) == 0 {
		return focusRow{}, false
	}
	idx := m.focusCursor
	if idx < 0 {
		idx = 0
	}
	if idx >= len(rows) {
		idx = len(rows) - 1
	}
	return rows[idx], true
}

// selectedParentFocus retorna a tarefa-foco principal mesmo quando o cursor está sobre um sub-passo.
func (m *Module) selectedParentFocus() (contracts.Task, bool) {
	row, ok := m.selectedFocusRow()
	if !ok {
		return contracts.Task{}, false
	}
	if !row.isSubtask {
		return row.task, true
	}
	for _, ft := range m.focusTasks {
		if ft.ID == row.parentID {
			return ft, true
		}
	}
	return contracts.Task{}, false
}

// currentFocusTarget determina o alvo ativo do timer Pomodoro e do Modo Túnel,
// priorizando activeTimerID pendente, depois a linha selecionada e, por fim, o primeiro foco (RF-TDAH-04, RF-TDAH-05).
func (m *Module) currentFocusTarget() (id int64, title string, isSub bool, task contracts.Task, ok bool) {
	if m.activeTimerID != 0 {
		for _, r := range m.visibleFocusRows() {
			if r.task.ID == m.activeTimerID && r.task.Status != contracts.TaskStatusDone {
				return r.task.ID, r.task.Title, r.isSubtask, r.task, true
			}
		}
	}
	if row, has := m.selectedFocusRow(); has && row.task.Status != contracts.TaskStatusDone {
		return row.task.ID, row.task.Title, row.isSubtask, row.task, true
	}
	if len(m.focusTasks) > 0 {
		ft := m.focusTasks[0]
		return ft.ID, ft.Title, false, ft, true
	}
	return 0, "", false, contracts.Task{}, false
}

// concludeActiveFocus conclui o micro-passo ou foco atual durante o Modo Túnel,
// encerrando e publicando atualização do Pomodoro se estava vinculado a ele (RF-TDAH-05).
func (m *Module) concludeActiveFocus() tea.Cmd {
	_, _, isSub, task, ok := m.currentFocusTarget()
	if !ok {
		m.setStatus("Nenhum foco ativo para concluir.", true)
		return nil
	}
	if isSub {
		return m.toggleSubtaskCmd(task)
	}
	m.clearTimerIfTarget(task.ID)
	return m.completeTaskCmd(task)
}

// clearTimerIfTarget pausa e desvincula o cronômetro Pomodoro quando taskID deixa
// os focos ativos (conclusão, adiamento, arquivamento ou rebaixamento) (RF-TDAH-04).
func (m *Module) clearTimerIfTarget(taskID int64) {
	if taskID == 0 || m.activeTimerID != taskID {
		return
	}
	wasRunning := m.timerRunning
	m.timerRunning = false
	m.timerGen++
	m.lastTickAt = time.Time{}
	m.activeTimerID = 0
	m.activeTimerTitle = ""
	if wasRunning {
		m.publishPomodoro()
	} else {
		m.publishPomodoro()
	}
}

// --- Lógica do timer Pomodoro ---

// currentCycleMinutes retorna as durações de foco e pausa em minutos conforme o ciclo ativo (25/5 ou 50/10, RF-TDAH-04).
func (m *Module) currentCycleMinutes() (int, int) {
	if m.longCycle {
		if m.baseFocusMins == altFocusMinutes {
			return defaultFocusMinutes, defaultBreakMinutes
		}
		return altFocusMinutes, altBreakMinutes
	}
	return m.baseFocusMins, m.baseBreakMins
}

// currentPhaseTotalSecs devolve a duração total em segundos da fase atual (FOCUS ou BREAK).
func (m *Module) currentPhaseTotalSecs() int {
	focusM, breakM := m.currentCycleMinutes()
	if strings.EqualFold(m.timerPhase, "BREAK") {
		return breakM * 60
	}
	return focusM * 60
}

// toggleCycle alterna entre o ciclo padrão (ex.: 25/5 min) e o ciclo longo (50/10 min) (RF-TDAH-04).
func (m *Module) toggleCycle() {
	m.longCycle = !m.longCycle
	total := m.currentPhaseTotalSecs()
	m.totalSecs = total
	if !m.timerRunning {
		m.remainingSecs = total
	} else if m.remainingSecs > total {
		m.remainingSecs = total
	}
	fM, bM := m.currentCycleMinutes()
	m.setStatus(fmt.Sprintf("Ciclo Pomodoro: %d/%dm", fM, bM), false)
	m.publishPomodoro()
}

// toggleTimer inicia ou pausa o cronômetro Pomodoro incrementando timerGen para
// invalidar ticks antigos, publicando estado no EventBus e agendando scheduleTickCmd (RF-TDAH-04).
func (m *Module) toggleTimer() tea.Cmd {
	if m.timerRunning {
		m.timerRunning = false
		m.timerGen++
		m.lastTickAt = time.Time{}
		m.publishPomodoro()
		return nil
	}

	if id, title, _, _, ok := m.currentFocusTarget(); ok {
		m.activeTimerID = id
		m.activeTimerTitle = title
	} else if m.activeTimerTitle == "" {
		m.activeTimerTitle = "Sessao de Foco"
	}

	if m.totalSecs <= 0 {
		m.totalSecs = m.currentPhaseTotalSecs()
	}
	if m.remainingSecs <= 0 {
		m.remainingSecs = m.totalSecs
	}

	m.timerRunning = true
	m.timerGen++
	m.lastTickAt = m.nowFn()
	m.publishPomodoro()
	return m.scheduleTickCmd(m.timerGen)
}

// handlePomodoroTick decrementa o cronômetro com base no tempo decorrido desde
// lastTickAt (mínimo 1s por pulso) quando msg.gen coincide com timerGen; ao zerar,
// alterna FOCUS <-> BREAK, emite BEL (\a) em TerminalOut e publica EvtPomodoroUpdated (RF-TDAH-04).
func (m *Module) handlePomodoroTick(msg pomodoroTickMsg) tea.Cmd {
	if !m.timerRunning || msg.gen != m.timerGen {
		return nil
	}
	m.spinnerTick++
	now := msg.at
	if now.IsZero() {
		now = m.nowFn()
	}
	delta := 1
	if !m.lastTickAt.IsZero() {
		if elapsed := int(now.Sub(m.lastTickAt).Seconds()); elapsed > 1 {
			delta = elapsed
		}
	}
	m.lastTickAt = now
	m.remainingSecs -= delta
	if m.remainingSecs <= 0 {
		if strings.EqualFold(m.timerPhase, "BREAK") {
			m.timerPhase = "FOCUS"
		} else {
			m.timerPhase = "BREAK"
		}
		m.totalSecs = m.currentPhaseTotalSecs()
		m.remainingSecs = m.totalSecs
		m.publishPomodoro()
		m.setStatus(fmt.Sprintf("Ciclo concluido! Fase: %s", m.timerPhase), false)
		return tea.Batch(m.bellCmd(), m.scheduleTickCmd(m.timerGen))
	}

	m.publishPomodoro()
	return m.scheduleTickCmd(m.timerGen)
}

// scheduleTickCmd agenda um pulso pomodoroTickMsg após 1 segundo para a geração gen (RF-TDAH-04).
func (m *Module) scheduleTickCmd(gen int) tea.Cmd {
	return tea.Tick(time.Second, func(t time.Time) tea.Msg {
		return pomodoroTickMsg{gen: gen, at: t}
	})
}

// bellCmd emite o caractere de campainha padrão de terminal (\a - BEL) em terminalOut ao fim de um ciclo Pomodoro (RF-TDAH-04).
func (m *Module) bellCmd() tea.Cmd {
	out := m.terminalOut
	return func() tea.Msg {
		if out != nil {
			_, _ = io.WriteString(out, "\a")
		}
		return nil
	}
}

// publishPomodoro envia contracts.EvtPomodoroUpdated ao EventBus para atualizar o
// cabeçalho global e o Dashboard (RF-CORE-04, RF-TDAH-04).
func (m *Module) publishPomodoro() {
	if m.bus == nil {
		return
	}
	title := m.activeTimerTitle
	if title == "" {
		if _, t, _, _, ok := m.currentFocusTarget(); ok {
			title = t
		}
	}
	m.bus.Publish(contracts.DomainEvent{
		Topic:     contracts.EvtPomodoroUpdated,
		Source:    contracts.ModTDAH,
		Timestamp: m.nowFn(),
		Payload: contracts.PomodoroStatusPayload{
			Running:       m.timerRunning,
			ActiveTitle:   sanitizeRNF02(title),
			RemainingSecs: m.remainingSecs,
			TotalSecs:     m.totalSecs,
			Phase:         m.timerPhase,
		},
	})
}

// --- Comandos assíncronos para TaskStore / AIService / SearchRegistry ---

// todayStr retorna a data atual formatada em YYYY-MM-DD usando o relógio injetado no módulo.
func (m *Module) todayStr() string {
	return m.nowFn().Format("2006-01-02")
}

// resetAndLoadCmd agenda a recarga inicial executando o reset diário de rotinas (RF-TDAH-06).
func (m *Module) resetAndLoadCmd() tea.Cmd {
	return m.loadDataCmd(true)
}

// loadDataCmd carrega tarefas, subtarefas ativas e rotinas do dia de forma assíncrona a partir da TaskStore.
func (m *Module) loadDataCmd(resetDay bool) tea.Cmd {
	tasksStore := m.tasks
	today := m.todayStr()
	if m.lastRoutineDay != today {
		resetDay = true
	}
	return func() tea.Msg {
		if tasksStore == nil {
			return dataLoadedMsg{subtasks: make(map[int64][]contracts.Task), loadedDay: today}
		}
		var resetErr error
		if resetDay {
			resetErr = tasksStore.ResetRoutinesIfNewDay(today)
		}
		allTasks, loadErr := tasksStore.ListTasks(contracts.TaskFilter{IncludeDone: true})
		subtasks := make(map[int64][]contracts.Task)
		if loadErr == nil {
			for _, t := range allTasks {
				if t.ParentTaskID == nil && (t.Status == contracts.TaskStatusFocus || t.Status == contracts.TaskStatusTodo) {
					subs, err := tasksStore.ListSubtasks(t.ID)
					if err == nil && len(subs) > 0 {
						subtasks[t.ID] = subs
					}
				}
			}
		}
		routines, routineErr := tasksStore.ListRoutines(today)
		return dataLoadedMsg{
			tasks:      allTasks,
			subtasks:   subtasks,
			routines:   routines,
			loadedDay:  today,
			resetErr:   resetErr,
			loadErr:    loadErr,
			routineErr: routineErr,
		}
	}
}

// applyLoadedData aplica o snapshot carregado, particionando tarefas por status (RF-TDAH-01, RF-TDAH-02, RF-TDAH-06, RF-TDAH-07) e limitando focos a maxDailyFocuses.
func (m *Module) applyLoadedData(msg dataLoadedMsg) {
	if msg.resetErr != nil {
		m.setStatus(fmt.Sprintf("Aviso rotinas: %s", sanitizeRNF02(msg.resetErr.Error())), true)
	}
	if msg.loadErr != nil {
		m.setStatus(fmt.Sprintf("Erro ao carregar tarefas: %s", sanitizeRNF02(msg.loadErr.Error())), true)
		return
	}

	m.focusTasks = nil
	m.todoTasks = nil
	m.inboxTasks = nil
	m.doneTasks = nil
	m.zombieTasks = nil

	subsByPID := make(map[int64][]contracts.Task)
	seenSubIDs := make(map[int64]bool)

	for pid, subs := range msg.subtasks {
		for _, sub := range subs {
			if sub.ID == 0 || !seenSubIDs[sub.ID] {
				if sub.ID != 0 {
					seenSubIDs[sub.ID] = true
				}
				subsByPID[pid] = append(subsByPID[pid], sub)
			}
		}
	}

	for _, t := range msg.tasks {
		if t.ParentTaskID != nil {
			pid := *t.ParentTaskID
			if t.ID == 0 || !seenSubIDs[t.ID] {
				if t.ID != 0 {
					seenSubIDs[t.ID] = true
				}
				subsByPID[pid] = append(subsByPID[pid], t)
			}
			continue
		}

		if t.Status == contracts.TaskStatusArchived {
			continue
		}
		if t.Status == contracts.TaskStatusDone {
			m.doneTasks = append(m.doneTasks, t)
			continue
		}
		if t.Status == contracts.TaskStatusZombie || t.PostponeCount >= zombieThreshold {
			m.zombieTasks = append(m.zombieTasks, t)
			continue
		}

		switch t.Status {
		case contracts.TaskStatusFocus:
			m.focusTasks = append(m.focusTasks, t)
		case contracts.TaskStatusTodo, contracts.TaskStatusDoing:
			m.todoTasks = append(m.todoTasks, t)
		case contracts.TaskStatusInbox:
			m.inboxTasks = append(m.inboxTasks, t)
		}
	}

	for pid := range subsByPID {
		sort.SliceStable(subsByPID[pid], func(i, j int) bool {
			return subsByPID[pid][i].ID < subsByPID[pid][j].ID
		})
	}
	m.subtasksByPID = subsByPID

	sort.SliceStable(m.focusTasks, func(i, j int) bool {
		if m.focusTasks[i].Priority != m.focusTasks[j].Priority {
			return m.focusTasks[i].Priority > m.focusTasks[j].Priority
		}
		return m.focusTasks[i].ID < m.focusTasks[j].ID
	})
	if len(m.focusTasks) > maxDailyFocuses {
		// Move eventuais focos excedentes para todoTasks preservando o limite visual de 3 focos (RF-TDAH-02).
		surplus := append([]contracts.Task(nil), m.focusTasks[maxDailyFocuses:]...)
		m.todoTasks = append(surplus, m.todoTasks...)
		m.focusTasks = m.focusTasks[:maxDailyFocuses]
	}

	if msg.routineErr == nil {
		m.routines = append([]contracts.RoutineItem(nil), msg.routines...)
		sort.SliceStable(m.routines, func(i, j int) bool {
			if m.routines[i].SortOrder != m.routines[j].SortOrder {
				return m.routines[i].SortOrder < m.routines[j].SortOrder
			}
			return m.routines[i].ID < m.routines[j].ID
		})
		if msg.resetErr == nil && msg.loadedDay != "" {
			m.lastRoutineDay = msg.loadedDay
		}
	}

	// Remove do cache de captura rápida apenas os itens já presentes na recarga da TaskStore (RF-TDAH-01).
	if m.tasks != nil {
		loadedIDs := make(map[int64]bool, len(msg.tasks))
		for _, t := range msg.tasks {
			if t.ID != 0 {
				loadedIDs[t.ID] = true
			}
		}
		m.busMu.Lock()
		kept := m.pendingCaptures[:0]
		for _, pc := range m.pendingCaptures {
			if pc.TaskID != 0 && !loadedIDs[pc.TaskID] {
				kept = append(kept, pc)
			}
		}
		if len(kept) == 0 {
			m.pendingCaptures = nil
		} else {
			m.pendingCaptures = append([]contracts.QuickCapturePayload(nil), kept...)
		}
		m.busMu.Unlock()
	}

	if m.activeTimerID != 0 {
		stillActive := false
		for _, r := range m.visibleFocusRows() {
			if r.task.ID == m.activeTimerID && r.task.Status != contracts.TaskStatusDone {
				stillActive = true
				break
			}
		}
		if !stillActive {
			m.clearTimerIfTarget(m.activeTimerID)
		}
	}

	m.clampCursors()
}

// clampCursors ajusta todos os cursores das listas visíveis para impedir índices fora dos limites após recargas ou triagens.
func (m *Module) clampCursors() {
	rows := m.visibleFocusRows()
	if len(rows) == 0 {
		m.focusCursor = 0
	} else if m.focusCursor >= len(rows) {
		m.focusCursor = len(rows) - 1
	}

	if len(m.routines) == 0 {
		m.routineCursor = 0
	} else if m.routineCursor >= len(m.routines) {
		m.routineCursor = len(m.routines) - 1
	}

	if len(m.zombieTasks) == 0 {
		m.zombieCursor = 0
	} else if m.zombieCursor >= len(m.zombieTasks) {
		m.zombieCursor = len(m.zombieTasks) - 1
	}

	if len(m.inboxTasks) == 0 {
		m.inboxCursor = 0
	} else if m.inboxCursor >= len(m.inboxTasks) {
		m.inboxCursor = len(m.inboxTasks) - 1
	}

	cands := m.focusCandidates()
	if len(cands) == 0 {
		m.pickerCursor = 0
	} else if m.pickerCursor >= len(cands) {
		m.pickerCursor = len(cands) - 1
	}

	if len(m.focusTasks) == 0 {
		m.replaceCursor = 0
	} else if m.replaceCursor >= len(m.focusTasks) {
		m.replaceCursor = len(m.focusTasks) - 1
	}

	var ritualLen int
	switch m.ritualStep {
	case ritualStepReviewDone:
		ritualLen = len(m.doneTasks)
	case ritualStepTriageInbox:
		ritualLen = len(m.effectiveInboxTasks())
	case ritualStepTomorrowFocus:
		ritualLen = len(m.ritualTomorrowCandidates())
	}
	if ritualLen == 0 {
		m.ritualCursor = 0
	} else if m.ritualCursor >= ritualLen {
		m.ritualCursor = ritualLen - 1
	}
}

// toggleSubtaskCmd alterna o estado de conclusão de um micro-passo na TaskStore e atualiza o índice global de busca (RF-TDAH-03).
func (m *Module) toggleSubtaskCmd(sub contracts.Task) tea.Cmd {
	tasksStore := m.tasks
	searchReg := m.search
	return func() tea.Msg {
		if tasksStore == nil {
			return taskOpDoneMsg{}
		}
		if sub.Status == contracts.TaskStatusDone {
			sub.Status = contracts.TaskStatusTodo
		} else {
			sub.Status = contracts.TaskStatusDone
		}
		if err := tasksStore.UpdateTask(sub); err != nil {
			return taskOpDoneMsg{err: err}
		}
		upsertTaskSearch(searchReg, sub)
		return taskOpDoneMsg{status: "Micro-passo atualizado."}
	}
}

// completeTaskCmd conclui a tarefa na TaskStore e atualiza a entrada correspondente no SearchRegistry (RF-TDAH-02).
func (m *Module) completeTaskCmd(t contracts.Task) tea.Cmd {
	tasksStore := m.tasks
	searchReg := m.search
	return func() tea.Msg {
		if tasksStore == nil {
			return taskOpDoneMsg{}
		}
		t.Status = contracts.TaskStatusDone
		if err := tasksStore.UpdateTask(t); err != nil {
			return taskOpDoneMsg{err: err}
		}
		upsertTaskSearch(searchReg, t)
		return taskOpDoneMsg{status: fmt.Sprintf("Concluida: %s", sanitizeRNF02(t.Title))}
	}
}

// postponeTaskCmd incrementa o contador de adiamentos, transforma em Tarefa Zumbi ao atingir zombieThreshold ou retorna ao backlog TODO (RF-TDAH-07).
func (m *Module) postponeTaskCmd(t contracts.Task) tea.Cmd {
	tasksStore := m.tasks
	searchReg := m.search
	return func() tea.Msg {
		if tasksStore == nil {
			return taskOpDoneMsg{}
		}
		updated, err := tasksStore.IncrementPostpone(t.ID)
		if err != nil {
			return taskOpDoneMsg{err: err}
		}
		if updated.ID == 0 {
			updated = t
			updated.PostponeCount++
		}
		if updated.PostponeCount >= zombieThreshold {
			if updated.Status != contracts.TaskStatusZombie {
				updated.Status = contracts.TaskStatusZombie
				if err := tasksStore.UpdateTask(updated); err != nil {
					return taskOpDoneMsg{err: err}
				}
			}
			upsertTaskSearch(searchReg, updated)
			return taskOpDoneMsg{status: fmt.Sprintf("Adiada %dx: virou Tarefa Zumbi [!]", updated.PostponeCount)}
		}
		if updated.Status == contracts.TaskStatusFocus {
			updated.Status = contracts.TaskStatusTodo
			if err := tasksStore.UpdateTask(updated); err != nil {
				return taskOpDoneMsg{err: err}
			}
		}
		upsertTaskSearch(searchReg, updated)
		return taskOpDoneMsg{status: fmt.Sprintf("Adiada (%dx) para Backlog TODO.", updated.PostponeCount)}
	}
}

// createSubtaskCmd cria um micro-passo vinculado a uma tarefa pai na TaskStore e o indexa no SearchRegistry (RF-TDAH-03).
func (m *Module) createSubtaskCmd(parent contracts.Task, title string) tea.Cmd {
	tasksStore := m.tasks
	searchReg := m.search
	now := m.nowFn()
	ctx := parent.Context
	if ctx == "" {
		ctx = contracts.CtxTDAH
	}
	return func() tea.Msg {
		if tasksStore == nil {
			return taskOpDoneMsg{}
		}
		pid := parent.ID
		created, err := tasksStore.CreateTask(contracts.Task{
			Title:        sanitizeRNF02(title),
			Context:      ctx,
			Status:       contracts.TaskStatusTodo,
			Priority:     parent.Priority,
			ParentTaskID: &pid,
			CreatedAt:    now,
		})
		if err != nil {
			return taskOpDoneMsg{err: err}
		}
		upsertTaskSearch(searchReg, created)
		return taskOpDoneMsg{status: "Micro-passo adicionado."}
	}
}

// countActiveFocuses conta tarefas principais em FOCUS excluindo tarefas zumbis (PostponeCount >= 3) (RF-TDAH-02).
func countActiveFocuses(store contracts.TaskStore) (int, error) {
	all, err := store.ListTasks(contracts.TaskFilter{Status: contracts.TaskStatusFocus})
	if err != nil {
		return 0, err
	}
	count := 0
	for _, item := range all {
		if item.ParentTaskID == nil && item.Status == contracts.TaskStatusFocus && item.PostponeCount < zombieThreshold {
			count++
		}
	}
	return count, nil
}

// createTaskCmd cria uma nova tarefa de foco ou backlog TODO na TaskStore com prioridade inicial e indexação global (RF-TDAH-02).
func (m *Module) createTaskCmd(title, ctx, status string) tea.Cmd {
	tasksStore := m.tasks
	searchReg := m.search
	now := m.nowFn()
	if ctx == "" {
		ctx = contracts.CtxTDAH
	}
	return func() tea.Msg {
		if tasksStore == nil {
			return taskOpDoneMsg{}
		}
		targetStatus := status
		if targetStatus == contracts.TaskStatusFocus {
			if cnt, err := countActiveFocuses(tasksStore); err == nil && cnt >= maxDailyFocuses {
				targetStatus = contracts.TaskStatusTodo
			}
		}
		created, err := tasksStore.CreateTask(contracts.Task{
			Title:     sanitizeRNF02(title),
			Context:   ctx,
			Status:    targetStatus,
			Priority:  1,
			CreatedAt: now,
		})
		if err != nil {
			return taskOpDoneMsg{err: err}
		}
		upsertTaskSearch(searchReg, created)
		if targetStatus == contracts.TaskStatusFocus {
			return taskOpDoneMsg{status: "Foco criado e adicionado."}
		}
		return taskOpDoneMsg{status: "Tarefa criada no backlog TODO."}
	}
}

// promoteTaskToFocusCmd promove uma tarefa para o status Focus validando na TaskStore o teto diário de maxDailyFocuses (RF-TDAH-02).
func (m *Module) promoteTaskToFocusCmd(t contracts.Task) tea.Cmd {
	tasksStore := m.tasks
	searchReg := m.search
	return func() tea.Msg {
		if tasksStore == nil {
			return taskOpDoneMsg{}
		}
		// Revalida a contagem na TaskStore para garantir o limite estrito de até 3 focos não zumbis.
		if focusCount, err := countActiveFocuses(tasksStore); err == nil && focusCount >= maxDailyFocuses {
			return taskOpDoneMsg{err: fmt.Errorf("limite maximo de %d focos atingido", maxDailyFocuses)}
		}
		t.Status = contracts.TaskStatusFocus
		if err := tasksStore.UpdateTask(t); err != nil {
			return taskOpDoneMsg{err: err}
		}
		upsertTaskSearch(searchReg, t)
		return taskOpDoneMsg{status: fmt.Sprintf("Promovida para Foco: %s", sanitizeRNF02(t.Title))}
	}
}

// swapFocusCmd rebaixa um foco ativo para TODO e promove a tarefa escolhida para Focus ajustando sua prioridade acima dos demais focos (RF-TDAH-02).
func (m *Module) swapFocusCmd(demote, promote contracts.Task) tea.Cmd {
	tasksStore := m.tasks
	searchReg := m.search
	return func() tea.Msg {
		if tasksStore == nil {
			return taskOpDoneMsg{}
		}
		maxPrio := demote.Priority
		if all, err := tasksStore.ListTasks(contracts.TaskFilter{Status: contracts.TaskStatusFocus}); err == nil {
			for _, item := range all {
				if item.Priority > maxPrio {
					maxPrio = item.Priority
				}
			}
		}
		if promote.Priority <= maxPrio {
			promote.Priority = maxPrio + 1
		}
		demote.Status = contracts.TaskStatusTodo
		if err := tasksStore.UpdateTask(demote); err != nil {
			return taskOpDoneMsg{err: err}
		}
		promote.Status = contracts.TaskStatusFocus
		if err := tasksStore.UpdateTask(promote); err != nil {
			return taskOpDoneMsg{err: err}
		}
		upsertTaskSearch(searchReg, demote)
		upsertTaskSearch(searchReg, promote)
		return taskOpDoneMsg{status: fmt.Sprintf("Foco trocado: %s", sanitizeRNF02(promote.Title))}
	}
}

// triageTaskCmd recarrega a tarefa mais recente na TaskStore, valida o teto de 3 focos e
// aplica o novo status removendo-a do índice de busca se arquivada (RF-TDAH-01, RF-TDAH-02, RF-TDAH-07).
func (m *Module) triageTaskCmd(t contracts.Task, newStatus, msg string) tea.Cmd {
	tasksStore := m.tasks
	searchReg := m.search
	return func() tea.Msg {
		if tasksStore == nil {
			return taskOpDoneMsg{}
		}
		cur := t
		if cur.ID > 0 {
			if fresh, err := tasksStore.GetTask(cur.ID); err == nil {
				cur = fresh
			}
		}
		if newStatus == contracts.TaskStatusFocus && cur.Status != contracts.TaskStatusFocus {
			if focusCount, err := countActiveFocuses(tasksStore); err == nil && focusCount >= maxDailyFocuses {
				return taskOpDoneMsg{err: fmt.Errorf("limite maximo de %d focos atingido", maxDailyFocuses)}
			}
		}
		cur.Status = newStatus
		if err := tasksStore.UpdateTask(cur); err != nil {
			return taskOpDoneMsg{err: err}
		}
		if newStatus == contracts.TaskStatusArchived {
			if searchReg != nil {
				_ = searchReg.Delete(fmt.Sprintf("task:%d", cur.ID))
			}
		} else {
			upsertTaskSearch(searchReg, cur)
		}
		return taskOpDoneMsg{status: msg}
	}
}

// archiveTaskCmd arquiva uma tarefa delegando para triageTaskCmd com TaskStatusArchived (RF-TDAH-01, RF-TDAH-07).
func (m *Module) archiveTaskCmd(t contracts.Task, msg string) tea.Cmd {
	return m.triageTaskCmd(t, contracts.TaskStatusArchived, msg)
}

// toggleRoutineCmd alterna o estado concluído de um item da rotina diária na data corrente (RF-TDAH-06).
func (m *Module) toggleRoutineCmd(item contracts.RoutineItem) tea.Cmd {
	tasksStore := m.tasks
	today := m.todayStr()
	return func() tea.Msg {
		if tasksStore == nil {
			return taskOpDoneMsg{}
		}
		if err := tasksStore.ToggleRoutine(item.ID, today); err != nil {
			return taskOpDoneMsg{err: err}
		}
		return taskOpDoneMsg{}
	}
}

// createRoutineCmd cadastra uma nova rotina recorrente diária na TaskStore para a data corrente (RF-TDAH-06).
func (m *Module) createRoutineCmd(title string) tea.Cmd {
	tasksStore := m.tasks
	today := m.todayStr()
	return func() tea.Msg {
		if tasksStore == nil {
			return taskOpDoneMsg{}
		}
		if _, err := tasksStore.CreateRoutine(sanitizeRNF02(title), today); err != nil {
			return taskOpDoneMsg{err: err}
		}
		return taskOpDoneMsg{status: "Rotina diaria adicionada."}
	}
}

// breakdownTaskCmd decompõe uma tarefa em 3 micro-passos concretos via IA degradável ou fallback local, persiste as subtarefas e opcionalmente reativa uma Tarefa Zumbi (RF-TDAH-03, RF-TDAH-07, RNF-06).
func (m *Module) breakdownTaskCmd(task contracts.Task, reactivate bool) tea.Cmd {
	aiSvc := m.ai
	tasksStore := m.tasks
	searchReg := m.search
	now := m.nowFn()
	return func() tea.Msg {
		steps, usedAI := generateMicroSteps(aiSvc, task)

		ctx := task.Context
		if ctx == "" {
			ctx = contracts.CtxTDAH
		}

		var created []contracts.Task
		pid := task.ID
		for i, step := range steps {
			sub := contracts.Task{
				Title:        step,
				Context:      ctx,
				Status:       contracts.TaskStatusTodo,
				Priority:     task.Priority,
				ParentTaskID: &pid,
				CreatedAt:    now.Add(time.Duration(i) * time.Millisecond),
			}
			if tasksStore != nil {
				saved, err := tasksStore.CreateTask(sub)
				if err != nil {
					return breakdownDoneMsg{parentID: pid, err: err}
				}
				upsertTaskSearch(searchReg, saved)
				created = append(created, saved)
			} else {
				sub.ID = -(now.UnixNano() + int64(i) + 1)
				created = append(created, sub)
			}
		}

		if reactivate && tasksStore != nil {
			targetStatus := contracts.TaskStatusTodo
			if focusCount, err := countActiveFocuses(tasksStore); err == nil && focusCount < maxDailyFocuses {
				targetStatus = contracts.TaskStatusFocus
			}
			task.Status = targetStatus
			task.PostponeCount = 0
			if err := tasksStore.UpdateTask(task); err != nil {
				return breakdownDoneMsg{parentID: pid, err: err}
			}
			upsertTaskSearch(searchReg, task)
		}

		return breakdownDoneMsg{
			parentID:    pid,
			steps:       steps,
			created:     created,
			usedAI:      usedAI,
			reactivated: reactivate,
		}
	}
}

// generateMicroSteps consulta a AIService (timeout de 5s) para quebrar a tarefa em 3 micro-passos e realiza degradação graciosa para localMicroSteps se a IA estiver indisponível ou incompleta (RF-TDAH-03, RNF-06).
func generateMicroSteps(aiSvc contracts.AIService, task contracts.Task) ([]string, bool) {
	if aiSvc != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if aiSvc.IsAvailable(ctx) {
			model := ""
			if models, err := aiSvc.ListModels(ctx); err == nil && len(models) > 0 {
				model = models[0]
			}
			resp, err := aiSvc.Generate(ctx, contracts.AIRequest{
				CallerModule: contracts.ModTDAH,
				Model:        model,
				SystemPrompt: "Voce e um assistente para TDAH. Quebre a tarefa em exatamente 3 micro-passos curtos, concretos e acionaveis, um por linha, sem texto extra e em ASCII simples.",
				UserPrompt:   fmt.Sprintf("Tarefa: %s\nDescricao: %s", sanitizeRNF02(task.Title), sanitizeRNF02(task.Description)),
			})
			if err == nil {
				parsed := parseAISteps(resp)
				if len(parsed) >= 3 {
					return parsed[:3], true
				}
				if len(parsed) > 0 {
					fallback := localMicroSteps(task.Title)
					for len(parsed) < 3 {
						parsed = append(parsed, fallback[len(parsed)])
					}
					return parsed[:3], true
				}
			}
		}
	}

	return localMicroSteps(task.Title), false
}

// parseAISteps extrai até 3 micro-passos limpos e sanitizados segundo RNF-02 a partir da saída textual bruta do modelo de IA (RF-TDAH-03).
func parseAISteps(raw string) []string {
	raw = strings.ReplaceAll(raw, "\r\n", "\n")
	lines := strings.Split(raw, "\n")
	var steps []string
	for _, line := range lines {
		s := strings.TrimSpace(line)
		if s == "" {
			continue
		}
		// Remove prefixos comuns de marcador ou numeração: "1.", "1)", "-", "*", "[ ]".
		s = strings.TrimPrefix(s, "[ ]")
		s = strings.TrimSpace(s)
		if len(s) >= 2 && (s[0] == '-' || s[0] == '*') && s[1] == ' ' {
			s = strings.TrimSpace(s[2:])
		} else if len(s) >= 2 && s[0] >= '1' && s[0] <= '9' && (s[1] == '.' || s[1] == ')') {
			s = strings.TrimSpace(s[2:])
		}
		s = sanitizeRNF02(strings.TrimSpace(s))
		if s != "" {
			steps = append(steps, s)
		}
		if len(steps) == 3 {
			break
		}
	}
	return steps
}

// localMicroSteps gera deterministicamente 3 micro-passos acionáveis de fallback local quando a IA estiver offline ou desabilitada (RF-TDAH-03, RNF-06).
func localMicroSteps(taskTitle string) []string {
	clean := strings.TrimSpace(sanitizeRNF02(taskTitle))
	if clean == "" {
		clean = "tarefa selecionada"
	}
	if runes := []rune(clean); len(runes) > 36 {
		clean = strings.TrimSpace(string(runes[:33])) + "..."
	}
	return []string{
		fmt.Sprintf("Definir meta de 2 min para: %s", clean),
		fmt.Sprintf("Executar bloco inicial (10 min): %s", clean),
		fmt.Sprintf("Revisar progresso e fechar: %s", clean),
	}
}

// upsertTaskSearch indexa ou atualiza a tarefa no SearchRegistry para busca global unificada.
func upsertTaskSearch(reg contracts.SearchRegistry, t contracts.Task) {
	if reg == nil || t.ID == 0 {
		return
	}
	ctx := t.Context
	if ctx == "" {
		ctx = contracts.CtxTDAH
	}
	_ = reg.Upsert(contracts.SearchItem{
		ID:         fmt.Sprintf("task:%d", t.ID),
		Module:     contracts.ModTDAH,
		EntityType: "task",
		Title:      sanitizeRNF02(t.Title),
		Snippet:    fmt.Sprintf("[%s] %s (%s)", sanitizeRNF02(ctx), sanitizeRNF02(t.Title), sanitizeRNF02(t.Status)),
	})
}

// setStatus registra uma mensagem informativa ou de erro na barra de status do módulo aplicando sanitização RNF-02.
func (m *Module) setStatus(msg string, isErr bool) {
	m.statusMsg = sanitizeRNF02(msg)
	m.statusIsErr = isErr
}

// consumePendingReload consome e limpa atomicamente a flag de recarga pendente sinalizada via EventBus.
func (m *Module) consumePendingReload() bool {
	m.busMu.Lock()
	dirty := m.pendingReload
	m.pendingReload = false
	m.busMu.Unlock()
	return dirty
}

// snapshotEnergy lê de forma thread-safe o último payload de energia recebido do módulo de saúde/psicologia (RF-PSI-05).
func (m *Module) snapshotEnergy() (contracts.HealthEnergyPayload, bool) {
	m.busMu.RLock()
	defer m.busMu.RUnlock()
	return m.energyPayload, m.hasEnergy
}

// snapshotPendingCaptures retorna uma cópia thread-safe das capturas rápidas em memória recebidas via EventBus (RF-TDAH-01).
func (m *Module) snapshotPendingCaptures() []contracts.QuickCapturePayload {
	m.busMu.RLock()
	defer m.busMu.RUnlock()
	if len(m.pendingCaptures) == 0 {
		return nil
	}
	out := make([]contracts.QuickCapturePayload, len(m.pendingCaptures))
	copy(out, m.pendingCaptures)
	return out
}

// effectiveInboxTasks mescla as tarefas Inbox da TaskStore com o buffer em memória de capturas rápidas (Ctrl+Space), evitando duplicatas por ID (RF-TDAH-01).
func (m *Module) effectiveInboxTasks() []contracts.Task {
	pending := m.snapshotPendingCaptures()
	if len(pending) == 0 {
		return m.inboxTasks
	}
	seenIDs := make(map[int64]bool, len(m.inboxTasks))
	out := make([]contracts.Task, 0, len(m.inboxTasks)+len(pending))
	for _, t := range m.inboxTasks {
		if t.ID != 0 {
			seenIDs[t.ID] = true
		}
		out = append(out, t)
	}
	for _, p := range pending {
		if p.TaskID != 0 && seenIDs[p.TaskID] {
			continue
		}
		out = append(out, contracts.Task{
			ID:      p.TaskID,
			Title:   p.Title,
			Context: p.Context,
			Status:  contracts.TaskStatusInbox,
		})
	}
	return out
}
