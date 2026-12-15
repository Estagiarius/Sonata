package calendar_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"tui-workspace/internal/contracts"
	"tui-workspace/internal/modules/calendar"
	"tui-workspace/internal/ui"
)

// --- Mocks thread-safe para testes do módulo Calendário ---

// mockEventBus simula contracts.EventBus com proteção de RWMutex para inspeção de eventos publicados (RF-CORE-04).
type mockEventBus struct {
	mu       sync.RWMutex
	handlers map[contracts.EventTopic][]contracts.EventHandler
	events   []contracts.DomainEvent
}

// newMockEventBus constrói um mockEventBus com mapa de inscritos inicializado.
func newMockEventBus() *mockEventBus {
	return &mockEventBus{
		handlers: make(map[contracts.EventTopic][]contracts.EventHandler),
	}
}

// Subscribe registra um handler para topic no barramento simulado.
func (b *mockEventBus) Subscribe(topic contracts.EventTopic, handler contracts.EventHandler) {
	b.mu.Lock()
	b.handlers[topic] = append(b.handlers[topic], handler)
	b.mu.Unlock()
}

// Publish registra o evento e dispara os handlers inscritos sem manter mutex travado.
func (b *mockEventBus) Publish(event contracts.DomainEvent) {
	b.mu.Lock()
	b.events = append(b.events, event)
	copied := append([]contracts.EventHandler(nil), b.handlers[event.Topic]...)
	b.mu.Unlock()

	for _, h := range copied {
		if h != nil {
			h(event)
		}
	}
}

// Published retorna uma cópia dos eventos publicados até o momento.
func (b *mockEventBus) Published() []contracts.DomainEvent {
	b.mu.RLock()
	defer b.mu.RUnlock()
	out := make([]contracts.DomainEvent, len(b.events))
	copy(out, b.events)
	return out
}

// mockCalendarStore simula contracts.CalendarStore em memória com proteção de mutex (RF-CAL-01 a RF-CAL-05).
type mockCalendarStore struct {
	mu     sync.Mutex
	nextID int64
	events []contracts.CalendarEvent
}

// newMockCalendarStore inicializa a store com eventos opcionais atribuindo IDs sequenciais.
func newMockCalendarStore(initial ...contracts.CalendarEvent) *mockCalendarStore {
	s := &mockCalendarStore{}
	for _, ev := range initial {
		s.nextID++
		if ev.ID == 0 {
			ev.ID = s.nextID
		} else if ev.ID > s.nextID {
			s.nextID = ev.ID
		}
		s.events = append(s.events, ev)
	}
	return s
}

// CreateEvent persiste ev no slice em memória gerando novo ID.
func (s *mockCalendarStore) CreateEvent(ev contracts.CalendarEvent) (contracts.CalendarEvent, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.nextID++
	ev.ID = s.nextID
	s.events = append(s.events, ev)
	return ev, nil
}

// UpdateEvent atualiza um evento existente localizado pelo ID.
func (s *mockCalendarStore) UpdateEvent(ev contracts.CalendarEvent) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.events {
		if s.events[i].ID == ev.ID {
			s.events[i] = ev
			return nil
		}
	}
	return errors.New("event not found")
}

// DeleteEvent remove o evento com o ID informado ou retorna erro se ausente.
func (s *mockCalendarStore) DeleteEvent(id int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.events {
		if s.events[i].ID == id {
			s.events = append(s.events[:i], s.events[i+1:]...)
			return nil
		}
	}
	return errors.New("event not found")
}

// ListEventsBetween retorna eventos que interceptam o intervalo [start, end).
func (s *mockCalendarStore) ListEventsBetween(start, end time.Time) ([]contracts.CalendarEvent, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []contracts.CalendarEvent
	for _, ev := range s.events {
		if !ev.EndTime.Before(start) && ev.StartTime.Before(end) {
			out = append(out, ev)
		}
	}
	return out, nil
}

// FindByICSUID localiza um evento pelo UID iCalendar para deduplicação na importação .ics (RF-CAL-05).
func (s *mockCalendarStore) FindByICSUID(uid string) (*contracts.CalendarEvent, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, ev := range s.events {
		if ev.ICSUID == uid && uid != "" {
			cp := ev
			return &cp, nil
		}
	}
	return nil, nil
}

// All devolve cópia de todos os eventos armazenados no mock para asserções de teste.
func (s *mockCalendarStore) All() []contracts.CalendarEvent {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]contracts.CalendarEvent, len(s.events))
	copy(out, s.events)
	return out
}

// mockLinkGraph simula contracts.LinkGraph para testar exibição de vínculos cruzados (RF-CORE-03).
type mockLinkGraph struct {
	mu    sync.RWMutex
	links map[string][]contracts.SearchItem
}

// newMockLinkGraph cria um grafo de vínculos em memória vazio.
func newMockLinkGraph() *mockLinkGraph {
	return &mockLinkGraph{
		links: make(map[string][]contracts.SearchItem),
	}
}

