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

// --- Mocks para testes unitários do módulo TDAH ---

// mockBus simula contracts.EventBus com proteção de RWMutex para validar eventos
// publicados e recebidos (EvtHealthEnergyLogged, EvtQuickCaptureCreated, EvtPomodoroUpdated) (RF-CORE-04).
type mockBus struct {
	mu       sync.RWMutex
	handlers map[contracts.EventTopic][]contracts.EventHandler
	events   []contracts.DomainEvent
}

// newMockBus inicializa um mockBus com mapa de inscritos pronto.
func newMockBus() *mockBus {
	return &mockBus{
		handlers: make(map[contracts.EventTopic][]contracts.EventHandler),
	}
}

// Subscribe registra handler para topic no barramento simulado.
func (b *mockBus) Subscribe(topic contracts.EventTopic, handler contracts.EventHandler) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.handlers[topic] = append(b.handlers[topic], handler)
}

// Publish registra ev e invoca os handlers inscritos fora da trava de leitura.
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

// EventsOf filtra os eventos publicados até o momento pelo tópico solicitado.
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

// mockTaskStore simula contracts.TaskStore em memória protegida por mutex para testar
// focos, subtarefas, adiamentos/zumbis e reset diário de rotinas (RF-TDAH-01 a RF-TDAH-08).
type mockTaskStore struct {
	mu           sync.Mutex
	nextTaskID   int64
	nextRoutID   int64
	tasks        []contracts.Task
	routines     []contracts.RoutineItem
	resetCalls   []string
	lastResetDay string
}

// CreateTask persiste t em memória atribuindo ID sequencial.
func (s *mockTaskStore) CreateTask(t contracts.Task) (contracts.Task, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.nextTaskID++
	t.ID = s.nextTaskID
	s.tasks = append(s.tasks, t)
	return t, nil
}

// UpdateTask atualiza a tarefa correspondente pelo ID ou retorna erro se ausente.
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

// GetTask recupera uma tarefa específica pelo ID.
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

// ListTasks retorna tarefas filtradas pelos critérios de contracts.TaskFilter.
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

// DeleteTask exclui a tarefa pelo ID do armazenamento simulado.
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

// IncrementPostpone incrementa PostponeCount e promove automaticamente para ZOMBIE em >= 3 (RF-TDAH-07).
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

// ListSubtasks lista os micro-passos vinculados à tarefa-pai parentID (RF-TDAH-03).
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

// ListRoutines devolve uma cópia segura das rotinas recorrentes do dia (RF-TDAH-06).
func (s *mockTaskStore) ListRoutines(today string) ([]contracts.RoutineItem, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]contracts.RoutineItem, len(s.routines))
	copy(out, s.routines)
	return out, nil
}

// ToggleRoutine alterna Done do item de rotina e atualiza ResetDate para today (RF-TDAH-06).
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

// ResetRoutinesIfNewDay registra a chamada e desmarca rotinas quando today difere de lastResetDay (RF-TDAH-06).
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

// CreateRoutine adiciona um novo item de rotina diária atribuindo ID e SortOrder sequenciais (RF-TDAH-06).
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

// mockAI simula contracts.AIService (Ollama local) para testar sugestão de
// micro-passos online e degradação graciosa offline/com erro (RF-TDAH-03, RNF-06).
type mockAI struct {
	available bool
	models    []string
	response  string
	err       error
	calls     []contracts.AIRequest
}

// IsAvailable retorna o estado simulado de conectividade do Ollama.
func (a *mockAI) IsAvailable(ctx context.Context) bool {
	return a.available
}

// ListModels devolve a lista simulada de modelos locais disponíveis.
func (a *mockAI) ListModels(ctx context.Context) ([]string, error) {
	return a.models, nil
}

// Generate registra a requisição e retorna response ou err conforme configurado no teste.
func (a *mockAI) Generate(ctx context.Context, req contracts.AIRequest) (string, error) {
	a.calls = append(a.calls, req)
	if a.err != nil {
		return "", a.err
	}
	return a.response, nil
}

// Embed satisfaz contracts.AIService nos testes do módulo TDAH.
func (a *mockAI) Embed(ctx context.Context, caller contracts.ModuleID, text string) ([]float32, error) {
	return nil, nil
}

// mockSearch simula contracts.SearchRegistry para verificar indexação e remoção ao arquivar (RF-CORE-02).
type mockSearch struct {
	mu      sync.Mutex
	upserts map[string]contracts.SearchItem
	deleted []string
}

// newMockSearch constrói um mockSearch com mapa de itens inicializado.
func newMockSearch() *mockSearch {
	return &mockSearch{upserts: make(map[string]contracts.SearchItem)}
}

// Upsert registra ou atualiza item no índice simulado.
func (s *mockSearch) Upsert(item contracts.SearchItem) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.upserts[item.ID] = item
	return nil
}

// Delete remove item pelo id e guarda histórico de exclusões para asserções.
func (s *mockSearch) Delete(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.upserts, id)
	s.deleted = append(s.deleted, id)
	return nil
}

