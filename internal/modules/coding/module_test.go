package coding

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"tui-workspace/internal/contracts"
	"tui-workspace/internal/ui"
)

// --- Mocks para testes unitários do módulo Programação ---

// mockCodingStore simula contracts.CodingStore em memória protegida por mutex para
// validar criação, movimentação, remoção de cards Kanban e busca/gravação de snippets (RF-DEV-01, RF-DEV-04).
type mockCodingStore struct {
	mu          sync.Mutex
	nextCardID  int64
	nextSnipID  int64
	cards       []contracts.DevCard
	snippets    []contracts.CodeSnippet
	savedCards  []contracts.DevCard
	savedSnips  []contracts.CodeSnippet
	deletedIDs  []int64
	listQueries []string
}

// newMockCodingStore inicializa um mockCodingStore com contadores de ID separados para cards e snippets.
func newMockCodingStore() *mockCodingStore {
	return &mockCodingStore{
		nextCardID: 100,
		nextSnipID: 200,
	}
}

// ListDevCards devolve uma cópia segura dos cards armazenados em memória.
func (s *mockCodingStore) ListDevCards() ([]contracts.DevCard, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]contracts.DevCard, len(s.cards))
	copy(out, s.cards)
	return out, nil
}

// SaveDevCard insere ou atualiza um card no mock atribuindo ID quando necessário e registrando histórico.
func (s *mockCodingStore) SaveDevCard(card contracts.DevCard) (contracts.DevCard, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if card.ID <= 0 {
		s.nextCardID++
		card.ID = s.nextCardID
	}
	replaced := false
	for i := range s.cards {
		if s.cards[i].ID == card.ID {
			s.cards[i] = card
			replaced = true
			break
		}
	}
	if !replaced {
		s.cards = append(s.cards, card)
	}
	s.savedCards = append(s.savedCards, card)
	return card, nil
}

// DeleteDevCard registra o ID removido e exclui o card correspondente da fatia em memória.
func (s *mockCodingStore) DeleteDevCard(id int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.deletedIDs = append(s.deletedIDs, id)
	for i := range s.cards {
		if s.cards[i].ID == id {
			s.cards = append(s.cards[:i], s.cards[i+1:]...)
			break
		}
	}
	return nil
}

// ListSnippets filtra snippets por título, linguagem, código ou tags simulando busca lexical.
func (s *mockCodingStore) ListSnippets(query string) ([]contracts.CodeSnippet, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.listQueries = append(s.listQueries, query)
	q := strings.ToLower(strings.TrimSpace(query))
	var out []contracts.CodeSnippet
	for _, sn := range s.snippets {
		if q == "" ||
			strings.Contains(strings.ToLower(sn.Title), q) ||
			strings.Contains(strings.ToLower(sn.Language), q) ||
			strings.Contains(strings.ToLower(sn.Code), q) ||
			strings.Contains(strings.ToLower(strings.Join(sn.Tags, " ")), q) {
			out = append(out, sn)
		}
	}
	return out, nil
}

// SaveSnippet insere no topo ou atualiza um snippet existente e guarda histórico de gravações.
func (s *mockCodingStore) SaveSnippet(sn contracts.CodeSnippet) (contracts.CodeSnippet, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if sn.ID <= 0 {
		s.nextSnipID++
		sn.ID = s.nextSnipID
	}
	replaced := false
	for i := range s.snippets {
		if s.snippets[i].ID == sn.ID {
			s.snippets[i] = sn
			replaced = true
			break
		}
	}
	if !replaced {
		s.snippets = append([]contracts.CodeSnippet{sn}, s.snippets...)
	}
	s.savedSnips = append(s.savedSnips, sn)
	return sn, nil
}

// DeleteSnippet remove o snippet pelo ID no repositório simulado.
func (s *mockCodingStore) DeleteSnippet(id int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.snippets {
		if s.snippets[i].ID == id {
			s.snippets = append(s.snippets[:i], s.snippets[i+1:]...)
			break
		}
	}
	return nil
}

// mockSearchRegistry simula contracts.SearchRegistry em memória para validar indexação global (RF-CORE-02).
type mockSearchRegistry struct {
	mu    sync.Mutex
	items map[string]contracts.SearchItem
}

