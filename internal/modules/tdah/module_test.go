package tdah

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"tui-workspace/internal/contracts"
	"tui-workspace/internal/ui"
)

// --- Mocks ---

type mockBus struct {
	mu       sync.RWMutex
	handlers map[contracts.EventTopic][]contracts.EventHandler
	events   []contracts.DomainEvent
}

func newMockBus() *mockBus {
	return &mockBus{
		handlers: make(map[contracts.EventTopic][]contracts.EventHandler),
	}
}

func (b *mockBus) Subscribe(topic contracts.EventTopic, handler contracts.EventHandler) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.handlers[topic] = append(b.handlers[topic], handler)
}

func (b *mockBus) Publish(ev contracts.DomainEvent) {
	b.mu.RLock()
	hs := append([]contracts.EventHandler(nil), b.handlers[ev.Topic]...)
	b.mu.RUnlock()

	b.mu.Lock()
	b.events = append(b.events, ev)
	b.mu.Unlock()

	for _, h := range hs {
		if h != nil {
			h(ev)
		}
	}
}

func (b *mockBus) EventsOf(topic contracts.EventTopic) []contracts.DomainEvent {
	b.mu.RLock()
	defer b.mu.RUnlock()
	var out []contracts.DomainEvent
	for _, ev := range b.events {
		if ev.Topic == topic {
			out = append(out, ev)
		}
	}
	return out
}

type mockTaskStore struct {
	mu           sync.Mutex
	nextTaskID   int64
	nextRoutID   int64
	tasks        []contracts.Task
	routines     []contracts.RoutineItem
	resetCalls   []string
	lastResetDay string
}

func (s *mockTaskStore) CreateTask(t contracts.Task) (contracts.Task, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.nextTaskID++
	t.ID = s.nextTaskID
	s.tasks = append(s.tasks, t)
	return t, nil
}

func (s *mockTaskStore) UpdateTask(t contracts.Task) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.tasks {
		if s.tasks[i].ID == t.ID {
			s.tasks[i] = t
			return nil
		}
	}
	return fmt.Errorf("task %d not found", t.ID)
}

func (s *mockTaskStore) GetTask(id int64) (contracts.Task, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, t := range s.tasks {
		if t.ID == id {
			return t, nil
		}
	}
	return contracts.Task{}, fmt.Errorf("task %d not found", id)
}

func (s *mockTaskStore) ListTasks(filter contracts.TaskFilter) ([]contracts.Task, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []contracts.Task
	for _, t := range s.tasks {
		if filter.Status != "" && t.Status != filter.Status {
			continue
		}
		if filter.Context != "" && t.Context != filter.Context {
			continue
		}
		if filter.ParentTaskID != nil {
			if t.ParentTaskID == nil || *t.ParentTaskID != *filter.ParentTaskID {
				continue
			}
		}
		if !filter.IncludeDone && filter.Status == "" && (t.Status == contracts.TaskStatusDone || t.Status == contracts.TaskStatusArchived) {
			continue
		}
		out = append(out, t)
	}
	return out, nil
}

func (s *mockTaskStore) DeleteTask(id int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.tasks {
		if s.tasks[i].ID == id {
			s.tasks = append(s.tasks[:i], s.tasks[i+1:]...)
			return nil
		}
	}
	return nil
}

func (s *mockTaskStore) IncrementPostpone(id int64) (contracts.Task, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.tasks {
		if s.tasks[i].ID == id {
			s.tasks[i].PostponeCount++
			if s.tasks[i].PostponeCount >= zombieThreshold {
				s.tasks[i].Status = contracts.TaskStatusZombie
			}
			return s.tasks[i], nil
		}
	}
	return contracts.Task{}, fmt.Errorf("task %d not found", id)
}

func (s *mockTaskStore) ListSubtasks(parentID int64) ([]contracts.Task, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []contracts.Task
	for _, t := range s.tasks {
		if t.ParentTaskID != nil && *t.ParentTaskID == parentID {
			out = append(out, t)
		}
	}
	return out, nil
}

func (s *mockTaskStore) ListRoutines(today string) ([]contracts.RoutineItem, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]contracts.RoutineItem, len(s.routines))
	copy(out, s.routines)
	return out, nil
}

func (s *mockTaskStore) ToggleRoutine(id int64, today string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.routines {
		if s.routines[i].ID == id {
			s.routines[i].Done = !s.routines[i].Done
			s.routines[i].ResetDate = today
			return nil
		}
	}
	return fmt.Errorf("routine %d not found", id)
}

func (s *mockTaskStore) ResetRoutinesIfNewDay(today string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.resetCalls = append(s.resetCalls, today)
	if s.lastResetDay != today {
		for i := range s.routines {
			if s.routines[i].ResetDate != today {
				s.routines[i].Done = false
				s.routines[i].ResetDate = today
			}
		}
		s.lastResetDay = today
	}
	return nil
}

func (s *mockTaskStore) CreateRoutine(title string, today string) (contracts.RoutineItem, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.nextRoutID++
	item := contracts.RoutineItem{
		ID:        s.nextRoutID,
		Title:     title,
		Done:      false,
		ResetDate: today,
		SortOrder: int(s.nextRoutID),
	}
	s.routines = append(s.routines, item)
	return item, nil
}

