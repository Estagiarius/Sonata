package teaching_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"tui-workspace/internal/contracts"
	"tui-workspace/internal/modules/teaching"
	"tui-workspace/internal/ui"
)

// --- Mocks thread-safe para testes isolados ---

// mockEventBus simula contracts.EventBus em memória para validar emissão e assinatura de EvtLessonCompleted.
type mockEventBus struct {
	mu       sync.RWMutex
	handlers map[contracts.EventTopic][]contracts.EventHandler
	events   []contracts.DomainEvent
}

// newMockEventBus instancia um barramento de eventos em memória para testes.
func newMockEventBus() *mockEventBus {
	return &mockEventBus{
		handlers: make(map[contracts.EventTopic][]contracts.EventHandler),
	}
}

// Subscribe registra handler para o tópico informado sob mutex.
func (b *mockEventBus) Subscribe(topic contracts.EventTopic, handler contracts.EventHandler) {
	if handler == nil {
		return
	}
	b.mu.Lock()
	b.handlers[topic] = append(b.handlers[topic], handler)
	b.mu.Unlock()
}

// Publish armazena o evento publicado e notifica os handlers registrados sem manter o mutex.
func (b *mockEventBus) Publish(event contracts.DomainEvent) {
	b.mu.Lock()
	b.events = append(b.events, event)
	hs := append([]contracts.EventHandler(nil), b.handlers[event.Topic]...)
	b.mu.Unlock()
	for _, h := range hs {
		h(event)
	}
}

// Events retorna uma cópia segura dos eventos publicados no barramento.
func (b *mockEventBus) Events() []contracts.DomainEvent {
	b.mu.RLock()
	defer b.mu.RUnlock()
	out := make([]contracts.DomainEvent, len(b.events))
	copy(out, b.events)
	return out
}

// mockTeachingStore simula contracts.TeachingStore em memória para árvore acadêmica, planos, notas e materiais.
type mockTeachingStore struct {
	mu        sync.Mutex
	nextID    int64
	nodes     []contracts.AcademicNode
	plans     []contracts.LessonPlan
	grades    []contracts.StudentGrade
	materials []contracts.TeachingMaterial
}

// newMockTeachingStore cria um repositório simulado de Docência com ID inicial sequencial.
func newMockTeachingStore() *mockTeachingStore {
	return &mockTeachingStore{nextID: 100}
}

// ListAcademicNodes devolve uma cópia de todos os nós acadêmicos armazenados.
func (s *mockTeachingStore) ListAcademicNodes() ([]contracts.AcademicNode, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]contracts.AcademicNode, len(s.nodes))
	copy(out, s.nodes)
	return out, nil
}

// CreateAcademicNode atribui ID caso necessário e persiste um novo nó acadêmico.
func (s *mockTeachingStore) CreateAcademicNode(node contracts.AcademicNode) (contracts.AcademicNode, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if node.ID == 0 {
		s.nextID++
		node.ID = s.nextID
	}
	s.nodes = append(s.nodes, node)
	return node, nil
}

// ListLessonPlans retorna os planos de aula associados à turma classID.
func (s *mockTeachingStore) ListLessonPlans(classID int64) ([]contracts.LessonPlan, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []contracts.LessonPlan
	for _, p := range s.plans {
		if p.ClassID == classID {
			out = append(out, p)
		}
	}
	return out, nil
}

// SaveLessonPlan insere ou atualiza um plano de aula no repositório simulado.
func (s *mockTeachingStore) SaveLessonPlan(plan contracts.LessonPlan) (contracts.LessonPlan, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if plan.ID == 0 {
		s.nextID++
		plan.ID = s.nextID
		s.plans = append(s.plans, plan)
		return plan, nil
	}
	for i := range s.plans {
		if s.plans[i].ID == plan.ID {
			s.plans[i] = plan
			return plan, nil
		}
	}
	s.plans = append(s.plans, plan)
	return plan, nil
}

// ListStudentGrades retorna as notas e faltas cadastradas para a turma classID.
func (s *mockTeachingStore) ListStudentGrades(classID int64) ([]contracts.StudentGrade, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []contracts.StudentGrade
	for _, g := range s.grades {
		if g.ClassID == classID {
			out = append(out, g)
		}
	}
	return out, nil
}

// SaveStudentGrade insere ou atualiza uma nota/frequência por ID ou por chave (turma, aluno, avaliação).
func (s *mockTeachingStore) SaveStudentGrade(grade contracts.StudentGrade) (contracts.StudentGrade, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if grade.ID == 0 {
		for i := range s.grades {
			g := s.grades[i]
			if g.ClassID == grade.ClassID && g.StudentIdentifier == grade.StudentIdentifier && g.EvaluationName == grade.EvaluationName {
				grade.ID = g.ID
				s.grades[i] = grade
				return grade, nil
			}
		}
		s.nextID++
		grade.ID = s.nextID
		s.grades = append(s.grades, grade)
		return grade, nil
	}
	for i := range s.grades {
		if s.grades[i].ID == grade.ID {
			s.grades[i] = grade
			return grade, nil
		}
	}
	s.grades = append(s.grades, grade)
	return grade, nil
}

// ListMaterials retorna os materiais didáticos vinculados à disciplina subjectID.
func (s *mockTeachingStore) ListMaterials(subjectID int64) ([]contracts.TeachingMaterial, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []contracts.TeachingMaterial
	for _, m := range s.materials {
		if m.SubjectID == subjectID {
			out = append(out, m)
		}
	}
	return out, nil
}

// SaveMaterial cria ou atualiza um material didático no repositório simulado.
func (s *mockTeachingStore) SaveMaterial(mat contracts.TeachingMaterial) (contracts.TeachingMaterial, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if mat.ID == 0 {
		s.nextID++
		mat.ID = s.nextID
		s.materials = append(s.materials, mat)
		return mat, nil
	}
	for i := range s.materials {
		if s.materials[i].ID == mat.ID {
			s.materials[i] = mat
			return mat, nil
		}
	}
	s.materials = append(s.materials, mat)
	return mat, nil
}

// mockSearchRegistry simula contracts.SearchRegistry em memória para validar indexação de planos e materiais.
type mockSearchRegistry struct {
	mu    sync.Mutex
	items []contracts.SearchItem
}

// Upsert insere ou atualiza item no índice simulado.
func (r *mockSearchRegistry) Upsert(item contracts.SearchItem) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.items {
		if r.items[i].ID == item.ID {
			r.items[i] = item
			return nil
		}
	}
	r.items = append(r.items, item)
	return nil
}

// Delete implementa contracts.SearchRegistry no mock como no-op.
func (r *mockSearchRegistry) Delete(id string) error { return nil }

// Query retorna uma cópia dos itens indexados no mock.
func (r *mockSearchRegistry) Query(text string, limit int) ([]contracts.SearchItem, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]contracts.SearchItem(nil), r.items...), nil
}

// Items devolve uma cópia segura de todos os itens gravados em mockSearchRegistry.
func (r *mockSearchRegistry) Items() []contracts.SearchItem {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]contracts.SearchItem(nil), r.items...)
}

// mockAIService simula contracts.AIService (Ollama) para testar modos online, offline e chamadas RAG.
type mockAIService struct {
	mu          sync.Mutex
	available   bool
	models      []string
	modelsErr   error
	generateOut string
	generateErr error
	embedErr    error
	genReqs     []contracts.AIRequest
	embedCalls  int
}

// IsAvailable informa se o serviço Ollama simulado está acessível.
func (a *mockAIService) IsAvailable(ctx context.Context) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.available
}

// ListModels retorna os modelos configurados ou modelsErr simulando Ollama offline.
func (a *mockAIService) ListModels(ctx context.Context) ([]string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.modelsErr != nil {
		return nil, a.modelsErr
	}
	return append([]string(nil), a.models...), nil
}

// Generate registra a requisição AIRequest para inspeção e retorna resposta ou erro simulado.
func (a *mockAIService) Generate(ctx context.Context, req contracts.AIRequest) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.genReqs = append(a.genReqs, req)
	if a.generateErr != nil {
		return "", a.generateErr
	}
	return a.generateOut, nil
}

