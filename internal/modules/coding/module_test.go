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

// --- Mocks ---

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

func newMockCodingStore() *mockCodingStore {
	return &mockCodingStore{
		nextCardID: 100,
		nextSnipID: 200,
	}
}

func (s *mockCodingStore) ListDevCards() ([]contracts.DevCard, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]contracts.DevCard, len(s.cards))
	copy(out, s.cards)
	return out, nil
}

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

type mockSearchRegistry struct {
	mu    sync.Mutex
	items map[string]contracts.SearchItem
}

func newMockSearchRegistry() *mockSearchRegistry {
	return &mockSearchRegistry{items: make(map[string]contracts.SearchItem)}
}

func (r *mockSearchRegistry) Upsert(item contracts.SearchItem) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.items[item.ID] = item
	return nil
}

func (r *mockSearchRegistry) Delete(id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.items, id)
	return nil
}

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

type mockLinkGraph struct {
	mu    sync.Mutex
	links map[string][]contracts.SearchItem
}

func (g *mockLinkGraph) Link(sourceType, sourceID, targetType, targetID string) error {
	return nil
}
func (g *mockLinkGraph) LinkWithRelation(sourceType, sourceID, targetType, targetID, relation string) error {
	return nil
}
func (g *mockLinkGraph) GetLinks(entityType, entityID string) ([]contracts.SearchItem, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.links[entityType+":"+entityID], nil
}

type mockEventBus struct {
	mu       sync.Mutex
	handlers map[contracts.EventTopic][]contracts.EventHandler
	events   []contracts.DomainEvent
}

func newMockEventBus() *mockEventBus {
	return &mockEventBus{handlers: make(map[contracts.EventTopic][]contracts.EventHandler)}
}

func (b *mockEventBus) Publish(ev contracts.DomainEvent) {
	b.mu.Lock()
	b.events = append(b.events, ev)
	hs := append([]contracts.EventHandler(nil), b.handlers[ev.Topic]...)
	b.mu.Unlock()
	for _, h := range hs {
		h(ev)
	}
}

func (b *mockEventBus) Subscribe(topic contracts.EventTopic, handler contracts.EventHandler) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.handlers[topic] = append(b.handlers[topic], handler)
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
		t.Fatalf("LoadTheme error: %v", err)
	}
	theme.ConfigureLipgloss()
	return ui.NewStyles(theme)
}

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
		// Drain follow-up commands cleanly (avoiding infinite loops, bounded depth).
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

func sendKey(t *testing.T, m *Module, msg tea.KeyMsg) {
	t.Helper()
	_, cmd := m.Update(msg)
	runCmd(t, m, cmd)
}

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

// --- Tests ---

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

	// Initially on column 0 (BACKLOG), row 0 ("Suporte .ics").
	// Move down to row 1 ("Exportar PDF") with j.
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'j'}})
	sel, ok := m.selectedCard()
	if !ok || sel.ID != 2 {
		t.Fatalf("expected card ID 2 after 'j', got %+v (ok=%v)", sel, ok)
	}

	// Move card right with 'L' -> column 1 (FOCUS) and persist via CodingStore.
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

	// Move right again with shift+right -> REVIEW, then left with 'H' -> FOCUS.
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyShiftRight})
	if m.activeCol != 2 {
		t.Fatalf("expected activeCol=2 after Shift+Right, got %d", m.activeCol)
	}
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'H'}})
	if m.activeCol != 1 {
		t.Fatalf("expected activeCol=1 after 'H', got %d", m.activeCol)
	}

	// Move right with 'L' twice to DONE (col 3), verify card appears in View(80, 24) sliding window.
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

	// Test creating new card via 'n' modal.
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'h'}}) // col 2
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

	// Select FOCUS column (col 1).
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'l'}})
	// Open Context Snapshot modal with 's'.
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'s'}})
	if m.modal != modalSnapshot || !m.IsCapturingText() {
		t.Fatalf("expected modalSnapshot open and capturing text")
	}

	// Validate modal RNF-02 and exact dimensions while open.
	modalView := m.View(80, 24)
	assertExactDimensionsAndRNF02(t, modalView, 80, 24)

	// Navigate fields with Tab: Dir(0) -> Branch(1) -> File(2) -> Line(3) -> NextStep(4).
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

	// Verify ContextSnapshotJSON saved in CodingStore.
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

	// Verify rendered view shows Context Snapshot details.
	boardView := ui.StripANSI(m.View(100, 30))
	for _, want := range []string{"CONTEXT SNAPSHOT (RETOMADA RAPIDA)", "feat/wal-mode", "internal/infra/db/sqlite.go:84", "Adicionar PRAGMA busy_timeout"} {
		if !strings.Contains(boardView, want) {
			t.Fatalf("expected %q in board view:\n%s", want, boardView)
		}
	}

	// Test 'o' in headless environment ($EDITOR empty) returns safe feedback without crash.
	t.Setenv("EDITOR", "")
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'o'}})
	if !strings.Contains(m.statusMsg, "$EDITOR") {
		t.Fatalf("expected safe $EDITOR feedback, got %q", m.statusMsg)
	}
}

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

	// Switch to Sub-tab 1 Quick Lookup via '/'.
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

	// Switch to Sub-tab 2 [2] Manuais/TLDR & Snippets.
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'2'}})
	if m.subTab != subTabManuals {
		t.Fatalf("expected subTabManuals after '2', got %v", m.subTab)
	}

	// Verify all 5 required offline cheat sheet categories exist (Git, Linux/Bash, SQL/SQLite, Go, Python).
	for _, query := range []string{"rebase", "journalctl", "PRAGMA", "goroutine", "dataclass"} {
		matches := m.filterCheatSheets(query)
		if len(matches) == 0 {
			t.Fatalf("expected offline cheat sheet match for %q", query)
		}
	}

	// Filter via '/' in Manuals mode.
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'/'}})
	typeString(t, m, "python")
	vPy := ui.StripANSI(m.View(100, 30))
	if !strings.Contains(vPy, "Dataclass") {
		t.Fatalf("expected Python cheat sheet after filtering 'python':\n%s", vPy)
	}
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyEsc})

	// Test graceful degradation when 'man' and 'tldr' are missing from PATH.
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

	// Clear filter with Esc and switch with Tab to Cofre de Snippets.
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyEsc})
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyTab})
	if m.manualTabMode != manualsModeSnippets {
		t.Fatalf("expected manualsModeSnippets after Tab")
	}

	// Copy selected snippet with 'y' -> with empty PATH (no wl-copy/xclip), must emit OSC 52!
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	wantB64 := base64.StdEncoding.EncodeToString([]byte("PRAGMA journal_mode=WAL;\nPRAGMA busy_timeout=5000;"))
	wantOSC := "\x1b]52;c;" + wantB64 + "\x07"
	if oscOut.String() != wantOSC {
		t.Fatalf("OSC 52 output = %q, want %q", oscOut.String(), wantOSC)
	}
	if !strings.Contains(m.statusMsg, "OSC 52") {
		t.Fatalf("expected OSC 52 confirmation in statusMsg, got %q", m.statusMsg)
	}

	// Create a new snippet via 'a' modal and verify CodingStore persistence.
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'a'}})
	if m.modal != modalNewSnippet {
		t.Fatalf("expected modalNewSnippet")
	}
	typeString(t, m, "Go Timeout")
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyTab}) // Lang (default "go")
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyTab}) // Tags
	typeString(t, m, "go, context")
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyTab}) // Summary
	typeString(t, m, "Context com timeout")
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyTab}) // Code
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

	// Toggle Zen full-width reader and verify dimensions.
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'z'}})
	vZen := m.View(100, 30)
	assertExactDimensionsAndRNF02(t, vZen, 100, 30)
}

