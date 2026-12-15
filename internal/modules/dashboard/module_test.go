package dashboard

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"tui-workspace/internal/contracts"
	"tui-workspace/internal/ui"
)

// --- Mocks thread-safe para isolamento dos testes unitários do Dashboard ---

// mockBus simula contracts.EventBus em memória com suporte concorrente para testes de publicação e assinatura (RF-CORE-04).
type mockBus struct {
	mu        sync.RWMutex
	handlers  map[contracts.EventTopic][]contracts.EventHandler
	published []contracts.DomainEvent
}

// newMockBus cria um barramento de eventos em memória pronto para uso nos testes.
func newMockBus() *mockBus {
	return &mockBus{
		handlers: make(map[contracts.EventTopic][]contracts.EventHandler),
	}
}

// Subscribe registra um handler para topic sob proteção de mutex.
func (b *mockBus) Subscribe(topic contracts.EventTopic, handler contracts.EventHandler) {
	if handler == nil {
		return
	}
	b.mu.Lock()
	b.handlers[topic] = append(b.handlers[topic], handler)
	b.mu.Unlock()
}

// Publish armazena o evento publicado e invoca os handlers assinados sem manter lock.
func (b *mockBus) Publish(ev contracts.DomainEvent) {
	if ev.Timestamp.IsZero() {
		ev.Timestamp = time.Now()
	}
	b.mu.Lock()
	b.published = append(b.published, ev)
	registered := make([]contracts.EventHandler, len(b.handlers[ev.Topic]))
	copy(registered, b.handlers[ev.Topic])
	b.mu.Unlock()

	for _, h := range registered {
		h(ev)
	}
}

// Published retorna uma cópia segura dos eventos publicados no barramento.
func (b *mockBus) Published() []contracts.DomainEvent {
	b.mu.RLock()
	defer b.mu.RUnlock()
	out := make([]contracts.DomainEvent, len(b.published))
	copy(out, b.published)
	return out
}

// mockTaskStore simula contracts.TaskStore em memória para validar foco, inbox e subtarefas.
type mockTaskStore struct {
	mu       sync.Mutex
	tasks    []contracts.Task
	subtasks map[int64][]contracts.Task
	err      error
}

// CreateTask implementa contracts.TaskStore no mock retornando a tarefa sem persistência extra.
func (s *mockTaskStore) CreateTask(t contracts.Task) (contracts.Task, error) { return t, nil }

// UpdateTask implementa contracts.TaskStore no mock como operação no-op.
func (s *mockTaskStore) UpdateTask(t contracts.Task) error { return nil }

// GetTask implementa contracts.TaskStore no mock retornando estrutura vazia.
func (s *mockTaskStore) GetTask(id int64) (contracts.Task, error) { return contracts.Task{}, nil }

// DeleteTask implementa contracts.TaskStore no mock como operação no-op.
func (s *mockTaskStore) DeleteTask(id int64) error { return nil }

// IncrementPostpone implementa contracts.TaskStore no mock retornando tarefa vazia.
func (s *mockTaskStore) IncrementPostpone(id int64) (contracts.Task, error) {
	return contracts.Task{}, nil
}

// ListRoutines implementa contracts.TaskStore no mock retornando lista vazia.
func (s *mockTaskStore) ListRoutines(today string) ([]contracts.RoutineItem, error) {
	return nil, nil
}

// ToggleRoutine implementa contracts.TaskStore no mock como operação no-op.
func (s *mockTaskStore) ToggleRoutine(id int64, today string) error { return nil }

// ResetRoutinesIfNewDay implementa contracts.TaskStore no mock como operação no-op.
func (s *mockTaskStore) ResetRoutinesIfNewDay(today string) error { return nil }

// CreateRoutine implementa contracts.TaskStore no mock retornando rotina vazia.
func (s *mockTaskStore) CreateRoutine(title string, today string) (contracts.RoutineItem, error) {
	return contracts.RoutineItem{}, nil
}

// ListTasks filtra as tarefas configuradas por Status ou devolve err simulado (RNF-06).
func (s *mockTaskStore) ListTasks(filter contracts.TaskFilter) ([]contracts.Task, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return nil, s.err
	}
	var out []contracts.Task
	for _, t := range s.tasks {
		if filter.Status != "" && t.Status != filter.Status {
			continue
		}
		out = append(out, t)
	}
	return out, nil
}

// ListSubtasks devolve uma cópia das subtarefas associadas a parentID ou erro simulado.
func (s *mockTaskStore) ListSubtasks(parentID int64) ([]contracts.Task, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return nil, s.err
	}
	subs := s.subtasks[parentID]
	out := make([]contracts.Task, len(subs))
	copy(out, subs)
	return out, nil
}

// mockCalendarStore simula contracts.CalendarStore em memória para testes da agenda diária.
type mockCalendarStore struct {
	mu     sync.Mutex
	events []contracts.CalendarEvent
	err    error
}

// CreateEvent implementa contracts.CalendarStore no mock retornando ev.
func (c *mockCalendarStore) CreateEvent(ev contracts.CalendarEvent) (contracts.CalendarEvent, error) {
	return ev, nil
}

// UpdateEvent implementa contracts.CalendarStore no mock como operação no-op.
func (c *mockCalendarStore) UpdateEvent(ev contracts.CalendarEvent) error { return nil }

// DeleteEvent implementa contracts.CalendarStore no mock como operação no-op.
func (c *mockCalendarStore) DeleteEvent(id int64) error { return nil }

// FindByICSUID implementa contracts.CalendarStore no mock retornando nil.
func (c *mockCalendarStore) FindByICSUID(uid string) (*contracts.CalendarEvent, error) {
	return nil, nil
}