// Link implementa contracts.LinkGraph no mock como operação no-op.
func (g *mockLinkGraph) Link(sourceType, sourceID, targetType, targetID string) error {
	return nil
}

// LinkWithRelation implementa contracts.LinkGraph no mock como operação no-op.
func (g *mockLinkGraph) LinkWithRelation(sourceType, sourceID, targetType, targetID, relation string) error {
	return nil
}

// AddMockLink associa item a uma entidade (entityType:entityID) para os cenários de teste.
func (g *mockLinkGraph) AddMockLink(entityType, entityID string, item contracts.SearchItem) {
	g.mu.Lock()
	key := entityType + ":" + entityID
	g.links[key] = append(g.links[key], item)
	g.mu.Unlock()
}

// GetLinks retorna cópia dos itens vinculados à entidade consultada.
func (g *mockLinkGraph) GetLinks(entityType, entityID string) ([]contracts.SearchItem, error) {
	g.mu.RLock()
	defer g.mu.RUnlock()
	key := entityType + ":" + entityID
	items := g.links[key]
	out := make([]contracts.SearchItem, len(items))
	copy(out, items)
	return out, nil
}

// --- Helpers de teste ---

// newTestStyles carrega o tema padrão em modo TrueColor ou ANSI 16 (RNF-01) restaurando o perfil após o teste.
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
		t.Fatalf("LoadTheme: %v", err)
	}
	theme.ConfigureLipgloss()
	return ui.NewStyles(theme)
}

// execCmds drena a fila de tea.Cmd gerados por Init/Update simulando o runtime do Bubble Tea.
func execCmds(t *testing.T, mod contracts.WorkspaceModule, cmd tea.Cmd) contracts.WorkspaceModule {
	t.Helper()
	const maxSteps = 20
	queue := []tea.Cmd{cmd}
	steps := 0
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		if cur == nil {
			continue
		}
		steps++
		if steps > maxSteps {
			t.Fatalf("exceeded maxSteps (%d) running tea.Cmds", maxSteps)
		}
		msg := cur()
		if msg == nil {
			continue
		}
		if batch, ok := msg.(tea.BatchMsg); ok {
			queue = append(queue, batch...)
			continue
		}
		var next tea.Cmd
		mod, next = mod.Update(msg)
		if next != nil {
			queue = append(queue, next)
		}
	}
	return mod
}

// sendKey envia uma tecla para mod.Update e executa quaisquer comandos assíncronos resultantes.
func sendKey(t *testing.T, mod *calendar.Module, k tea.KeyMsg) *calendar.Module {
	t.Helper()
	updated, cmd := mod.Update(k)
	if cmd != nil {
		updated = execCmds(t, updated, cmd)
	}
	return updated.(*calendar.Module)
}