// newMockSearchRegistry constrói um mockSearchRegistry com mapa inicializado.
func newMockSearchRegistry() *mockSearchRegistry {
	return &mockSearchRegistry{items: make(map[string]contracts.SearchItem)}
}

// Upsert insere ou atualiza item no índice de busca simulado.
func (r *mockSearchRegistry) Upsert(item contracts.SearchItem) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.items[item.ID] = item
	return nil
}

// Delete remove um item indexado pelo identificador.
func (r *mockSearchRegistry) Delete(id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.items, id)
	return nil
}

// Query busca por substring em título e snippet dentro do índice simulado.
func (r *mockSearchRegistry) Query(text string, limit int) ([]contracts.SearchItem, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []contracts.SearchItem
	for _, it := range r.items {
		if strings.Contains(strings.ToLower(it.Title+" "+it.Snippet), strings.ToLower(text)) {
			out = append(out, it)
		}
	}
	return out, nil
}

// mockLinkGraph simula contracts.LinkGraph em memória para vínculos cruzados (RF-CORE-03).
type mockLinkGraph struct {
	mu    sync.Mutex
	links map[string][]contracts.SearchItem
}

// Link satisfaz contracts.LinkGraph sem persistência nos testes do módulo.
func (g *mockLinkGraph) Link(sourceType, sourceID, targetType, targetID string) error {
	return nil
}

// LinkWithRelation satisfaz vínculos rotulados no mock de grafo cruzado.
func (g *mockLinkGraph) LinkWithRelation(sourceType, sourceID, targetType, targetID, relation string) error {
	return nil
}

// GetLinks devolve os vínculos simulados para a chave entityType:entityID.
func (g *mockLinkGraph) GetLinks(entityType, entityID string) ([]contracts.SearchItem, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.links[entityType+":"+entityID], nil
}

// mockEventBus simula contracts.EventBus com disparo síncrono de handlers para testes (RF-CORE-04).
type mockEventBus struct {
	mu       sync.Mutex
	handlers map[contracts.EventTopic][]contracts.EventHandler
	events   []contracts.DomainEvent
}

// newMockEventBus inicializa um mockEventBus pronto para assinaturas e publicações.
func newMockEventBus() *mockEventBus {
	return &mockEventBus{handlers: make(map[contracts.EventTopic][]contracts.EventHandler)}
}

// Publish registra ev e notifica os handlers inscritos fora da seção crítica.
func (b *mockEventBus) Publish(ev contracts.DomainEvent) {
	b.mu.Lock()
	b.events = append(b.events, ev)
	hs := append([]contracts.EventHandler(nil), b.handlers[ev.Topic]...)
	b.mu.Unlock()
	for _, h := range hs {
		h(ev)
	}
}

// Subscribe registra handler para o tópico informado no barramento simulado.
func (b *mockEventBus) Subscribe(topic contracts.EventTopic, handler contracts.EventHandler) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.handlers[topic] = append(b.handlers[topic], handler)
}

// --- Helpers de teste ---

// newTestStyles cria estilos Lipgloss configurados para TrueColor ou fallback ANSI 16 (RNF-01).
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
		t.Fatalf("LoadTheme error: %v", err)
	}
	theme.ConfigureLipgloss()
	return ui.NewStyles(theme)
}

// runCmd executa comandos TEA (incluindo tea.BatchMsg e follow-up de profundidade limitada) sobre m.
func runCmd(t *testing.T, m *Module, cmd tea.Cmd) {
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
			runCmd(t, m, sub)
		}
		return
	}
	_, nextCmd := m.Update(msg)
	if nextCmd != nil {
		// Drena comandos encadeados com profundidade limitada para evitar loops infinitos.
		follow := nextCmd()
		if follow != nil {
			if subBatch, ok := follow.(tea.BatchMsg); ok {
				for _, sub := range subBatch {
					if sub != nil {
						if subMsg := sub(); subMsg != nil {
							m.Update(subMsg)
						}
					}
				}
			} else {
				m.Update(follow)
			}
		}
	}
}

// sendKey envia msg ao método Update de m e drena eventuais comandos assíncronos gerados.
func sendKey(t *testing.T, m *Module, msg tea.KeyMsg) {
	t.Helper()
	_, cmd := m.Update(msg)
	runCmd(t, m, cmd)
}

