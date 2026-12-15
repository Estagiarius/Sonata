package dashboard

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"tui-workspace/internal/contracts"
	"tui-workspace/internal/ui"
)

// Garantia em tempo de compilação de que Module implementa contracts.WorkspaceModule.
var _ contracts.WorkspaceModule = (*Module)(nil)

// Índices dos quadrantes da grade 2x2 e limites operacionais do Dashboard (RF-CORE-05, RF-CAL-04, RNF-05).
const (
	// quadAgenda identifica o quadrante superior esquerdo (AGENDA DE HOJE).
	quadAgenda = 0
	// quadFocus identifica o quadrante superior direito (FOCO ATUAL TDAH).
	quadFocus = 1
	// quadInbox identifica o quadrante inferior esquerdo (INBOX RAPIDA).
	quadInbox = 2
	// quadHealth identifica o quadrante inferior direito (SAUDE & SISTEMA).
	quadHealth = 3
	// quadCount representa o total de quadrantes navegáveis por Tab/Shift+Tab.
	quadCount = 4

	// dailyWorkloadLimitHours define o teto diário padrão de horas alocadas antes de alertar sobrecarga (RF-CAL-04).
	dailyWorkloadLimitHours = 8.0
	// aiCheckTimeout limita a sondagem assíncrona de disponibilidade do Ollama para não degradar a UI (RNF-05, RNF-06).
	aiCheckTimeout = 1500 * time.Millisecond
)

// Config agrupa as dependências e parâmetros opcionais injetados no módulo Dashboard (RF-CORE-05).
type Config struct {
	// Styles define a paleta e os estilos compartilhados da TUI (fallback para ui.NewStyles(false) se nil).
	Styles *ui.Styles
	// Bus permite assinar eventos reativos e publicar solicitações de navegação (RF-CORE-04).
	Bus contracts.EventBus
	// Tasks fornece tarefas em foco e itens da caixa de entrada rápida (RF-TDAH-01, RF-TDAH-02).
	Tasks contracts.TaskStore
	// Calendar fornece os compromissos exibidos na agenda diária (RF-CAL-04).
	Calendar contracts.CalendarStore
	// Health fornece logs recentes de sono e energia para o cartão de saúde (RF-PSI-05).
	Health contracts.PersonalHealthStore
	// Vault informa o estado atual do Cofre Clínico sem expor dados sensíveis (RF-PSI-01).
	Vault contracts.ClinicalVault
	// AI consulta disponibilidade e modelo ativo do Ollama local com degradação graciosa (RNF-06).
	AI contracts.AIService
	// RootPath define o ponto de montagem avaliado via syscall.Statfs (padrão "/").
	RootPath string
}

// Module implementa o módulo Dashboard (Alt+1) satisfazendo contracts.WorkspaceModule.
// Mantém estado de navegação em memória (RF-CORE-01), cache assíncrono alimentado por
// tea.Cmd (RNF-05) e canal coalescido para reagir a eventos do EventBus (RF-CORE-04)
// sem acoplamento direto com outros pacotes de internal/modules/*.
type Module struct {
	styles   *ui.Styles
	bus      contracts.EventBus
	tasks    contracts.TaskStore
	calendar contracts.CalendarStore
	health   contracts.PersonalHealthStore
	vault    contracts.ClinicalVault
	ai       contracts.AIService
	rootPath string
	nowFn    func() time.Time

	width        int
	height       int
	activeQuad   int
	agendaCursor int
	inboxCursor  int

	// Estado de domínio em cache (atualizado assincronamente via tea.Cmd).
	agenda      []contracts.CalendarEvent
	focusTask   *contracts.Task
	nextStep    string
	inboxTasks  []contracts.Task
	healthLogs  []contracts.HealthPersonalLog
	diskPercent float64
	diskOK      bool
	vaultStatus contracts.VaultStatus
	aiOnline    bool
	aiModel     string

	pomodoro    contracts.PomodoroStatusPayload
	hasPomodoro bool

	// dataSeq e aiSeq isolam sequências de carregamento de dados e sondagem de IA (RNF-05).
	dataSeq       uint64
	aiSeq         uint64
	lastDataSeq   uint64
	lastAISeq     uint64
	mu            sync.Mutex
	listenerArmed bool
	eventSignal   chan struct{}
	pendingPomo   *contracts.PomodoroStatusPayload
	pendingReload bool
	pendingLock   bool
}