func TestGitReposScanAndPorcelainParsing(t *testing.T) {
	// Unit tests for porcelain v1 branch & ahead/behind parsing.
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

	// Integration test with real temporary git repo nested 2 levels under root.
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

		// Trigger EventBus quick capture for DEV to verify thread-safe bus ingestion.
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
		sendKey(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'k'}}) // drains pending bus events

		for _, size := range [][2]int{{80, 24}, {80, 22}, {100, 30}, {100, 28}} {
			w, h := size[0], size[1]

			// Sub-tab 1: Board
			sendKey(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'1'}})
			assertExactDimensionsAndRNF02(t, m.View(w, h), w, h)

			// Sub-tab 2: Manuals & Snippets
			sendKey(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'2'}})
			assertExactDimensionsAndRNF02(t, m.View(w, h), w, h)
			sendKey(t, m, tea.KeyMsg{Type: tea.KeyTab})
			assertExactDimensionsAndRNF02(t, m.View(w, h), w, h)
			sendKey(t, m, tea.KeyMsg{Type: tea.KeyTab})

			// Sub-tab 3: Repos
			sendKey(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'3'}})
			assertExactDimensionsAndRNF02(t, m.View(w, h), w, h)
		}

		// Degenerate tiny / zero sizes must never panic.
		if got := m.View(0, 0); got != "" {
			t.Fatalf("expected empty view for 0x0, got %q", got)
		}
		assertExactDimensionsAndRNF02(t, m.View(24, 10), 24, 10)
	}
}

func TestClipboardToolsMockManualsAndSnapshotBranchAutoDetect(t *testing.T) {
	binDir := t.TempDir()
	copiedFile := filepath.Join(binDir, "copied.txt")

	// Fake wl-copy that writes stdin to copiedFile.
	wlCopyPath := filepath.Join(binDir, "wl-copy")
	wlScript := "#!/bin/sh\ncat > " + copiedFile + "\n"
	if err := os.WriteFile(wlCopyPath, []byte(wlScript), 0o755); err != nil {
		t.Fatal(err)
	}

	// Fake man that outputs groff overstrikes and non-ASCII punctuation.
	manPath := filepath.Join(binDir, "man")
	manScript := "#!/bin/sh\nprintf 'N\\bNA\\bAM\\bME\\bE\\n    sqlite3 ‐ CLI — test\\n'\n"
	if err := os.WriteFile(manPath, []byte(manScript), 0o755); err != nil {
		t.Fatal(err)
	}

	t.Setenv("PATH", binDir+":"+os.Getenv("PATH"))

	// Create a real git repo on branch feat/snap-auto.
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

	// Press 's' -> async detectBranchCmd fills empty Branch in Snapshot modal!
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'s'}})
	if m.snapBranch.Value() != "feat/snap-auto" {
		t.Fatalf("expected auto-detected branch 'feat/snap-auto', got %q", m.snapBranch.Value())
	}
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyEsc})

	// Switch to Sub-tab 2, test mock man output overstrike cleaning + RNF-02.
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'2'}})
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'/'}})
	typeString(t, m, "sqlite3")
	sendKey(t, m, tea.KeyMsg{Type: tea.KeyEnter})
	vMan := m.View(100, 30)
	assertExactDimensionsAndRNF02(t, vMan, 100, 30)
	if !strings.Contains(ui.StripANSI(vMan), "NAME") {
		t.Fatalf("expected cleaned groff overstrike 'NAME' in manual view:\n%s", ui.StripANSI(vMan))
	}

	// Switch to Snippets and copy via fake wl-copy.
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