// ListEventsBetween devolve cópia segura dos eventos ou erro simulado para testar degradação.
func (c *mockCalendarStore) ListEventsBetween(start, end time.Time) ([]contracts.CalendarEvent, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.err != nil {
		return nil, c.err
	}
	out := make([]contracts.CalendarEvent, len(c.events))
	copy(out, c.events)
	return out, nil
}

// mockHealthStore simula contracts.PersonalHealthStore para testes de sparkline de sono e energia.
type mockHealthStore struct {
	mu   sync.Mutex
	logs []contracts.HealthPersonalLog
	err  error
}

// UpsertHealthLog implementa contracts.PersonalHealthStore no mock retornando log.
func (h *mockHealthStore) UpsertHealthLog(log contracts.HealthPersonalLog) (contracts.HealthPersonalLog, error) {
	return log, nil
}

// GetHealthLogByDate implementa contracts.PersonalHealthStore no mock retornando nil.
func (h *mockHealthStore) GetHealthLogByDate(date string) (*contracts.HealthPersonalLog, error) {
	return nil, nil
}

// ListRecentHealthLogs devolve cópia dos registros recentes de saúde pessoal ou erro simulado.
func (h *mockHealthStore) ListRecentHealthLogs(limit int) ([]contracts.HealthPersonalLog, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.err != nil {
		return nil, h.err
	}
	out := make([]contracts.HealthPersonalLog, len(h.logs))
	copy(out, h.logs)
	return out, nil
}

// mockVault simula contracts.ClinicalVault para testar exibição segura de estado trancado/aberto (RF-PSI-01).
type mockVault struct {
	mu     sync.Mutex
	status contracts.VaultStatus
}

// Status retorna o estado atual protegido por mutex.
func (v *mockVault) Status() contracts.VaultStatus {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.status
}

// SetStatus altera o estado do cofre simulado durante os testes.
func (v *mockVault) SetStatus(st contracts.VaultStatus) {
	v.mu.Lock()
	v.status = st
	v.mu.Unlock()
}

// MountPoint retorna o caminho padrão do ponto de montagem clínico.
func (v *mockVault) MountPoint() string { return "/mnt/cofre_clinico" }

// DeviceStatus retorna o rótulo fixo do dispositivo nos testes.
func (v *mockVault) DeviceStatus() string { return "MOUNTED" }

// RemainingLockSeconds retorna tempo restante simulado de auto-lock.
func (v *mockVault) RemainingLockSeconds() int { return 300 }

// Unlock implementa contracts.ClinicalVault no mock sem erro.
func (v *mockVault) Unlock(passphrase string) error { return nil }

// Lock atualiza o estado simulado para VaultLocked.
func (v *mockVault) Lock() { v.SetStatus(contracts.VaultLocked) }

// TouchActivity implementa contracts.ClinicalVault no mock como no-op.
func (v *mockVault) TouchActivity() {}

// ListPatients implementa contracts.ClinicalVault no mock retornando nil.
func (v *mockVault) ListPatients() ([]contracts.Patient, error) { return nil, nil }

// CreatePatient implementa contracts.ClinicalVault no mock retornando paciente vazio.
func (v *mockVault) CreatePatient(codeAlias, status string) (contracts.Patient, error) {
	return contracts.Patient{}, nil
}

// ListSessions implementa contracts.ClinicalVault no mock retornando nil.
func (v *mockVault) ListSessions(patientID int64) ([]contracts.ClinicalSession, error) {
	return nil, nil
}

// SaveSession implementa contracts.ClinicalVault no mock retornando sessão vazia.
func (v *mockVault) SaveSession(s contracts.ClinicalSession) (contracts.ClinicalSession, error) {
	return contracts.ClinicalSession{}, nil
}

// mockAIService simula contracts.AIService para testar status online/offline do Ollama (RNF-06).
type mockAIService struct {
	mu        sync.Mutex
	available bool
	models    []string
}

// IsAvailable informa se o serviço simulado está ativo.
func (a *mockAIService) IsAvailable(ctx context.Context) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.available
}

// ListModels devolve cópia da lista de modelos disponíveis simulados.
func (a *mockAIService) ListModels(ctx context.Context) ([]string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make([]string, len(a.models))
	copy(out, a.models)
	return out, nil
}

// Generate implementa contracts.AIService no mock retornando string vazia.
func (a *mockAIService) Generate(ctx context.Context, req contracts.AIRequest) (string, error) {
	return "", nil
}

// Embed implementa contracts.AIService no mock retornando nil.
func (a *mockAIService) Embed(ctx context.Context, caller contracts.ModuleID, text string) ([]float32, error) {
	return nil, nil
}

// --- Helpers de teste ---

// newTestStyles cria estilos Lipgloss em modo TrueColor ou ANSI 16 (RNF-01) restaurando o perfil ao final do teste.
func newTestStyles(t *testing.T, ansi16 bool) *ui.Styles {
	t.Helper()
	prev := lipgloss.ColorProfile()
	t.Cleanup(func() {
		lipgloss.SetColorProfile(prev)
	})
	if ansi16 {
		t.Setenv("TERM", "linux")
		t.Setenv("COLORTERM", "")
	} else {
		t.Setenv("TERM", "xterm-256color")
		t.Setenv("COLORTERM", "truecolor")
	}
	theme, err := ui.LoadTheme(t.TempDir())
	if err != nil {
		t.Fatalf("LoadTheme error: %v", err)
	}
	theme.ConfigureLipgloss()
	return ui.NewStyles(theme)
}