// dashboardDataMsg transporta o snapshot assíncrono de agenda, foco, inbox, saúde, disco e cofre (RNF-05).
type dashboardDataMsg struct {
	seq         uint64
	agenda      []contracts.CalendarEvent
	focusTask   *contracts.Task
	nextStep    string
	inboxTasks  []contracts.Task
	healthLogs  []contracts.HealthPersonalLog
	diskPercent float64
	diskOK      bool
	vaultStatus contracts.VaultStatus
}

// aiStatusMsg transporta o resultado assíncrono da sondagem ao AIService (Ollama) para degradação graciosa (RNF-06).
type aiStatusMsg struct {
	seq    uint64
	online bool
	model  string
}

// busEventMsg entrega ao loop TEA eventos coalescidos recebidos do EventBus em background (RF-CORE-04).
type busEventMsg struct {
	hasPomodoro bool
	pomodoro    contracts.PomodoroStatusPayload
	reload      bool
	vaultLocked bool
}

// New constrói um Module de Dashboard com padrões seguros (RNF-06) e assina
// os tópicos relevantes do EventBus quando fornecido (RF-CORE-04).
func New(cfg Config) *Module {
	styles := cfg.Styles
	if styles == nil {
		styles = ui.NewStyles(nil)
	}
	rootPath := strings.TrimSpace(cfg.RootPath)
	if rootPath == "" {
		rootPath = "/"
	}

	m := &Module{
		styles:      styles,
		bus:         cfg.Bus,
		tasks:       cfg.Tasks,
		calendar:    cfg.Calendar,
		health:      cfg.Health,
		vault:       cfg.Vault,
		ai:          cfg.AI,
		rootPath:    rootPath,
		nowFn:       time.Now,
		vaultStatus: contracts.VaultDiskMissing,
		eventSignal: make(chan struct{}, 1),
	}

	if m.bus != nil {
		m.subscribeBusEvents()
	}

	return m
}

// subscribeBusEvents registra handlers thread-safe no EventBus para sincronizar
// inbox, agenda, saúde, cofre clínico e cronômetro Pomodoro sem bloquear quem publica (RF-CORE-04).
func (m *Module) subscribeBusEvents() {
	reloadHandler := func(ev contracts.DomainEvent) {
		m.mu.Lock()
		m.pendingReload = true
		if ev.Topic == contracts.EvtVaultLocked {
			m.pendingLock = true
		}
		m.mu.Unlock()
		m.signalBus()
	}

	m.bus.Subscribe(contracts.EvtQuickCaptureCreated, reloadHandler)
	m.bus.Subscribe(contracts.EvtTaskScheduled, reloadHandler)
	m.bus.Subscribe(contracts.EvtHealthEnergyLogged, reloadHandler)
	m.bus.Subscribe(contracts.EvtVaultLocked, reloadHandler)

	m.bus.Subscribe(contracts.EvtPomodoroUpdated, func(ev contracts.DomainEvent) {
		payload, ok := ev.Payload.(contracts.PomodoroStatusPayload)
		if !ok {
			if ptr, okPtr := ev.Payload.(*contracts.PomodoroStatusPayload); okPtr && ptr != nil {
				payload = *ptr
				ok = true
			}
		}
		if !ok {
			return
		}
		m.mu.Lock()
		pCopy := payload
		m.pendingPomo = &pCopy
		m.mu.Unlock()
		m.signalBus()
	})
}

// signalBus envia um sinal não bloqueante em eventSignal para despertar o listener TEA do EventBus.
func (m *Module) signalBus() {
	select {
	case m.eventSignal <- struct{}{}:
	default:
	}
}

// ID retorna o identificador único do módulo Dashboard (contracts.ModDashboard).
func (m *Module) ID() contracts.ModuleID {
	return contracts.ModDashboard
}

// Title retorna o título exibido no cabeçalho global em ASCII compatível com RNF-02.
func (m *Module) Title() string {
	return "INICIO"
}

// ContextColorToken retorna o token de cor semântica do Dashboard ("ctx_tdah").
func (m *Module) ContextColorToken() string {
	return "ctx_tdah"
}