// Query satisfaz contracts.SearchRegistry nos testes do módulo TDAH.
func (s *mockSearch) Query(text string, limit int) ([]contracts.SearchItem, error) {
	return nil, nil
}

// --- Helpers de teste ---

// newTestStyles cria estilos Lipgloss em modo TrueColor ou ANSI 16 isolando o perfil global (RNF-01).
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

// drainCmds executa comandos Bubble Tea síncronos/em lote sobre m com limite de passos.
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

// sendKey envia uma tecla a m.Update e drena os comandos assíncronos decorrentes.
func sendKey(t *testing.T, m *Module, k tea.KeyMsg) {
	t.Helper()
	_, cmd := m.Update(k)
	drainCmds(t, m, cmd)
}

// keyRunes constrói um tea.KeyMsg de runas para uso conciso nos testes.
func keyRunes(s string) tea.KeyMsg {
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)}
}

// typeString simula a digitação sequencial dos caracteres de s no módulo m.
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

// assertExactDimensions verifica se a saída renderizada possui exatamente wantW x wantH células (RNF-04).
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

// assertRNF02 garante ausência de emojis, Nerd Fonts ou caracteres fora de RNF-02.
func assertRNF02(t *testing.T, view string) {
	t.Helper()
	if err := ui.ValidateRNF02(view); err != nil {
		t.Fatalf("RNF-02 violation: %v\nplain:\n%s", err, ui.StripANSI(view))
	}
}

// --- Suíte de testes ---

// TestModuleMetadataAndInterfaces valida ID, título ASCII, token ctx_tdah,
// dicas contextuais RNF-02 e implementação das interfaces contratuais.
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

// TestMaxThreeFocusesAndPickerSwap valida a regra dos 3 focos diários, ocultação do
// backlog na tela principal e substituição em 2 etapas pelo seletor 'v' (RF-TDAH-02).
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

	// Caso A: store possui > 3 focos (5) -> UI limita estritamente a 3 focos visíveis e oculta backlog.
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

	// Rebaixa os focos excedentes 4 e 5 para TODO antes de testar troca e promoção direta.
	_ = store.UpdateTask(contracts.Task{ID: 4, Title: "Foco 4", Context: contracts.CtxDEV, Status: contracts.TaskStatusTodo, Priority: 6})
	_ = store.UpdateTask(contracts.Task{ID: 5, Title: "Foco 5", Context: contracts.CtxDEV, Status: contracts.TaskStatusTodo, Priority: 5})
	drainCmds(t, m, m.OnFocus())

	// Pressiona 'v' -> abre o seletor, escolhe "Tarefa Backlog A" e troca com "Foco 1" na etapa 2.
	sendKey(t, m, keyRunes("v"))
	if m.mode != modeFocusPicker {
		t.Fatalf("expected modeFocusPicker, got %v", m.mode)
	}
	pickerView := m.View(100, 30)
	assertRNF02(t, pickerView)
	if !strings.Contains(ui.StripANSI(pickerView), "Tarefa Backlog A") {
		t.Fatalf("expected TODO candidate in picker:\n%s", ui.StripANSI(pickerView))
	}

	// Etapa 1: desce duas linhas (Foco 4 e Foco 5) até "Tarefa Backlog A" e avança para substituição (3/3 ocupados).
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyDown})
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyDown})
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.pickerStep != pickerStepReplace {
		t.Fatalf("expected pickerStepReplace when 3 focuses already active")
	}

	// Etapa 2: Enter substitui o primeiro foco ("Foco 1").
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

	// Testa promoção direta quando há < 3 focos: conclui um foco com Space e promove outro.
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

// TestZombieDetectionPostponeBreakdownAndArchive verifica a detecção de tarefas
// zumbis ao atingir 3 adiamentos ('p'), badge [!], quebra em 3 micro-passos com
// reativação ('k') e arquivamento sem penalidade ('x') (RF-TDAH-07).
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

	// Inicialmente z2 (4x) aparece no painel de tarefas zumbis.
	plain := ui.StripANSI(m.View(100, 30))
	if !strings.Contains(plain, "[!] Atualizar curriculo (4x)") {
		t.Fatalf("expected zombie badge '[!] Atualizar curriculo (4x)' in view:\n%s", plain)
	}

	// Adia f1 (PostponeCount 2 -> 3): deve virar ZOMBIE automaticamente.
	sendKey(t, m, keyRunes("p"))
	gotF1, _ := store.GetTask(f1.ID)
	if gotF1.PostponeCount != 3 || gotF1.Status != contracts.TaskStatusZombie {
		t.Fatalf("expected f1 to become ZOMBIE with PostponeCount=3, got %+v", gotF1)
	}
	if len(m.focusTasks) != 0 || len(m.zombieTasks) != 2 {
		t.Fatalf("expected 0 focuses and 2 zombies, got focus=%d zombies=%d", len(m.focusTasks), len(m.zombieTasks))
	}

	// Alterna até o painel de Zumbis (Tab duas vezes: Focos -> Rotinas -> Zumbis).
	sendKey(t, m, keyRunes("tab"))
	sendKey(t, m, keyRunes("tab"))
	if m.activePanel != panelZombies {
		t.Fatalf("expected activePanel=panelZombies, got %v", m.activePanel)
	}

	// Pressiona 'k' no primeiro zumbi -> cria 3 micro-passos e reativa para FOCUS (< 3 focos).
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

	// Pressiona 'x' no zumbi restante -> arquiva sem penalidade.
	remainingZombieID := m.zombieTasks[0].ID
	sendKey(t, m, keyRunes("x"))
	archived, _ := store.GetTask(remainingZombieID)
	if archived.Status != contracts.TaskStatusArchived {
		t.Fatalf("expected zombie archived via 'x', got status %q", archived.Status)
	}
	_ = z2
}