type mockAI struct {
	available bool
	models    []string
	response  string
	err       error
	calls     []contracts.AIRequest
}

func (a *mockAI) IsAvailable(ctx context.Context) bool {
	return a.available
}

func (a *mockAI) ListModels(ctx context.Context) ([]string, error) {
	return a.models, nil
}

func (a *mockAI) Generate(ctx context.Context, req contracts.AIRequest) (string, error) {
	a.calls = append(a.calls, req)
	if a.err != nil {
		return "", a.err
	}
	return a.response, nil
}

func (a *mockAI) Embed(ctx context.Context, caller contracts.ModuleID, text string) ([]float32, error) {
	return nil, nil
}

type mockSearch struct {
	mu      sync.Mutex
	upserts map[string]contracts.SearchItem
	deleted []string
}

func newMockSearch() *mockSearch {
	return &mockSearch{upserts: make(map[string]contracts.SearchItem)}
}

func (s *mockSearch) Upsert(item contracts.SearchItem) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.upserts[item.ID] = item
	return nil
}

func (s *mockSearch) Delete(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.upserts, id)
	s.deleted = append(s.deleted, id)
	return nil
}

func (s *mockSearch) Query(text string, limit int) ([]contracts.SearchItem, error) {
	return nil, nil
}

// --- Test Helpers ---

func newTestStyles(t *testing.T, ansi16 bool) *ui.Styles {
	t.Helper()
	prev := lipgloss.ColorProfile()
	t.Cleanup(func() { lipgloss.SetColorProfile(prev) })
	if ansi16 {
		t.Setenv("TERM", "linux")
		t.Setenv("COLORTERM", "")
	} else {
		t.Setenv("TERM", "xterm-256color")
		t.Setenv("COLORTERM", "truecolor")
	}
	theme, err := ui.LoadTheme(t.TempDir())
	if err != nil {
		t.Fatalf("LoadTheme: %v", err)
	}
	theme.ConfigureLipgloss()
	return ui.NewStyles(theme)
}

func drainCmds(t *testing.T, m *Module, cmd tea.Cmd) {
	t.Helper()
	const maxSteps = 20
	for step := 0; cmd != nil && step < maxSteps; step++ {
		msg := cmd()
		if msg == nil {
			return
		}
		if batch, ok := msg.(tea.BatchMsg); ok {
			for _, sub := range batch {
				if sub != nil {
					drainCmds(t, m, sub)
				}
			}
			return
		}
		updated, next := m.Update(msg)
		m = updated.(*Module)
		cmd = next
	}
}

func sendKey(t *testing.T, m *Module, k tea.KeyMsg) {
	t.Helper()
	_, cmd := m.Update(k)
	drainCmds(t, m, cmd)
}

func keyRunes(s string) tea.KeyMsg {
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)}
}