// Init inicializa o ciclo TEA disparando em paralelo a carga de dados, a checagem do Ollama
// e o listener assíncrono do EventBus (RNF-05).
func (m *Module) Init() tea.Cmd {
	cmds := []tea.Cmd{
		m.nextLoadDataCmd(),
		m.nextCheckAICmd(),
	}
	if busCmd := m.armBusListenerCmd(); busCmd != nil {
		cmds = append(cmds, busCmd)
	}
	return tea.Batch(cmds...)
}

// OnFocus drena pendências acumuladas do EventBus e agenda recarga assíncrona ao focar a aba (RF-CORE-01, RNF-05).
func (m *Module) OnFocus() tea.Cmd {
	m.drainPendingEvents(false)
	return tea.Batch(
		m.nextLoadDataCmd(),
		m.nextCheckAICmd(),
	)
}

// OnBlur preserva todo o estado de cursores e quadrante ativo ao sair da aba (RF-CORE-01).
func (m *Module) OnBlur() tea.Cmd {
	return nil
}

// ContextualHints retorna os atalhos principais do rodapé dinâmico conforme o quadrante focado (RNF-02, RNF-03).
func (m *Module) ContextualHints() []contracts.KeyHint {
	switch m.activeQuad {
	case quadAgenda:
		return []contracts.KeyHint{
			{Key: "Tab", Desc: "Painel"},
			{Key: "j/k", Desc: "Item"},
			{Key: "Enter", Desc: "Calendario"},
			{Key: "r", Desc: "Atualizar"},
			{Key: "?", Desc: "Ajuda"},
		}
	case quadFocus:
		return []contracts.KeyHint{
			{Key: "Tab", Desc: "Painel"},
			{Key: "Space", Desc: "Timer"},
			{Key: "Enter", Desc: "Abrir TDAH"},
			{Key: "r", Desc: "Atualizar"},
			{Key: "?", Desc: "Ajuda"},
		}
	case quadInbox:
		return []contracts.KeyHint{
			{Key: "Tab", Desc: "Painel"},
			{Key: "j/k", Desc: "Item"},
			{Key: "Enter", Desc: "Triar"},
			{Key: "r", Desc: "Atualizar"},
			{Key: "?", Desc: "Ajuda"},
		}
	default:
		return []contracts.KeyHint{
			{Key: "Tab", Desc: "Painel"},
			{Key: "Enter", Desc: "Saude/PSI"},
			{Key: "r", Desc: "Atualizar"},
			{Key: "Ctrl+Space", Desc: "Captura"},
			{Key: "?", Desc: "Ajuda"},
		}
	}
}

// Update processa mensagens do Bubble Tea (redimensionamento SIGWINCH, resultados assíncronos
// de dados/IA, eventos do EventBus e teclado), descartando respostas antigas via dataSeq/aiSeq (RNF-04, RNF-05).
func (m *Module) Update(msg tea.Msg) (contracts.WorkspaceModule, tea.Cmd) {
	var cmds []tea.Cmd

	drainedPomo, needReload := m.drainPendingEvents(true)
	if needReload {
		cmds = append(cmds, m.nextLoadDataCmd(), m.nextCheckAICmd())
	}

	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height

	case dashboardDataMsg:
		// Exige correspondência exata com dataSeq para que respostas antigas nunca revertam EvtVaultLocked.
		if msg.seq == m.dataSeq && msg.seq >= m.lastDataSeq {
			m.lastDataSeq = msg.seq
			m.agenda = msg.agenda
			m.focusTask = msg.focusTask
			m.nextStep = msg.nextStep
			m.inboxTasks = msg.inboxTasks
			m.healthLogs = msg.healthLogs
			m.diskPercent = msg.diskPercent
			m.diskOK = msg.diskOK
			m.vaultStatus = msg.vaultStatus
			m.clampCursors()
		}

	case aiStatusMsg:
		if msg.seq == m.aiSeq && msg.seq >= m.lastAISeq {
			m.lastAISeq = msg.seq
			m.aiOnline = msg.online
			m.aiModel = msg.model
		}

	case busEventMsg:
		if msg.hasPomodoro && !drainedPomo {
			m.pomodoro = msg.pomodoro
			m.hasPomodoro = true
		}
		if msg.vaultLocked {
			m.vaultStatus = contracts.VaultLocked
			m.dataSeq++
			m.lastDataSeq = m.dataSeq
		}
		if msg.reload && !needReload {
			cmds = append(cmds, m.nextLoadDataCmd(), m.nextCheckAICmd())
		}
		if busCmd := m.armBusListenerCmd(); busCmd != nil {
			cmds = append(cmds, busCmd)
		}

	case tea.KeyMsg:
		if cmd := m.handleKey(msg); cmd != nil {
			cmds = append(cmds, cmd)
		}
	}

	if len(cmds) == 0 {
		return m, nil
	}
	if len(cmds) == 1 {
		return m, cmds[0]
	}
	return m, tea.Batch(cmds...)
}