// TestRoutinesResetOnNewDayAndToggle testa marcação, criação ('n') e reset
// automático do checklist de rotinas na mudança de data (RF-TDAH-06).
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

	// Alterna para o painel de rotinas e marca a primeira rotina com Space.
	sendKey(t, m, keyRunes("tab"))
	if m.activePanel != panelRoutines {
		t.Fatalf("expected panelRoutines, got %v", m.activePanel)
	}
	sendKey(t, m, tea.KeyMsg{Type: tea.KeySpace})
	if !m.routines[0].Done {
		t.Fatalf("expected routine 1 to be Done=true after Space")
	}

	// Adiciona nova rotina com 'n'.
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

	// Avança para o dia seguinte e chama OnFocus() -> rotinas devem reiniciar com Done=false.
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

// TestMicroStepsOnlineAIAndOfflineDegradation valida adição manual ('a'), alternância
// de sub-passo, decomposição via AIService (Ollama) com CallerModule=ModTDAH e
// fallback local determinístico com AI nula, offline ou com erro (RF-TDAH-03, RNF-06).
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

	// Caso 1: IA local (Ollama) online.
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

	// Micro-passo manual via 'a'.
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

	// Marca o micro-passo manual com Seta Abaixo + Space.
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyDown})
	sendKey(t, m, tea.KeyMsg{Type: tea.KeySpace})
	subsF1, _ = store.ListSubtasks(f1.ID)
	if subsF1[0].Status != contracts.TaskStatusDone {
		t.Fatalf("expected subtask toggled to DONE, got %q", subsF1[0].Status)
	}

	// Gera 3 micro-passos via IA com 'b'.
	sendKey(t, m, keyRunes("b"))
	if len(aiOnline.calls) != 1 || aiOnline.calls[0].CallerModule != contracts.ModTDAH {
		t.Fatalf("expected AI call with CallerModule=ModTDAH, got %+v", aiOnline.calls)
	}
	subsF1, _ = store.ListSubtasks(f1.ID)
	if len(subsF1) != 4 { // 1 manual + 3 da IA
		t.Fatalf("expected 4 total subtasks for f1, got %d", len(subsF1))
	}
	view := m.View(100, 30)
	assertRNF02(t, view)
	if !strings.Contains(ui.StripANSI(view), "\u2514\u2500 [x] Ler contrato atual") {
		t.Fatalf("expected tree branch subtask rendering in view:\n%s", ui.StripANSI(view))
	}

	// Caso 2: IA ausente (nil), offline ou com erro -> degrada graciosamente criando 3 passos locais.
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

// TestPomodoroTimerTicksBellAndPhaseTransition valida alternância de ciclo ('c'),
// início/pausa ('t'/Enter), transição FOCUS->BREAK ao zerar, disparo do sinal BEL (\a)
// e emissão de EvtPomodoroUpdated no barramento (RF-TDAH-04, RF-CORE-04).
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

	// Alterna ciclo com 'c': 1/1 -> 50/10 -> 1/1.
	sendKey(t, m, keyRunes("c"))
	if m.totalSecs != 50*60 {
		t.Fatalf("expected 50m cycle after 'c', got %d secs", m.totalSecs)
	}
	sendKey(t, m, keyRunes("c"))
	if m.totalSecs != 60 {
		t.Fatalf("expected 1m cycle back after second 'c', got %d secs", m.totalSecs)
	}

	// Inicia o timer com 't' (sem executar tea.Tick(1s) sincronamente).
	_, startCmd := m.Update(keyRunes("t"))
	if !m.timerRunning || startCmd == nil {
		t.Fatalf("expected timerRunning=true and non-nil tick cmd")
	}

	// Simula ticks até restar 1 segundo.
	m.remainingSecs = 2
	_, cmd1 := m.Update(pomodoroTickMsg{gen: m.timerGen, at: time.Now()})
	if m.remainingSecs != 1 || m.timerPhase != "FOCUS" || cmd1 == nil {
		t.Fatalf("expected remaining=1 FOCUS after first tick, got rem=%d phase=%s", m.remainingSecs, m.timerPhase)
	}

	// Tick ao zerar -> alterna FOCUS -> BREAK, reinicia remainingSecs e inclui bellCmd no BatchMsg.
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
	// Executa apenas o primeiro comando do batch (bellCmd = tea.Printf("\a")) garantindo ausência de panic.
	_ = batchMsg[0]()

	pomoEvts := bus.EventsOf(contracts.EvtPomodoroUpdated)
	if len(pomoEvts) < 3 {
		t.Fatalf("expected EvtPomodoroUpdated events published, got %d", len(pomoEvts))
	}
	lastPayload, ok := pomoEvts[len(pomoEvts)-1].Payload.(contracts.PomodoroStatusPayload)
	if !ok || lastPayload.Phase != "BREAK" {
		t.Fatalf("expected last PomodoroStatusPayload phase BREAK, got %+v", pomoEvts[len(pomoEvts)-1].Payload)
	}

	// Pausa o cronômetro com Enter.
	_, pauseCmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.timerRunning || pauseCmd != nil {
		t.Fatalf("expected Enter to pause timer")
	}
}