// typeString simula a digitação caractere a caractere de s enviando KeyMsgs para mod.
func typeString(t *testing.T, mod *calendar.Module, s string) *calendar.Module {
	t.Helper()
	for _, r := range s {
		if r == ' ' {
			mod = sendKey(t, mod, tea.KeyMsg{Type: tea.KeySpace, Runes: []rune{' '}})
		} else {
			mod = sendKey(t, mod, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
		}
	}
	return mod
}

// assertExactDimensions garante que rendered tem exatamente wantH linhas com largura visual wantW (RNF-04).
func assertExactDimensions(t *testing.T, rendered string, wantW, wantH int) {
	t.Helper()
	lines := strings.Split(rendered, "\n")
	if len(lines) != wantH {
		t.Fatalf("line count = %d, want %d\nrendered:\n%s", len(lines), wantH, rendered)
	}
	for i, line := range lines {
		if w := lipgloss.Width(line); w != wantW {
			t.Fatalf("line %d visual width = %d, want %d\nline: %q", i, w, wantW, line)
		}
	}
}

// assertRNF02 verifica estritamente se rendered obedece às faixas permitidas pela RNF-02.
func assertRNF02(t *testing.T, rendered string) {
	t.Helper()
	if err := ui.ValidateRNF02(rendered); err != nil {
		t.Fatalf("RNF-02 validation failed: %v\nrendered:\n%s", err, rendered)
	}
}

// todayAt constrói um time.Time na data corrente com a hora e minuto especificados.
func todayAt(hour, min int) time.Time {
	now := time.Now()
	return time.Date(now.Year(), now.Month(), now.Day(), hour, min, 0, 0, now.Location())
}

// --- Testes ---

// TestModuleContractsAndHints verifica os contratos de identidade do módulo de calendário,
// o estado inicial de captura de texto e as dicas contextuais compatíveis com RNF-02.
func TestModuleContractsAndHints(t *testing.T) {
	mod := calendar.New(calendar.Config{})
	if mod.ID() != contracts.ModCalendar {
		t.Fatalf("ID() = %q, want %q", mod.ID(), contracts.ModCalendar)
	}
	if mod.Title() != "CALENDARIO" {
		t.Fatalf("Title() = %q, want CALENDARIO", mod.Title())
	}
	if mod.ContextColorToken() != "ctx_doc" {
		t.Fatalf("ContextColorToken() = %q, want ctx_doc", mod.ContextColorToken())
	}
	if mod.IsCapturingText() {
		t.Fatalf("expected IsCapturingText() == false initially")
	}
	hints := mod.ContextualHints()
	if len(hints) < 4 || len(hints) > 5 {
		t.Fatalf("expected 4-5 contextual hints, got %d: %+v", len(hints), hints)
	}
}

// TestViewModesToggleAndSubTabsHeader testa a alternância entre os modos Diária, Semanal
// e Mensal (d/s/w/m), o cabeçalho SubTabsHeader, o layout em 7 colunas e a conformidade RNF-02
// (RF-CAL-01).
func TestViewModesToggleAndSubTabsHeader(t *testing.T) {
	store := newMockCalendarStore(
		contracts.CalendarEvent{
			Title:     "Atendimento Pct A",
			Context:   contracts.CtxPSI,
			StartTime: todayAt(9, 0),
			EndTime:   todayAt(10, 0),
		},
		contracts.CalendarEvent{
			Title:     "Aula Estruturas",
			Context:   contracts.CtxDOC,
			StartTime: todayAt(14, 0),
			EndTime:   todayAt(16, 0),
		},
	)

	mod := calendar.New(calendar.Config{
		Styles:   newTestStyles(t, false),
		Calendar: store,
	})
	mod = execCmds(t, mod, mod.Init()).(*calendar.Module)

	// Default Daily mode
	subD := mod.SubTabsHeader()
	assertRNF02(t, subD)
	if !strings.Contains(subD, "[d]Diario*") {
		t.Fatalf("expected daily subtab active, got %q", subD)
	}
	vDaily := mod.View(100, 30)
	assertRNF02(t, vDaily)
	assertExactDimensions(t, vDaily, 100, 30)
	if !strings.Contains(ui.StripANSI(vDaily), "DETALHES & TIME-BLOCKING") {
		t.Fatalf("expected details panel in daily view:\n%s", ui.StripANSI(vDaily))
	}

	// Switch to Weekly via 's'
	mod = sendKey(t, mod, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'s'}})
	subS := mod.SubTabsHeader()
	assertRNF02(t, subS)
	if !strings.Contains(subS, "[s]Semanal*") {
		t.Fatalf("expected weekly subtab active on 's', got %q", subS)
	}
	vWeekly := mod.View(100, 30)
	assertRNF02(t, vWeekly)
	assertExactDimensions(t, vWeekly, 100, 30)
	plainWeekly := ui.StripANSI(vWeekly)
	for _, wd := range []string{"Seg", "Ter", "Qua", "Qui", "Sex", "Sab", "Dom"} {
		if !strings.Contains(plainWeekly, wd) {
			t.Fatalf("weekly view missing weekday %q:\n%s", wd, plainWeekly)
		}
	}

	// Switch to Monthly via 'm'
	mod = sendKey(t, mod, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'m'}})
	subM := mod.SubTabsHeader()
	assertRNF02(t, subM)
	if !strings.Contains(subM, "[m]Mensal*") {
		t.Fatalf("expected monthly subtab active on 'm', got %q", subM)
	}
	vMonthly := mod.View(100, 30)
	assertRNF02(t, vMonthly)
	assertExactDimensions(t, vMonthly, 100, 30)
	if !strings.Contains(ui.StripANSI(vMonthly), "MES:") {
		t.Fatalf("expected monthly grid header:\n%s", ui.StripANSI(vMonthly))
	}

	// Also verify 'w' switches to Weekly and 'd' back to Daily
	mod = sendKey(t, mod, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'w'}})
	if !strings.Contains(mod.SubTabsHeader(), "[s]Semanal*") {
		t.Fatalf("expected weekly subtab active on 'w', got %q", mod.SubTabsHeader())
	}
	mod = sendKey(t, mod, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'d'}})
	if !strings.Contains(mod.SubTabsHeader(), "[d]Diario*") {
		t.Fatalf("expected daily subtab active on 'd', got %q", mod.SubTabsHeader())
	}
}