func typeString(t *testing.T, m *Module, s string) {
	t.Helper()
	for _, r := range s {
		if r == ' ' {
			sendKey(t, m, tea.KeyMsg{Type: tea.KeySpace, Runes: []rune{' '}})
		} else {
			sendKey(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
		}
	}
}

func assertExactDimensions(t *testing.T, view string, wantW, wantH int) {
	t.Helper()
	lines := strings.Split(view, "\n")
	if len(lines) != wantH {
		t.Fatalf("line count = %d, want %d\nview:\n%s", len(lines), wantH, view)
	}
	for i, line := range lines {
		if w := lipgloss.Width(line); w != wantW {
			t.Fatalf("line %d visual width = %d, want %d\nline: %q", i, w, wantW, line)
		}
	}
}

func assertRNF02(t *testing.T, view string) {
	t.Helper()
	if err := ui.ValidateRNF02(view); err != nil {
		t.Fatalf("RNF-02 violation: %v\nplain:\n%s", err, ui.StripANSI(view))
	}
}

// --- Tests ---

func TestModuleMetadataAndInterfaces(t *testing.T) {
	m := New(Config{Styles: newTestStyles(t, false)})

	var _ contracts.WorkspaceModule = m
	var _ contracts.TunnelCapable = m
	var _ contracts.InputCaptureChecker = m

	if m.ID() != contracts.ModTDAH {
		t.Fatalf("ID() = %q, want %q", m.ID(), contracts.ModTDAH)
	}
	if m.Title() != "ORGANIZACAO & TDAH" {
		t.Fatalf("Title() = %q, want %q", m.Title(), "ORGANIZACAO & TDAH")
	}
	if m.ContextColorToken() != "ctx_tdah" {
		t.Fatalf("ContextColorToken() = %q, want ctx_tdah", m.ContextColorToken())
	}

	hints := m.ContextualHints()
	if len(hints) < 4 || len(hints) > 5 {
		t.Fatalf("ContextualHints() len = %d, want 4..5", len(hints))
	}
	for _, h := range hints {
		assertRNF02(t, h.Key+" "+h.Desc)
	}
}

func TestMaxThreeFocusesAndPickerSwap(t *testing.T) {
	store := &mockTaskStore{}
	for i := 1; i <= 5; i++ {
		_, _ = store.CreateTask(contracts.Task{
			Title:    fmt.Sprintf("Foco %d", i),
			Context:  contracts.CtxDEV,
			Status:   contracts.TaskStatusFocus,
			Priority: 10 - i,
		})
	}
	todo, _ := store.CreateTask(contracts.Task{
		Title:   "Tarefa Backlog A",
		Context: contracts.CtxDOC,
		Status:  contracts.TaskStatusTodo,
	})
	_, _ = store.CreateTask(contracts.Task{
		Title:   "Item Inbox B",
		Context: contracts.CtxPSI,
		Status:  contracts.TaskStatusInbox,
	})

	// Case A: Store has >3 focuses (5) -> UI strictly caps visible focuses at 3 and hides backlog.
	m := New(Config{
		Styles: newTestStyles(t, false),
		Tasks:  store,
		Search: newMockSearch(),
	})
	drainCmds(t, m, m.Init())

	if len(m.focusTasks) != 3 {
		t.Fatalf("focusTasks len = %d, want max 3", len(m.focusTasks))
	}

	plain := ui.StripANSI(m.View(100, 30))
	assertRNF02(t, m.View(100, 30))
	if !strings.Contains(plain, "Foco 1") || !strings.Contains(plain, "Foco 2") || !strings.Contains(plain, "Foco 3") {
		t.Fatalf("expected top 3 focuses in view:\n%s", plain)
	}
	if strings.Contains(plain, "Foco 4") || strings.Contains(plain, "Foco 5") || strings.Contains(plain, "Tarefa Backlog A") {
		t.Fatalf("backlog or >3 focuses must be hidden in main view:\n%s", plain)
	}

	// Demote extra seeded focuses 4 & 5 to TODO so store reflects standard 3/3 focuses before testing swap & promote.
	_ = store.UpdateTask(contracts.Task{ID: 4, Title: "Foco 4", Context: contracts.CtxDEV, Status: contracts.TaskStatusTodo, Priority: 6})
	_ = store.UpdateTask(contracts.Task{ID: 5, Title: "Foco 5", Context: contracts.CtxDEV, Status: contracts.TaskStatusTodo, Priority: 5})
	drainCmds(t, m, m.OnFocus())

	// Press 'v' -> open Focus Picker, choose "Tarefa Backlog A", step 2 swap out "Foco 1".
	sendKey(t, m, keyRunes("v"))
	if m.mode != modeFocusPicker {
		t.Fatalf("expected modeFocusPicker, got %v", m.mode)
	}
	pickerView := m.View(100, 30)
	assertRNF02(t, pickerView)
	if !strings.Contains(ui.StripANSI(pickerView), "Tarefa Backlog A") {
		t.Fatalf("expected TODO candidate in picker:\n%s", ui.StripANSI(pickerView))
	}

	// Step 1: Move Down twice (past Foco 4 and Foco 5) to select "Tarefa Backlog A" and advance to replace step because 3/3 are full.
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyDown})
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyDown})
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.pickerStep != pickerStepReplace {
		t.Fatalf("expected pickerStepReplace when 3 focuses already active")
	}

	// Step 2: Enter replaces first focus ("Foco 1").
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.mode != modeNormal {
		t.Fatalf("expected modeNormal after swap")
	}
	if len(m.focusTasks) != 3 {
		t.Fatalf("focusTasks len after swap = %d, want 3", len(m.focusTasks))
	}
	foundTodoPromoted := false
	for _, ft := range m.focusTasks {
		if ft.ID == todo.ID {
			foundTodoPromoted = true
		}
	}
	if !foundTodoPromoted {
		t.Fatalf("expected Tarefa Backlog A to be promoted to FOCUS, got %+v", m.focusTasks)
	}

	// Test promoting when < 3 focuses: complete one focus with Space, then promote another task directly.
	sendKey(t, m, tea.KeyMsg{Type: tea.KeySpace})
	if len(m.focusTasks) != 2 {
		t.Fatalf("expected 2 focuses after completing one, got %d", len(m.focusTasks))
	}
	sendKey(t, m, keyRunes("v"))
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyEnter})
	if len(m.focusTasks) != 3 {
		t.Fatalf("expected 3 focuses after direct promotion, got %d", len(m.focusTasks))
	}
}