// TestEnergyAdaptationEvent verifica a assinatura de EvtHealthEnergyLogged para
// exibir e limpar o alerta adaptativo de baixa energia ou sono curto (RF-CORE-04, RF-PSI-05).
func TestEnergyAdaptationEvent(t *testing.T) {
	bus := newMockBus()
	m := New(Config{
		Styles: newTestStyles(t, false),
		Bus:    bus,
	})
	m.nowFn = func() time.Time { return time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC) }

	// Energia baixa (EnergyLevel <= 2).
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

	// Energia normal (EnergyLevel 4, SleepHours 7.5) limpa o alerta.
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

	// Sono curto (SleepHours < 6) também aciona o aviso mesmo com EnergyLevel == 3.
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

// TestInboxTriageAndQuickCaptureEvent valida a integração com EvtQuickCaptureCreated
// (Ctrl+Space) e o fluxo do modal de triagem 'i' (Foco, TODO, Arquivar e limpeza de busca) (RF-TDAH-01).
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

	// Simula Captura Rápida Ctrl+Space persistindo na TaskStore e publicando EvtQuickCaptureCreated.
	t1, _ := store.CreateTask(contracts.Task{Title: "Ideia A", Context: contracts.CtxDEV, Status: contracts.TaskStatusInbox})
	t2, _ := store.CreateTask(contracts.Task{Title: "Ideia B", Context: contracts.CtxDOC, Status: contracts.TaskStatusInbox})
	t3, _ := store.CreateTask(contracts.Task{Title: "Ideia C", Context: contracts.CtxTDAH, Status: contracts.TaskStatusInbox})
	bus.Publish(contracts.DomainEvent{
		Topic:   contracts.EvtQuickCaptureCreated,
		Source:  contracts.ModTDAH,
		Payload: contracts.QuickCapturePayload{TaskID: t1.ID, Title: t1.Title, Context: t1.Context},
	})

	// Abre a triagem da Inbox com 'i'.
	sendKey(t, m, keyRunes("i"))
	if m.mode != modeInboxTriage {
		t.Fatalf("expected modeInboxTriage, got %v", m.mode)
	}
	view := m.View(100, 30)
	assertRNF02(t, view)
	if !strings.Contains(ui.StripANSI(view), "Ideia A") {
		t.Fatalf("expected Ideia A in Inbox Triage modal:\n%s", ui.StripANSI(view))
	}

	// 'f' promove Ideia A para FOCUS.
	sendKey(t, m, keyRunes("f"))
	got1, _ := store.GetTask(t1.ID)
	if got1.Status != contracts.TaskStatusFocus {
		t.Fatalf("expected Ideia A status FOCUS, got %q", got1.Status)
	}

	// 't' move Ideia B para TODO.
	sendKey(t, m, keyRunes("t"))
	got2, _ := store.GetTask(t2.ID)
	if got2.Status != contracts.TaskStatusTodo {
		t.Fatalf("expected Ideia B status TODO, got %q", got2.Status)
	}

	// 'x' arquiva Ideia C e remove do SearchRegistry.
	sendKey(t, m, keyRunes("x"))
	got3, _ := store.GetTask(t3.ID)
	if got3.Status != contracts.TaskStatusArchived {
		t.Fatalf("expected Ideia C status ARCHIVED, got %q", got3.Status)
	}
	if len(search.deleted) == 0 {
		t.Fatalf("expected archived task deleted from SearchRegistry")
	}

	// 'Esc' fecha a triagem da Inbox.
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyEsc})
	if m.mode != modeNormal {
		t.Fatalf("expected modeNormal after Esc")
	}
}