// TestCreateEventFormAndTransitionSuggestionAndInsertT testa a criação de evento pelo modal 'n',
// a captura de texto (IsCapturingText) preservando '?', a sugestão de transição [t] entre
// contextos adjacentes e a inserção rápida com a tecla 't' (RF-CAL-02, RF-CAL-03).
func TestCreateEventFormAndTransitionSuggestionAndInsertT(t *testing.T) {
	store := newMockCalendarStore(
		contracts.CalendarEvent{
			Title:     "Atendimento Clinico",
			Context:   contracts.CtxPSI,
			StartTime: todayAt(9, 0),
			EndTime:   todayAt(10, 0),
		},
	)
	mod := calendar.New(calendar.Config{
		Styles:            newTestStyles(t, false),
		Calendar:          store,
		TransitionMinutes: 15,
	})
	mod = execCmds(t, mod, mod.Init()).(*calendar.Module)

	// Press 'n' to open modal; since 09:00-10:00 is selected, start time prefills 10:00
	mod = sendKey(t, mod, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'n'}})
	if !mod.IsCapturingText() {
		t.Fatalf("expected IsCapturingText() == true in new event modal")
	}

	// Type title including '?' (must stay in title, not swallowed)
	mod = typeString(t, mod, "Aula Estruturas?")

	// Tab to Context field and cycle PSI -> DOC using Space
	mod = sendKey(t, mod, tea.KeyMsg{Type: tea.KeyTab})
	mod = sendKey(t, mod, tea.KeyMsg{Type: tea.KeySpace, Runes: []rune{' '}})

	// Tab to Start field (already 10:00, verify modal RNF-02)
	mod = sendKey(t, mod, tea.KeyMsg{Type: tea.KeyTab})
	// Tab to Duration field, clear with Ctrl+U, type "90"
	mod = sendKey(t, mod, tea.KeyMsg{Type: tea.KeyTab})
	mod = sendKey(t, mod, tea.KeyMsg{Type: tea.KeyCtrlU})
	mod = typeString(t, mod, "90")

	modalView := mod.View(100, 30)
	assertRNF02(t, modalView)
	assertExactDimensions(t, modalView, 100, 30)
	if !strings.Contains(ui.StripANSI(modalView), "Aula Estruturas?") {
		t.Fatalf("expected title in modal:\n%s", ui.StripANSI(modalView))
	}

	// Press Enter to submit async createEventCmd
	mod = sendKey(t, mod, tea.KeyMsg{Type: tea.KeyEnter})
	if mod.IsCapturingText() {
		t.Fatalf("expected modal to close after Enter")
	}

	events := store.All()
	if len(events) != 2 {
		t.Fatalf("expected 2 events in store, got %d", len(events))
	}
	created := events[1]
	if created.Title != "Aula Estruturas?" || created.Context != contracts.CtxDOC {
		t.Fatalf("unexpected created event: %+v", created)
	}
	if created.StartTime.Hour() != 10 || created.StartTime.Minute() != 0 {
		t.Fatalf("expected start 10:00, got %s", created.StartTime.Format("15:04"))
	}
	if created.EndTime.Sub(created.StartTime) != 90*time.Minute {
		t.Fatalf("expected 90m duration, got %v", created.EndTime.Sub(created.StartTime))
	}

	// Because 10:00 [DOC] is adjacent to 09:00-10:00 [PSI], transition suggestion [t] must be highlighted
	plainAfter := ui.StripANSI(mod.View(100, 30))
	if !strings.Contains(plainAfter, "[t]") {
		t.Fatalf("expected transition suggestion [t] after adjacent different-context save:\n%s", plainAfter)
	}

	// Navigate up ('k') to the 09:00 [PSI] event and press 't' to insert 15m transition buffer
	mod = sendKey(t, mod, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'k'}})
	mod = sendKey(t, mod, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'t'}})

	events = store.All()
	if len(events) != 3 {
		t.Fatalf("expected 3 events after transition buffer insertion, got %d", len(events))
	}
	var foundTrans *contracts.CalendarEvent
	for i := range events {
		if events[i].IsTransitionBuffer {
			foundTrans = &events[i]
			break
		}
	}
	if foundTrans == nil {
		t.Fatalf("expected IsTransitionBuffer == true event in store")
	}
	if foundTrans.Title != "Margem de Transicao" || foundTrans.Context != "---" {
		t.Fatalf("unexpected transition buffer fields: %+v", *foundTrans)
	}
	if !foundTrans.StartTime.Equal(todayAt(10, 0)) || !foundTrans.EndTime.Equal(todayAt(10, 15)) {
		t.Fatalf("unexpected transition buffer times: %s - %s", foundTrans.StartTime, foundTrans.EndTime)
	}

	plainWithTrans := ui.StripANSI(mod.View(100, 30))
	if !strings.Contains(plainWithTrans, "[---] Margem de Transicao") {
		t.Fatalf("expected transition buffer rendered in daily view:\n%s", plainWithTrans)
	}
}