// execNonBlockingCmd executa recursivamente comandos TEA síncronos/batches alimentando m.Update.
func execNonBlockingCmd(t *testing.T, m *Module, cmd tea.Cmd) {
	t.Helper()
	if cmd == nil {
		return
	}
	msg := cmd()
	if msg == nil {
		return
	}
	if batch, ok := msg.(tea.BatchMsg); ok {
		for _, sub := range batch {
			execNonBlockingCmd(t, m, sub)
		}
		return
	}
	_, next := m.Update(msg)
	execNonBlockingCmd(t, m, next)
}

// assertExactDimensions verifica se a saída renderizada possui exatamente wantHeight linhas com largura wantWidth (RNF-04).
func assertExactDimensions(t *testing.T, rendered string, wantWidth, wantHeight int) {
	t.Helper()
	lines := strings.Split(rendered, "\n")
	if len(lines) != wantHeight {
		t.Fatalf("line count = %d, want %d\nrendered:\n%s", len(lines), wantHeight, rendered)
	}
	for i, line := range lines {
		if w := lipgloss.Width(line); w != wantWidth {
			t.Fatalf("line %d visual width = %d, want %d\nline: %q", i, w, wantWidth, line)
		}
	}
}

// assertRNF02 valida que rendered contém apenas caracteres permitidos pela RNF-02.
func assertRNF02(t *testing.T, rendered string) {
	t.Helper()
	if err := ui.ValidateRNF02(rendered); err != nil {
		t.Fatalf("RNF-02 validation failed: %v\nrendered:\n%s", err, rendered)
	}
}

// fixedNow fixa a data/hora determinística usada pelos testes de agenda e saúde.
func fixedNow() time.Time {
	return time.Date(2026, 12, 14, 14, 0, 0, 0, time.UTC)
}

// sampleConfig monta uma Config completa com mocks populados para os cenários do Dashboard.
func sampleConfig(t *testing.T) (Config, *mockBus, *mockTaskStore, *mockCalendarStore, *mockHealthStore, *mockVault, *mockAIService) {
	t.Helper()
	day := fixedNow()
	bus := newMockBus()
	tasks := &mockTaskStore{
		tasks: []contracts.Task{
			{
				ID:          1,
				Title:       "Refatorar parser SQLite",
				Description: "Fallback description step",
				Context:     contracts.CtxDEV,
				Status:      contracts.TaskStatusFocus,
			},
			{ID: 2, Title: "Corrigir prova Turma B", Context: contracts.CtxDOC, Status: contracts.TaskStatusInbox},
			{ID: 3, Title: "Comprar filtro de cafe", Context: contracts.CtxPESSOAL, Status: contracts.TaskStatusInbox},
			{ID: 4, Title: "Ler man page do sqlite3", Context: contracts.CtxDEV, Status: contracts.TaskStatusInbox},
		},
		subtasks: map[int64][]contracts.Task{
			1: {
				{ID: 11, Title: "Criar schema inicial", Status: contracts.TaskStatusDone},
				{ID: 12, Title: "Testar migration v2", Status: contracts.TaskStatusTodo},
			},
		},
	}
	cal := &mockCalendarStore{
		events: []contracts.CalendarEvent{
			{
				ID:        102,
				Title:     "Aula: Estrut. de Dados",
				Context:   contracts.CtxDOC,
				StartTime: time.Date(day.Year(), day.Month(), day.Day(), 14, 0, 0, 0, day.Location()),
				EndTime:   time.Date(day.Year(), day.Month(), day.Day(), 16, 0, 0, 0, day.Location()),
			},
			{
				ID:        100,
				Title:     "Atendimento - Pct. A",
				Context:   contracts.CtxPSI,
				StartTime: time.Date(day.Year(), day.Month(), day.Day(), 9, 0, 0, 0, day.Location()),
				EndTime:   time.Date(day.Year(), day.Month(), day.Day(), 10, 30, 0, 0, day.Location()),
			},
			{
				ID:                 101,
				Title:              "Margem de transicao",
				Context:            "",
				IsTransitionBuffer: true,
				StartTime:          time.Date(day.Year(), day.Month(), day.Day(), 10, 30, 0, 0, day.Location()),
				EndTime:            time.Date(day.Year(), day.Month(), day.Day(), 10, 45, 0, 0, day.Location()),
			},
			{
				ID:        103,
				Title:     "Revisar PR #14",
				Context:   contracts.CtxDEV,
				StartTime: time.Date(day.Year(), day.Month(), day.Day(), 19, 0, 0, 0, day.Location()),
				EndTime:   time.Date(day.Year(), day.Month(), day.Day(), 22, 0, 0, 0, day.Location()),
			},
		},
	}
	health := &mockHealthStore{
		logs: []contracts.HealthPersonalLog{
			{Date: "2026-12-14", SleepHours: 7.5, EnergyLevel: 4},
			{Date: "2026-12-08", SleepHours: 6.0, EnergyLevel: 3},
			{Date: "2026-12-09", SleepHours: 7.0, EnergyLevel: 4},
			{Date: "2026-12-10", SleepHours: 5.5, EnergyLevel: 2},
			{Date: "2026-12-11", SleepHours: 6.5, EnergyLevel: 3},
			{Date: "2026-12-12", SleepHours: 8.0, EnergyLevel: 5},
			{Date: "2026-12-13", SleepHours: 8.5, EnergyLevel: 5},
		},
	}
	vault := &mockVault{status: contracts.VaultLocked}
	ai := &mockAIService{available: true, models: []string{"llama3:8b"}}

	cfg := Config{
		Styles:   newTestStyles(t, false),
		Bus:      bus,
		Tasks:    tasks,
		Calendar: cal,
		Health:   health,
		Vault:    vault,
		AI:       ai,
		RootPath: t.TempDir(),
	}
	return cfg, bus, tasks, cal, health, vault, ai
}