// TestGuidedClosingRitualThreeSteps percorre as 3 etapas do Ritual Guiado de
// Encerramento ('r'): revisar concluídas, triar Inbox e escolher focos de amanhã (RF-TDAH-08).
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

	// Abre o Ritual com 'r' -> Etapa 1: revisar concluídas.
	sendKey(t, m, keyRunes("r"))
	if m.mode != modeRitual || m.ritualStep != ritualStepReviewDone {
		t.Fatalf("expected ritualStepReviewDone, got mode=%v step=%v", m.mode, m.ritualStep)
	}
	v1 := m.View(100, 30)
	assertRNF02(t, v1)
	if !strings.Contains(ui.StripANSI(v1), "1. Revisar concluidas hoje") || !strings.Contains(ui.StripANSI(v1), "Feito hoje") {
		t.Fatalf("expected step 1 content in ritual view:\n%s", ui.StripANSI(v1))
	}

	// Avança para a Etapa 2: triagem da Inbox.
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.ritualStep != ritualStepTriageInbox {
		t.Fatalf("expected ritualStepTriageInbox, got %v", m.ritualStep)
	}
	v2 := m.View(100, 30)
	assertRNF02(t, v2)
	if !strings.Contains(ui.StripANSI(v2), "2. Triar Inbox pendente") || !strings.Contains(ui.StripANSI(v2), "Inbox pendente") {
		t.Fatalf("expected step 2 content in ritual view:\n%s", ui.StripANSI(v2))
	}
	// Move item da Inbox para TODO com 't'.
	sendKey(t, m, keyRunes("t"))
	gotInb, _ := store.GetTask(inb.ID)
	if gotInb.Status != contracts.TaskStatusTodo {
		t.Fatalf("expected inbox item moved to TODO in ritual step 2, got %q", gotInb.Status)
	}

	// Avança para a Etapa 3: escolher os 3 focos de amanhã.
	sendKey(t, m, keyRunes("n"))
	if m.ritualStep != ritualStepTomorrowFocus {
		t.Fatalf("expected ritualStepTomorrowFocus, got %v", m.ritualStep)
	}
	v3 := m.View(100, 30)
	assertRNF02(t, v3)
	if !strings.Contains(ui.StripANSI(v3), "3. Escolher os 3 focos de amanha") {
		t.Fatalf("expected step 3 header in ritual view:\n%s", ui.StripANSI(v3))
	}

	// Desce até "Foco de amanha" (após o item triado) e marca como foco com Space.
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyDown})
	sendKey(t, m, tea.KeyMsg{Type: tea.KeySpace})
	gotTodo, _ := store.GetTask(todo.ID)
	if gotTodo.Status != contracts.TaskStatusFocus {
		t.Fatalf("expected tomorrow focus selected in step 3, got %q", gotTodo.Status)
	}

	// Conclui o ritual com Enter.
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.mode != modeNormal {
		t.Fatalf("expected modeNormal after finishing ritual")
	}
}

// TestTunnelModeViewAndActions testa RenderTunnelView, controle de timer por Space,
// conclusão da tarefa em foco com 'x' e saída do Modo Túnel com F11 (RF-TDAH-05, RNF-02).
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

	// Space alterna início e pausa do timer no Modo Túnel.
	_, tickCmd := m.Update(tea.KeyMsg{Type: tea.KeySpace})
	if !m.timerRunning || tickCmd == nil {
		t.Fatalf("expected Space in Tunnel Mode to start timer")
	}
	sendKey(t, m, tea.KeyMsg{Type: tea.KeySpace})
	if m.timerRunning {
		t.Fatalf("expected second Space in Tunnel Mode to pause timer")
	}

	// 'x' conclui o foco ativo no Modo Túnel.
	sendKey(t, m, keyRunes("x"))
	gotF1, _ := store.GetTask(f1.ID)
	if gotF1.Status != contracts.TaskStatusDone {
		t.Fatalf("expected 'x' in Tunnel Mode to conclude task, got %q", gotF1.Status)
	}

	// F11 encerra o Modo Túnel quando tratado diretamente pelo módulo.
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyF11})
	if m.IsTunnelMode() {
		t.Fatalf("expected F11 to exit tunnel mode")
	}
}

// TestResponsiveViewsAndRNF02AcrossThemes garante conformidade RNF-02 e dimensões
// exatas em diferentes larguras e modais tanto em TrueColor quanto em ANSI 16 (RNF-01, RNF-04).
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

		// Verifica também os modais v, i e r em 80x24 e 100x30.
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

// TestConcurrentBusAndRenderRace exercita publicações concorrentes no EventBus em
// paralelo com renderizações e redimensionamentos sob detector -race (RF-CORE-04, RNF-04).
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

// syncBellWriter atua como io.Writer protegido por mutex para capturar BEL (\a) nos testes -race.
type syncBellWriter struct {
	mu  sync.Mutex
	buf strings.Builder
}

// Write grava bytes recebidos de TerminalOut sob exclusão mútua.
func (w *syncBellWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.Write(p)
}

// String retorna o conteúdo capturado até o momento de forma segura para corridas.
func (w *syncBellWriter) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.String()
}

// errTriageTaskStore envolve mockTaskStore para injetar falha em UpdateTask sem afetar leitura.
type errTriageTaskStore struct {
	*mockTaskStore
	updateErr error
}