// Embed contabiliza chamadas e produz vetores determinísticos por palavra-chave para validar busca RAG híbrida.
func (a *mockAIService) Embed(ctx context.Context, caller contracts.ModuleID, text string) ([]float32, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.embedCalls++
	if a.embedErr != nil {
		return nil, a.embedErr
	}
	lower := strings.ToLower(text)
	if strings.Contains(lower, "fila") {
		return []float32{1, 0, 0}, nil
	}
	if strings.Contains(lower, "arvore") {
		return []float32{0, 1, 0}, nil
	}
	return []float32{0, 0, 1}, nil
}

// --- Helpers de Teste ---

// newTestStyles carrega um tema isolado em diretório temporário alternando entre TrueColor e ANSI-16.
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

// execCmds drena recursivamente comandos e tea.BatchMsg gerados pelo módulo sob teste.
func execCmds(t *testing.T, mod *teaching.Module, cmd tea.Cmd) {
	t.Helper()
	queue := []tea.Cmd{}
	if cmd != nil {
		queue = append(queue, cmd)
	}
	for steps := 0; len(queue) > 0; steps++ {
		if steps > 100 {
			t.Fatalf("execCmds exceeded 100 steps (possible infinite command loop)")
		}
		cur := queue[0]
		queue = queue[1:]
		if cur == nil {
			continue
		}
		msg := cur()
		if msg == nil {
			continue
		}
		if batch, ok := msg.(tea.BatchMsg); ok {
			for _, bcmd := range batch {
				if bcmd != nil {
					queue = append(queue, bcmd)
				}
			}
			continue
		}
		updated, nextCmd := mod.Update(msg)
		if updated != mod {
			t.Fatalf("expected Update to return *Module")
		}
		if nextCmd != nil {
			queue = append(queue, nextCmd)
		}
	}
}

// sendKey envia uma tecla ao módulo e executa toda a cadeia de comandos gerada.
func sendKey(t *testing.T, mod *teaching.Module, key tea.KeyMsg) {
	t.Helper()
	_, cmd := mod.Update(key)
	execCmds(t, mod, cmd)
}

// sendRune envia uma tecla de runa ao módulo.
func sendRune(t *testing.T, mod *teaching.Module, s string) {
	t.Helper()
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)})
}

// typeString digita uma string caractere a caractere no módulo.
func typeString(t *testing.T, mod *teaching.Module, text string) {
	t.Helper()
	for _, r := range text {
		if r == ' ' {
			sendKey(t, mod, tea.KeyMsg{Type: tea.KeySpace})
		} else {
			sendKey(t, mod, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
		}
	}
}

// assertExactDimensions valida que a renderização ocupa exatamente wantWidth x wantHeight células.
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

// seedDefaultAcademicStore popula um mockTeachingStore padrão com instituição, curso, disciplina, duas turmas, planos, notas e materiais.
func seedDefaultAcademicStore() *mockTeachingStore {
	s := newMockTeachingStore()
	instID := int64(1)
	courseID := int64(2)
	subjID := int64(3)
	classAID := int64(4)
	classBID := int64(5)

	s.nodes = []contracts.AcademicNode{
		{ID: instID, ParentID: nil, Level: "INST", Name: "Instituto Federal"},
		{ID: courseID, ParentID: &instID, Level: "COURSE", Name: "Sistemas de Informacao"},
		{ID: subjID, ParentID: &courseID, Level: "SUBJECT", Name: "Estruturas de Dados"},
		{ID: classAID, ParentID: &subjID, Level: "CLASS", Name: "Turma A", Semester: "2026/1"},
		{ID: classBID, ParentID: &subjID, Level: "CLASS", Name: "Turma B", Semester: "2026/2"},
	}

	s.plans = []contracts.LessonPlan{
		{
			ID:             10,
			ClassID:        classAID,
			Date:           "2026-05-10",
			Topic:          "Fila Circular",
			Objectives:     "Implementar fila circular com vetor estatico",
			Methodology:    "Exposicao dialogada e live coding",
			Resources:      "Quadro e IDE",
			DeliveredNotes: "Implementacao completa com testes de borda",
			StopPoint:      "Exercicio 3 da lista",
			NextPending:    "Revisar complexidade amortizada",
			Status:         "Ministrada",
		},
		{
			ID:          11,
			ClassID:     classBID,
			Date:        "2026-12-14",
			Topic:       "Arvores Binarias de Busca",
			Objectives:  "Compreender insercao, busca e remocao em BST",
			Methodology: "Aula expositiva + exercicios praticos",
			Resources:   "Slides e compilador Go",
			Status:      "Planejada",
		},
	}

	s.grades = []contracts.StudentGrade{
		// Turma A
		{ID: 1, ClassID: classAID, StudentIdentifier: "Ana Silva", EvaluationName: "P1", Score: 8.5, Weight: 3, Absences: 1},
		{ID: 2, ClassID: classAID, StudentIdentifier: "Ana Silva", EvaluationName: "P2", Score: 9.0, Weight: 3, Absences: 1},
		{ID: 3, ClassID: classAID, StudentIdentifier: "Ana Silva", EvaluationName: "Trab", Score: 9.5, Weight: 4, Absences: 1},
		{ID: 4, ClassID: classAID, StudentIdentifier: "Bruno Costa", EvaluationName: "P1", Score: 5.0, Weight: 3, Absences: 4},
		{ID: 5, ClassID: classAID, StudentIdentifier: "Bruno Costa", EvaluationName: "P2", Score: 4.5, Weight: 3, Absences: 4},
		{ID: 6, ClassID: classAID, StudentIdentifier: "Bruno Costa", EvaluationName: "Trab", Score: 6.0, Weight: 4, Absences: 4},
		{ID: 7, ClassID: classAID, StudentIdentifier: "Carla Dias", EvaluationName: "P1", Score: 7.5, Weight: 3, Absences: 0},
		{ID: 8, ClassID: classAID, StudentIdentifier: "Carla Dias", EvaluationName: "P2", Score: 8.0, Weight: 3, Absences: 0},
		{ID: 9, ClassID: classAID, StudentIdentifier: "Carla Dias", EvaluationName: "Trab", Score: 8.5, Weight: 4, Absences: 0},

		// Turma B (different students)
		{ID: 10, ClassID: classBID, StudentIdentifier: "Daniela Lima", EvaluationName: "P1", Score: 4.0, Weight: 2, Absences: 2},
		{ID: 11, ClassID: classBID, StudentIdentifier: "Daniela Lima", EvaluationName: "P2", Score: 7.0, Weight: 8, Absences: 2},
	}

	s.materials = []contracts.TeachingMaterial{
		{
			ID:        20,
			SubjectID: subjID,
			Title:     "Slides Fila Circular e Deque",
			FilePath:  "/docs/ed/slides_fila.pdf",
			Tags:      []string{"fila", "circular", "slides"},
			CreatedAt: time.Date(2026, 5, 1, 10, 0, 0, 0, time.UTC),
		},
	}
	return s
}

// --- Testes Unitários ---

// TestModuleContractsAndSubTabs valida identidade do módulo (Alt+5), sub-abas
// [1..4], conformidade RNF-02 de cabeçalhos/dicas e proteção de dígitos em IsCapturingText.
func TestModuleContractsAndSubTabs(t *testing.T) {
	styles := newTestStyles(t, false)
	store := newMockTeachingStore()
	if _, err := store.CreateAcademicNode(contracts.AcademicNode{
		Level: "CLASS",
		Name:  "Turma Teste",
	}); err != nil {
		t.Fatalf("CreateAcademicNode failed: %v", err)
	}
	mod := teaching.New(teaching.Config{Styles: styles, Teaching: store})
	execCmds(t, mod, mod.Init())

	if mod.ID() != contracts.ModTeaching {
		t.Fatalf("ID() = %q, want %q", mod.ID(), contracts.ModTeaching)
	}
	if mod.Title() != "DOCENCIA" {
		t.Fatalf("Title() = %q, want DOCENCIA", mod.Title())
	}
	if mod.ContextColorToken() != "ctx_doc" {
		t.Fatalf("ContextColorToken() = %q, want ctx_doc", mod.ContextColorToken())
	}

	subTabChecks := []struct {
		key      string
		expected string
	}{
		{"1", ">[1]Planos"},
		{"2", ">[2]Diario"},
		{"3", ">[3]Notas"},
		{"4", ">[4]Materiais"},
	}
	for _, tc := range subTabChecks {
		sendRune(t, mod, tc.key)
		hdr := mod.SubTabsHeader()
		if err := ui.ValidateRNF02(hdr); err != nil {
			t.Fatalf("SubTabsHeader RNF-02 error: %v", err)
		}
		for _, tok := range []string{"[1]Planos", "[2]Diario", "[3]Notas", "[4]Materiais"} {
			if !strings.Contains(hdr, tok) {
				t.Fatalf("SubTabsHeader %q missing %q", hdr, tok)
			}
		}
		if !strings.Contains(hdr, tc.expected) {
			t.Fatalf("SubTabsHeader %q did not highlight %q", hdr, tc.expected)
		}
		hints := mod.ContextualHints()
		if len(hints) < 4 || len(hints) > 5 {
			t.Fatalf("ContextualHints count = %d, want 4..5", len(hints))
		}
		for _, h := range hints {
			if err := ui.ValidateRNF02(h.Key + " " + h.Desc); err != nil {
				t.Fatalf("ContextualHints RNF-02 error: %v", err)
			}
		}
	}

	// Switch to Planos, open modal ('n'), ensure IsCapturingText() is true and typing '3' does NOT switch sub-tab.
	sendRune(t, mod, "1")
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyTab}) // focus main
	sendRune(t, mod, "n")
	if !mod.IsCapturingText() {
		t.Fatalf("expected IsCapturingText() == true when lesson modal is open")
	}
	sendRune(t, mod, "3")
	if !strings.Contains(mod.SubTabsHeader(), ">[1]Planos") {
		t.Fatalf("typing '3' inside text input switched sub-tab unexpectedly: %q", mod.SubTabsHeader())
	}
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyEsc})
	if mod.IsCapturingText() {
		t.Fatalf("expected IsCapturingText() == false after Esc")
	}
}