// drainPendingEvents transfere sob mutex os eventos acumulados do EventBus para o estado do módulo,
// informando se houve atualização de Pomodoro e se um recarregamento assíncrono deve ser agendado (RF-CORE-04, RNF-05).
func (m *Module) drainPendingEvents(triggerReload bool) (bool, bool) {
	m.mu.Lock()
	pomo := m.pendingPomo
	m.pendingPomo = nil
	reload := m.pendingReload
	m.pendingReload = false
	vaultLocked := m.pendingLock
	m.pendingLock = false
	m.mu.Unlock()

	updatedPomo := false
	if pomo != nil {
		m.pomodoro = *pomo
		m.hasPomodoro = true
		updatedPomo = true
	}
	if vaultLocked {
		m.vaultStatus = contracts.VaultLocked
		// Avança dataSeq imediatamente para invalidar cargas anteriores que ainda estavam em voo.
		m.dataSeq++
		m.lastDataSeq = m.dataSeq
	}
	return updatedPomo, triggerReload && reload
}

// handleKey processa a navegação 100% por teclado entre quadrantes e itens (RNF-03):
// Tab/Shift+Tab alternam painéis, j/k/setas movem o cursor, Space controla o timer, Enter navega e r recarrega.
func (m *Module) handleKey(msg tea.KeyMsg) tea.Cmd {
	switch {
	case msg.Type == tea.KeyTab || msg.String() == "tab":
		m.activeQuad = (m.activeQuad + 1) % quadCount
		return nil

	case msg.Type == tea.KeyShiftTab || msg.String() == "shift+tab":
		m.activeQuad = (m.activeQuad - 1 + quadCount) % quadCount
		return nil

	case msg.Type == tea.KeyDown || msg.String() == "j":
		m.moveCursor(1)
		return nil

	case msg.Type == tea.KeyUp || msg.String() == "k":
		m.moveCursor(-1)
		return nil

	case msg.Type == tea.KeySpace || msg.String() == " ":
		if m.activeQuad == quadFocus {
			entityID := ""
			if m.focusTask != nil && m.focusTask.ID > 0 {
				entityID = fmt.Sprintf("%d", m.focusTask.ID)
			}
			m.publishNavigate(contracts.NavigateModulePayload{
				Target:    contracts.ModTDAH,
				SubAction: "toggle_timer",
				EntityID:  entityID,
			})
		}
		return nil

	case msg.Type == tea.KeyEnter || msg.String() == "enter":
		m.handleEnter()
		return nil

	case msg.String() == "r":
		return tea.Batch(m.nextLoadDataCmd(), m.nextCheckAICmd())
	}
	return nil
}

// moveCursor desloca o cursor vertical do quadrante ativo (Agenda ou Inbox) respeitando limites (RNF-03).
func (m *Module) moveCursor(delta int) {
	switch m.activeQuad {
	case quadAgenda:
		if len(m.agenda) == 0 {
			m.agendaCursor = 0
			return
		}
		m.agendaCursor += delta
		if m.agendaCursor < 0 {
			m.agendaCursor = 0
		} else if m.agendaCursor >= len(m.agenda) {
			m.agendaCursor = len(m.agenda) - 1
		}
	case quadInbox:
		if len(m.inboxTasks) == 0 {
			m.inboxCursor = 0
			return
		}
		m.inboxCursor += delta
		if m.inboxCursor < 0 {
			m.inboxCursor = 0
		} else if m.inboxCursor >= len(m.inboxTasks) {
			m.inboxCursor = len(m.inboxTasks) - 1
		}
	}
}