// UpdateTask retorna updateErr quando configurado antes de delegar ao mockTaskStore.
func (s *errTriageTaskStore) UpdateTask(t contracts.Task) error {
	if s.updateErr != nil {
		return s.updateErr
	}
	return s.mockTaskStore.UpdateTask(t)
}

// TestPomodoroDriftBellClearTargetAndTunnelBox valida TerminalOut BEL, cálculo de
// elapsed time sem drift no Pomodoro, limpeza do timer ao concluir/adiar alvo,
// NavigateModulePayload ("toggle_timer"/"triage") e alinhamento de bordas no Modo Túnel (RF-TDAH-04, RF-TDAH-05).
func TestPomodoroDriftBellClearTargetAndTunnelBox(t *testing.T) {
	bus := newMockBus()
	bellBuf := &syncBellWriter{}
	store := &mockTaskStore{}
	f1, _ := store.CreateTask(contracts.Task{Title: "Foco Timer", Context: contracts.CtxDEV, Status: contracts.TaskStatusFocus, Priority: 2})
	_, _ = store.CreateTask(contracts.Task{Title: "Inbox Item", Context: contracts.CtxTDAH, Status: contracts.TaskStatusInbox})

	curTime := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	m := New(Config{
		Styles:       newTestStyles(t, false),
		Bus:          bus,
		Tasks:        store,
		TerminalOut:  bellBuf,
		FocusMinutes: 1, // 60s
		BreakMinutes: 5,
	})
	m.nowFn = func() time.Time { return curTime }
	drainCmds(t, m, m.Init())

	// NavigateModulePayload toggle_timer inicia o timer diretamente no alvo f1.
	_, navCmd := m.Update(contracts.NavigateModulePayload{Target: contracts.ModTDAH, SubAction: "toggle_timer"})
	if !m.timerRunning || m.activeTimerID != f1.ID || navCmd == nil {
		t.Fatalf("expected toggle_timer NavigateModulePayload to start timer on f1")
	}

	// Pulso imediato (0s decorridos) ainda decrementa ao menos 1s; salto de 5s decrementa 5s.
	_, _ = m.Update(pomodoroTickMsg{gen: m.timerGen, at: curTime})
	if m.remainingSecs != 59 {
		t.Fatalf("expected min 1s decrement on zero-elapsed tick, got %d", m.remainingSecs)
	}
	curTime = curTime.Add(5 * time.Second)
	_, _ = m.Update(pomodoroTickMsg{gen: m.timerGen, at: curTime})
	if m.remainingSecs != 54 {
		t.Fatalf("expected 5s elapsed decrement without drift, got %d", m.remainingSecs)
	}

	// Ao expirar (> 54s), muda para BREAK e executa bellCmd gravando "\a" em TerminalOut.
	curTime = curTime.Add(60 * time.Second)
	_, expireCmd := m.Update(pomodoroTickMsg{gen: m.timerGen, at: curTime})
	if batch, ok := expireCmd().(tea.BatchMsg); ok && len(batch) > 0 && batch[0] != nil {
		_ = batch[0]()
	}
	if !strings.Contains(bellBuf.String(), "\a") || m.timerPhase != "BREAK" {
		t.Fatalf("expected BEL written to TerminalOut and BREAK phase, bell=%q phase=%s", bellBuf.String(), m.timerPhase)
	}

	// Adiar a tarefa-alvo ('p') deve limpar e pausar o timer vinculado imediatamente.
	sendKey(t, m, keyRunes("p"))
	if m.timerRunning || m.activeTimerID != 0 {
		t.Fatalf("expected clearTimerIfTarget when postponing active timer task")
	}

	// NavigateModulePayload SubAction=="triage" abre modal de triagem da Inbox.
	_, triageCmd := m.Update(contracts.NavigateModulePayload{Target: contracts.ModTDAH, SubAction: "triage"})
	drainCmds(t, m, triageCmd)
	if m.mode != modeInboxTriage {
		t.Fatalf("expected modeInboxTriage after NavigateModulePayload('triage'), got %v", m.mode)
	}
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyEsc})

	// RenderTunnelView não pode ter duas bordas verticais coladas ("││") em linhas em branco.
	tunnel := m.RenderTunnelView(80, 24)
	assertRNF02(t, tunnel)
	assertExactDimensions(t, tunnel, 80, 24)
	if strings.Contains(ui.StripANSI(tunnel), "\u2502\u2502") {
		t.Fatalf("RenderTunnelView blank spacer lines missing innerW padding:\n%s", ui.StripANSI(tunnel))
	}
}