// TestAcademicHierarchyNavigationAndAddNode valida navegação na árvore acadêmica
// com recarga por turma e inclusão de nova turma/semestre via modal (RF-DOC-01).
func TestAcademicHierarchyNavigationAndAddNode(t *testing.T) {
	styles := newTestStyles(t, false)
	store := seedDefaultAcademicStore()
	mod := teaching.New(teaching.Config{
		Styles:   styles,
		Teaching: store,
	})
	execCmds(t, mod, mod.Init())

	// Initially at node 0 (Instituicao), effective class is Turma A (ID 4).
	view1 := ui.StripANSI(mod.View(100, 30))
	if !strings.Contains(view1, "Turma A") || !strings.Contains(view1, "Fila Circular") {
		t.Fatalf("expected initial class Turma A and plan Fila Circular in view:\n%s", view1)
	}

	// Move down sidebar with j: 0(Inst) -> 1(Course) -> 2(Subj) -> 3(Turma A) -> 4(Turma B).
	for i := 0; i < 4; i++ {
		sendRune(t, mod, "j")
	}
	view2 := ui.StripANSI(mod.View(100, 30))
	if !strings.Contains(view2, "Turma B") || !strings.Contains(view2, "Arvores Binarias de Busca") {
		t.Fatalf("expected navigating j to load Turma B plan Arvores Binarias de Busca, got:\n%s", view2)
	}

	// Press 'a' on Turma B to add a new Turma C under the same Subject.
	sendRune(t, mod, "a")
	if !mod.IsCapturingText() {
		t.Fatalf("expected IsCapturingText() == true in add-node modal")
	}
	typeString(t, mod, "Turma C")
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyTab})
	typeString(t, mod, "2027/1")
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyEnter})

	nodes, _ := store.ListAcademicNodes()
	found := false
	for _, n := range nodes {
		if n.Name == "Turma C" && n.Semester == "2027/1" && n.Level == "CLASS" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected new CLASS node Turma C (2027/1) in store, got %+v", nodes)
	}
}

// TestLessonPlansMarkMinistradaAndDiarioEventFlow valida criação de plano,
// marcação como "Ministrada" (m) com publicação de EvtLessonCompleted, edição no
// Diário e abertura automática via evento externo vindo do Calendário (RF-DOC-02, RF-DOC-03, RF-CORE-04).
func TestLessonPlansMarkMinistradaAndDiarioEventFlow(t *testing.T) {
	styles := newTestStyles(t, false)
	store := seedDefaultAcademicStore()
	bus := newMockEventBus()
	search := &mockSearchRegistry{}

	mod := teaching.New(teaching.Config{
		Styles:   styles,
		Bus:      bus,
		Teaching: store,
		Search:   search,
	})
	execCmds(t, mod, mod.Init())

	// Navigate to Turma B (row 4) which has "Arvores Binarias de Busca" (Planejada).
	for i := 0; i < 4; i++ {
		sendRune(t, mod, "j")
	}
	// Focus main panel on [1] Planos.
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyTab})

	// Create a new plan with 'n'.
	sendRune(t, mod, "n")
	typeString(t, mod, "Grafos BFS")
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyTab}) // Date (pre-filled)
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyTab}) // Objectives
	typeString(t, mod, "Busca em largura")
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyEnter})

	viewPlan := ui.StripANSI(mod.View(100, 30))
	if !strings.Contains(viewPlan, "Grafos BFS") || !strings.Contains(viewPlan, "Busca em largura") {
		t.Fatalf("expected newly created plan in ZenView:\n%s", viewPlan)
	}

	// Mark the newly created plan as Ministrada with 'm'.
	sendRune(t, mod, "m")

	// Verify EvtLessonCompleted was published on EventBus.
	events := bus.Events()
	var completedEv *contracts.LessonCompletedPayload
	for _, ev := range events {
		if ev.Topic == contracts.EvtLessonCompleted {
			if p, ok := ev.Payload.(contracts.LessonCompletedPayload); ok {
				completedEv = &p
			}
		}
	}
	if completedEv == nil || completedEv.Topic != "Grafos BFS" {
		t.Fatalf("expected EvtLessonCompleted for 'Grafos BFS', got %+v", events)
	}

	// Verify sub-tab [2] Diario opened automatically on that plan.
	if !strings.Contains(mod.SubTabsHeader(), ">[2]Diario") {
		t.Fatalf("expected sub-tab [2]Diario active after marking Ministrada, got %q", mod.SubTabsHeader())
	}

	// Edit DeliveredNotes, StopPoint, and NextPending in Diario.
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyEnter})
	if !mod.IsCapturingText() {
		t.Fatalf("expected IsCapturingText() == true when editing Diario")
	}
	typeString(t, mod, "Implementacao BFS em fila")
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyTab})
	typeString(t, mod, "Exercicio 4")
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyTab})
	typeString(t, mod, "Iniciar DFS na proxima aula")
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyEnter})

	plans, _ := store.ListLessonPlans(5)
	var updatedPlan *contracts.LessonPlan
	for i := range plans {
		if plans[i].Topic == "Grafos BFS" {
			updatedPlan = &plans[i]
			break
		}
	}
	if updatedPlan == nil {
		t.Fatalf("expected Grafos BFS plan in store")
	}
	if updatedPlan.Status != "Ministrada" {
		t.Fatalf("expected Status Ministrada, got %q", updatedPlan.Status)
	}
	if updatedPlan.DeliveredNotes != "Implementacao BFS em fila" ||
		updatedPlan.StopPoint != "Exercicio 4" ||
		updatedPlan.NextPending != "Iniciar DFS na proxima aula" {
		t.Fatalf("unexpected diary fields saved: %+v", *updatedPlan)
	}

	// Now test external EvtLessonCompleted (e.g., from Calendar) opening corresponding plan in Diario.
	sendRune(t, mod, "3") // switch away to Notas
	bus.Publish(contracts.DomainEvent{
		Topic:     contracts.EvtLessonCompleted,
		Source:    contracts.ModCalendar,
		Timestamp: time.Now(),
		Payload: contracts.LessonCompletedPayload{
			PlanID:  10,
			ClassID: 4, // Turma A
			Date:    time.Date(2026, 5, 10, 0, 0, 0, 0, time.UTC),
			Topic:   "Fila Circular",
		},
	})
	execCmds(t, mod, mod.OnFocus())

	if !strings.Contains(mod.SubTabsHeader(), ">[2]Diario") {
		t.Fatalf("expected external EvtLessonCompleted to open [2]Diario, got %q", mod.SubTabsHeader())
	}
	diaryView := ui.StripANSI(mod.View(100, 30))
	if !strings.Contains(diaryView, "Fila Circular") || !strings.Contains(diaryView, "Exercicio 3 da lista") {
		t.Fatalf("expected external EvtLessonCompleted to open Fila Circular diary details, got:\n%s", diaryView)
	}
}