// typeString simula a digitação caractere por caractere de s no módulo m.
func typeString(t *testing.T, m *Module, s string) {
	t.Helper()
	for _, r := range s {
		var km tea.KeyMsg
		if r == ' ' {
			km = tea.KeyMsg{Type: tea.KeySpace, Runes: []rune{' '}}
		} else {
			km = tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}}
		}
		sendKey(t, m, km)
	}
}

// assertExactDimensionsAndRNF02 verifica conformidade estrita com RNF-02 e dimensões exatas wantW x wantH (RNF-04).
func assertExactDimensionsAndRNF02(t *testing.T, rendered string, wantW, wantH int) {
	t.Helper()
	if err := ui.ValidateRNF02(rendered); err != nil {
		t.Fatalf("RNF-02 validation failed: %v\nrendered:\n%s", err, ui.StripANSI(rendered))
	}
	lines := strings.Split(rendered, "\n")
	if len(lines) != wantH {
		t.Fatalf("line count = %d, want %d\nrendered:\n%s", len(lines), wantH, ui.StripANSI(rendered))
	}
	for i, line := range lines {
		if w := lipgloss.Width(line); w != wantW {
			t.Fatalf("line %d visual width = %d, want %d\nline: %q", i, w, wantW, ui.StripANSI(line))
		}
	}
}

// --- Suíte de testes ---

// TestModuleInterfacesAndMetadata valida metadados, sub-abas, dicas iniciais e implementação das interfaces de contracts.
func TestModuleInterfacesAndMetadata(t *testing.T) {
	m := New(Config{Styles: newTestStyles(t, false)})

	var _ contracts.WorkspaceModule = m
	var _ contracts.SubTabsProvider = m
	var _ contracts.InputCaptureChecker = m

	if m.ID() != contracts.ModCoding {
		t.Fatalf("ID() = %q, want %q", m.ID(), contracts.ModCoding)
	}
	if m.Title() != "PROGRAMACAO" {
		t.Fatalf("Title() = %q, want %q", m.Title(), "PROGRAMACAO")
	}
	if m.ContextColorToken() != "ctx_dev" {
		t.Fatalf("ContextColorToken() = %q, want %q", m.ContextColorToken(), "ctx_dev")
	}
	if got := m.SubTabsHeader(); got != "[1]Board  [2]Manuais/TLDR  [3]Repos" {
		t.Fatalf("SubTabsHeader() = %q", got)
	}
	if len(m.repoRoots) != 1 || m.repoRoots[0] != "." {
		t.Fatalf("expected default RepoRoots [.], got %v", m.repoRoots)
	}
	hints := m.ContextualHints()
	if len(hints) < 4 || len(hints) > 5 {
		t.Fatalf("expected 4-5 ContextualHints, got %d", len(hints))
	}
	if m.IsCapturingText() {
		t.Fatalf("expected IsCapturingText() == false initially")
	}
}