// --- Testes ---

// TestModuleIdentityAndHints valida a identidade do módulo Dashboard, o token de cor
// e as dicas contextuais para todos os quadrantes conforme RNF-02.
func TestModuleIdentityAndHints(t *testing.T) {
	cfg, _, _, _, _, _, _ := sampleConfig(t)
	m := New(cfg)

	if m.ID() != contracts.ModDashboard {
		t.Fatalf("ID() = %q, want %q", m.ID(), contracts.ModDashboard)
	}
	if m.Title() != "INICIO" {
		t.Fatalf("Title() = %q, want INICIO", m.Title())
	}
	if m.ContextColorToken() != "ctx_tdah" {
		t.Fatalf("ContextColorToken() = %q, want ctx_tdah", m.ContextColorToken())
	}

	for q := 0; q < quadCount; q++ {
		hints := m.ContextualHints()
		if len(hints) < 4 || len(hints) > 5 {
			t.Fatalf("quadrant %d ContextualHints len = %d, want 4..5", q, len(hints))
		}
		for _, h := range hints {
			if strings.TrimSpace(h.Key) == "" || strings.TrimSpace(h.Desc) == "" {
				t.Fatalf("quadrant %d has empty hint: %+v", q, h)
			}
			assertRNF02(t, h.Key+" "+h.Desc)
		}
		m.Update(tea.KeyMsg{Type: tea.KeyTab})
	}
}

// TestOnFocusAndContentRendering verifica o carregamento assíncrono em OnFocus, a grade 2x2
// em 100x30, o alerta de sobrecarga > 8.0h [!], os badges de cofre/IA ([OPEN], [off]) e o
// fallback de descrição para o próximo passo (RF-CORE-01, RF-CORE-02, RF-CORE-03).
func TestOnFocusAndContentRendering(t *testing.T) {
	cfg, _, tasks, cal, _, vault, ai := sampleConfig(t)
	m := New(cfg)
	m.nowFn = fixedNow

	execNonBlockingCmd(t, m, m.OnFocus())

	view := m.View(100, 30)
	assertRNF02(t, view)
	assertExactDimensions(t, view, 100, 30)
	plain := ui.StripANSI(view)

	expected := []string{
		"AGENDA DE HOJE",
		"09:00 [PSI] Atendimento - Pct. A",
		"10:30 [---] Margem de transicao",
		"14:00 [DOC] Aula: Estrut. de Dados",
		"19:00 [DEV] Revisar PR #14",
		"Carga: 6.5h / 8.0h [OK]",
		"FOCO ATUAL (TDAH)",
		"[>] Refatorar parser SQLite",
		"Proximo passo: Testar migration v2",
		"INBOX RAPIDA (3)",
		"[DOC] Corrigir prova Turma B",
		"SAUDE & SISTEMA",
		"Sono (7d):",
		"Energia: 4/5",
		"Cofre Clinico: [LOCK]",
		"[* online] llama3:8b",
		"%",
	}
	for _, want := range expected {
		if !strings.Contains(plain, want) {
			t.Fatalf("expected %q in rendered dashboard:\n%s", want, plain)
		}
	}

	// Verify overloaded workload (> 8.0h -> [!]) and Vault [OPEN] and AI [off].
	cal.mu.Lock()
	cal.events = append(cal.events, contracts.CalendarEvent{
		ID:        104,
		Title:     "Sessao extra",
		Context:   contracts.CtxDEV,
		StartTime: time.Date(2026, 12, 14, 22, 0, 0, 0, time.UTC),
		EndTime:   time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC),
	})
	cal.mu.Unlock()
	vault.SetStatus(contracts.VaultUnlocked)
	ai.mu.Lock()
	ai.available = false
	ai.mu.Unlock()

	// Remove open subtask so nextStep falls back to Focus task description.
	tasks.mu.Lock()
	tasks.subtasks[1] = []contracts.Task{{ID: 11, Title: "Done step", Status: contracts.TaskStatusDone}}
	tasks.mu.Unlock()

	execNonBlockingCmd(t, m, m.OnFocus())
	plain2 := ui.StripANSI(m.View(100, 30))
	for _, want := range []string{
		"Carga: 8.5h / 8.0h [!]",
		"Proximo passo: Fallback description step",
		"Cofre Clinico: [OPEN]",
		"[off]",
	} {
		if !strings.Contains(plain2, want) {
			t.Fatalf("expected %q in updated dashboard:\n%s", want, plain2)
		}
	}
}