func TestZombieDetectionPostponeBreakdownAndArchive(t *testing.T) {
	store := &mockTaskStore{}
	f1, _ := store.CreateTask(contracts.Task{
		Title:         "Organizar cabos mesa",
		Context:       contracts.CtxTDAH,
		Status:        contracts.TaskStatusFocus,
		PostponeCount: 2,
	})
	z2, _ := store.CreateTask(contracts.Task{
		Title:         "Atualizar curriculo",
		Context:       contracts.CtxDOC,
		Status:        contracts.TaskStatusZombie,
		PostponeCount: 4,
	})

	m := New(Config{
		Styles: newTestStyles(t, false),
		Tasks:  store,
		AI:     &mockAI{available: false},
		Search: newMockSearch(),
	})
	drainCmds(t, m, m.Init())

	// Initially z2 (4x) is in zombies panel.
	plain := ui.StripANSI(m.View(100, 30))
	if !strings.Contains(plain, "[!] Atualizar curriculo (4x)") {
		t.Fatalf("expected zombie badge '[!] Atualizar curriculo (4x)' in view:\n%s", plain)
	}

	// Postpone f1 (PostponeCount 2 -> 3): must turn into ZOMBIE!
	sendKey(t, m, keyRunes("p"))
	gotF1, _ := store.GetTask(f1.ID)
	if gotF1.PostponeCount != 3 || gotF1.Status != contracts.TaskStatusZombie {
		t.Fatalf("expected f1 to become ZOMBIE with PostponeCount=3, got %+v", gotF1)
	}
	if len(m.focusTasks) != 0 || len(m.zombieTasks) != 2 {
		t.Fatalf("expected 0 focuses and 2 zombies, got focus=%d zombies=%d", len(m.focusTasks), len(m.zombieTasks))
	}

	// Switch to Zombies panel (Tab twice: Focus -> Routines -> Zombies).
	sendKey(t, m, keyRunes("tab"))
	sendKey(t, m, keyRunes("tab"))
	if m.activePanel != panelZombies {
		t.Fatalf("expected activePanel=panelZombies, got %v", m.activePanel)
	}

	// Press 'k' on first zombie -> breaks into 3 micro-steps and reactivates to FOCUS (since < 3 focuses).
	sendKey(t, m, keyRunes("k"))
	firstZombieID := m.focusTasks[0].ID
	subs, _ := store.ListSubtasks(firstZombieID)
	if len(subs) != 3 {
		t.Fatalf("expected 3 micro-steps created on zombie 'k', got %d", len(subs))
	}
	reactivated, _ := store.GetTask(firstZombieID)
	if reactivated.Status != contracts.TaskStatusFocus || reactivated.PostponeCount != 0 {
		t.Fatalf("expected reactivated zombie to be FOCUS with PostponeCount=0, got %+v", reactivated)
	}

	// Press 'x' on remaining zombie -> archives without penalty.
	remainingZombieID := m.zombieTasks[0].ID
	sendKey(t, m, keyRunes("x"))
	archived, _ := store.GetTask(remainingZombieID)
	if archived.Status != contracts.TaskStatusArchived {
		t.Fatalf("expected zombie archived via 'x', got status %q", archived.Status)
	}
	_ = z2
}

func TestRoutinesResetOnNewDayAndToggle(t *testing.T) {
	day1 := time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)
	day2 := time.Date(2026, 12, 15, 8, 30, 0, 0, time.UTC)
	curTime := day1

	store := &mockTaskStore{
		lastResetDay: "2026-12-14",
		routines: []contracts.RoutineItem{
			{ID: 1, Title: "Hidratacao e cafe", Done: false, ResetDate: "2026-12-14", SortOrder: 1},
			{ID: 2, Title: "Revisar 3 focos", Done: true, ResetDate: "2026-12-14", SortOrder: 2},
		},
	}

	m := New(Config{
		Styles: newTestStyles(t, false),
		Tasks:  store,
	})
	m.nowFn = func() time.Time { return curTime }

	drainCmds(t, m, m.Init())
	if len(store.resetCalls) != 1 || store.resetCalls[0] != "2026-12-14" {
		t.Fatalf("expected Init() to call ResetRoutinesIfNewDay(2026-12-14), got %v", store.resetCalls)
	}

	// Switch to routines panel and toggle first routine with Space.
	sendKey(t, m, keyRunes("tab"))
	if m.activePanel != panelRoutines {
		t.Fatalf("expected panelRoutines, got %v", m.activePanel)
	}
	sendKey(t, m, tea.KeyMsg{Type: tea.KeySpace})
	if !m.routines[0].Done {
		t.Fatalf("expected routine 1 to be Done=true after Space")
	}

	// Add new routine with 'n'.
	sendKey(t, m, keyRunes("n"))
	if !m.IsCapturingText() {
		t.Fatalf("expected IsCapturingText() == true when adding routine")
	}
	typeString(t, m, "Alongamento")
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.IsCapturingText() {
		t.Fatalf("expected IsCapturingText() == false after Enter")
	}
	if len(m.routines) != 3 {
		t.Fatalf("expected 3 routines after creation, got %d", len(m.routines))
	}

	// Advance to next day and call OnFocus() -> routines must reset Done=false.
	curTime = day2
	drainCmds(t, m, m.OnFocus())
	if len(store.resetCalls) < 2 || store.resetCalls[len(store.resetCalls)-1] != "2026-12-15" {
		t.Fatalf("expected OnFocus() to call ResetRoutinesIfNewDay(2026-12-15), got %v", store.resetCalls)
	}
	for _, r := range m.routines {
		if r.Done {
			t.Fatalf("expected routine %q to be reset to Done=false on new day", r.Title)
		}
	}
}