// TestCognitiveOverloadAlertAndTransitionsExcluded garante que 8h regulares mais
// 1h de transição não disparam sobrecarga cognitiva, e que 9h regulares ativam
// o alerta visual StateWarn no resumo do dia (RF-CAL-05).
func TestCognitiveOverloadAlertAndTransitionsExcluded(t *testing.T) {
	// Exactly 8h of non-transition events + 1h of transition buffers -> must NOT overload!
	store := newMockCalendarStore(
		contracts.CalendarEvent{
			Title:     "Bloco Manha PSI",
			Context:   contracts.CtxPSI,
			StartTime: todayAt(8, 0),
			EndTime:   todayAt(12, 0),
		},
		contracts.CalendarEvent{
			Title:              "Margem de Transicao",
			Context:            "---",
			StartTime:          todayAt(12, 0),
			EndTime:            todayAt(13, 0),
			IsTransitionBuffer: true,
		},
		contracts.CalendarEvent{
			Title:     "Bloco Tarde DEV",
			Context:   contracts.CtxDEV,
			StartTime: todayAt(13, 0),
			EndTime:   todayAt(17, 0),
		},
	)

	styles := newTestStyles(t, false)
	mod := calendar.New(calendar.Config{
		Styles:          styles,
		Calendar:        store,
		DailyLimitHours: 8.0,
	})
	mod = execCmds(t, mod, mod.Init()).(*calendar.Module)

	view8h := mod.View(100, 30)
	assertRNF02(t, view8h)
	plain8h := ui.StripANSI(view8h)
	if !strings.Contains(plain8h, "[OK] 8.0h / 8.0h") {
		t.Fatalf("expected 8.0h within limit (excluding transitions), got:\n%s", plain8h)
	}

	// Add 1h more non-transition event -> 9.0h > 8.0h -> must display overload alert in styles.StateWarn!
	_, err := store.CreateEvent(contracts.CalendarEvent{
		Title:     "Aula Extra",
		Context:   contracts.CtxDOC,
		StartTime: todayAt(18, 0),
		EndTime:   todayAt(19, 0),
	})
	if err != nil {
		t.Fatalf("CreateEvent: %v", err)
	}
	mod = execCmds(t, mod, mod.OnFocus()).(*calendar.Module)

	view9h := mod.View(100, 30)
	assertRNF02(t, view9h)
	plain9h := ui.StripANSI(view9h)
	if !strings.Contains(plain9h, "[!] 9.0h alocadas (> 8.0h!)") {
		t.Fatalf("expected cognitive overload warning for 9.0h, got:\n%s", plain9h)
	}
	expectedWarnStyled := styles.StateWarn.Bold(true).Render("[!] 9.0h alocadas (> 8.0h!)")
	if !strings.Contains(view9h, expectedWarnStyled) {
		t.Fatalf("expected overload alert rendered with styles.StateWarn (%q)", expectedWarnStyled)
	}
}

// TestCrossLinksDOCLessonCompletionAndEvtTaskScheduled testa a consulta de vínculos
// em LinkGraph, a publicação de EvtLessonCompleted via tecla 'x' apenas em blocos [DOC]
// e o recarregamento reativo ao receber EvtTaskScheduled pelo EventBus (RF-CAL-01, RNF-04).
func TestCrossLinksDOCLessonCompletionAndEvtTaskScheduled(t *testing.T) {
	bus := newMockEventBus()
	links := newMockLinkGraph()
	links.AddMockLink("event", "1", contracts.SearchItem{
		ID:         "lesson:12",
		Module:     contracts.ModTeaching,
		EntityType: "lesson",
		Title:      "Plano Aula #12",
	})

	store := newMockCalendarStore(
		contracts.CalendarEvent{
			ID:        1,
			Title:     "Aula Estrutura de Dados",
			Context:   contracts.CtxDOC,
			StartTime: todayAt(14, 0),
			EndTime:   todayAt(16, 0),
		},
		contracts.CalendarEvent{
			ID:        2,
			Title:     "Atendimento Paciente B",
			Context:   contracts.CtxPSI,
			StartTime: todayAt(17, 0),
			EndTime:   todayAt(18, 0),
		},
	)

	mod := calendar.New(calendar.Config{
		Styles:   newTestStyles(t, false),
		Bus:      bus,
		Calendar: store,
		Links:    links,
	})
	mod = execCmds(t, mod, mod.Init()).(*calendar.Module)

	// Verify Cross-Links loaded from Links.GetLinks("event", "1")
	plain := ui.StripANSI(mod.View(100, 30))
	if !strings.Contains(plain, "-> Plano Aula #12") {
		t.Fatalf("expected cross-link in details panel, got:\n%s", plain)
	}

	// Press 'x' on DOC event -> must publish contracts.EvtLessonCompleted
	mod = sendKey(t, mod, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'x'}})
	published := bus.Published()
	if len(published) != 1 || published[0].Topic != contracts.EvtLessonCompleted {
		t.Fatalf("expected 1 EvtLessonCompleted, got %+v", published)
	}
	payload, ok := published[0].Payload.(contracts.LessonCompletedPayload)
	if !ok || payload.Topic != "Aula Estrutura de Dados" || payload.PlanID != 12 {
		t.Fatalf("unexpected LessonCompletedPayload: %+v", published[0].Payload)
	}

	// Navigate to PSI event ('j' skips 16:00 gap slot, then 'j' selects 17:00 PSI event)
	mod = sendKey(t, mod, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'j'}})
	mod = sendKey(t, mod, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'j'}})
	mod = sendKey(t, mod, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'x'}})
	if len(bus.Published()) != 1 {
		t.Fatalf("expected 'x' on PSI event NOT to publish EvtLessonCompleted, got %d", len(bus.Published()))
	}

	// Simulate EvtTaskScheduled from another module (e.g. Quick Capture @hoje)
	_, err := store.CreateEvent(contracts.CalendarEvent{
		Title:     "Revisar PR #14",
		Context:   contracts.CtxDEV,
		StartTime: todayAt(19, 0),
		EndTime:   todayAt(20, 0),
	})
	if err != nil {
		t.Fatalf("CreateEvent: %v", err)
	}
	bus.Publish(contracts.DomainEvent{
		Topic:  contracts.EvtTaskScheduled,
		Source: contracts.ModTDAH,
		Payload: contracts.TaskScheduledPayload{
			TaskID:    99,
			Title:     "Revisar PR #14",
			Context:   contracts.CtxDEV,
			StartTime: todayAt(19, 0),
			EndTime:   todayAt(20, 0),
		},
	})

	// Next Update tick/resize or OnFocus reloads events via tea.Cmd
	updated, cmd := mod.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	if cmd == nil {
		t.Fatalf("expected reload tea.Cmd after EvtTaskScheduled")
	}
	mod = execCmds(t, updated, cmd).(*calendar.Module)

	plainAfterBus := ui.StripANSI(mod.View(100, 30))
	if !strings.Contains(plainAfterBus, "Revisar PR #14") {
		t.Fatalf("expected scheduled task event after EvtTaskScheduled reload:\n%s", plainAfterBus)
	}
}