// TestInitAndAsyncBusEvents testa o bombeamento concorrente de comandos em Init
// e as atualizações assíncronas via EventBus (EvtPomodoroUpdated, EvtQuickCaptureCreated,
// EvtTaskScheduled, EvtHealthEnergyLogged e EvtVaultLocked) sem acoplamento direto (RNF-04).
func TestInitAndAsyncBusEvents(t *testing.T) {
	cfg, bus, tasks, cal, health, vault, _ := sampleConfig(t)
	m := New(cfg)
	m.nowFn = fixedNow

	// Pump Init() cmds concurrently (simulating Bubble Tea runtime).
	msgCh := make(chan tea.Msg, 32)
	var dispatch func(tea.Cmd)
	dispatch = func(cmd tea.Cmd) {
		if cmd == nil {
			return
		}
		go func() {
			msg := cmd()
			if msg == nil {
				return
			}
			if batch, ok := msg.(tea.BatchMsg); ok {
				for _, sub := range batch {
					dispatch(sub)
				}
				return
			}
			msgCh <- msg
		}()
	}

	dispatch(m.Init())

	drainUntil := func(timeout time.Duration, pred func() bool) {
		t.Helper()
		deadline := time.After(timeout)
		for !pred() {
			select {
			case msg := <-msgCh:
				_, next := m.Update(msg)
				dispatch(next)
			case <-deadline:
				t.Fatalf("timed out waiting for async dashboard condition")
			}
		}
	}

	// Wait for initial load from Init().
	drainUntil(2*time.Second, func() bool {
		return len(m.agenda) == 4 && m.focusTask != nil && m.aiOnline
	})

	// 1. Publish EvtPomodoroUpdated asynchronously -> updates progress bar via async bus channel.
	bus.Publish(contracts.DomainEvent{
		Topic:  contracts.EvtPomodoroUpdated,
		Source: contracts.ModTDAH,
		Payload: contracts.PomodoroStatusPayload{
			Running:       true,
			ActiveTitle:   "Refatorar parser SQLite",
			RemainingSecs: 600,
			TotalSecs:     1500,
			Phase:         "FOCUS",
		},
	})
	drainUntil(2*time.Second, func() bool {
		return m.hasPomodoro && m.pomodoro.RemainingSecs == 600
	})
	plainPomo := ui.StripANSI(m.View(100, 30))
	if !strings.Contains(plainPomo, "60% (15m/25m)") {
		t.Fatalf("expected Pomodoro bar '60%% (15m/25m)' after EvtPomodoroUpdated, got:\n%s", plainPomo)
	}

	// 2. Publish EvtQuickCaptureCreated -> reloads Inbox count.
	tasks.mu.Lock()
	tasks.tasks = append(tasks.tasks, contracts.Task{
		ID:      5,
		Title:   "Nova ideia capturada",
		Context: contracts.CtxTDAH,
		Status:  contracts.TaskStatusInbox,
	})
	tasks.mu.Unlock()
	bus.Publish(contracts.DomainEvent{
		Topic:  contracts.EvtQuickCaptureCreated,
		Source: contracts.ModTDAH,
	})
	drainUntil(2*time.Second, func() bool {
		return len(m.inboxTasks) == 4
	})

	// 3. Publish EvtTaskScheduled -> reloads Agenda.
	cal.mu.Lock()
	cal.events = append(cal.events, contracts.CalendarEvent{
		ID:        105,
		Title:     "Reuniao alinhamento",
		Context:   contracts.CtxDOC,
		StartTime: time.Date(2026, 12, 14, 17, 0, 0, 0, time.UTC),
		EndTime:   time.Date(2026, 12, 14, 17, 30, 0, 0, time.UTC),
	})
	cal.mu.Unlock()
	bus.Publish(contracts.DomainEvent{
		Topic:  contracts.EvtTaskScheduled,
		Source: contracts.ModCalendar,
	})
	drainUntil(2*time.Second, func() bool {
		return len(m.agenda) == 5
	})

	// 4. Publish EvtHealthEnergyLogged -> reloads health logs.
	health.mu.Lock()
	health.logs = append(health.logs, contracts.HealthPersonalLog{
		Date:        "2026-12-15",
		SleepHours:  5.0,
		EnergyLevel: 2,
	})
	health.mu.Unlock()
	bus.Publish(contracts.DomainEvent{
		Topic:  contracts.EvtHealthEnergyLogged,
		Source: contracts.ModHealthPsi,
	})
	drainUntil(2*time.Second, func() bool {
		return len(m.healthLogs) > 0 && m.healthLogs[len(m.healthLogs)-1].EnergyLevel == 2
	})

	// 5. Publish EvtVaultLocked -> sets vault status [LOCK].
	vault.SetStatus(contracts.VaultUnlocked)
	execNonBlockingCmd(t, m, m.OnFocus())
	if m.vaultStatus != contracts.VaultUnlocked {
		t.Fatalf("expected VaultUnlocked after OnFocus, got %v", m.vaultStatus)
	}
	vault.SetStatus(contracts.VaultLocked)
	bus.Publish(contracts.DomainEvent{
		Topic:  contracts.EvtVaultLocked,
		Source: contracts.ModHealthPsi,
	})
	drainUntil(2*time.Second, func() bool {
		return m.vaultStatus == contracts.VaultLocked
	})
}