func TestMicroStepsOnlineAIAndOfflineDegradation(t *testing.T) {
	store := &mockTaskStore{}
	f1, _ := store.CreateTask(contracts.Task{
		Title:   "Refatorar parser SQLite",
		Context: contracts.CtxDEV,
		Status:  contracts.TaskStatusFocus,
	})
	f2, _ := store.CreateTask(contracts.Task{
		Title:   "Corrigir provas",
		Context: contracts.CtxDOC,
		Status:  contracts.TaskStatusFocus,
	})

	// Case 1: Online AI
	aiOnline := &mockAI{
		available: true,
		models:    []string{"llama3:8b"},
		response:  "1. Abrir arquivo schema.go\n2. Escrever teste unitario\n3. Validar migration",
	}
	m := New(Config{
		Styles: newTestStyles(t, false),
		Tasks:  store,
		AI:     aiOnline,
	})
	drainCmds(t, m, m.Init())

	// Manual micro-step with 'a'
	sendKey(t, m, keyRunes("a"))
	if !m.IsCapturingText() {
		t.Fatalf("expected IsCapturingText() == true in add subtask modal")
	}
	typeString(t, m, "Ler contrato atual")
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyEnter})
	subsF1, _ := store.ListSubtasks(f1.ID)
	if len(subsF1) != 1 || subsF1[0].Title != "Ler contrato atual" {
		t.Fatalf("expected manual subtask created, got %+v", subsF1)
	}

	// Toggle manual subtask with Down + Space
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyDown})
	sendKey(t, m, tea.KeyMsg{Type: tea.KeySpace})
	subsF1, _ = store.ListSubtasks(f1.ID)
	if subsF1[0].Status != contracts.TaskStatusDone {
		t.Fatalf("expected subtask toggled to DONE, got %q", subsF1[0].Status)
	}

	// AI micro-steps with 'b'
	sendKey(t, m, keyRunes("b"))
	if len(aiOnline.calls) != 1 || aiOnline.calls[0].CallerModule != contracts.ModTDAH {
		t.Fatalf("expected AI call with CallerModule=ModTDAH, got %+v", aiOnline.calls)
	}
	subsF1, _ = store.ListSubtasks(f1.ID)
	if len(subsF1) != 4 { // 1 manual + 3 AI
		t.Fatalf("expected 4 total subtasks for f1, got %d", len(subsF1))
	}
	view := m.View(100, 30)
	assertRNF02(t, view)
	if !strings.Contains(ui.StripANSI(view), "\u2514\u2500 [x] Ler contrato atual") {
		t.Fatalf("expected tree branch subtask rendering in view:\n%s", ui.StripANSI(view))
	}

	// Case 2: Offline AI (IsAvailable == false) and Erroring AI + nil AI -> graceful degradation creating 3 local steps!
	for _, tc := range []struct {
		name string
		ai   contracts.AIService
	}{
		{name: "nil_ai", ai: nil},
		{name: "offline_ai", ai: &mockAI{available: false}},
		{name: "error_ai", ai: &mockAI{available: true, err: errors.New("connection refused")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			localStore := &mockTaskStore{}
			task, _ := localStore.CreateTask(contracts.Task{
				Title:   f2.Title,
				Context: contracts.CtxDOC,
				Status:  contracts.TaskStatusFocus,
			})
			mod := New(Config{
				Styles: newTestStyles(t, false),
				Tasks:  localStore,
				AI:     tc.ai,
			})
			drainCmds(t, mod, mod.Init())
			sendKey(t, mod, keyRunes("b"))
			subs, _ := localStore.ListSubtasks(task.ID)
			if len(subs) != 3 {
				t.Fatalf("%s: expected 3 local fallback micro-steps, got %d", tc.name, len(subs))
			}
			assertRNF02(t, mod.View(100, 30))
		})
	}
}

func TestPomodoroTimerTicksBellAndPhaseTransition(t *testing.T) {
	bus := newMockBus()
	store := &mockTaskStore{}
	_, _ = store.CreateTask(contracts.Task{
		Title:   "Estudar Go concurrency",
		Context: contracts.CtxDEV,
		Status:  contracts.TaskStatusFocus,
	})

	m := New(Config{
		Styles:       newTestStyles(t, false),
		Bus:          bus,
		Tasks:        store,
		FocusMinutes: 1,
		BreakMinutes: 1,
	})
	drainCmds(t, m, m.Init())

	// Toggle cycle 'c': 1/1 -> 50/10 -> 1/1
	sendKey(t, m, keyRunes("c"))
	if m.totalSecs != 50*60 {
		t.Fatalf("expected 50m cycle after 'c', got %d secs", m.totalSecs)
	}
	sendKey(t, m, keyRunes("c"))
	if m.totalSecs != 60 {
		t.Fatalf("expected 1m cycle back after second 'c', got %d secs", m.totalSecs)
	}

	// Start timer with 't' (note: don't execute tea.Tick(1s) synchronously).
	_, startCmd := m.Update(keyRunes("t"))
	if !m.timerRunning || startCmd == nil {
		t.Fatalf("expected timerRunning=true and non-nil tick cmd")
	}

	// Simulate ticks down to 1 remaining second.
	m.remainingSecs = 2
	_, cmd1 := m.Update(pomodoroTickMsg{gen: m.timerGen, at: time.Now()})
	if m.remainingSecs != 1 || m.timerPhase != "FOCUS" || cmd1 == nil {
		t.Fatalf("expected remaining=1 FOCUS after first tick, got rem=%d phase=%s", m.remainingSecs, m.timerPhase)
	}

	// Tick to zero -> alternates FOCUS -> BREAK, resets remainingSecs to BreakMinutes*60, and includes bellCmd!
	_, cmdZero := m.Update(pomodoroTickMsg{gen: m.timerGen, at: time.Now()})
	if m.timerPhase != "BREAK" || m.remainingSecs != 60 {
		t.Fatalf("expected phase BREAK and remaining=60 at zero, got phase=%s rem=%d", m.timerPhase, m.remainingSecs)
	}
	if cmdZero == nil {
		t.Fatalf("expected batch command with bell and next tick")
	}
	batchMsg, ok := cmdZero().(tea.BatchMsg)
	if !ok || len(batchMsg) < 2 {
		t.Fatalf("expected BatchMsg containing bellCmd and tickCmd, got %T", cmdZero())
	}
	// Execute ONLY the first command in batch (bellCmd = tea.Printf("\a")), verifying it runs cleanly without panic.
	_ = batchMsg[0]()

	pomoEvts := bus.EventsOf(contracts.EvtPomodoroUpdated)
	if len(pomoEvts) < 3 {
		t.Fatalf("expected EvtPomodoroUpdated events published, got %d", len(pomoEvts))
	}
	lastPayload, ok := pomoEvts[len(pomoEvts)-1].Payload.(contracts.PomodoroStatusPayload)
	if !ok || lastPayload.Phase != "BREAK" {
		t.Fatalf("expected last PomodoroStatusPayload phase BREAK, got %+v", pomoEvts[len(pomoEvts)-1].Payload)
	}

	// Pause timer with Enter
	_, pauseCmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.timerRunning || pauseCmd != nil {
		t.Fatalf("expected Enter to pause timer")
	}
}