// TestKanbanNavigationAndMoveHL valida carregamento, navegação j/k/h/l,
// movimentação H/L/Shift+Setas, persistência na CodingStore, janela deslizante
// em 80x24 e criação de card pelo modal 'n' (RF-DEV-01, RNF-02, RNF-04).
func TestKanbanNavigationAndMoveHL(t *testing.T) {
	store := newMockCodingStore()
	store.cards = []contracts.DevCard{
		{ID: 1, Title: "Suporte .ics", RepoPath: "/tmp/tui-workspace", Branch: "main", Column: colBacklog, Priority: 1},
		{ID: 2, Title: "Exportar PDF", RepoPath: "/tmp/tui-workspace", Branch: "main", Column: colBacklog, Priority: 1},
		{ID: 3, Title: "Parser SQLite", RepoPath: "/tmp/tui-workspace", Branch: "feat/db", Column: colFocus, Priority: 2},
	}
	search := newMockSearchRegistry()
	m := New(Config{
		Styles:    newTestStyles(t, false),
		Coding:    store,
		Search:    search,
		RepoRoots: []string{t.TempDir()},
	})

	runCmd(t, m, m.Init())
	if len(m.cards) != 3 {
		t.Fatalf("expected 3 loaded cards, got %d", len(m.cards))
	}

	// Inicialmente na coluna 0 (BACKLOG), linha 0 ("Suporte .ics"); desce para a linha 1 ("Exportar PDF") com j.
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'j'}})
	sel, ok := m.selectedCard()
	if !ok || sel.ID != 2 {
		t.Fatalf("expected card ID 2 after 'j', got %+v (ok=%v)", sel, ok)
	}

	// Move o card para a direita com 'L' -> coluna 1 (FOCUS) e persiste via CodingStore.
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'L'}})
	if m.activeCol != 1 {
		t.Fatalf("expected activeCol=1 after 'L', got %d", m.activeCol)
	}
	sel, ok = m.selectedCard()
	if !ok || sel.ID != 2 || sel.Column != colFocus {
		t.Fatalf("expected card 2 in FOCUS, got %+v", sel)
	}

	store.mu.Lock()
	if len(store.savedCards) == 0 || store.savedCards[len(store.savedCards)-1].Column != colFocus {
		store.mu.Unlock()
		t.Fatalf("expected CodingStore.SaveDevCard to persist FOCUS column")
	}
	store.mu.Unlock()

	// Move novamente à direita com Shift+Right -> REVIEW e retorna com 'H' -> FOCUS.
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyShiftRight})
	if m.activeCol != 2 {
		t.Fatalf("expected activeCol=2 after Shift+Right, got %d", m.activeCol)
	}
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'H'}})
	if m.activeCol != 1 {
		t.Fatalf("expected activeCol=1 after 'H', got %d", m.activeCol)
	}

	// Move duas vezes com 'L' até DONE (col 3) e valida exibição na janela deslizante 80x24.
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'L'}})
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'L'}})
	if m.activeCol != 3 {
		t.Fatalf("expected activeCol=3 (DONE), got %d", m.activeCol)
	}
	v80 := m.View(80, 24)
	assertExactDimensionsAndRNF02(t, v80, 80, 24)
	if !strings.Contains(ui.StripANSI(v80), "CONCLUIDO") {
		t.Fatalf("expected CONCLUIDO column visible on 80x24 when col 3 active:\n%s", ui.StripANSI(v80))
	}

	// Testa criação de novo card via modal 'n'.
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'h'}}) // coluna 2
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'n'}})
	if !m.IsCapturingText() || m.modal != modalNewCard {
		t.Fatalf("expected modalNewCard to capture text")
	}
	typeString(t, m, "Novo Teste Bus")
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyCtrlS})
	if m.modal != modalNone {
		t.Fatalf("expected modalNewCard to close on Ctrl+S")
	}
	foundNew := false
	for _, c := range store.cards {
		if c.Title == "Novo Teste Bus" && c.Column == colReview {
			foundNew = true
		}
	}
	if !foundNew {
		t.Fatalf("expected new card persisted in REVIEW column, got %+v", store.cards)
	}
}