// TestICSRoundtripExportAndImportCmd testa ExportICS/ParseICS em ida e volta com caracteres
// escapados, linhas dobradas, isolamento de VALARM aninhado, DURATION, comandos 'e'/'i'
// via tea.Cmd e deduplicação por ICSUID (RF-CAL-04).
func TestICSRoundtripExportAndImportCmd(t *testing.T) {
	t1 := time.Date(2026, 12, 14, 9, 0, 0, 0, time.Local)
	t2 := time.Date(2026, 12, 14, 10, 0, 0, 0, time.Local)
	t3 := time.Date(2026, 12, 14, 10, 15, 0, 0, time.Local)

	input := []contracts.CalendarEvent{
		{
			ID:        1,
			Title:     "Sessao, Clinica; Teste\\1",
			Context:   contracts.CtxPSI,
			StartTime: t1,
			EndTime:   t2,
			ICSUID:    "uid-psi-1@tui",
		},
		{
			ID:                 2,
			Title:              "Margem de Transicao",
			Context:            "---",
			StartTime:          t2,
			EndTime:            t3,
			IsTransitionBuffer: true,
			ICSUID:             "uid-trans-2@tui",
		},
	}

	icsText := calendar.ExportICS(input)
	if !strings.HasPrefix(icsText, "BEGIN:VCALENDAR\r\n") || !strings.Contains(icsText, "END:VCALENDAR\r\n") {
		t.Fatalf("invalid RFC 5545 wrapper:\n%s", icsText)
	}
	if !strings.Contains(icsText, "BEGIN:VEVENT\r\n") || !strings.Contains(icsText, "END:VEVENT\r\n") {
		t.Fatalf("missing VEVENT blocks:\n%s", icsText)
	}

	parsed, err := calendar.ParseICS(icsText)
	if err != nil {
		t.Fatalf("ParseICS failed: %v", err)
	}
	if len(parsed) != 2 {
		t.Fatalf("expected 2 parsed events, got %d", len(parsed))
	}
	if parsed[0].ICSUID != "uid-psi-1@tui" || parsed[0].Title != input[0].Title || parsed[0].Context != contracts.CtxPSI {
		t.Fatalf("roundtrip mismatch on event 0: %+v", parsed[0])
	}
	if !parsed[0].StartTime.Equal(t1) || !parsed[0].EndTime.Equal(t2) {
		t.Fatalf("roundtrip timestamp mismatch: got %s..%s, want %s..%s", parsed[0].StartTime, parsed[0].EndTime, t1, t2)
	}
	if !parsed[1].IsTransitionBuffer || parsed[1].Context != "---" || parsed[1].ICSUID != "uid-trans-2@tui" {
		t.Fatalf("roundtrip mismatch on transition event: %+v", parsed[1])
	}

	// Test invalid ICS returns error
	if _, err := calendar.ParseICS("NOT A CALENDAR"); err == nil {
		t.Fatalf("expected error on invalid ICS input")
	}

	// Test folded lines + VALARM nested summary isolation
	folded := "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nBEGIN:VEVENT\r\nUID:folded-1\r\nDTSTART:20261214T120000Z\r\nDURATION:PT45M\r\nSUMMARY:Long Event\r\n  Title Continued\r\nBEGIN:VALARM\r\nSUMMARY:Alarm Should Ignore\r\nEND:VALARM\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"
	foldedParsed, err := calendar.ParseICS(folded)
	if err != nil {
		t.Fatalf("ParseICS folded failed: %v", err)
	}
	if len(foldedParsed) != 1 || foldedParsed[0].Title != "Long Event Title Continued" {
		t.Fatalf("unexpected folded parse result: %+v", foldedParsed)
	}
	if foldedParsed[0].EndTime.Sub(foldedParsed[0].StartTime) != 45*time.Minute {
		t.Fatalf("expected 45m DURATION, got %v", foldedParsed[0].EndTime.Sub(foldedParsed[0].StartTime))
	}

	// End-to-end 'e' export and 'i' import via tea.Cmd
	exportDir := t.TempDir()
	storeExport := newMockCalendarStore(
		contracts.CalendarEvent{
			Title:     "Reuniao Sync",
			Context:   contracts.CtxDEV,
			StartTime: todayAt(11, 0),
			EndTime:   todayAt(12, 0),
			ICSUID:    "sync-11@tui",
		},
	)
	modExp := calendar.New(calendar.Config{
		Styles:       newTestStyles(t, false),
		Calendar:     storeExport,
		ICSExportDir: exportDir,
	})
	modExp = execCmds(t, modExp, modExp.Init()).(*calendar.Module)

	// Export via 'e'
	modExp = sendKey(t, modExp, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'e'}})
	files, err := os.ReadDir(exportDir)
	if err != nil || len(files) != 1 {
		t.Fatalf("expected 1 exported .ics file in %s, got %v (err=%v)", exportDir, files, err)
	}
	exportedPath := filepath.Join(exportDir, files[0].Name())

	// Import into a fresh CalendarStore via 'i'
	storeImport := newMockCalendarStore()
	modImp := calendar.New(calendar.Config{
		Styles:       newTestStyles(t, false),
		Calendar:     storeImport,
		ICSExportDir: exportDir,
	})
	modImp = execCmds(t, modImp, modImp.Init()).(*calendar.Module)

	modImp = sendKey(t, modImp, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'i'}})
	if !modImp.IsCapturingText() {
		t.Fatalf("expected IsCapturingText() == true in import modal")
	}
	modImp = sendKey(t, modImp, tea.KeyMsg{Type: tea.KeyCtrlU})
	modImp = typeString(t, modImp, exportedPath)
	modImp = sendKey(t, modImp, tea.KeyMsg{Type: tea.KeyEnter})

	imported := storeImport.All()
	if len(imported) != 1 || imported[0].Title != "Reuniao Sync" || imported[0].ICSUID != "sync-11@tui" {
		t.Fatalf("expected 1 imported event in storeImport, got %+v", imported)
	}

	// Re-importing the same file updates in place instead of duplicating
	modImp = sendKey(t, modImp, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'i'}})
	modImp = sendKey(t, modImp, tea.KeyMsg{Type: tea.KeyEnter})
	if len(storeImport.All()) != 1 {
		t.Fatalf("expected UID deduplication on re-import, got %d events", len(storeImport.All()))
	}
}