// TestGradesNavigationPreservesCellAcrossBlurFocusAndQuickCapture valida
// navegação célula a célula na planilha, preservação da célula selecionada em
// OnBlur/OnFocus/WindowSizeMsg (fluxo Captura Rápida) e persistência de notas/faltas (RF-DOC-04, RF-CORE-01).
func TestGradesNavigationPreservesCellAcrossBlurFocusAndQuickCapture(t *testing.T) {
	styles := newTestStyles(t, false)
	store := seedDefaultAcademicStore()
	mod := teaching.New(teaching.Config{
		Styles:   styles,
		Teaching: store,
	})
	execCmds(t, mod, mod.Init())

	// Switch to [3] Notas and focus main panel.
	sendRune(t, mod, "3")
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyTab})

	if r, c := mod.SelectedGradeCell(); r != 0 || c != 0 {
		t.Fatalf("initial SelectedGradeCell() = (%d, %d), want (0, 0)", r, c)
	}

	// Navigate cell-by-cell with h/j/k/l and arrow keys.
	// Grid for Turma A: rows = [Ana Silva, Bruno Costa, Carla Dias], cols = [P1(0), P2(1), Trab(2), Faltas(3)].
	sendRune(t, mod, "j")                           // (1, 0)
	sendRune(t, mod, "l")                           // (1, 1)
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyRight}) // (1, 2) -> Bruno Costa, Trab
	if r, c := mod.SelectedGradeCell(); r != 1 || c != 2 {
		t.Fatalf("after navigation SelectedGradeCell() = (%d, %d), want (1, 2)", r, c)
	}

	// Simulate losing focus (OnBlur -> Alt+1 switch away / Ctrl+Space quick capture modal).
	execCmds(t, mod, mod.OnBlur())
	if r, c := mod.SelectedGradeCell(); r != 1 || c != 2 {
		t.Fatalf("after OnBlur SelectedGradeCell() = (%d, %d), want (1, 2)", r, c)
	}

	// Simulate regaining focus (OnFocus + WindowSizeMsg as after Ctrl+Space / tab return).
	execCmds(t, mod, mod.OnFocus())
	_, wCmd := mod.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	execCmds(t, mod, wCmd)
	if r, c := mod.SelectedGradeCell(); r != 1 || c != 2 {
		t.Fatalf("after OnFocus SelectedGradeCell() = (%d, %d), want (1, 2)", r, c)
	}

	// Edit exact cell (1, 2) (Bruno Costa, Trab: currently 6.0 -> change to 9.0).
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyEnter})
	if !mod.IsCapturingText() {
		t.Fatalf("expected IsCapturingText() == true when editing grade cell")
	}
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyCtrlA})
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyCtrlU}) // clear prefilled "6.0"
	// Select all / backspace fallback if cursor at 0:
	for i := 0; i < 6; i++ {
		sendKey(t, mod, tea.KeyMsg{Type: tea.KeyDelete})
	}
	typeString(t, mod, "9.0")
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyEnter})

	// Cell position (1, 2) must STILL be preserved!
	if r, c := mod.SelectedGradeCell(); r != 1 || c != 2 {
		t.Fatalf("after editing cell SelectedGradeCell() = (%d, %d), want (1, 2)", r, c)
	}

	// Check weighted average updated in view: (5.0*3 + 4.5*3 + 9.0*4)/10 = 6.45 -> 6.5 (no '!' alert).
	view := ui.StripANSI(mod.View(100, 30))
	if !strings.Contains(view, "6.5") {
		t.Fatalf("expected updated weighted average 6.5 in grades view:\n%s", view)
	}
	if strings.Contains(view, "!6.5") || strings.Contains(view, "!5.3") {
		t.Fatalf("did not expect warning '!' for Bruno after raising score to 6.5:\n%s", view)
	}

	// Navigate to Faltas column (col 3) for row 0 (Ana Silva) and edit Absences to 4.
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyUp})    // (0, 2)
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyRight}) // (0, 3) -> Faltas
	if r, c := mod.SelectedGradeCell(); r != 0 || c != 3 {
		t.Fatalf("SelectedGradeCell() = (%d, %d), want (0, 3)", r, c)
	}
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyEnter})
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyBackspace})
	typeString(t, mod, "4")
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyEnter})

	if r, c := mod.SelectedGradeCell(); r != 0 || c != 3 {
		t.Fatalf("after editing Faltas SelectedGradeCell() = (%d, %d), want (0, 3)", r, c)
	}

	grades, _ := store.ListStudentGrades(4)
	for _, g := range grades {
		if g.StudentIdentifier == "Ana Silva" && g.Absences != 4 {
			t.Fatalf("expected Ana Silva absences=4 persisted across grade records, got %+v", g)
		}
		if g.StudentIdentifier == "Bruno Costa" && g.EvaluationName == "Trab" && g.Score != 9.0 {
			t.Fatalf("expected Bruno Costa Trab=9.0 persisted, got %+v", g)
		}
	}
}

// TestGradesWeightedAverageAndStateWarnHighlight valida cálculo de média ponderada
// distinta da média simples e destaque visual StateWarn com prefixo '!' abaixo de 6.0 (RF-DOC-04).
func TestGradesWeightedAverageAndStateWarnHighlight(t *testing.T) {
	styles := newTestStyles(t, false)
	lipgloss.SetColorProfile(termenv.TrueColor)
	store := seedDefaultAcademicStore()
	mod := teaching.New(teaching.Config{
		Styles:   styles,
		Teaching: store,
	})
	execCmds(t, mod, mod.Init())

	sendRune(t, mod, "3") // [3] Notas
	rawView := mod.View(100, 30)
	plainView := ui.StripANSI(rawView)

	// Ana: (8.5*3 + 9.0*3 + 9.5*4)/10 = 9.05 -> 9.1
	// Bruno: (5.0*3 + 4.5*3 + 6.0*4)/10 = 5.25 -> !5.3
	if !strings.Contains(plainView, "9.1") {
		t.Fatalf("expected Ana weighted avg 9.1 in view:\n%s", plainView)
	}
	if !strings.Contains(plainView, "!5.3") {
		t.Fatalf("expected Bruno below-6.0 warning !5.3 in view:\n%s", plainView)
	}

	// Verify !5.3 is styled with styles.StateWarn.
	expectedWarnSeq := styles.StateWarn.Render(" !5.3 ")
	if !strings.Contains(rawView, expectedWarnSeq) && !strings.Contains(rawView, styles.StateWarn.Render(" !5.3  ")) {
		t.Fatalf("expected raw view to contain StateWarn-styled !5.3; got raw lines around Bruno")
	}

	// Switch sidebar to Turma B where Daniela has P1(w=2)=4.0 and P2(w=8)=7.0 => weighted avg = 6.4 (NOT < 6.0, whereas unweighted would be 5.5).
	for i := 0; i < 4; i++ {
		sendRune(t, mod, "j")
	}
	turmaBView := ui.StripANSI(mod.View(100, 30))
	if !strings.Contains(turmaBView, "6.4") || strings.Contains(turmaBView, "!6.4") || strings.Contains(turmaBView, "!5.5") {
		t.Fatalf("expected weighted average 6.4 without warning for Daniela in Turma B:\n%s", turmaBView)
	}
}

