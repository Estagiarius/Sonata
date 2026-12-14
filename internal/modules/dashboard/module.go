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

var _ contracts.WorkspaceModule = (*Module)(nil)

const (
	quadAgenda = 0
	quadFocus  = 1
	quadInbox  = 2
	quadHealth = 3
	quadCount  = 4

	dailyWorkloadLimitHours = 8.0
	aiCheckTimeout          = 1500 * time.Millisecond
)

// Config configures the Dashboard module dependencies.
type Config struct {
	Styles   *ui.Styles
	Bus      contracts.EventBus
	Tasks    contracts.TaskStore
	Calendar contracts.CalendarStore
	Health   contracts.PersonalHealthStore
	Vault    contracts.ClinicalVault
	AI       contracts.AIService
	RootPath string
}

// Module implements the Alt+1 Dashboard (Home) workspace module.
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

	// Cached domain state (updated asynchronously via tea.Cmd)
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

	loadSeq       uint64
	lastDataSeq   uint64
	lastAISeq     uint64
	mu            sync.Mutex
	listenerArmed bool
	eventSignal   chan struct{}
	pendingPomo   *contracts.PomodoroStatusPayload
	pendingReload bool
	pendingLock   bool
}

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

type aiStatusMsg struct {
	seq    uint64
	online bool
	model  string
}

type busEventMsg struct {
	hasPomodoro bool
	pomodoro    contracts.PomodoroStatusPayload
	reload      bool
	vaultLocked bool
}

// New constructs a Dashboard Module with safe defaults and EventBus subscriptions.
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

func (m *Module) signalBus() {
	select {
	case m.eventSignal <- struct{}{}:
	default:
	}
}

// ID implements contracts.WorkspaceModule.
func (m *Module) ID() contracts.ModuleID {
	return contracts.ModDashboard
}

// Title implements contracts.WorkspaceModule.
func (m *Module) Title() string {
	return "INICIO"
}

// ContextColorToken implements contracts.WorkspaceModule.
func (m *Module) ContextColorToken() string {
	return "ctx_tdah"
}

// Init implements contracts.WorkspaceModule.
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

// OnFocus implements contracts.WorkspaceModule.
func (m *Module) OnFocus() tea.Cmd {
	m.drainPendingEvents(false)
	return tea.Batch(
		m.nextLoadDataCmd(),
		m.nextCheckAICmd(),
	)
}

// OnBlur implements contracts.WorkspaceModule.
func (m *Module) OnBlur() tea.Cmd {
	return nil
}

// ContextualHints implements contracts.WorkspaceModule.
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

// Update implements contracts.WorkspaceModule.
func (m *Module) Update(msg tea.Msg) (contracts.WorkspaceModule, tea.Cmd) {
	var cmds []tea.Cmd

	if m.drainPendingEvents(true) {
		cmds = append(cmds, m.nextLoadDataCmd(), m.nextCheckAICmd())
	}

	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height

	case dashboardDataMsg:
		if msg.seq >= m.lastDataSeq {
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
		if msg.seq >= m.lastAISeq {
			m.lastAISeq = msg.seq
			m.aiOnline = msg.online
			m.aiModel = msg.model
		}

	case busEventMsg:
		if msg.hasPomodoro {
			m.pomodoro = msg.pomodoro
			m.hasPomodoro = true
		}
		if msg.vaultLocked {
			m.vaultStatus = contracts.VaultLocked
		}
		if msg.reload {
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

func (m *Module) drainPendingEvents(triggerReload bool) bool {
	m.mu.Lock()
	pomo := m.pendingPomo
	m.pendingPomo = nil
	reload := m.pendingReload
	m.pendingReload = false
	vaultLocked := m.pendingLock
	m.pendingLock = false
	m.mu.Unlock()

	if pomo != nil {
		m.pomodoro = *pomo
		m.hasPomodoro = true
	}
	if vaultLocked {
		m.vaultStatus = contracts.VaultLocked
	}
	return triggerReload && reload
}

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

func (m *Module) nextLoadDataCmd() tea.Cmd {
	m.loadSeq++
	seq := m.loadSeq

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

		res := dashboardDataMsg{
			seq:         seq,
			vaultStatus: contracts.VaultDiskMissing,
		}

		if calendar != nil {
			dayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
			dayEnd := dayStart.Add(24*time.Hour - time.Nanosecond)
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

func (m *Module) nextCheckAICmd() tea.Cmd {
	m.loadSeq++
	seq := m.loadSeq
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
		pomo := m.pendingPomo
		m.pendingPomo = nil
		reload := m.pendingReload
		m.pendingReload = false
		vaultLocked := m.pendingLock
		m.pendingLock = false
		m.mu.Unlock()

		var msg busEventMsg
		if pomo != nil {
			msg.hasPomodoro = true
			msg.pomodoro = *pomo
		}
		msg.reload = reload
		msg.vaultLocked = vaultLocked
		return msg
	}
}