// TestResponsiveViewsAndRNF02AcrossSizesAndThemes valida a responsividade e a conformidade
// RNF-02 em TrueColor e ANSI 16 nas dimensões 80x24, 100x30 e 40x12, além da navegação
// de dias com 'h'/'l' e renderização de modais (RF-CAL-01, RNF-02).
func TestResponsiveViewsAndRNF02AcrossSizesAndThemes(t *testing.T) {
	store := newMockCalendarStore(
		contracts.CalendarEvent{
			Title:     "Sessao Acentuada: Avaliacao",
			Context:   contracts.CtxPSI,
			StartTime: todayAt(9, 0),
			EndTime:   todayAt(10, 30),
		},
		contracts.CalendarEvent{
			Title:     "Aula: Grafos & Arvores",
			Context:   contracts.CtxDOC,
			StartTime: todayAt(14, 0),
			EndTime:   todayAt(16, 0),
		},
		contracts.CalendarEvent{
			Title:     "Sprint TUI",
			Context:   contracts.CtxDEV,
			StartTime: todayAt(18, 0),
			EndTime:   todayAt(20, 0),
		},
	)

	sizes := []struct{ w, h int }{
		{80, 24},
		{100, 30},
		{40, 12},
	}

	for _, ansi16 := range []bool{false, true} {
		styles := newTestStyles(t, ansi16)
		mod := calendar.New(calendar.Config{
			Styles:   styles,
			Calendar: store,
		})
		mod = execCmds(t, mod, mod.Init()).(*calendar.Module)

		for _, modeKey := range []rune{'d', 's', 'm'} {
			mod = sendKey(t, mod, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{modeKey}})
			for _, sz := range sizes {
				v := mod.View(sz.w, sz.h)
				assertRNF02(t, v)
				assertExactDimensions(t, v, sz.w, sz.h)
			}
		}

		// Also test day navigation h/l
		mod = sendKey(t, mod, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'d'}})
		mod = sendKey(t, mod, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'l'}})
		mod = sendKey(t, mod, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'h'}})
		assertRNF02(t, mod.View(80, 24))

		// Test modal rendering at 80x24 and 100x30
		mod = sendKey(t, mod, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'n'}})
		for _, sz := range []struct{ w, h int }{{80, 24}, {100, 30}} {
			mv := mod.View(sz.w, sz.h)
			assertRNF02(t, mv)
			assertExactDimensions(t, mv, sz.w, sz.h)
		}
		mod = sendKey(t, mod, tea.KeyMsg{Type: tea.KeyEsc})
	}
}