// TestKeyboardNavigationAndModuleEvents verifica Tab/Shift+Tab, j/k/setas, Space,
// Enter publicando EvtNavigateModule no barramento, preservação de estado em OnBlur
// e recarregamento assíncrono com 'r' (RF-CORE-01, RNF-04).
func TestKeyboardNavigationAndModuleEvents(t *testing.T) {
	cfg, bus, _, _, _, _, _ := sampleConfig(t)
	m := New(cfg)
	m.nowFn = fixedNow
	execNonBlockingCmd(t, m, m.OnFocus())

	// Tab forward: 0 -> 1 -> 2 -> 3 -> 0
	for want := 1; want <= 4; want++ {
		m.Update(tea.KeyMsg{Type: tea.KeyTab})
		if m.activeQuad != want%quadCount {
			t.Fatalf("after Tab %d activeQuad = %d, want %d", want, m.activeQuad, want%quadCount)
		}
	}
	// Shift+Tab backward: 0 -> 3 -> 2 -> 1 -> 0
	m.Update(tea.KeyMsg{Type: tea.KeyShiftTab})
	if m.activeQuad != quadHealth {
		t.Fatalf("Shift+Tab from 0 got %d, want %d", m.activeQuad, quadHealth)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyShiftTab})
	if m.activeQuad != quadInbox {
		t.Fatalf("Shift+Tab from 3 got %d, want %d", m.activeQuad, quadInbox)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyShiftTab})
	m.Update(tea.KeyMsg{Type: tea.KeyShiftTab})
	if m.activeQuad != quadAgenda {
		t.Fatalf("expected activeQuad back to 0, got %d", m.activeQuad)
	}

	// j/k in Agenda (4 items)
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'k'}}) // clamp at 0
	if m.agendaCursor != 0 {
		t.Fatalf("agendaCursor clamped up = %d, want 0", m.agendaCursor)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'j'}})
	m.Update(tea.KeyMsg{Type: tea.KeyDown})
	if m.agendaCursor != 2 {
		t.Fatalf("agendaCursor after j + Down = %d, want 2", m.agendaCursor)
	}
	for i := 0; i < 5; i++ {
		m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'j'}})
	}
	if m.agendaCursor != 3 {
		t.Fatalf("agendaCursor clamped down = %d, want 3", m.agendaCursor)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyUp})
	if m.agendaCursor != 2 {
		t.Fatalf("agendaCursor after Up = %d, want 2", m.agendaCursor)
	}

	// Enter on Agenda -> ModCalendar
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})

	// Tab to Focus (quad 1) -> Space toggles timer, Enter opens ModTDAH
	m.Update(tea.KeyMsg{Type: tea.KeyTab})
	m.Update(tea.KeyMsg{Type: tea.KeySpace, Runes: []rune{' '}})
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})

	// Tab to Inbox (quad 2) -> j selects item 1, Enter opens ModTDAH triage
	m.Update(tea.KeyMsg{Type: tea.KeyTab})
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'j'}})
	if m.inboxCursor != 1 {
		t.Fatalf("inboxCursor after j = %d, want 1", m.inboxCursor)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})

	// Tab to Health & System (quad 3) -> Enter opens ModHealthPsi
	m.Update(tea.KeyMsg{Type: tea.KeyTab})
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})

	// Verify OnBlur preserves state and r returns async reload cmd
	if cmd := m.OnBlur(); cmd != nil {
		t.Fatalf("expected OnBlur to return nil")
	}
	if m.agendaCursor != 2 || m.inboxCursor != 1 || m.activeQuad != quadHealth {
		t.Fatalf("expected dashboard state preserved on OnBlur")
	}
	_, refreshCmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'r'}})
	if refreshCmd == nil {
		t.Fatalf("expected 'r' key to return async reload command")
	}
	execNonBlockingCmd(t, m, refreshCmd)

	events := bus.Published()
	if len(events) != 5 {
		t.Fatalf("published events = %d, want 5 (%+v)", len(events), events)
	}

	nav0 := events[0].Payload.(contracts.NavigateModulePayload)
	if events[0].Topic != contracts.EvtNavigateModule || nav0.Target != contracts.ModCalendar {
		t.Fatalf("event[0] = %+v, want ModCalendar", events[0])
	}
	nav1 := events[1].Payload.(contracts.NavigateModulePayload)
	if events[1].Topic != contracts.EvtNavigateModule || nav1.Target != contracts.ModTDAH || nav1.SubAction != "toggle_timer" {
		t.Fatalf("event[1] = %+v, want ModTDAH toggle_timer", events[1])
	}
	nav2 := events[2].Payload.(contracts.NavigateModulePayload)
	if events[2].Topic != contracts.EvtNavigateModule || nav2.Target != contracts.ModTDAH || nav2.SubAction != "" {
		t.Fatalf("event[2] = %+v, want ModTDAH open", events[2])
	}
	nav3 := events[3].Payload.(contracts.NavigateModulePayload)
	if events[3].Topic != contracts.EvtNavigateModule || nav3.Target != contracts.ModTDAH || nav3.SubAction != "triage" {
		t.Fatalf("event[3] = %+v, want ModTDAH triage", events[3])
	}
	nav4 := events[4].Payload.(contracts.NavigateModulePayload)
	if events[4].Topic != contracts.EvtNavigateModule || nav4.Target != contracts.ModHealthPsi {
		t.Fatalf("event[4] = %+v, want ModHealthPsi", events[4])
	}
}

// TestViewDimensionsAndStrictRNF02 valida a renderização em TrueColor e ANSI 16 nas dimensões
// 80x24, 80x22, 100x30 e 100x28, garantindo sanitização de títulos acentuados para RNF-02.
func TestViewDimensionsAndStrictRNF02(t *testing.T) {
	for _, ansiMode := range []bool{false, true} {
		cfg, _, tasks, cal, _, _, _ := sampleConfig(t)
		cfg.Styles = newTestStyles(t, ansiMode)

		// Inject non-ASCII Portuguese accents & symbols into dynamic DB items to prove sanitization.
		cal.events = append(cal.events, contracts.CalendarEvent{
			ID:        200,
			Title:     "Sessão clínica João — revisão • café…",
			Context:   contracts.CtxPSI,
			StartTime: time.Date(2026, 12, 14, 11, 0, 0, 0, time.UTC),
			EndTime:   time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC),
		})
		tasks.tasks[0].Title = "Refatoração crítica — módulo Árvore ✓"
		tasks.tasks[1].Title = "Avaliação Turma B (João)"

		m := New(cfg)
		m.nowFn = fixedNow
		execNonBlockingCmd(t, m, m.OnFocus())
		m.Update(busEventMsg{
			hasPomodoro: true,
			pomodoro: contracts.PomodoroStatusPayload{
				Running:       true,
				ActiveTitle:   tasks.tasks[0].Title,
				RemainingSecs: 600,
				TotalSecs:     1500,
				Phase:         "FOCUS",
			},
		})

		sizes := []struct {
			w int
			h int
		}{
			{80, 24},
			{80, 22},
			{100, 30},
			{100, 28},
		}

		for _, sz := range sizes {
			m.Update(tea.WindowSizeMsg{Width: sz.w, Height: sz.h})
			for q := 0; q < quadCount; q++ {
				view := m.View(sz.w, sz.h)
				assertRNF02(t, view)
				assertExactDimensions(t, view, sz.w, sz.h)
				m.Update(tea.KeyMsg{Type: tea.KeyTab})
			}
		}
	}
}