// TestMaterialsCreationAndSearchIndexing valida catalogação de materiais didáticos
// por disciplina/tags e indexação automática no SearchRegistry global (RF-DOC-05, RF-CORE-02).
func TestMaterialsCreationAndSearchIndexing(t *testing.T) {
	styles := newTestStyles(t, false)
	store := seedDefaultAcademicStore()
	search := &mockSearchRegistry{}
	mod := teaching.New(teaching.Config{
		Styles:   styles,
		Teaching: store,
		Search:   search,
	})
	execCmds(t, mod, mod.Init())

	// Switch to [4] Materiais and focus main panel.
	sendRune(t, mod, "4")
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyTab})

	initialView := ui.StripANSI(mod.View(100, 30))
	if !strings.Contains(initialView, "Slides Fila Circular") {
		t.Fatalf("expected seeded material in Materiais view:\n%s", initialView)
	}

	// Create new material with 'n'.
	sendRune(t, mod, "n")
	typeString(t, mod, "Lista Arvores AVL")
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyTab})
	typeString(t, mod, "/docs/ed/lista_avl.pdf")
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyTab})
	typeString(t, mod, "avl, arvores, exercicios")
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyEnter})

	mats, _ := store.ListMaterials(3)
	if len(mats) != 2 || mats[1].Title != "Lista Arvores AVL" {
		t.Fatalf("expected saved material Lista Arvores AVL, got %+v", mats)
	}
	items := search.Items()
	if len(items) != 1 || items[0].Module != contracts.ModTeaching || items[0].Title != "Lista Arvores AVL" {
		t.Fatalf("expected SearchRegistry.Upsert to index material, got %+v", items)
	}
}

// TestOllamaGracefulDegradationOfflineAndNil verifica degradação graciosa sem
// panic quando Ollama está offline ou AI == nil, mantendo Fallback Lexical no RAG (RF-DOC-06, RNF-06).
func TestOllamaGracefulDegradationOfflineAndNil(t *testing.T) {
	styles := newTestStyles(t, false)
	store := seedDefaultAcademicStore()
	offlineAI := &mockAIService{
		available:   false,
		modelsErr:   errors.New("connection refused localhost:11434"),
		generateErr: errors.New("connection refused localhost:11434"),
		embedErr:    errors.New("connection refused localhost:11434"),
	}

	mod := teaching.New(teaching.Config{
		Styles:   styles,
		Teaching: store,
		AI:       offlineAI,
	})
	execCmds(t, mod, mod.Init())

	// Cycle models with 'M' while offline -> no panic, graceful status.
	sendRune(t, mod, "M")
	v := mod.View(100, 30)
	if err := ui.ValidateRNF02(v); err != nil {
		t.Fatalf("RNF-02 failed after offline M: %v", err)
	}

	// Generate with 'g' while offline -> Generate called with ModTeaching, graceful offline message shown.
	sendRune(t, mod, "g")
	typeString(t, mod, "Rubrica de Arvores")
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyEnter})

	offlineAI.mu.Lock()
	genCount := len(offlineAI.genReqs)
	var caller contracts.ModuleID
	if genCount > 0 {
		caller = offlineAI.genReqs[0].CallerModule
	}
	offlineAI.mu.Unlock()
	if genCount != 1 || caller != contracts.ModTeaching {
		t.Fatalf("expected Generate called once with CallerModule=%q, got count=%d caller=%q", contracts.ModTeaching, genCount, caller)
	}

	errModalView := mod.View(100, 30)
	if err := ui.ValidateRNF02(errModalView); err != nil {
		t.Fatalf("RNF-02 failed on offline generate modal: %v", err)
	}
	plainErrModal := ui.StripANSI(errModalView)
	if !strings.Contains(plainErrModal, "OFFLINE") || !strings.Contains(plainErrModal, "connection refused") {
		t.Fatalf("expected graceful offline error modal, got:\n%s", plainErrModal)
	}
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyEsc})

	// RAG search with 'r' while offline -> lexical fallback finds "Fila Circular" with where & when!
	sendRune(t, mod, "r")
	typeString(t, mod, "Fila Circular")
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyEnter})

	ragView := mod.View(100, 30)
	if err := ui.ValidateRNF02(ragView); err != nil {
		t.Fatalf("RNF-02 failed on offline RAG modal: %v", err)
	}
	plainRAG := ui.StripANSI(ragView)
	if !strings.Contains(plainRAG, "Fallback Lexical") ||
		!strings.Contains(plainRAG, "Turma A (2026/1)") ||
		!strings.Contains(plainRAG, "2026-05-10") ||
		!strings.Contains(plainRAG, "Fila Circular") {
		t.Fatalf("expected offline RAG lexical fallback to show where/when for Fila Circular, got:\n%s", plainRAG)
	}
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyEsc})

	// Also verify AI == nil never panics across Init, M, g, r.
	nilMod := teaching.New(teaching.Config{
		Styles:   styles,
		Teaching: store,
		AI:       nil,
	})
	execCmds(t, nilMod, nilMod.Init())
	sendRune(t, nilMod, "M")
	sendRune(t, nilMod, "g")
	typeString(t, nilMod, "Teste")
	sendKey(t, nilMod, tea.KeyMsg{Type: tea.KeyEnter})
	sendKey(t, nilMod, tea.KeyMsg{Type: tea.KeyEsc})
	sendRune(t, nilMod, "r")
	typeString(t, nilMod, "Fila")
	sendKey(t, nilMod, tea.KeyMsg{Type: tea.KeyEnter})
	if err := ui.ValidateRNF02(nilMod.View(80, 24)); err != nil {
		t.Fatalf("RNF-02 failed with AI=nil: %v", err)
	}
}

// TestOllamaOnlineGenerateHybridRAGAndCycleModels valida troca cíclica de modelo (M),
// geração de rascunho com CallerModule == ModTeaching (g) e busca RAG híbrida via Embed (r) (RF-DOC-06).
func TestOllamaOnlineGenerateHybridRAGAndCycleModels(t *testing.T) {
	styles := newTestStyles(t, false)
	store := seedDefaultAcademicStore()
	onlineAI := &mockAIService{
		available:   true,
		models:      []string{"llama3:8b", "mistral:7b"},
		generateOut: "Plano gerado: Objetivos de BST e exercicios guiados.",
	}

	mod := teaching.New(teaching.Config{
		Styles:   styles,
		Teaching: store,
		AI:       onlineAI,
	})
	execCmds(t, mod, mod.Init())

	// Initial model should be llama3:8b; pressing M cycles to mistral:7b.
	sendRune(t, mod, "M")
	viewAfterM := ui.StripANSI(mod.View(100, 30))
	if !strings.Contains(viewAfterM, "mistral:7b") {
		t.Fatalf("expected M to cycle model to mistral:7b, got:\n%s", viewAfterM)
	}

	// Generate with g using mistral:7b.
	sendRune(t, mod, "g")
	typeString(t, mod, "Arvores B")
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyEnter})

	onlineAI.mu.Lock()
	req := onlineAI.genReqs[0]
	onlineAI.mu.Unlock()
	if req.CallerModule != contracts.ModTeaching || req.Model != "mistral:7b" {
		t.Fatalf("unexpected AIRequest: %+v", req)
	}
	if !strings.Contains(ui.StripANSI(mod.View(100, 30)), "Objetivos de BST") {
		t.Fatalf("expected generated draft rendered in modal")
	}
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyEsc})

	// Hybrid RAG with r calls Embed and shows Hibrido mode.
	sendRune(t, mod, "r")
	typeString(t, mod, "Fila Circular")
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyEnter})

	onlineAI.mu.Lock()
	embedCalls := onlineAI.embedCalls
	onlineAI.mu.Unlock()
	if embedCalls == 0 {
		t.Fatalf("expected Embed to be called when Ollama is online")
	}
	ragOut := ui.StripANSI(mod.View(100, 30))
	if !strings.Contains(ragOut, "Hibrido (Ollama Embed + Lexical)") || !strings.Contains(ragOut, "Turma A (2026/1)") {
		t.Fatalf("expected hybrid RAG output with location, got:\n%s", ragOut)
	}
}