// TestContextSnapshotSaveAndHeadlessEditor valida preenchimento e persistência JSON
// do Context Snapshot ('s') além da degradação segura de 'o' quando $EDITOR está vazio (RF-DEV-02, RNF-06).
func TestContextSnapshotSaveAndHeadlessEditor(t *testing.T) {
	repoDir := t.TempDir()
	store := newMockCodingStore()
	store.cards = []contracts.DevCard{
		{ID: 10, Title: "Parser SQLite", RepoPath: repoDir, Branch: "", Column: colFocus},
	}
	m := New(Config{
		Styles:    newTestStyles(t, false),
		Coding:    store,
		RepoRoots: []string{repoDir},
	})
	runCmd(t, m, m.Init())

	// Seleciona a coluna FOCUS (col 1).
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'l'}})
	// Abre o modal de Context Snapshot com 's'.
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'s'}})
	if m.modal != modalSnapshot || !m.IsCapturingText() {
		t.Fatalf("expected modalSnapshot open and capturing text")
	}

	// Valida RNF-02 e dimensões exatas com o modal aberto.
	modalView := m.View(80, 24)
	assertExactDimensionsAndRNF02(t, modalView, 80, 24)

	// Navega pelos campos com Tab: Dir(0) -> Branch(1) -> File(2) -> Line(3) -> NextStep(4).
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyTab})
	typeString(t, m, "feat/wal-mode")
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyTab})
	typeString(t, m, "internal/infra/db/sqlite.go")
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyTab})
	typeString(t, m, "84")
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyTab})
	typeString(t, m, "Adicionar PRAGMA busy_timeout")
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyEnter})

	if m.modal != modalNone {
		t.Fatalf("expected modalSnapshot to close on Enter from last field")
	}

	// Verifica ContextSnapshotJSON persistido na CodingStore.
	cards, _ := store.ListDevCards()
	if len(cards) != 1 {
		t.Fatalf("expected 1 card, got %d", len(cards))
	}
	var snap contracts.ContextSnapshot
	if err := json.Unmarshal([]byte(cards[0].ContextSnapshotJSON), &snap); err != nil {
		t.Fatalf("invalid ContextSnapshotJSON %q: %v", cards[0].ContextSnapshotJSON, err)
	}
	if snap.ProjectDir != repoDir || snap.Branch != "feat/wal-mode" || snap.FilePath != "internal/infra/db/sqlite.go" || snap.Line != 84 || snap.NextStep != "Adicionar PRAGMA busy_timeout" {
		t.Fatalf("unexpected saved ContextSnapshot: %+v", snap)
	}
	if snap.SavedAt.IsZero() {
		t.Fatalf("expected non-zero SavedAt")
	}

	// Verifica que a visão renderizada exibe os dados do Context Snapshot.
	boardView := ui.StripANSI(m.View(100, 30))
	for _, want := range []string{"CONTEXT SNAPSHOT (RETOMADA RAPIDA)", "feat/wal-mode", "internal/infra/db/sqlite.go:84", "Adicionar PRAGMA busy_timeout"} {
		if !strings.Contains(boardView, want) {
			t.Fatalf("expected %q in board view:\n%s", want, boardView)
		}
	}

	// Testa 'o' em ambiente headless ($EDITOR vazio) garantindo feedback seguro sem panic.
	t.Setenv("EDITOR", "")
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'o'}})
	if !strings.Contains(m.statusMsg, "$EDITOR") {
		t.Fatalf("expected safe $EDITOR feedback, got %q", m.statusMsg)
	}
}