// clampCursors garante que agendaCursor e inboxCursor permaneçam válidos após recargas assíncronas.
func (m *Module) clampCursors() {
	if len(m.agenda) == 0 {
		m.agendaCursor = 0
	} else if m.agendaCursor >= len(m.agenda) {
		m.agendaCursor = len(m.agenda) - 1
	} else if m.agendaCursor < 0 {
		m.agendaCursor = 0
	}

	if len(m.inboxTasks) == 0 {
		m.inboxCursor = 0
	} else if m.inboxCursor >= len(m.inboxTasks) {
		m.inboxCursor = len(m.inboxTasks) - 1
	} else if m.inboxCursor < 0 {
		m.inboxCursor = 0
	}
}

// handleEnter emite solicitação de troca de aba contextual via EventBus conforme o quadrante focado,
// preservando isolamento estrito entre módulos (RF-CORE-04, RF-CORE-05).
func (m *Module) handleEnter() {
	switch m.activeQuad {
	case quadAgenda:
		entityID := ""
		if m.agendaCursor >= 0 && m.agendaCursor < len(m.agenda) && m.agenda[m.agendaCursor].ID > 0 {
			entityID = fmt.Sprintf("%d", m.agenda[m.agendaCursor].ID)
		}
		m.publishNavigate(contracts.NavigateModulePayload{
			Target:    contracts.ModCalendar,
			SubAction: "select_event",
			EntityID:  entityID,
		})

	case quadFocus:
		entityID := ""
		if m.focusTask != nil && m.focusTask.ID > 0 {
			entityID = fmt.Sprintf("%d", m.focusTask.ID)
		}
		m.publishNavigate(contracts.NavigateModulePayload{
			Target:   contracts.ModTDAH,
			EntityID: entityID,
		})

	case quadInbox:
		entityID := ""
		if m.inboxCursor >= 0 && m.inboxCursor < len(m.inboxTasks) && m.inboxTasks[m.inboxCursor].ID > 0 {
			entityID = fmt.Sprintf("%d", m.inboxTasks[m.inboxCursor].ID)
		}
		m.publishNavigate(contracts.NavigateModulePayload{
			Target:    contracts.ModTDAH,
			SubAction: "triage",
			EntityID:  entityID,
		})

	case quadHealth:
		m.publishNavigate(contracts.NavigateModulePayload{
			Target: contracts.ModHealthPsi,
		})
	}
}

// publishNavigate publica contracts.EvtNavigateModule no EventBus quando disponível (RF-CORE-04).
func (m *Module) publishNavigate(payload contracts.NavigateModulePayload) {
	if m.bus == nil {
		return
	}
	now := time.Now()
	if m.nowFn != nil {
		now = m.nowFn()
	}
	m.bus.Publish(contracts.DomainEvent{
		Topic:     contracts.EvtNavigateModule,
		Source:    contracts.ModDashboard,
		Timestamp: now,
		Payload:   payload,
	})
}