// TestViewDimensionsAndStrictRNF02 verifica dimensões exatas (80x24 e 100x30),
// perfis TrueColor e ANSI-16, modais e sanitização dinâmica RNF-02 sem panic em tamanhos mínimos (RNF-01, RNF-02, RNF-04).
func TestViewDimensionsAndStrictRNF02(t *testing.T) {
	store := seedDefaultAcademicStore()
	bus := newMockEventBus()
	ai := &mockAIService{available: true, models: []string{"llama3:8b"}}

	for _, ansi16 := range []bool{false, true} {
		styles := newTestStyles(t, ansi16)
		mod := teaching.New(teaching.Config{
			Styles:   styles,
			Bus:      bus,
			Teaching: store,
			AI:       ai,
		})
		execCmds(t, mod, mod.Init())

		// Inject an entry with accented characters to verify dynamic sanitization also obeys RNF-02.
		_, _ = store.SaveLessonPlan(contracts.LessonPlan{
			ClassID:     4,
			Date:        "2026-06-01",
			Topic:       "Árvores Balanceadas — AVL & Inserção",
			Objectives:  "Revisão conceitual • Complexidade O(log n)",
			Methodology: "Exposição",
			Resources:   "Código em Go",
			Status:      "Planejada",
		})
		execCmds(t, mod, mod.OnFocus())

		for _, sz := range []struct{ w, h int }{{80, 24}, {100, 30}} {
			for _, tabKey := range []string{"1", "2", "3", "4"} {
				sendRune(t, mod, tabKey)
				// Render with sidebar focused
				vSide := mod.View(sz.w, sz.h)
				if err := ui.ValidateRNF02(vSide); err != nil {
					t.Fatalf("ansi16=%v size=%dx%d tab=%s sidebar RNF-02 error: %v", ansi16, sz.w, sz.h, tabKey, err)
				}
				assertExactDimensions(t, vSide, sz.w, sz.h)

				// Render with main panel focused
				sendKey(t, mod, tea.KeyMsg{Type: tea.KeyTab})
				vMain := mod.View(sz.w, sz.h)
				if err := ui.ValidateRNF02(vMain); err != nil {
					t.Fatalf("ansi16=%v size=%dx%d tab=%s main RNF-02 error: %v", ansi16, sz.w, sz.h, tabKey, err)
				}
				assertExactDimensions(t, vMain, sz.w, sz.h)
				sendKey(t, mod, tea.KeyMsg{Type: tea.KeyTab})
			}

			// Render with modal open at both 80x24 and 100x30
			sendRune(t, mod, "g")
			vModal := mod.View(sz.w, sz.h)
			if err := ui.ValidateRNF02(vModal); err != nil {
				t.Fatalf("ansi16=%v size=%dx%d modal RNF-02 error: %v", ansi16, sz.w, sz.h, err)
			}
			assertExactDimensions(t, vModal, sz.w, sz.h)
			sendKey(t, mod, tea.KeyMsg{Type: tea.KeyEsc})
		}

		// Degenerate tiny / zero sizes must not panic
		_ = mod.View(0, 0)
		_ = mod.View(30, 10)
	}
}

// errGradeStore envolve mockTeachingStore para injetar falha em SaveStudentGrade.
type errGradeStore struct {
	*mockTeachingStore
	saveErr error
}

// SaveStudentGrade retorna saveErr quando configurado antes de delegar ao store.
func (s *errGradeStore) SaveStudentGrade(grade contracts.StudentGrade) (contracts.StudentGrade, error) {
	if s.saveErr != nil {
		return contracts.StudentGrade{}, s.saveErr
	}
	return s.mockTeachingStore.SaveStudentGrade(grade)
}

// spyAIService envolve mockAIService registrando todos os textos passados ao método Embed.
type spyAIService struct {
	*mockAIService
	mu            sync.Mutex
	embeddedTexts []string
}

// Embed registra o texto consultado e delega a geração do embedding ao mockAIService.
func (a *spyAIService) Embed(ctx context.Context, caller contracts.ModuleID, text string) ([]float32, error) {
	a.mu.Lock()
	a.embeddedTexts = append(a.embeddedTexts, text)
	a.mu.Unlock()
	return a.mockAIService.Embed(ctx, caller, text)
}

// TestLessonEventsIgnoreSelfResolveClassZeroAndClearDiary valida que eventos do
// próprio ModTeaching são ignorados, ClassID==0 resolve a turma alvo (ou avisa
// quando não há turmas), nenhum rascunho ID==0 entra em Planos, NavigateModulePayload
// abre Diário e a troca de turma limpa o Diário (RF-CORE-04, RF-DOC-03).
func TestLessonEventsIgnoreSelfResolveClassZeroAndClearDiary(t *testing.T) {
	styles := newTestStyles(t, false)
	store := seedDefaultAcademicStore()
	bus := newMockEventBus()

	mod := teaching.New(teaching.Config{
		Styles:   styles,
		Bus:      bus,
		Teaching: store,
	})
	execCmds(t, mod, mod.Init())

	// Evento originado do próprio ModTeaching deve ser ignorado pelo listener do bus.
	bus.Publish(contracts.DomainEvent{
		Topic:  contracts.EvtLessonCompleted,
		Source: contracts.ModTeaching,
		Payload: contracts.LessonCompletedPayload{
			ClassID: 4,
			Topic:   "Fila Circular",
		},
	})
	execCmds(t, mod, mod.OnFocus())
	if !strings.Contains(mod.SubTabsHeader(), ">[1]Planos") {
		t.Fatalf("expected self-originated EvtLessonCompleted ignored, header=%q", mod.SubTabsHeader())
	}

	// Evento externo com ClassID == 0 deve resolver Turma B pelo tema e abrir [2]Diario.
	bus.Publish(contracts.DomainEvent{
		Topic:  contracts.EvtLessonCompleted,
		Source: contracts.ModCalendar,
		Payload: contracts.LessonCompletedPayload{
			ClassID: 0,
			Topic:   "Arvores Binarias de Busca",
		},
	})
	execCmds(t, mod, mod.OnFocus())
	if !strings.Contains(mod.SubTabsHeader(), ">[2]Diario") {
		t.Fatalf("expected [2]Diario after resolving ClassID==0 event, header=%q", mod.SubTabsHeader())
	}
	vResolved := ui.StripANSI(mod.View(100, 30))
	if !strings.Contains(vResolved, "Arvores Binarias de Busca") {
		t.Fatalf("expected Turma B lesson resolved in Diario view:\n%s", vResolved)
	}

	// Evento com PlanID == 0 para Turma A abre Diário sem poluir [1]Planos e limpa ao trocar de turma.
	bus.Publish(contracts.DomainEvent{
		Topic:  contracts.EvtLessonCompleted,
		Source: contracts.ModCalendar,
		Payload: contracts.LessonCompletedPayload{
			PlanID:  0,
			ClassID: 4,
			Topic:   "Aula Externa Rascunho",
		},
	})
	execCmds(t, mod, mod.OnFocus())
	if !strings.Contains(ui.StripANSI(mod.View(100, 30)), "Aula Externa Rascunho") {
		t.Fatalf("expected unsaved external lesson shown in Diario")
	}
	sendRune(t, mod, "1")
	vPlans := ui.StripANSI(mod.View(100, 30))
	if strings.Contains(vPlans, "Aula Externa Rascunho") {
		t.Fatalf("unsaved ID==0 diary draft must NOT be inserted into plans list:\n%s", vPlans)
	}

	// Trocar da Turma A para Turma B deve limpar o rascunho de Diário em andamento.
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyTab})
	sendRune(t, mod, "j")
	sendRune(t, mod, "2")
	vSwitched := ui.StripANSI(mod.View(100, 30))
	if strings.Contains(vSwitched, "Aula Externa Rascunho") || !strings.Contains(vSwitched, "Arvores Binarias de Busca") {
		t.Fatalf("expected diary reset when switching class to Turma B, got:\n%s", vSwitched)
	}

	// NavigateModulePayload com SubAction=="diary" alterna para [2]Diario diretamente.
	sendRune(t, mod, "1")
	_, navCmd := mod.Update(contracts.NavigateModulePayload{
		Target:    contracts.ModTeaching,
		SubAction: "diary",
	})
	execCmds(t, mod, navCmd)
	if !strings.Contains(mod.SubTabsHeader(), ">[2]Diario") {
		t.Fatalf("expected NavigateModulePayload(diary) to activate [2]Diario, got %q", mod.SubTabsHeader())
	}

	// Em store vazio sem turmas, ClassID == 0 deve exibir aviso amigável sem pânico.
	emptyStore := newMockTeachingStore()
	emptyBus := newMockEventBus()
	emptyMod := teaching.New(teaching.Config{
		Styles:   styles,
		Bus:      emptyBus,
		Teaching: emptyStore,
	})
	execCmds(t, emptyMod, emptyMod.Init())
	emptyBus.Publish(contracts.DomainEvent{
		Topic:   contracts.EvtLessonCompleted,
		Source:  contracts.ModCalendar,
		Payload: contracts.LessonCompletedPayload{ClassID: 0, Topic: "Sem Turma"},
	})
	execCmds(t, emptyMod, emptyMod.OnFocus())
	vEmpty := ui.StripANSI(emptyMod.View(100, 30))
	if !strings.Contains(vEmpty, "Nenhuma turma") {
		t.Fatalf("expected warning when ClassID==0 has no classes in store:\n%s", vEmpty)
	}
	if err := ui.ValidateRNF02(emptyMod.View(100, 30)); err != nil {
		t.Fatalf("empty class resolution view violated RNF-02: %v", err)
	}
}