// TestGracefulDegradationWithNilAndErrors garante degradação graciosa sem panics diante de
// dependências nulas, RootPath inválido, dimensões mínimas (0x0..100x30) e erros nos repositórios.
func TestGracefulDegradationWithNilAndErrors(t *testing.T) {
	// Case 1: All dependencies nil and invalid RootPath.
	mNil := New(Config{
		RootPath: "/nonexistent/mount/for/dashboard/test",
	})
	if mNil.rootPath == "" {
		t.Fatalf("expected non-empty rootPath")
	}

	// Default RootPath fallback check.
	mDef := New(Config{})
	if mDef.rootPath != "/" {
		t.Fatalf("default rootPath = %q, want '/'", mDef.rootPath)
	}

	// With nil Bus, Init must not block on bus channel.
	execNonBlockingCmd(t, mNil, mNil.Init())
	execNonBlockingCmd(t, mNil, mNil.OnFocus())

	for _, key := range []tea.KeyMsg{
		{Type: tea.KeyTab},
		{Type: tea.KeyRunes, Runes: []rune{'j'}},
		{Type: tea.KeyRunes, Runes: []rune{'k'}},
		{Type: tea.KeyEnter},
		{Type: tea.KeySpace, Runes: []rune{' '}},
	} {
		mNil.Update(key)
	}

	for _, sz := range []struct{ w, h int }{{0, 0}, {10, 4}, {40, 12}, {80, 24}, {100, 30}} {
		v := mNil.View(sz.w, sz.h)
		assertRNF02(t, v)
		if sz.w > 0 && sz.h > 0 {
			assertExactDimensions(t, v, sz.w, sz.h)
		}
	}
	plain := ui.StripANSI(mNil.View(80, 24))
	for _, want := range []string{"[NO-DISK]", "[off]", "[N/D]", "INBOX RAPIDA (0)"} {
		if !strings.Contains(plain, want) {
			t.Fatalf("expected %q in degraded dashboard:\n%s", want, plain)
		}
	}

	// Case 2: Erroring stores must not panic or corrupt view.
	errBoom := errors.New("db offline")
	mErr := New(Config{
		Styles:   newTestStyles(t, false),
		Tasks:    &mockTaskStore{err: errBoom},
		Calendar: &mockCalendarStore{err: errBoom},
		Health:   &mockHealthStore{err: errBoom},
		RootPath: t.TempDir(),
	})
	execNonBlockingCmd(t, mErr, mErr.OnFocus())
	vErr := mErr.View(80, 24)
	assertRNF02(t, vErr)
	assertExactDimensions(t, vErr, 80, 24)
}

// TestScrollingAndPomodoroFallbackAndRootStatfs testa a rolagem de Agenda/Inbox além da
// altura do viewport em 80x24, a leitura real de syscall.Statfs em "/" e o fallback de
// título do Pomodoro quando não há tarefa em foco (RF-CORE-01, RF-CORE-03).
func TestScrollingAndPomodoroFallbackAndRootStatfs(t *testing.T) {
	day := fixedNow()
	var events []contracts.CalendarEvent
	var inbox []contracts.Task
	for i := 0; i < 12; i++ {
		events = append(events, contracts.CalendarEvent{
			ID:        int64(i + 1),
			Title:     "Compromisso #" + string(rune('A'+i)),
			Context:   contracts.CtxDEV,
			StartTime: time.Date(day.Year(), day.Month(), day.Day(), 8+i, 0, 0, 0, time.UTC),
			EndTime:   time.Date(day.Year(), day.Month(), day.Day(), 8+i, 30, 0, 0, time.UTC),
		})
		inbox = append(inbox, contracts.Task{
			ID:      int64(100 + i),
			Title:   "InboxItem #" + string(rune('A'+i)),
			Context: contracts.CtxDOC,
			Status:  contracts.TaskStatusInbox,
		})
	}

	m := New(Config{
		Styles:   newTestStyles(t, false),
		Calendar: &mockCalendarStore{events: events},
		Tasks:    &mockTaskStore{tasks: inbox},
		RootPath: "/",
	})
	m.nowFn = fixedNow
	execNonBlockingCmd(t, m, m.OnFocus())

	if !m.diskOK {
		t.Fatalf("expected syscall.Statfs on '/' to succeed")
	}

	// Scroll down past visible rows in Agenda on 80x24.
	for i := 0; i < 10; i++ {
		m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'j'}})
	}
	if m.agendaCursor != 10 {
		t.Fatalf("agendaCursor = %d, want 10", m.agendaCursor)
	}
	plain80 := ui.StripANSI(m.View(80, 24))
	if !strings.Contains(plain80, "Compromisso #K") {
		t.Fatalf("expected scrolled item Compromisso #K visible in 80x24:\n%s", plain80)
	}

	// Scroll down in Inbox.
	m.Update(tea.KeyMsg{Type: tea.KeyTab})
	m.Update(tea.KeyMsg{Type: tea.KeyTab})
	for i := 0; i < 10; i++ {
		m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'j'}})
	}
	if m.inboxCursor != 10 {
		t.Fatalf("inboxCursor = %d, want 10", m.inboxCursor)
	}
	plain80Inbox := ui.StripANSI(m.View(80, 24))
	if !strings.Contains(plain80Inbox, "InboxItem #K") {
		t.Fatalf("expected scrolled item InboxItem #K visible in 80x24:\n%s", plain80Inbox)
	}

	// Pomodoro fallback when no FOCUS task exists in TaskStore + short (<60s) total duration.
	m.Update(busEventMsg{
		hasPomodoro: true,
		pomodoro: contracts.PomodoroStatusPayload{
			Running:       false,
			ActiveTitle:   "Foco via Pomodoro",
			RemainingSecs: 15,
			TotalSecs:     30,
			Phase:         "BREAK",
		},
	})
	view100 := m.View(100, 30)
	assertRNF02(t, view100)
	assertExactDimensions(t, view100, 100, 30)
	plain100 := ui.StripANSI(view100)
	for _, want := range []string{"[>] Foco via Pomodoro", "50% (15s/30s)", "BREAK [PAUSADO]", "Proximo passo: (sem sub-passos)"} {
		if !strings.Contains(plain100, want) {
			t.Fatalf("expected %q in view100:\n%s", want, plain100)
		}
	}
	t.Logf("80x24:\n%s\n100x30:\n%s", plain80Inbox, plain100)
}