// TestReloadDataPruningMidnightResetFocusCapsAndRitualErrors valida consumo de
// pendingReload em dataLoadedMsg, poda seletiva de pendingCaptures, virada da
// meia-noite em lastRoutineDay, limite de 3 focos ignorando zumbis, excedente
// movido para todoTasks, GetTask em triageTaskCmd, clamp de cursores, erros no
// ritual, localMicroSteps por runas e expiração de alerta de energia por data.
func TestReloadDataPruningMidnightResetFocusCapsAndRitualErrors(t *testing.T) {
	bus := newMockBus()
	base := &mockTaskStore{}
	store := &errTriageTaskStore{mockTaskStore: base}
	day1 := time.Date(2026, 12, 15, 23, 59, 55, 0, time.UTC)
	curTime := day1

	// Cria 4 focos ativos + 1 foco com PostponeCount >= 3 (Zumbi) + 1 rotina + 1 concluída.
	f1, _ := base.CreateTask(contracts.Task{Title: "Foco 1", Context: contracts.CtxDEV, Status: contracts.TaskStatusFocus, Priority: 5})
	_, _ = base.CreateTask(contracts.Task{Title: "Foco 2", Context: contracts.CtxDEV, Status: contracts.TaskStatusFocus, Priority: 4})
	_, _ = base.CreateTask(contracts.Task{Title: "Foco 3", Context: contracts.CtxDEV, Status: contracts.TaskStatusFocus, Priority: 3})
	_, _ = base.CreateTask(contracts.Task{Title: "Foco 4 Excedente", Context: contracts.CtxDEV, Status: contracts.TaskStatusFocus, Priority: 2})
	_, _ = base.CreateTask(contracts.Task{Title: "Zumbi Status Foco", Context: contracts.CtxTDAH, Status: contracts.TaskStatusFocus, PostponeCount: 4})
	_, _ = base.CreateTask(contracts.Task{Title: "Concluida 1", Context: contracts.CtxTDAH, Status: contracts.TaskStatusDone})
	inb, _ := base.CreateTask(contracts.Task{Title: "Inbox para Triar", Context: contracts.CtxTDAH, Status: contracts.TaskStatusInbox})
	base.routines = []contracts.RoutineItem{{ID: 1, Title: "Agua", Done: true, ResetDate: "2026-12-15"}}
	base.lastResetDay = "2026-12-15"

	m := New(Config{
		Styles: newTestStyles(t, false),
		Bus:    bus,
		Tasks:  store,
	})
	m.nowFn = func() time.Time { return curTime }
	drainCmds(t, m, m.Init())

	// Foco 4 excedente deve ter sido preservado em todoTasks e Zumbi separado em zombieTasks.
	if len(m.focusTasks) != 3 || len(m.zombieTasks) != 1 {
		t.Fatalf("expected 3 focuses and 1 zombie, got focus=%d zombie=%d", len(m.focusTasks), len(m.zombieTasks))
	}
	foundSurplus := false
	for _, td := range m.todoTasks {
		if td.Title == "Foco 4 Excedente" {
			foundSurplus = true
			break
		}
	}
	if !foundSurplus {
		t.Fatalf("expected surplus focus moved to todoTasks, got %+v", m.todoTasks)
	}

	// Poda seletiva de pendingCaptures + consumePendingReload mesmo durante dataLoadedMsg.
	m.busMu.Lock()
	m.pendingReload = true
	m.pendingCaptures = []contracts.QuickCapturePayload{
		{TaskID: f1.ID, Title: "Ja no DB", Context: contracts.CtxTDAH},
		{TaskID: 999, Title: "Ainda Pendente", Context: contracts.CtxTDAH},
	}
	m.busMu.Unlock()

	_, followReloadCmd := m.Update(dataLoadedMsg{
		tasks:     []contracts.Task{f1},
		subtasks:  make(map[int64][]contracts.Task),
		loadedDay: "2026-12-15",
	})
	if followReloadCmd == nil {
		t.Fatalf("expected consumePendingReload inside dataLoadedMsg to schedule follow-up loadDataCmd")
	}
	left := m.snapshotPendingCaptures()
	if len(left) != 1 || left[0].TaskID != 999 {
		t.Fatalf("expected only unpersisted capture 999 kept after pruning, got %+v", left)
	}

	// Simula virada de meia-noite no PomodoroTickMsg -> ResetRoutinesIfNewDay disparado para 2026-12-16.
	m.timerRunning = true
	m.timerGen = 1
	m.remainingSecs = 20
	curTime = curTime.Add(10 * time.Second) // 2026-12-16
	_, midnightCmd := m.Update(pomodoroTickMsg{gen: 1, at: curTime})
	drainCmds(t, m, midnightCmd)
	if len(base.resetCalls) < 2 || base.resetCalls[len(base.resetCalls)-1] != "2026-12-16" {
		t.Fatalf("expected midnight rollover ResetRoutinesIfNewDay for 2026-12-16, got %v", base.resetCalls)
	}
	m.timerRunning = false

	// Alerta de baixa energia de ontem ("2026-12-15") expira no novo dia ("2026-12-16").
	bus.Publish(contracts.DomainEvent{
		Topic:  contracts.EvtHealthEnergyLogged,
		Source: contracts.ModHealthPsi,
		Payload: contracts.HealthEnergyPayload{
			Date:        "2026-12-15",
			SleepHours:  4.0,
			EnergyLevel: 1,
		},
	})
	if strings.Contains(ui.StripANSI(m.View(100, 30)), "Baixa energia") {
		t.Fatalf("expected yesterday's low-energy alert to expire on 2026-12-16")
	}

	// Em countActiveFocuses, 2 focos reais + 1 zumbi (Status=Focus, PostponeCount>=3) deve contar 2.
	_ = base.UpdateTask(contracts.Task{ID: f1.ID, Title: f1.Title, Context: f1.Context, Status: contracts.TaskStatusTodo})
	for _, ft := range base.tasks {
		if ft.Title == "Foco 4 Excedente" {
			ft.Status = contracts.TaskStatusTodo
			_ = base.UpdateTask(ft)
		}
	}
	cnt, err := countActiveFocuses(base)
	if err != nil || cnt != 2 {
		t.Fatalf("expected countActiveFocuses==2 excluding zombie focus, got %d (err=%v)", cnt, err)
	}

	// triageTaskCmd busca registro fresco com GetTask (preservando Título atualizado no store).
	updatedInb := inb
	updatedInb.Title = "Titulo Atualizado DB"
	_ = base.UpdateTask(updatedInb)
	staleInb := inb
	staleInb.Title = "Titulo Antigo Stale"
	resMsg := m.triageTaskCmd(staleInb, contracts.TaskStatusTodo, "triado")().(taskOpDoneMsg)
	if resMsg.err != nil {
		t.Fatalf("triageTaskCmd failed: %v", resMsg.err)
	}
	freshAfter, _ := base.GetTask(inb.ID)
	if freshAfter.Title != "Titulo Atualizado DB" || freshAfter.Status != contracts.TaskStatusTodo {
		t.Fatalf("expected triageTaskCmd to preserve fresh DB fields, got %+v", freshAfter)
	}

	// Clamping de replaceCursor e ritualCursor.
	m.replaceCursor = 99
	m.ritualStep = ritualStepReviewDone
	m.ritualCursor = 99
	m.clampCursors()
	if m.replaceCursor >= len(m.focusTasks) || m.ritualCursor > 0 && m.ritualCursor >= len(m.doneTasks) {
		t.Fatalf("expected replaceCursor and ritualCursor clamped cleanly, got %d / %d", m.replaceCursor, m.ritualCursor)
	}

	// Erro em taskOpDoneMsg durante modeRitual preenche ritualMessage.
	m.mode = modeRitual
	_, _ = m.Update(taskOpDoneMsg{err: errors.New("db locked")})
	if !strings.Contains(m.ritualMessage, "db locked") {
		t.Fatalf("expected ritualMessage to display taskOpDoneMsg error, got %q", m.ritualMessage)
	}
	m.mode = modeNormal

	// localMicroSteps trunca por runas preservando título legível e RNF-02.
	steps := localMicroSteps("Revisão estratégica de arquitetura distribuída e observabilidade contínua")
	if len(steps) != 3 || !strings.Contains(steps[0], "...") {
		t.Fatalf("expected rune-truncated localMicroSteps, got %+v", steps)
	}
}