// TestOfflineCheatSheetsAndGracefulManualsAndSnippets verifica consulta rápida '/',
// os 5 cheat sheets embutidos, degradação quando man/tldr faltam no PATH, cópia OSC 52
// e criação/leitura Zen de snippets (RF-DEV-03, RF-DEV-04, RNF-06).
func TestOfflineCheatSheetsAndGracefulManualsAndSnippets(t *testing.T) {
	store := newMockCodingStore()
	store.snippets = []contracts.CodeSnippet{
		{
			ID:       1,
			Title:    "SQLite WAL Mode",
			Language: "sql",
			Tags:     []string{"sqlite", "wal"},
			Summary:  "Habilita concorrencia de leitura",
			Code:     "PRAGMA journal_mode=WAL;\nPRAGMA busy_timeout=5000;",
		},
	}
	search := newMockSearchRegistry()
	var oscOut bytes.Buffer

	m := New(Config{
		Styles:    newTestStyles(t, false),
		Coding:    store,
		Search:    search,
		RepoRoots: []string{t.TempDir()},
	})
	m.clipboardOut = &oscOut
	runCmd(t, m, m.Init())

	// Ativa a busca rápida no Board via '/'.
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'/'}})
	if !m.IsCapturingText() {
		t.Fatalf("expected IsCapturingText() true during Board quick lookup")
	}
	typeString(t, m, "wal")
	vBoard := ui.StripANSI(m.View(100, 30))
	if !strings.Contains(vBoard, "PRAGMA journal_mode=WAL") {
		t.Fatalf("expected offline SQLite WAL cheat sheet preview on Board quick lookup:\n%s", vBoard)
	}
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyEsc})

	// Alterna para a sub-aba 2 [2] Manuais/TLDR & Snippets.
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'2'}})
	if m.subTab != subTabManuals {
		t.Fatalf("expected subTabManuals after '2', got %v", m.subTab)
	}

	// Confirma presença das 5 categorias obrigatórias de cheat sheets offline (Git, Linux/Bash, SQL/SQLite, Go, Python).
	for _, query := range []string{"rebase", "journalctl", "PRAGMA", "goroutine", "dataclass"} {
		matches := m.filterCheatSheets(query)
		if len(matches) == 0 {
			t.Fatalf("expected offline cheat sheet match for %q", query)
		}
	}

	// Filtra via '/' no modo Manuais.
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'/'}})
	typeString(t, m, "python")
	vPy := ui.StripANSI(m.View(100, 30))
	if !strings.Contains(vPy, "Dataclass") {
		t.Fatalf("expected Python cheat sheet after filtering 'python':\n%s", vPy)
	}
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyEsc})

	// Testa degradação graciosa quando 'man' e 'tldr' não existem no PATH.
	t.Setenv("PATH", t.TempDir())
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'/'}})
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyCtrlU})
	typeString(t, m, "foobar_inexistente")
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyEnter})
	vMissing := m.View(80, 24)
	assertExactDimensionsAndRNF02(t, vMissing, 80, 24)
	if !strings.Contains(ui.StripANSI(vMissing), "nao instalados") && !strings.Contains(ui.StripANSI(vMissing), "indisponivel") {
		t.Fatalf("expected graceful degradation message when man/tldr unavailable:\n%s", ui.StripANSI(vMissing))
	}

	// Limpa filtro com Esc e alterna com Tab para o Cofre de Snippets.
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyEsc})
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyTab})
	if m.manualTabMode != manualsModeSnippets {
		t.Fatalf("expected manualsModeSnippets after Tab")
	}

	// Copia snippet selecionado com 'y' -> sem wl-copy/xclip no PATH, deve emitir sequência OSC 52.
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	wantB64 := base64.StdEncoding.EncodeToString([]byte("PRAGMA journal_mode=WAL;\nPRAGMA busy_timeout=5000;"))
	wantOSC := "\x1b]52;c;" + wantB64 + "\x07"
	if oscOut.String() != wantOSC {
		t.Fatalf("OSC 52 output = %q, want %q", oscOut.String(), wantOSC)
	}
	if !strings.Contains(m.statusMsg, "OSC 52") {
		t.Fatalf("expected OSC 52 confirmation in statusMsg, got %q", m.statusMsg)
	}

	// Cria um novo snippet pelo modal 'a' e valida persistência na CodingStore.
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'a'}})
	if m.modal != modalNewSnippet {
		t.Fatalf("expected modalNewSnippet")
	}
	typeString(t, m, "Go Timeout")
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyTab}) // Linguagem (padrão "go")
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyTab}) // Tags
	typeString(t, m, "go, context")
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyTab}) // Resumo
	typeString(t, m, "Context com timeout")
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyTab}) // Código
	typeString(t, m, "ctx, cancel := context.WithTimeout(ctx, time.Second)")
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyCtrlS})

	if m.modal != modalNone {
		t.Fatalf("expected modalNewSnippet closed after Ctrl+S")
	}
	store.mu.Lock()
	savedCount := len(store.savedSnips)
	store.mu.Unlock()
	if savedCount != 1 {
		t.Fatalf("expected 1 saved snippet in store, got %d", savedCount)
	}

	// Alterna leitor Zen em largura total ('z') e verifica dimensões exatas.
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'z'}})
	vZen := m.View(100, 30)
	assertExactDimensionsAndRNF02(t, vZen, 100, 30)
}