// TestCreateSecondRootInstitutionAndRawMaterialPath valida criação de segunda instituição raiz
// via Tab no modal e via tecla 'I', e preservação de FilePath UTF-8 em TeachingMaterial (RF-DOC-01, RF-DOC-05).
func TestCreateSecondRootInstitutionAndRawMaterialPath(t *testing.T) {
	styles := newTestStyles(t, false)
	store := seedDefaultAcademicStore()
	mod := teaching.New(teaching.Config{
		Styles:   styles,
		Teaching: store,
	})
	execCmds(t, mod, mod.Init())

	// No nó raiz (INST), 'a' abre criação de COURSE; Tab alterna para criar nova INST raiz.
	sendRune(t, mod, "a")
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyTab})
	typeString(t, mod, "UFSC")
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyEnter})

	// Em qualquer turma da árvore, 'I' abre diretamente criação de nova INST raiz.
	sendRune(t, mod, "I")
	typeString(t, mod, "PUC")
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyEnter})

	nodes, _ := store.ListAcademicNodes()
	var instCount int
	var hasUFSC, hasPUC bool
	for _, n := range nodes {
		if n.Level == "INST" && n.ParentID == nil {
			instCount++
			if n.Name == "UFSC" {
				hasUFSC = true
			}
			if n.Name == "PUC" {
				hasPUC = true
			}
		}
	}
	if instCount < 3 || !hasUFSC || !hasPUC {
		t.Fatalf("expected both second and third root INST nodes saved, got nodes=%+v", nodes)
	}

	// Volta o cursor da árvore até o primeiro nó raiz ("Instituto Federal") que contém a disciplina (ID 3).
	for i := 0; i < 10; i++ {
		sendRune(t, mod, "k")
	}

	// Em [4]Materiais, FilePath com acentuação UTF-8 é preservado integralmente na persistência.
	sendRune(t, mod, "4")
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyTab})
	sendRune(t, mod, "n")
	typeString(t, mod, "Apostila Arvores")
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyTab})
	utfPath := "/home/docência/Árvores/aula_01.pdf"
	for _, r := range utfPath {
		sendKey(t, mod, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyTab})
	typeString(t, mod, "avl")
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyEnter})

	mats, _ := store.ListMaterials(3)
	foundUTF := false
	for _, mat := range mats {
		if mat.FilePath == utfPath {
			foundUTF = true
			break
		}
	}
	if !foundUTF {
		t.Fatalf("expected raw UTF-8 FilePath %q preserved in store, got %+v", utfPath, mats)
	}
	if err := ui.ValidateRNF02(mod.View(100, 30)); err != nil {
		t.Fatalf("material view with UTF-8 path violated RNF-02: %v", err)
	}
}

// TestGradesWeightNormalizationNaNRejectionReuseIDAndErrorReload valida normalização de
// peso <= 0 para 1.0, rejeição de NaN/Inf, reúso de ID em submitAddGrade e recarga em erro (RF-DOC-04).
func TestGradesWeightNormalizationNaNRejectionReuseIDAndErrorReload(t *testing.T) {
	styles := newTestStyles(t, false)
	base := seedDefaultAcademicStore()
	errStore := &errGradeStore{mockTeachingStore: base}

	mod := teaching.New(teaching.Config{
		Styles:   styles,
		Teaching: errStore,
	})
	execCmds(t, mod, mod.Init())

	sendRune(t, mod, "3")
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyTab})

	// Lança "Zoe" P1 com peso 0 (normalizado para 1.0) e nota 8.0.
	sendRune(t, mod, "n")
	typeString(t, mod, "Zoe")
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyTab})
	typeString(t, mod, "P1")
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyTab})
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyCtrlU})
	typeString(t, mod, "0")
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyTab})
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyCtrlU})
	typeString(t, mod, "8.0")
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyTab})
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyCtrlU})
	typeString(t, mod, "0")
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyEnter})

	// Lança "Zoe" P2 com peso 1.0 e nota 10.0 -> média esperada 9.0.
	sendRune(t, mod, "n")
	typeString(t, mod, "Zoe")
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyTab})
	typeString(t, mod, "P2")
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyTab})
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyCtrlU})
	typeString(t, mod, "1.0")
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyTab})
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyCtrlU})
	typeString(t, mod, "10.0")
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyTab})
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyCtrlU})
	typeString(t, mod, "0")
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyEnter})

	vZoeAvg := ui.StripANSI(mod.View(100, 30))
	if !strings.Contains(vZoeAvg, "Zoe") || !strings.Contains(vZoeAvg, "9.0") {
		t.Fatalf("expected Zoe weighted average 9.0 rendered with weight<=0 normalized to 1.0:\n%s", vZoeAvg)
	}

	// Tenta lançar novamente ("Zoe", "P1") com "NaN" -> deve rejeitar sem fechar modal.
	sendRune(t, mod, "n")
	typeString(t, mod, "Zoe")
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyTab})
	typeString(t, mod, "P1")
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyTab})
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyCtrlU})
	typeString(t, mod, "NaN")
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyTab})
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyCtrlU})
	typeString(t, mod, "9.0")
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyEnter})
	if !mod.IsCapturingText() || !strings.Contains(ui.StripANSI(mod.View(100, 30)), "Peso invalido") {
		t.Fatalf("expected NaN weight rejected in add-grade modal")
	}
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyEsc})

	// Tenta editar célula existente com "Inf" -> deve rejeitar.
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyEnter})
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyCtrlU})
	typeString(t, mod, "Inf")
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyEnter})
	if !mod.IsCapturingText() || !strings.Contains(ui.StripANSI(mod.View(100, 30)), "Nota invalida") {
		t.Fatalf("expected Inf score rejected in cell edit modal")
	}
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyEsc})

	// Re-lança ("Zoe", "P1") via submitAddGrade com nova nota 6.0 -> deve reusar ID existente sem duplicar.
	sendRune(t, mod, "n")
	typeString(t, mod, "Zoe")
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyTab})
	typeString(t, mod, "P1")
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyTab})
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyCtrlU})
	typeString(t, mod, "1")
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyTab})
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyCtrlU})
	typeString(t, mod, "6.0")
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyTab})
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyCtrlU})
	typeString(t, mod, "1")
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyEnter})

	grades, _ := base.ListStudentGrades(4)
	p1Matches := 0
	for _, g := range grades {
		if g.StudentIdentifier == "Zoe" && g.EvaluationName == "P1" {
			p1Matches++
			if g.Score != 6.0 {
				t.Fatalf("expected Zoe P1 updated to 6.0, got %v", g.Score)
			}
		}
	}
	if p1Matches != 1 {
		t.Fatalf("expected existing grade ID reused without duplication, got %d records", p1Matches)
	}

	// Erro em SaveStudentGrade deve recarregar as notas autoritativas da store (desfazendo alteração local).
	errStore.saveErr = errors.New("falha sql simulada")
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyEnter})
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyCtrlU})
	typeString(t, mod, "0.0")
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyEnter})

	vReloaded := ui.StripANSI(mod.View(100, 30))
	if !strings.Contains(vReloaded, "8.5") {
		t.Fatalf("expected authoritative cell value 8.5 restored after SaveStudentGrade failure:\n%s", vReloaded)
	}
}