// nextLoadDataCmd cria um tea.Cmd assíncrono que coleta agenda do dia, tarefa em foco,
// inbox, logs recentes de saúde, status do cofre clínico e uso de disco via syscall.Statfs,
// com degradação graciosa para dependências nulas ou com erro (RF-CORE-05, RNF-05, RNF-06).
func (m *Module) nextLoadDataCmd() tea.Cmd {
	m.dataSeq++
	seq := m.dataSeq

	tasks := m.tasks
	calendar := m.calendar
	health := m.health
	vault := m.vault
	rootPath := m.rootPath
	nowFn := m.nowFn

	return func() tea.Msg {
		now := time.Now()
		if nowFn != nil {
			now = nowFn()
		}
		loc := now.Location()
		if loc == nil {
			loc = time.Local
		}

		res := dashboardDataMsg{
			seq:         seq,
			vaultStatus: contracts.VaultDiskMissing,
		}

		if calendar != nil {
			dayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
			dayEnd := dayStart.AddDate(0, 0, 1)
			if evs, err := calendar.ListEventsBetween(dayStart, dayEnd); err == nil && len(evs) > 0 {
				sorted := make([]contracts.CalendarEvent, len(evs))
				copy(sorted, evs)
				sort.SliceStable(sorted, func(i, j int) bool {
					return sorted[i].StartTime.Before(sorted[j].StartTime)
				})
				res.agenda = sorted
			}
		}

		if tasks != nil {
			if focusList, err := tasks.ListTasks(contracts.TaskFilter{Status: contracts.TaskStatusFocus}); err == nil {
				for _, t := range focusList {
					if t.Status != "" && !strings.EqualFold(t.Status, contracts.TaskStatusFocus) {
						continue
					}
					tCopy := t
					res.focusTask = &tCopy
					res.nextStep = resolveNextStep(tasks, tCopy)
					break
				}
			}

			if inboxList, err := tasks.ListTasks(contracts.TaskFilter{Status: contracts.TaskStatusInbox}); err == nil {
				for _, t := range inboxList {
					if t.Status != "" && !strings.EqualFold(t.Status, contracts.TaskStatusInbox) {
						continue
					}
					res.inboxTasks = append(res.inboxTasks, t)
				}
			}
		}

		if health != nil {
			if logs, err := health.ListRecentHealthLogs(7); err == nil && len(logs) > 0 {
				sorted := make([]contracts.HealthPersonalLog, len(logs))
				copy(sorted, logs)
				allDated := true
				for _, l := range sorted {
					if strings.TrimSpace(l.Date) == "" {
						allDated = false
						break
					}
				}
				if allDated {
					sort.SliceStable(sorted, func(i, j int) bool {
						return sorted[i].Date < sorted[j].Date
					})
				}
				if len(sorted) > 7 {
					sorted = sorted[len(sorted)-7:]
				}
				res.healthLogs = sorted
			}
		}

		if vault != nil {
			res.vaultStatus = vault.Status()
		}

		var st syscall.Statfs_t
		if err := syscall.Statfs(rootPath, &st); err == nil && st.Blocks > 0 {
			var used uint64
			if st.Blocks > st.Bfree {
				used = st.Blocks - st.Bfree
			}
			res.diskPercent = float64(used) / float64(st.Blocks) * 100.0
			res.diskOK = true
		}

		return res
	}
}

// resolveNextStep determina o próximo micro-passo acionável da tarefa em foco a partir da
// primeira subtarefa pendente ou, na ausência dela, da primeira linha da descrição (RF-TDAH-03).
func resolveNextStep(tasks contracts.TaskStore, focusTask contracts.Task) string {
	if tasks != nil && focusTask.ID > 0 {
		if subs, err := tasks.ListSubtasks(focusTask.ID); err == nil {
			for _, sub := range subs {
				if strings.EqualFold(sub.Status, contracts.TaskStatusDone) || strings.EqualFold(sub.Status, contracts.TaskStatusArchived) {
					continue
				}
				if title := strings.TrimSpace(sub.Title); title != "" {
					return title
				}
			}
		}
	}
	for _, line := range strings.Split(strings.ReplaceAll(focusTask.Description, "\r\n", "\n"), "\n") {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

// nextCheckAICmd consulta assincronamente se o Ollama local está online e qual modelo
// está disponível, usando timeout curto para degradar graciosamente quando offline (RNF-05, RNF-06).
func (m *Module) nextCheckAICmd() tea.Cmd {
	m.aiSeq++
	seq := m.aiSeq
	ai := m.ai

	return func() tea.Msg {
		if ai == nil {
			return aiStatusMsg{seq: seq, online: false}
		}
		ctx, cancel := context.WithTimeout(context.Background(), aiCheckTimeout)
		defer cancel()

		online := ai.IsAvailable(ctx)
		model := ""
		if online {
			if models, err := ai.ListModels(ctx); err == nil && len(models) > 0 {
				model = strings.TrimSpace(models[0])
			}
		}
		return aiStatusMsg{
			seq:    seq,
			online: online,
			model:  model,
		}
	}
}

// armBusListenerCmd arma uma única goroutine TEA aguardando eventSignal e emitindo
// um sinal busEventMsg{} ao receber notificações do EventBus, deixando a drenagem
// atômica para drainPendingEvents no loop principal e evitando sobrescrita por snapshots antigos (RF-CORE-04, RNF-05).
func (m *Module) armBusListenerCmd() tea.Cmd {
	if m.bus == nil {
		return nil
	}
	m.mu.Lock()
	if m.listenerArmed {
		m.mu.Unlock()
		return nil
	}
	m.listenerArmed = true
	sig := m.eventSignal
	m.mu.Unlock()

	return func() tea.Msg {
		<-sig

		m.mu.Lock()
		m.listenerArmed = false
		m.mu.Unlock()

		return busEventMsg{}
	}
}