// TestGitReposScanAndPorcelainParsing testa o parser porcelain v1 (branch, ahead/behind,
// detached HEAD) e o escaneamento real de repositório Git aninhado até nível 2 (RF-DEV-05).
func TestGitReposScanAndPorcelainParsing(t *testing.T) {
	// Testes unitários do parseamento porcelain v1 de branch e ahead/behind.
	sample := "## feat/bus...origin/feat/bus [ahead 3, behind 2]\n M a.go\nA  b.go\n?? c.txt\n"
	parsed := parseGitStatusPorcelain(sample)
	if parsed.Branch != "feat/bus" || parsed.Upstream != "origin/feat/bus" {
		t.Fatalf("unexpected branch/upstream: %+v", parsed)
	}
	if parsed.Ahead != 3 || parsed.Behind != 2 || parsed.DirtyCount != 3 || parsed.StagedCount != 1 || parsed.ModifiedCount != 1 || parsed.UntrackedCount != 1 {
		t.Fatalf("unexpected porcelain counts: %+v", parsed)
	}

	detached := parseGitStatusPorcelain("## HEAD (no branch)\n")
	if detached.Branch != "HEAD (detached)" {
		t.Fatalf("expected detached branch, got %q", detached.Branch)
	}

	// Teste de integração com repositório Git temporário aninhado 2 níveis abaixo de root.
	root := t.TempDir()
	nestedRepo := filepath.Join(root, "org", "demo-repo")
	if err := os.MkdirAll(nestedRepo, 0o755); err != nil {
		t.Fatal(err)
	}
	runGit := func(args ...string) {
		cmd := exec.Command("git", append([]string{"-C", nestedRepo}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v (%s)", args, err, string(out))
		}
	}
	runGit("init", "-b", "main")
	if err := os.WriteFile(filepath.Join(nestedRepo, "README.md"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	m := New(Config{
		Styles:    newTestStyles(t, false),
		RepoRoots: []string{root},
	})
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'3'}})
	if m.subTab != subTabRepos {
		t.Fatalf("expected subTabRepos")
	}
	if len(m.repos) != 1 {
		t.Fatalf("expected 1 scanned repo at depth 2, got %d (%+v)", len(m.repos), m.repos)
	}
	if m.repos[0].Name != "demo-repo" || m.repos[0].Branch != "main" || m.repos[0].DirtyCount != 1 {
		t.Fatalf("unexpected scanned repo status: %+v", m.repos[0])
	}

	vRepos80 := m.View(80, 24)
	assertExactDimensionsAndRNF02(t, vRepos80, 80, 24)
	vRepos100 := m.View(100, 30)
	assertExactDimensionsAndRNF02(t, vRepos100, 100, 30)
	if !strings.Contains(ui.StripANSI(vRepos100), "demo-repo") {
		t.Fatalf("expected demo-repo in Repos view:\n%s", ui.StripANSI(vRepos100))
	}
}

// TestViewsAllSizesAndModesRNF02 valida ingestão de captura rápida [DEV] via EventBus
// e garante dimensões exatas e conformidade RNF-02 em TrueColor e ANSI 16 (RNF-01, RNF-04).
func TestViewsAllSizesAndModesRNF02(t *testing.T) {
	store := newMockCodingStore()
	store.cards = []contracts.DevCard{
		{ID: 1, Title: "Tarefa com acento: configuracao", Column: colBacklog, RepoPath: "~/code/app", Branch: "main"},
		{ID: 2, Title: "Implementar parser WAL", Column: colFocus, RepoPath: "~/code/app", Branch: "feat/wal"},
		{ID: 3, Title: "Testar race condition", Column: colReview, Branch: "feat/bus"},
		{ID: 4, Title: "Setup inicial", Column: colDone, Branch: "main"},
	}
	store.snippets = []contracts.CodeSnippet{
		{ID: 1, Title: "WAL Pragma", Language: "sql", Tags: []string{"sql"}, Summary: "WAL mode", Code: "PRAGMA journal_mode=WAL;"},
	}
	bus := newMockEventBus()

	for _, ansi16 := range []bool{false, true} {
		styles := newTestStyles(t, ansi16)
		m := New(Config{
			Styles:    styles,
			Bus:       bus,
			Coding:    store,
			RepoRoots: []string{t.TempDir()},
		})
		runCmd(t, m, m.Init())

		// Dispara captura rápida para DEV no EventBus validando ingestão thread-safe.
		bus.Publish(contracts.DomainEvent{
			Topic:     contracts.EvtQuickCaptureCreated,
			Source:    contracts.ModTDAH,
			Timestamp: time.Now(),
			Payload: contracts.QuickCapturePayload{
				TaskID:  99,
				Title:   "Corrigir migracao",
				Context: contracts.CtxDEV,
			},
		})
		sendKey(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'k'}}) // drena eventos pendentes do barramento

		for _, size := range [][2]int{{80, 24}, {80, 22}, {100, 30}, {100, 28}} {
			w, h := size[0], size[1]

			// Sub-aba 1: Board
			sendKey(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'1'}})
			assertExactDimensionsAndRNF02(t, m.View(w, h), w, h)

			// Sub-aba 2: Manuais e Snippets
			sendKey(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'2'}})
			assertExactDimensionsAndRNF02(t, m.View(w, h), w, h)
			sendKey(t, m, tea.KeyMsg{Type: tea.KeyTab})
			assertExactDimensionsAndRNF02(t, m.View(w, h), w, h)
			sendKey(t, m, tea.KeyMsg{Type: tea.KeyTab})

			// Sub-aba 3: Repos
			sendKey(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'3'}})
			assertExactDimensionsAndRNF02(t, m.View(w, h), w, h)
		}

		// Dimensões mínimas ou nulas nunca devem causar panic.
		if got := m.View(0, 0); got != "" {
			t.Fatalf("expected empty view for 0x0, got %q", got)
		}
		assertExactDimensionsAndRNF02(t, m.View(24, 10), 24, 10)
	}
}