// TestTeachingRAGSortingModelsBusyAndUTF8Wrap valida ordenação lexical antes do
// corte top-12 no RAG híbrido, separação de modelsBusy/aiBusy e quebra por runas UTF-8 (RF-DOC-06, RNF-02).
func TestTeachingRAGSortingModelsBusyAndUTF8Wrap(t *testing.T) {
	styles := newTestStyles(t, false)
	store := seedDefaultAcademicStore()
	// Insere 14 materiais irrelevantes antes de um material relevante para garantir que o corte top-12
	// ocorra APÓS a ordenação lexical.
	for i := 0; i < 14; i++ {
		_, _ = store.SaveMaterial(contracts.TeachingMaterial{
			SubjectID: 3,
			Title:     "Banana Irrelevante " + string(rune('A'+i)),
			FilePath:  "/tmp/banana.pdf",
			Tags:      []string{"fruta"},
			CreatedAt: time.Date(2026, 1, 1+i, 10, 0, 0, 0, time.UTC),
		})
	}
	_, _ = store.SaveMaterial(contracts.TeachingMaterial{
		SubjectID: 3,
		Title:     "Algoritmo de Dijkstra em Grafos",
		FilePath:  "/tmp/dijkstra.pdf",
		Tags:      []string{"grafo", "caminho minimo"},
		CreatedAt: time.Date(2026, 5, 2, 10, 0, 0, 0, time.UTC),
	})

	longUTFWord := strings.Repeat("ação", 28)
	spyAI := &spyAIService{
		mockAIService: &mockAIService{
			available:   true,
			models:      []string{"llama3:8b", "mistral:7b"},
			generateOut: "Plano com termo longo: " + longUTFWord,
		},
	}

	mod := teaching.New(teaching.Config{
		Styles:   styles,
		Teaching: store,
		AI:       spyAI,
	})
	execCmds(t, mod, mod.Init())

	// Executa busca RAG por "Dijkstra" e valida que o material #15 entrou no top-12 embarcado.
	sendRune(t, mod, "r")
	typeString(t, mod, "Dijkstra")
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyEnter})

	spyAI.mu.Lock()
	embedded := append([]string(nil), spyAI.embeddedTexts...)
	spyAI.mu.Unlock()
	if len(embedded) > 13 { // 1 query + <=12 candidatos
		t.Fatalf("expected at most 1 query + 12 candidate embeddings, got %d", len(embedded))
	}
	foundDijkstra := false
	for _, txt := range embedded {
		if strings.Contains(txt, "Dijkstra") {
			foundDijkstra = true
			break
		}
	}
	if !foundDijkstra {
		t.Fatalf("expected top lexical candidate Dijkstra included in top-12 embeddings, embedded=%v", embedded)
	}
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyEsc})

	// Testa independência entre modelsBusy e aiBusy enquanto geração está em andamento.
	sendRune(t, mod, "g")
	typeString(t, mod, "Acoes")
	_, genCmd := mod.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if genCmd == nil {
		t.Fatalf("expected async generate cmd")
	}

	// Dispara troca de modelo 'M' concorrente e entrega ollamaModelsMsg antes do término de genCmd.
	_, modelsCmd := mod.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'M'}})
	if modelsCmd != nil {
		modelsMsg := modelsCmd()
		_, _ = mod.Update(modelsMsg)
	}
	vStillBusy := ui.StripANSI(mod.View(100, 30))
	if !strings.Contains(vStillBusy, "Ollama processando...") {
		t.Fatalf("ollamaModelsMsg must not clear active aiBusy indicator:\n%s", vStillBusy)
	}

	// Conclui geração com palavras acentuadas longas e valida RNF-02 em largura estreita.
	execCmds(t, mod, genCmd)
	vResult := mod.View(80, 24)
	if err := ui.ValidateRNF02(vResult); err != nil {
		t.Fatalf("AI result with wrapped UTF-8 words violated RNF-02: %v", err)
	}
	if !strings.Contains(ui.StripANSI(vResult), "acaoacao") {
		t.Fatalf("expected wrapped transliterated text in AI result modal:\n%s", ui.StripANSI(vResult))
	}
}

// TestModalsBlockedWithoutActiveClassOrSubject verifica que, com apenas um nó
// INST selecionado (sem SUBJECT/CLASS), o rótulo exibe "Sem turma selecionada" e
// os modais de novo plano ([1]Planos), lançamento de nota ([3]Notas) e material
// ([4]Materiais) são bloqueados com aviso "[!] " em vez de abrirem sobre nó
// inválido (RF-DOC-01, RF-DOC-02, RF-DOC-04, RF-DOC-05, RNF-02).
func TestModalsBlockedWithoutActiveClassOrSubject(t *testing.T) {
	store := newMockTeachingStore()
	if _, err := store.CreateAcademicNode(contracts.AcademicNode{
		Level: "INST",
		Name:  "Instituto Sem Turmas",
	}); err != nil {
		t.Fatalf("CreateAcademicNode failed: %v", err)
	}

	mod := teaching.New(teaching.Config{
		Styles:   newTestStyles(t, false),
		Teaching: store,
	})
	execCmds(t, mod, mod.Init())

	// Verifica rótulo no painel principal sem turma ativa.
	viewInit := ui.StripANSI(mod.View(100, 30))
	if strings.Contains(viewInit, "Turma: Instituto Sem Turmas") {
		t.Fatalf("expected INST node not to be rendered as Turma label:\n%s", viewInit)
	}
	if !strings.Contains(viewInit, "Sem turma selecionada") {
		t.Fatalf("expected 'Sem turma selecionada' label without active CLASS:\n%s", viewInit)
	}
	if err := ui.ValidateRNF02(mod.View(100, 30)); err != nil {
		t.Fatalf("RNF-02 violation on initial view: %v", err)
	}

	// Move foco para o painel principal e tenta abrir modais nas abas 1, 3 e 4.
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyTab})
	cases := []struct {
		tabKey    string
		modalText string
		wantMsg   string
	}{
		{tabKey: "1", modalText: "NOVO PLANO", wantMsg: "Selecione uma Turma"},
		{tabKey: "3", modalText: "LANCAR NOTA", wantMsg: "Selecione uma Turma"},
		{tabKey: "4", modalText: "NOVO MATERIAL", wantMsg: "Selecione Disciplina"},
	}
	for _, tc := range cases {
		sendRune(t, mod, tc.tabKey)
		sendRune(t, mod, "n")
		plain := ui.StripANSI(mod.View(100, 30))
		if strings.Contains(plain, tc.modalText) {
			t.Fatalf("tab %s: modal %q must stay closed without required active node:\n%s", tc.tabKey, tc.modalText, plain)
		}
		if !strings.Contains(plain, "[!] ") || !strings.Contains(plain, tc.wantMsg) {
			t.Fatalf("tab %s: expected warning mentioning %q in view:\n%s", tc.tabKey, tc.wantMsg, plain)
		}
		if err := ui.ValidateRNF02(mod.View(100, 30)); err != nil {
			t.Fatalf("tab %s: RNF-02 violation: %v", tc.tabKey, err)
		}
	}
}