// TestTimezoneClippingStaleVaultAndPomodoroOrder valida os bugs corrigidos:
// horários exibidos no fuso local em vez de UTC, recorte de eventos multi-dia
// em totalWorkloadHours, carga stale incapaz de reverter EvtVaultLocked e
// preservação do Pomodoro mais recente drenado antes de busEventMsg.
func TestTimezoneClippingStaleVaultAndPomodoroOrder(t *testing.T) {
	loc := time.FixedZone("BRT", -3*3600)
	nowLocal := time.Date(2026, 12, 14, 10, 0, 0, 0, loc)

	bus := newMockBus()
	vault := &mockVault{status: contracts.VaultUnlocked}
	cal := &mockCalendarStore{
		events: []contracts.CalendarEvent{
			{
				ID:      1,
				Title:   "Evento UTC",
				Context: contracts.CtxPSI,
				// 12:00 UTC equivale a 09:00 BRT (-03:00).
				StartTime: time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC),
				EndTime:   time.Date(2026, 12, 14, 14, 0, 0, 0, time.UTC),
			},
			{
				ID:      2,
				Title:   "Viagem multi-dia",
				Context: contracts.CtxPESSOAL,
				// Atravessa 3 dias (72h no total), mas apenas 2h pertencem a 2026-12-14 (22:00..00:00 BRT).
				StartTime: time.Date(2026, 12, 14, 22, 0, 0, 0, loc),
				EndTime:   time.Date(2026, 12, 17, 22, 0, 0, 0, loc),
			},
		},
	}

	m := New(Config{
		Styles:   newTestStyles(t, false),
		Bus:      bus,
		Calendar: cal,
		Vault:    vault,
	})
	m.nowFn = func() time.Time { return nowLocal }

	// Dispara carga #1 com cofre destrancado.
	cmd1 := m.nextLoadDataCmd()
	staleMsg := cmd1()

	// Antes de carga #1 ser processada no Update, chega EvtVaultLocked pelo EventBus.
	vault.SetStatus(contracts.VaultLocked)
	bus.Publish(contracts.DomainEvent{
		Topic:  contracts.EvtVaultLocked,
		Source: contracts.ModHealthPsi,
	})
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	if m.vaultStatus != contracts.VaultLocked {
		t.Fatalf("expected VaultLocked immediately after EvtVaultLocked, got %v", m.vaultStatus)
	}

	// Entrega a resposta stale da carga #1: NÃO pode reverter m.vaultStatus para VaultUnlocked.
	m.Update(staleMsg)
	if m.vaultStatus != contracts.VaultLocked {
		t.Fatalf("stale dashboardDataMsg reverted vaultStatus to %v, want VaultLocked", m.vaultStatus)
	}

	// Executa carga atualizada normal e checa horário BRT (09:00) e recorte multi-dia (2h + 2h = 4.0h).
	execNonBlockingCmd(t, m, m.OnFocus())
	plain := ui.StripANSI(m.View(100, 30))
	if !strings.Contains(plain, "09:00 [PSI] Evento UTC") {
		t.Fatalf("expected event time converted to local BRT (09:00), got:\n%s", plain)
	}
	if !strings.Contains(plain, "Carga: 4.0h / 8.0h [OK]") {
		t.Fatalf("expected clipped workload 4.0h (not 74h), got:\n%s", plain)
	}

	// Verifica que um Pomodoro mais recente enfileirado via bus vence snapshot antigo de busEventMsg.
	bus.Publish(contracts.DomainEvent{
		Topic:  contracts.EvtPomodoroUpdated,
		Source: contracts.ModTDAH,
		Payload: contracts.PomodoroStatusPayload{
			Running:       false,
			ActiveTitle:   "Novo estado pausado",
			RemainingSecs: 900,
			TotalSecs:     1500,
			Phase:         "FOCUS",
		},
	})
	m.Update(busEventMsg{
		hasPomodoro: true,
		pomodoro: contracts.PomodoroStatusPayload{
			Running:       true,
			ActiveTitle:   "Snapshot antigo ativo",
			RemainingSecs: 1400,
			TotalSecs:     1500,
			Phase:         "FOCUS",
		},
	})
	if m.pomodoro.Running || m.pomodoro.ActiveTitle != "Novo estado pausado" {
		t.Fatalf("stale busEventMsg overwrote newer drained Pomodoro: %+v", m.pomodoro)
	}
}