func TestEnergyAdaptationEvent(t *testing.T) {
	bus := newMockBus()
	m := New(Config{
		Styles: newTestStyles(t, false),
		Bus:    bus,
	})

	// Low energy (EnergyLevel <= 2)
	bus.Publish(contracts.DomainEvent{
		Topic:  contracts.EvtHealthEnergyLogged,
		Source: contracts.ModHealthPsi,
		Payload: contracts.HealthEnergyPayload{
			Date:        "2026-12-14",
			SleepHours:  7.5,
			EnergyLevel: 2,
		},
	})
	plainLowE := ui.StripANSI(m.View(100, 30))
	if !strings.Contains(plainLowE, "Baixa energia") || !strings.Contains(plainLowE, "1-2 focos leves") {
		t.Fatalf("expected low-energy suggestion in view:\n%s", plainLowE)
	}

	// Normal energy (EnergyLevel 4, SleepHours 7.5) clears warning
	bus.Publish(contracts.DomainEvent{
		Topic:  contracts.EvtHealthEnergyLogged,
		Source: contracts.ModHealthPsi,
		Payload: contracts.HealthEnergyPayload{
			Date:        "2026-12-14",
			SleepHours:  7.5,
			EnergyLevel: 4,
		},
	})
	plainNorm := ui.StripANSI(m.View(100, 30))
	if strings.Contains(plainNorm, "Baixa energia") {
		t.Fatalf("expected low-energy warning to clear when energy/sleep normal:\n%s", plainNorm)
	}

	// Short sleep (SleepHours < 6) triggers warning even if EnergyLevel == 3
	bus.Publish(contracts.DomainEvent{
		Topic:  contracts.EvtHealthEnergyLogged,
		Source: contracts.ModHealthPsi,
		Payload: contracts.HealthEnergyPayload{
			Date:        "2026-12-14",
			SleepHours:  5.0,
			EnergyLevel: 3,
		},
	})
	plainLowSleep := ui.StripANSI(m.View(100, 30))
	if !strings.Contains(plainLowSleep, "Baixa energia") {
		t.Fatalf("expected low-sleep warning when SleepHours < 6:\n%s", plainLowSleep)
	}
}

func TestInboxTriageAndQuickCaptureEvent(t *testing.T) {
	bus := newMockBus()
	store := &mockTaskStore{}
	search := newMockSearch()

	m := New(Config{
		Styles: newTestStyles(t, false),
		Bus:    bus,
		Tasks:  store,
		Search: search,
	})
	drainCmds(t, m, m.Init())

	// Simulate Ctrl+Space Quick Capture persisting to TaskStore and emitting EvtQuickCaptureCreated.
	t1, _ := store.CreateTask(contracts.Task{Title: "Ideia A", Context: contracts.CtxDEV, Status: contracts.TaskStatusInbox})
	t2, _ := store.CreateTask(contracts.Task{Title: "Ideia B", Context: contracts.CtxDOC, Status: contracts.TaskStatusInbox})
	t3, _ := store.CreateTask(contracts.Task{Title: "Ideia C", Context: contracts.CtxTDAH, Status: contracts.TaskStatusInbox})
	bus.Publish(contracts.DomainEvent{
		Topic:   contracts.EvtQuickCaptureCreated,
		Source:  contracts.ModTDAH,
		Payload: contracts.QuickCapturePayload{TaskID: t1.ID, Title: t1.Title, Context: t1.Context},
	})

	// Open Inbox Triage with 'i'
	sendKey(t, m, keyRunes("i"))
	if m.mode != modeInboxTriage {
		t.Fatalf("expected modeInboxTriage, got %v", m.mode)
	}
	view := m.View(100, 30)
	assertRNF02(t, view)
	if !strings.Contains(ui.StripANSI(view), "Ideia A") {
		t.Fatalf("expected Ideia A in Inbox Triage modal:\n%s", ui.StripANSI(view))
	}

	// 'f' promotes Ideia A to FOCUS
	sendKey(t, m, keyRunes("f"))
	got1, _ := store.GetTask(t1.ID)
	if got1.Status != contracts.TaskStatusFocus {
		t.Fatalf("expected Ideia A status FOCUS, got %q", got1.Status)
	}

	// 't' moves Ideia B to TODO
	sendKey(t, m, keyRunes("t"))
	got2, _ := store.GetTask(t2.ID)
	if got2.Status != contracts.TaskStatusTodo {
		t.Fatalf("expected Ideia B status TODO, got %q", got2.Status)
	}

	// 'x' archives Ideia C
	sendKey(t, m, keyRunes("x"))
	got3, _ := store.GetTask(t3.ID)
	if got3.Status != contracts.TaskStatusArchived {
		t.Fatalf("expected Ideia C status ARCHIVED, got %q", got3.Status)
	}
	if len(search.deleted) == 0 {
		t.Fatalf("expected archived task deleted from SearchRegistry")
	}

	// 'Esc' closes Inbox Triage
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyEsc})
	if m.mode != modeNormal {
		t.Fatalf("expected modeNormal after Esc")
	}
}