// TestArrowNavigationFormValidationConflictsAndNilStore valida o fallback quando
// CalendarStore, Bus ou Links são nulos, navegação por setas, mensagens de validação do
// formulário, alternância dos 5 contextos e detecção de conflitos sobrepostos (RF-CAL-02, RF-CAL-03).
func TestArrowNavigationFormValidationConflictsAndNilStore(t *testing.T) {
	// Test nil CalendarStore/Bus/Links fallback & cycling all 5 contexts
	mod := calendar.New(calendar.Config{
		Styles: newTestStyles(t, false),
	})
	mod = execCmds(t, mod, mod.Init()).(*calendar.Module)

	// Arrow navigation left/right and up/down
	mod = sendKey(t, mod, tea.KeyMsg{Type: tea.KeyRight})
	mod = sendKey(t, mod, tea.KeyMsg{Type: tea.KeyDown})
	mod = sendKey(t, mod, tea.KeyMsg{Type: tea.KeyUp})
	mod = sendKey(t, mod, tea.KeyMsg{Type: tea.KeyLeft})

	// Open 'n' modal and test validation errors before valid save
	mod = sendKey(t, mod, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'n'}})
	mod = sendKey(t, mod, tea.KeyMsg{Type: tea.KeyEnter}) // empty title error
	if !mod.IsCapturingText() {
		t.Fatalf("expected modal to remain open on empty title validation error")
	}
	if !strings.Contains(ui.StripANSI(mod.View(100, 30)), "Titulo obrigatorio") {
		t.Fatalf("expected empty title error message in modal")
	}

	mod = typeString(t, mod, "Bloco Pessoal")
	// Cycle through all contexts: PSI -> DOC -> DEV -> TDAH -> PESSOAL (4 steps)
	mod = sendKey(t, mod, tea.KeyMsg{Type: tea.KeyTab})
	for i := 0; i < 4; i++ {
		mod = sendKey(t, mod, tea.KeyMsg{Type: tea.KeyRight})
	}
	// Test bad time error then fix
	mod = sendKey(t, mod, tea.KeyMsg{Type: tea.KeyTab})
	mod = sendKey(t, mod, tea.KeyMsg{Type: tea.KeyCtrlU})
	mod = typeString(t, mod, "99:99")
	mod = sendKey(t, mod, tea.KeyMsg{Type: tea.KeyEnter})
	if !mod.IsCapturingText() || !strings.Contains(ui.StripANSI(mod.View(100, 30)), "Hora invalida") {
		t.Fatalf("expected invalid time validation error")
	}

	mod = sendKey(t, mod, tea.KeyMsg{Type: tea.KeyCtrlU})
	mod = typeString(t, mod, "10:00")
	mod = sendKey(t, mod, tea.KeyMsg{Type: tea.KeyEnter})
	if mod.IsCapturingText() {
		t.Fatalf("expected modal to close after valid submission with nil store")
	}
	plain := ui.StripANSI(mod.View(100, 30))
	if !strings.Contains(plain, "[PESSOAL]") || !strings.Contains(plain, "Bloco Pessoal") {
		t.Fatalf("expected in-memory created PESSOAL event:\n%s", plain)
	}

	// Test overlapping conflict detection
	store := newMockCalendarStore(
		contracts.CalendarEvent{
			Title:     "Reuniao A",
			Context:   contracts.CtxDEV,
			StartTime: todayAt(15, 0),
			EndTime:   todayAt(16, 30),
		},
		contracts.CalendarEvent{
			Title:     "Reuniao B",
			Context:   contracts.CtxDOC,
			StartTime: todayAt(16, 0),
			EndTime:   todayAt(17, 0),
		},
	)
	modConflict := calendar.New(calendar.Config{
		Styles:   newTestStyles(t, false),
		Calendar: store,
	})
	modConflict = execCmds(t, modConflict, modConflict.Init()).(*calendar.Module)

	conflictView := modConflict.View(100, 30)
	assertRNF02(t, conflictView)
	if !strings.Contains(ui.StripANSI(conflictView), "Conflito") {
		t.Fatalf("expected conflict indicator for overlapping events:\n%s", ui.StripANSI(conflictView))
	}
}