// TestClipboardToolsMockManualsAndSnapshotBranchAutoDetect valida detecção automática
// de branch no Context Snapshot, limpeza de overstrikes groff em man simulado e cópia via wl-copy (RF-DEV-02 a RF-DEV-04).
func TestClipboardToolsMockManualsAndSnapshotBranchAutoDetect(t *testing.T) {
	binDir := t.TempDir()
	copiedFile := filepath.Join(binDir, "copied.txt")

	// Binário simulado wl-copy que grava stdin em copiedFile.
	wlCopyPath := filepath.Join(binDir, "wl-copy")
	wlScript := "#!/bin/sh\ncat > " + copiedFile + "\n"
	if err := os.WriteFile(wlCopyPath, []byte(wlScript), 0o755); err != nil {
		t.Fatal(err)
	}

	// Binário simulado man que emite overstrikes groff e pontuação não ASCII.
	manPath := filepath.Join(binDir, "man")
	manScript := "#!/bin/sh\nprintf 'N\\bNA\\bAM\\bME\\bE\\n    sqlite3 ‐ CLI — test\\n'\n"
	if err := os.WriteFile(manPath, []byte(manScript), 0o755); err != nil {
		t.Fatal(err)
	}

	t.Setenv("PATH", binDir+":"+os.Getenv("PATH"))

	// Cria repositório Git real na branch feat/snap-auto.
	repoDir := t.TempDir()
	if out, err := exec.Command("git", "-C", repoDir, "init", "-b", "feat/snap-auto").CombinedOutput(); err != nil {
		t.Fatalf("git init failed: %v (%s)", err, string(out))
	}

	store := newMockCodingStore()
	store.cards = []contracts.DevCard{
		{ID: 55, Title: "Snap Auto", RepoPath: repoDir, Column: colBacklog},
	}
	store.snippets = []contracts.CodeSnippet{
		{ID: 7, Title: "Test Copy", Language: "go", Code: "fmt.Println(\"ok\")"},
	}

	m := New(Config{
		Styles:    newTestStyles(t, false),
		Coding:    store,
		RepoRoots: []string{repoDir},
	})
	runCmd(t, m, m.Init())

	// Pressiona 's' -> detectBranchCmd assíncrono preenche Branch vazia no modal de Snapshot.
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'s'}})
	if m.snapBranch.Value() != "feat/snap-auto" {
		t.Fatalf("expected auto-detected branch 'feat/snap-auto', got %q", m.snapBranch.Value())
	}
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyEsc})

	// Alterna para Sub-aba 2 e testa limpeza de overstrikes groff + conformidade RNF-02.
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'2'}})
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'/'}})
	typeString(t, m, "sqlite3")
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyEnter})
	vMan := m.View(100, 30)
	assertExactDimensionsAndRNF02(t, vMan, 100, 30)
	if !strings.Contains(ui.StripANSI(vMan), "NAME") {
		t.Fatalf("expected cleaned groff overstrike 'NAME' in manual view:\n%s", ui.StripANSI(vMan))
	}

	// Alterna para Snippets e copia via wl-copy simulado.
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyEsc})
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyTab})
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	gotBytes, err := os.ReadFile(copiedFile)
	if err != nil {
		t.Fatalf("expected wl-copy to write %s: %v", copiedFile, err)
	}
	if string(gotBytes) != "fmt.Println(\"ok\")" {
		t.Fatalf("wl-copy received %q", string(gotBytes))
	}
	if !strings.Contains(m.statusMsg, "wl-copy") {
		t.Fatalf("expected wl-copy status message, got %q", m.statusMsg)
	}
}