// TestEmptyFocusPickerClosesOnEnterOrQAndShowsHint valida que o Focus Picker
// vazio exibe a dica "[Enter/Esc] Fechar" em conformidade com RNF-02 e fecha
// retornando a modeNormal ao pressionar Enter, Space ou 'q' (RF-TDAH-02, RNF-03).
func TestEmptyFocusPickerClosesOnEnterOrQAndShowsHint(t *testing.T) {
	store := &mockTaskStore{}
	m := New(Config{
		Styles: newTestStyles(t, false),
		Tasks:  store,
	})
	drainCmds(t, m, m.Init())

	// Abre Focus Picker sem tarefas candidatas (TODO/INBOX vazio).
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'v'}})
	if m.mode != modeFocusPicker {
		t.Fatalf("expected modeFocusPicker after 'v', got %v", m.mode)
	}
	view := m.View(100, 30)
	if err := ui.ValidateRNF02(view); err != nil {
		t.Fatalf("RNF-02 violation in empty Focus Picker: %v", err)
	}
	if !strings.Contains(ui.StripANSI(view), "[Enter/Esc] Fechar") {
		t.Fatalf("expected '[Enter/Esc] Fechar' hint in empty Focus Picker:\n%s", ui.StripANSI(view))
	}

	// Enter fecha o picker vazio com mensagem discreta.
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.mode != modeNormal {
		t.Fatalf("expected modeNormal after Enter on empty Focus Picker, got %v", m.mode)
	}
	if !strings.Contains(m.statusMsg, "Nenhuma tarefa em TODO/INBOX") {
		t.Fatalf("expected informative status message after closing empty picker, got %q", m.statusMsg)
	}

	// 'q' também fecha o picker vazio.
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'v'}})
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'q'}})
	if m.mode != modeNormal {
		t.Fatalf("expected modeNormal after 'q' on empty Focus Picker, got %v", m.mode)
	}
}