func TestGuidedClosingRitualThreeSteps(t *testing.T) {
	store := &mockTaskStore{
		routines: []contracts.RoutineItem{
			{ID: 1, Title: "Agua", Done: true},
		},
	}
	_, _ = store.CreateTask(contracts.Task{Title: "Feito hoje", Context: contracts.CtxDEV, Status: contracts.TaskStatusDone})
	inb, _ := store.CreateTask(contracts.Task{Title: "Inbox pendente", Context: contracts.CtxDOC, Status: contracts.TaskStatusInbox})
	todo, _ := store.CreateTask(contracts.Task{Title: "Foco de amanha", Context: contracts.CtxPSI, Status: contracts.TaskStatusTodo})

	m := New(Config{
		Styles: newTestStyles(t, false),
		Tasks:  store,
	})
	drainCmds(t, m, m.Init())

	// Open Ritual with 'r' -> Step 1: Review done
	sendKey(t, m, keyRunes("r"))
	if m.mode != modeRitual || m.ritualStep != ritualStepReviewDone {
		t.Fatalf("expected ritualStepReviewDone, got mode=%v step=%v", m.mode, m.ritualStep)
	}
	v1 := m.View(100, 30)
	assertRNF02(t, v1)
	if !strings.Contains(ui.StripANSI(v1), "1. Revisar concluidas hoje") || !strings.Contains(ui.StripANSI(v1), "Feito hoje") {
		t.Fatalf("expected step 1 content in ritual view:\n%s", ui.StripANSI(v1))
	}

	// Advance to Step 2: Triage inbox
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.ritualStep != ritualStepTriageInbox {
		t.Fatalf("expected ritualStepTriageInbox, got %v", m.ritualStep)
	}
	v2 := m.View(100, 30)
	assertRNF02(t, v2)
	if !strings.Contains(ui.StripANSI(v2), "2. Triar Inbox pendente") || !strings.Contains(ui.StripANSI(v2), "Inbox pendente") {
		t.Fatalf("expected step 2 content in ritual view:\n%s", ui.StripANSI(v2))
	}
	// Triage inbox item to TODO with 't'
	sendKey(t, m, keyRunes("t"))
	gotInb, _ := store.GetTask(inb.ID)
	if gotInb.Status != contracts.TaskStatusTodo {
		t.Fatalf("expected inbox item moved to TODO in ritual step 2, got %q", gotInb.Status)
	}

	// Advance to Step 3: Choose tomorrow's 3 focuses
	sendKey(t, m, keyRunes("n"))
	if m.ritualStep != ritualStepTomorrowFocus {
		t.Fatalf("expected ritualStepTomorrowFocus, got %v", m.ritualStep)
	}
	v3 := m.View(100, 30)
	assertRNF02(t, v3)
	if !strings.Contains(ui.StripANSI(v3), "3. Escolher os 3 focos de amanha") {
		t.Fatalf("expected step 3 header in ritual view:\n%s", ui.StripANSI(v3))
	}

	// Move down to "Foco de amanha" (since triaged inbox item is first in TODO) and toggle into tomorrow's focus with Space
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyDown})
	sendKey(t, m, tea.KeyMsg{Type: tea.KeySpace})
	gotTodo, _ := store.GetTask(todo.ID)
	if gotTodo.Status != contracts.TaskStatusFocus {
		t.Fatalf("expected tomorrow focus selected in step 3, got %q", gotTodo.Status)
	}

	// Finish ritual with Enter
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.mode != modeNormal {
		t.Fatalf("expected modeNormal after finishing ritual")
	}
}

func TestTunnelModeViewAndActions(t *testing.T) {
	store := &mockTaskStore{}
	f1, _ := store.CreateTask(contracts.Task{
		Title:   "Escrever testes de migracao (SQLite)",
		Context: contracts.CtxDEV,
		Status:  contracts.TaskStatusFocus,
	})

	m := New(Config{
		Styles:       newTestStyles(t, false),
		Tasks:        store,
		FocusMinutes: 25,
	})
	drainCmds(t, m, m.Init())

	m.SetTunnelMode(true)
	if !m.IsTunnelMode() {
		t.Fatalf("expected IsTunnelMode() == true")
	}

	m.remainingSecs = 18*60 + 42
	for _, sz := range []struct{ w, h int }{{80, 24}, {100, 30}} {
		tv := m.RenderTunnelView(sz.w, sz.h)
		assertRNF02(t, tv)
		assertExactDimensions(t, tv, sz.w, sz.h)

		plain := ui.StripANSI(tv)
		for _, want := range []string{
			"[ MODO TUNEL - FOCO UNICO ]",
			"Escrever testes de migracao (SQLite)",
			"18:42 / 25:00",
			"[Space] Pausar/Retomar  [x] Concluir  [F11] Sair do Tunel",
		} {
			if !strings.Contains(plain, want) {
				t.Fatalf("tunnel view %dx%d missing %q:\n%s", sz.w, sz.h, want, plain)
			}
		}
		if !strings.Contains(plain, "\u2588") || !strings.Contains(plain, "\u2591") {
			t.Fatalf("expected block progress bar chars in tunnel view:\n%s", plain)
		}
	}

	// Space toggles timer in tunnel mode
	_, tickCmd := m.Update(tea.KeyMsg{Type: tea.KeySpace})
	if !m.timerRunning || tickCmd == nil {
		t.Fatalf("expected Space in Tunnel Mode to start timer")
	}
	sendKey(t, m, tea.KeyMsg{Type: tea.KeySpace})
	if m.timerRunning {
		t.Fatalf("expected second Space in Tunnel Mode to pause timer")
	}

	// 'x' concludes active focus in tunnel mode
	sendKey(t, m, keyRunes("x"))
	gotF1, _ := store.GetTask(f1.ID)
	if gotF1.Status != contracts.TaskStatusDone {
		t.Fatalf("expected 'x' in Tunnel Mode to conclude task, got %q", gotF1.Status)
	}

	// F11 exits tunnel mode when handled directly
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyF11})
	if m.IsTunnelMode() {
		t.Fatalf("expected F11 to exit tunnel mode")
	}
}

func TestResponsiveViewsAndRNF02AcrossThemes(t *testing.T) {
	store := &mockTaskStore{
		routines: []contracts.RoutineItem{
			{ID: 1, Title: "Cafe e agua (sem acento no test)", Done: true},
			{ID: 2, Title: "Preparação clínica com acentos çãé", Done: false},
		},
	}
	f1, _ := store.CreateTask(contracts.Task{
		Title:   "Tarefa com título acentuado çãõ",
		Context: contracts.CtxDEV,
		Status:  contracts.TaskStatusFocus,
	})
	_, _ = store.CreateTask(contracts.Task{
		Title:        "Sub-passo inicial",
		Context:      contracts.CtxDEV,
		Status:       contracts.TaskStatusTodo,
		ParentTaskID: &f1.ID,
	})
	_, _ = store.CreateTask(contracts.Task{
		Title:         "Tarefa zumbi antiga",
		Context:       contracts.CtxTDAH,
		Status:        contracts.TaskStatusZombie,
		PostponeCount: 5,
	})
	_, _ = store.CreateTask(contracts.Task{
		Title:   "Inbox rápida",
		Context: contracts.CtxPSI,
		Status:  contracts.TaskStatusInbox,
	})

	for _, ansi16 := range []bool{false, true} {
		styles := newTestStyles(t, ansi16)
		m := New(Config{Styles: styles, Tasks: store})
		drainCmds(t, m, m.Init())

		for _, sz := range []struct{ w, h int }{{80, 24}, {100, 30}, {40, 12}} {
			v := m.View(sz.w, sz.h)
			assertRNF02(t, v)
			assertExactDimensions(t, v, sz.w, sz.h)
		}

		// Also verify modals at 80x24 and 100x30
		for _, key := range []string{"v", "i", "r"} {
			sendKey(t, m, keyRunes(key))
			for _, sz := range []struct{ w, h int }{{80, 24}, {100, 30}} {
				mv := m.View(sz.w, sz.h)
				assertRNF02(t, mv)
				assertExactDimensions(t, mv, sz.w, sz.h)
			}
			sendKey(t, m, tea.KeyMsg{Type: tea.KeyEsc})
		}
	}
}

func TestConcurrentBusAndRenderRace(t *testing.T) {
	bus := newMockBus()
	store := &mockTaskStore{}
	_, _ = store.CreateTask(contracts.Task{Title: "Foco concorrente", Context: contracts.CtxDEV, Status: contracts.TaskStatusFocus})

	m := New(Config{
		Styles: newTestStyles(t, false),
		Bus:    bus,
		Tasks:  store,
	})
	drainCmds(t, m, m.Init())

	var wg sync.WaitGroup
	for g := 0; g < 6; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 30; i++ {
				bus.Publish(contracts.DomainEvent{
					Topic:  contracts.EvtHealthEnergyLogged,
					Source: contracts.ModHealthPsi,
					Payload: contracts.HealthEnergyPayload{
						EnergyLevel: (i % 5) + 1,
						SleepHours:  float64(4 + (i % 5)),
					},
				})
				bus.Publish(contracts.DomainEvent{
					Topic:  contracts.EvtQuickCaptureCreated,
					Source: contracts.ModTDAH,
					Payload: contracts.QuickCapturePayload{
						TaskID:  int64(1000 + id*100 + i),
						Title:   fmt.Sprintf("Cap %d-%d", id, i),
						Context: contracts.CtxTDAH,
					},
				})
			}
		}(g)
	}

	for i := 0; i < 40; i++ {
		_, _ = m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
		_ = m.View(100, 30)
		_ = m.RenderTunnelView(80, 24)
	}
	wg.Wait()
	assertRNF02(t, m.View(100, 30))
}
