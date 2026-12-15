package files

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"tui-workspace/internal/contracts"
	"tui-workspace/internal/ui"
)

// --- Mocks thread-safe para testes do módulo Arquivos & Discos ---

// mockBookmarkStore simula contracts.BookmarkStore em memória com deduplicação por caminho (RF-ARQ-04).
type mockBookmarkStore struct {
	mu     sync.Mutex
	nextID int64
	items  []contracts.FileBookmark
}

// AddBookmark insere ou atualiza um favorito em memória atribuindo ID incremental.
func (s *mockBookmarkStore) AddBookmark(b contracts.FileBookmark) (contracts.FileBookmark, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.items {
		if filepath.Clean(s.items[i].Path) == filepath.Clean(b.Path) {
			b.ID = s.items[i].ID
			s.items[i] = b
			return b, nil
		}
	}
	s.nextID++
	b.ID = s.nextID
	s.items = append(s.items, b)
	return b, nil
}

// RemoveBookmark remove o favorito cujo ID corresponde ao informado.
func (s *mockBookmarkStore) RemoveBookmark(id int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]contracts.FileBookmark, 0, len(s.items))
	for _, it := range s.items {
		if it.ID != id {
			out = append(out, it)
		}
	}
	s.items = out
	return nil
}

// ListBookmarks retorna uma cópia segura dos favoritos armazenados.
func (s *mockBookmarkStore) ListBookmarks() ([]contracts.FileBookmark, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]contracts.FileBookmark, len(s.items))
	copy(out, s.items)
	return out, nil
}

// mockSearchRegistry simula contracts.SearchRegistry para validar indexação, exclusão e barreira RF-PSI-06.
type mockSearchRegistry struct {
	mu      sync.Mutex
	items   map[string]contracts.SearchItem
	upserts []contracts.SearchItem
	deleted []string
}

// newMockSearchRegistry inicializa um índice de busca simulado vazio.
func newMockSearchRegistry() *mockSearchRegistry {
	return &mockSearchRegistry{
		items: make(map[string]contracts.SearchItem),
	}
}

// Upsert grava item no mapa e registra o histórico para inspeção nos testes.
func (r *mockSearchRegistry) Upsert(item contracts.SearchItem) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.items[item.ID] = item
	r.upserts = append(r.upserts, item)
	return nil
}

// Delete remove id do mapa e registra a exclusão para validação após move/delete.
func (r *mockSearchRegistry) Delete(id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.items, id)
	r.deleted = append(r.deleted, id)
	return nil
}

// Query realiza busca simples por substring em título e snippet até limit resultados.
func (r *mockSearchRegistry) Query(text string, limit int) ([]contracts.SearchItem, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []contracts.SearchItem
	for _, it := range r.items {
		if text == "" || strings.Contains(strings.ToLower(it.Title+it.Snippet), strings.ToLower(text)) {
			out = append(out, it)
			if limit > 0 && len(out) >= limit {
				break
			}
		}
	}
	return out, nil
}

// --- Helpers de teste ---

// newTestStyles inicializa estilos em TrueColor ou ANSI 16 (RNF-01) restaurando o perfil ao término.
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
		t.Fatalf("LoadTheme failed: %v", err)
	}
	theme.ConfigureLipgloss()
	return ui.NewStyles(theme)
}

// drainCmds drena recursivamente toda a cadeia de tea.Cmd gerada pelo módulo.
func drainCmds(t *testing.T, m *Module, cmd tea.Cmd) {
	t.Helper()
	drainCmdsWithHook(t, m, cmd, nil)
}

// drainCmdsWithHook executa a fila de tea.Cmd invocando onMsg antes de cada Update (útil para observar progresso em background).
func drainCmdsWithHook(t *testing.T, m *Module, cmd tea.Cmd, onMsg func(tea.Msg)) {
	t.Helper()
	const maxSteps = 100
	queue := []tea.Cmd{}
	if cmd != nil {
		queue = append(queue, cmd)
	}
	steps := 0
	for len(queue) > 0 {
		steps++
		if steps > maxSteps {
			t.Fatalf("exceeded max async command steps (%d)", maxSteps)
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
			queue = append(queue, batch...)
			continue
		}
		if onMsg != nil {
			onMsg(msg)
		}
		updated, nextCmd := m.Update(msg)
		if updatedMod, ok := updated.(*Module); ok {
			m = updatedMod
		}
		if nextCmd != nil {
			queue = append(queue, nextCmd)
		}
	}
}

// sendKey encaminha key para m.Update e devolve o tea.Cmd emitido.
func sendKey(t *testing.T, m *Module, key tea.KeyMsg) tea.Cmd {
	t.Helper()
	_, cmd := m.Update(key)
	return cmd
}

// sendRune envia uma tecla de caractere r para m.Update.
func sendRune(t *testing.T, m *Module, r rune) tea.Cmd {
	t.Helper()
	return sendKey(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
}

// sendSpecial envia uma tecla especial (Tab, Enter, Space, F5..F8, etc.) para m.Update.
func sendSpecial(t *testing.T, m *Module, kt tea.KeyType) tea.Cmd {
	t.Helper()
	return sendKey(t, m, tea.KeyMsg{Type: kt})
}

// assertViewDimensionsAndRNF02 valida que m.View respeita RNF-02 e possui exatamente width x height células (RNF-04).
func assertViewDimensionsAndRNF02(t *testing.T, m *Module, width, height int) string {
	t.Helper()
	view := m.View(width, height)
	if err := ui.ValidateRNF02(view); err != nil {
		t.Fatalf("RNF-02 validation failed for %dx%d: %v\nview:\n%s", width, height, err, view)
	}
	lines := strings.Split(view, "\n")
	if len(lines) != height {
		t.Fatalf("view(%d,%d) line count = %d, want %d\nview:\n%s", width, height, len(lines), height, view)
	}
	for i, line := range lines {
		if w := lipgloss.Width(line); w != width {
			t.Fatalf("view(%d,%d) line %d visual width = %d, want %d\nline: %q", width, height, i, w, width, line)
		}
	}
	return view
}

// createSampleTree cria em diretório temporário arquivos Markdown, CSV, Go, PDF e texto acentuado para os testes.
func createSampleTree(t *testing.T) string {
	t.Helper()
	root := t.TempDir()

	if err := os.MkdirAll(filepath.Join(root, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "dest"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "docs", "sub.txt"), []byte("inside docs\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "aula_04.md"), []byte("# Aula 04: Arvores Binarias\n\n- Percursos\n- Balanceamento\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "notas.csv"), []byte("Aluno,P1,Media\nAna Silva,8.5,9.0\nBruno,5.0,5.5\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "exemplo.go"), []byte("package main\n\n// Comentario\nfunc main() {\n\tprintln(\"ok\", 42)\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "manual.pdf"), []byte("%PDF-1.4\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "relatório_ç.txt"), []byte("Texto com acentuação e travessão — teste.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return root
}

// findEntryIndex localiza o índice de name na fatia de fileEntry retornando -1 se ausente.
func findEntryIndex(entries []fileEntry, name string) int {
	for i, e := range entries {
		if e.Name == name {
			return i
		}
	}
	return -1
}

// --- Testes ---

// TestModuleContractsAndHints valida os contratos do módulo de arquivos (WorkspaceModule
// e InputCaptureChecker) e a conformidade RNF-02 das dicas contextuais.
func TestModuleContractsAndHints(t *testing.T) {
	m := New(Config{
		Styles:   newTestStyles(t, false),
		StartDir: t.TempDir(),
	})

	if m.ID() != contracts.ModFiles {
		t.Fatalf("ID() = %q, want %q", m.ID(), contracts.ModFiles)
	}
	if m.Title() != "ARQUIVOS & DISCOS" {
		t.Fatalf("Title() = %q, want %q", m.Title(), "ARQUIVOS & DISCOS")
	}
	if m.ContextColorToken() != "ctx_files" {
		t.Fatalf("ContextColorToken() = %q, want %q", m.ContextColorToken(), "ctx_files")
	}
	if m.IsCapturingText() {
		t.Fatalf("expected IsCapturingText() == false initially")
	}

	hints := m.ContextualHints()
	if len(hints) < 4 || len(hints) > 5 {
		t.Fatalf("ContextualHints() len = %d, want 4..5", len(hints))
	}
	for _, h := range hints {
		if err := ui.ValidateRNF02(h.Key + " " + h.Desc); err != nil {
			t.Fatalf("ContextualHint %+v failed RNF-02: %v", h, err)
		}
	}
}

// TestListingNavigationAndViewsRNF02 valida a ordenação (.., diretórios, arquivos),
// badges por extensão, renderização ANSI 16 e TrueColor em 80x24/100x30, navegação
// por teclado (j/k/Enter/Backspace/Tab/Space) e preservação de estado em OnBlur/OnFocus (RF-ARQ-01, RNF-02).
func TestListingNavigationAndViewsRNF02(t *testing.T) {
	root := createSampleTree(t)

	for _, ansi16 := range []bool{false, true} {
		m := New(Config{
			Styles:          newTestStyles(t, ansi16),
			StartDir:        root,
			VaultMountPoint: "/mnt/cofre_clinico",
		})
		m.lsblkRunner = func(ctx context.Context) ([]byte, error) {
			return []byte(`{
				"blockdevices": [
					{"name":"nvme0n1","mountpoint":null,"size":"480G","children":[
						{"name":"nvme0n1p2","mountpoint":"/","size":"480G","fssize":"480G","fsused":"230G","fsuse%":"48%"}
					]},
					{"name":"sda","mountpoint":null,"size":"500G","children":[
						{"name":"sda1","mountpoint":"/mnt/cofre_clinico","size":"500G","fssize":"500G","fsused":"90G","fsuse%":"18%"}
					]}
				]
			}`), nil
		}

		drainCmds(t, m, m.Init())

		if !m.left.loaded || len(m.left.entries) < 7 {
			t.Fatalf("expected left pane entries loaded, got len=%d err=%q", len(m.left.entries), m.left.err)
		}

		// Verify sorting: .. first, then directories (dest, docs), then files.
		if !m.left.entries[0].IsParent || m.left.entries[0].Name != ".." {
			t.Fatalf("entry[0] = %+v, want '..'", m.left.entries[0])
		}
		if m.left.entries[1].Name != "dest" || m.left.entries[1].Badge != "[DIR]" {
			t.Fatalf("entry[1] = %+v, want dest [DIR]", m.left.entries[1])
		}
		if m.left.entries[2].Name != "docs" || m.left.entries[2].Badge != "[DIR]" {
			t.Fatalf("entry[2] = %+v, want docs [DIR]", m.left.entries[2])
		}

		// Verify file badges.
		mdIdx := findEntryIndex(m.left.entries, "aula_04.md")
		csvIdx := findEntryIndex(m.left.entries, "notas.csv")
		goIdx := findEntryIndex(m.left.entries, "exemplo.go")
		pdfIdx := findEntryIndex(m.left.entries, "manual.pdf")
		txtIdx := findEntryIndex(m.left.entries, "relatório_ç.txt")
		if mdIdx < 0 || m.left.entries[mdIdx].Badge != "[MD]" {
			t.Fatalf("unexpected md badge: %+v", m.left.entries)
		}
		if csvIdx < 0 || m.left.entries[csvIdx].Badge != "[CSV]" {
			t.Fatalf("unexpected csv badge")
		}
		if goIdx < 0 || m.left.entries[goIdx].Badge != "[GO]" {
			t.Fatalf("unexpected go badge")
		}
		if pdfIdx < 0 || m.left.entries[pdfIdx].Badge != "[PDF]" {
			t.Fatalf("unexpected pdf badge")
		}
		if txtIdx < 0 || m.left.entries[txtIdx].Badge != "[FILE]" {
			t.Fatalf("unexpected txt badge")
		}

		// Validate 80x24 and 100x30 views and RNF-02 compliance.
		v80 := assertViewDimensionsAndRNF02(t, m, 80, 24)
		plain80 := ui.StripANSI(v80)
		for _, want := range []string{"DISCOS & MONTAGENS (lsblk)", "[MONTADO]", "[LOCK ISOLADO]", "█", "░", "[DIR]", "[MD]", "> .."} {
			if !strings.Contains(plain80, want) {
				t.Fatalf("ansi16=%v view(80,24) missing %q\n%s", ansi16, want, plain80)
			}
		}

		v100 := assertViewDimensionsAndRNF02(t, m, 100, 30)
		plain100 := ui.StripANSI(v100)
		if !strings.Contains(plain100, "/dev/sda1 (/mnt/cofre_clinico)") {
			t.Fatalf("ansi16=%v view(100,30) missing vault device label:\n%s", ansi16, plain100)
		}

		// Navigate j/k and Enter into docs/, then Backspace back to root.
		drainCmds(t, m, sendRune(t, m, 'j')) // dest
		drainCmds(t, m, sendRune(t, m, 'j')) // docs
		if cur, ok := m.left.currentEntry(); !ok || cur.Name != "docs" {
			t.Fatalf("expected cursor on 'docs', got %+v", cur)
		}
		drainCmds(t, m, sendSpecial(t, m, tea.KeyEnter))
		if m.left.dir != filepath.Join(root, "docs") {
			t.Fatalf("expected left dir to enter docs, got %q", m.left.dir)
		}
		if findEntryIndex(m.left.entries, "sub.txt") < 0 {
			t.Fatalf("expected sub.txt inside docs/")
		}
		drainCmds(t, m, sendSpecial(t, m, tea.KeyBackspace))
		if m.left.dir != root {
			t.Fatalf("expected Backspace to return to %q, got %q", root, m.left.dir)
		}

		// Tab toggles between left and right panes.
		if m.focus != focusLeft {
			t.Fatalf("expected initial focusLeft")
		}
		drainCmds(t, m, sendSpecial(t, m, tea.KeyTab))
		if m.focus != focusRight {
			t.Fatalf("expected focusRight after Tab")
		}
		drainCmds(t, m, sendSpecial(t, m, tea.KeyTab))
		if m.focus != focusLeft {
			t.Fatalf("expected focusLeft after second Tab")
		}

		// Space toggles multi-selection *.
		drainCmds(t, m, sendSpecial(t, m, tea.KeySpace))
		if len(m.left.selected) != 1 {
			t.Fatalf("expected 1 selected entry, got %d", len(m.left.selected))
		}
		vSel := assertViewDimensionsAndRNF02(t, m, 100, 30)
		if !strings.Contains(ui.StripANSI(vSel), "> * [DIR]") {
			t.Fatalf("expected '> * [DIR]' marker in view:\n%s", ui.StripANSI(vSel))
		}
		drainCmds(t, m, sendSpecial(t, m, tea.KeySpace))
		if len(m.left.selected) != 0 {
			t.Fatalf("expected selection cleared on second Space")
		}

		// Test Tab persistence via OnBlur / OnFocus.
		drainCmds(t, m, m.OnBlur())
		drainCmds(t, m, m.OnFocus())
		if m.left.dir != root {
			t.Fatalf("expected OnFocus to preserve dir %q", root)
		}
	}
}

// TestAsyncPreviewMarkdownCSVCodeAndPDF verifica o fluxo assíncrono de pré-visualização
// via tea.Cmd para Markdown, CSV em tabela ASCII, destaque de código Go, fallback de
// pdftotext ausente, sanitização de texto PDF para RNF-02 e rolagem de preview (RF-ARQ-02).
func TestAsyncPreviewMarkdownCSVCodeAndPDF(t *testing.T) {
	root := createSampleTree(t)
	m := New(Config{
		Styles:   newTestStyles(t, false),
		StartDir: root,
	})
	m.lsblkRunner = func(ctx context.Context) ([]byte, error) {
		return []byte(`{"blockdevices":[]}`), nil
	}
	drainCmds(t, m, m.Init())

	// Preview Markdown via Enter.
	mdIdx := findEntryIndex(m.left.entries, "aula_04.md")
	m.left.cursor = mdIdx
	drainCmds(t, m, sendSpecial(t, m, tea.KeyEnter))
	if m.rightMode != rightModePreview {
		t.Fatalf("expected rightModePreview after Enter on .md")
	}
	if m.preview.kind != previewMarkdown {
		t.Fatalf("expected previewMarkdown, got %v", m.preview.kind)
	}
	vMD := ui.StripANSI(assertViewDimensionsAndRNF02(t, m, 100, 30))
	if !strings.Contains(vMD, "PREVIEW: aula_04.md") || !strings.Contains(vMD, "1 | # Aula 04: Arvores Binarias") {
		t.Fatalf("expected numbered markdown preview, got:\n%s", vMD)
	}

	// Move down to CSV while right pane is in preview mode -> auto-updates preview to aligned ASCII table.
	csvIdx := findEntryIndex(m.left.entries, "notas.csv")
	for m.left.cursor != csvIdx {
		delta := 1
		if m.left.cursor > csvIdx {
			delta = -1
		}
		key := 'j'
		if delta < 0 {
			key = 'k'
		}
		drainCmds(t, m, sendRune(t, m, key))
	}
	if m.preview.kind != previewCSV {
		t.Fatalf("expected previewCSV, got %v", m.preview.kind)
	}
	vCSV := ui.StripANSI(assertViewDimensionsAndRNF02(t, m, 100, 30))
	if !strings.Contains(vCSV, "Aluno") || !strings.Contains(vCSV, "Ana Silva") || !strings.Contains(vCSV, "-+-") {
		t.Fatalf("expected aligned ASCII CSV columns in preview:\n%s", vCSV)
	}

	// Preview Go file with syntax highlighting and line numbers.
	m.left.cursor = findEntryIndex(m.left.entries, "exemplo.go")
	drainCmds(t, m, sendRune(t, m, 'p')) // toggle off
	drainCmds(t, m, sendRune(t, m, 'p')) // toggle on -> loads current cursor
	if m.preview.kind != previewCode {
		t.Fatalf("expected previewCode for .go, got %v", m.preview.kind)
	}
	vGo := assertViewDimensionsAndRNF02(t, m, 80, 24)
	if !strings.Contains(ui.StripANSI(vGo), "package main") {
		t.Fatalf("expected go code preview content")
	}

	// Preview PDF with missing pdftotext -> graceful degradation.
	m.pdftotextRunner = func(ctx context.Context, path string) ([]byte, error) {
		return nil, errPdftotextMissing
	}
	m.left.cursor = findEntryIndex(m.left.entries, "manual.pdf")
	drainCmds(t, m, sendSpecial(t, m, tea.KeyEnter))
	vPDFMissing := ui.StripANSI(assertViewDimensionsAndRNF02(t, m, 80, 24))
	if !strings.Contains(vPDFMissing, "pdftotext indisponivel no sistema") {
		t.Fatalf("expected graceful pdftotext degradation message, got:\n%s", vPDFMissing)
	}

	// Preview PDF with mocked pdftotext outputting form feed & accents.
	m.pdftotextRunner = func(ctx context.Context, path string) ([]byte, error) {
		return []byte("Página 1 — Resumo Clínico\fPágina 2"), nil
	}
	drainCmds(t, m, sendRune(t, m, 'p'))
	drainCmds(t, m, sendRune(t, m, 'p'))
	vPDFOk := ui.StripANSI(assertViewDimensionsAndRNF02(t, m, 100, 30))
	if !strings.Contains(vPDFOk, "Pagina 1 - Resumo Clinico") {
		t.Fatalf("expected sanitized PDF extracted text, got:\n%s", vPDFOk)
	}

	// Focus right preview pane and scroll, then toggle back to dir mode.
	drainCmds(t, m, sendSpecial(t, m, tea.KeyTab))
	drainCmds(t, m, sendRune(t, m, 'j'))
	drainCmds(t, m, sendRune(t, m, 'p'))
	if m.rightMode != rightModeDir {
		t.Fatalf("expected p to toggle back to rightModeDir")
	}
}

// TestDiskFallbackAndUdisksDegradation testa o fallback para /proc/mounts + Statfs
// quando lsblk falha, a prioridade do selo [LOCK ISOLADO] no cofre e a degradação
// graciosa quando udisksctl retorna erro no modal de montagem (RF-ARQ-05, RF-PSI-06).
func TestDiskFallbackAndUdisksDegradation(t *testing.T) {
	root := createSampleTree(t)
	mountsPath := filepath.Join(t.TempDir(), "mounts")
	mountsData := strings.Join([]string{
		"proc /proc proc rw 0 0",
		"/dev/nvme0n1p2 / ext4 rw,relatime 0 0",
		"/dev/sda1 /mnt/cofre_clinico ext4 rw,relatime 0 0",
	}, "\n") + "\n"
	if err := os.WriteFile(mountsPath, []byte(mountsData), 0o644); err != nil {
		t.Fatal(err)
	}

	m := New(Config{
		Styles:          newTestStyles(t, false),
		StartDir:        root,
		VaultMountPoint: "/mnt/cofre_clinico",
		MountsFile:      mountsPath,
	})
	// Force lsblk failure to exercise automatic /proc/mounts + syscall.Statfs fallback.
	m.lsblkRunner = func(ctx context.Context) ([]byte, error) {
		return nil, errors.New("lsblk missing")
	}
	m.udisksRunner = func(ctx context.Context, mount bool, dev string) (string, error) {
		return "", errors.New("udisksctl indisponivel no sistema")
	}

	drainCmds(t, m, m.Init())

	if len(m.disks) != 2 {
		t.Fatalf("expected 2 non-pseudo disks from fallback, got %d: %+v", len(m.disks), m.disks)
	}
	if !m.disks[0].IsVault || m.disks[0].Mountpoint != "/mnt/cofre_clinico" {
		t.Fatalf("expected VaultMountPoint prioritized first, got %+v", m.disks[0])
	}
	if m.disks[1].Mountpoint != "/" || !strings.Contains(m.disks[1].UseText, "%") {
		t.Fatalf("expected '/' with statfs usage, got %+v", m.disks[1])
	}

	view := ui.StripANSI(assertViewDimensionsAndRNF02(t, m, 100, 30))
	if !strings.Contains(view, "[LOCK ISOLADO]") || !strings.Contains(view, "[MONTADO]") {
		t.Fatalf("expected [LOCK ISOLADO] and [MONTADO] in fallback disk card:\n%s", view)
	}

	// Press 'm' to open disk modal, press Enter/m to trigger udisksctl graceful error.
	drainCmds(t, m, sendRune(t, m, 'm'))
	if m.modal != modalDisks {
		t.Fatalf("expected modalDisks on 'm'")
	}
	assertViewDimensionsAndRNF02(t, m, 80, 24)
	drainCmds(t, m, sendSpecial(t, m, tea.KeyEnter))
	if !m.statusErr || !strings.Contains(m.statusMsg, "udisksctl indisponivel no sistema") {
		t.Fatalf("expected graceful udisksctl error, got err=%v msg=%q", m.statusErr, m.statusMsg)
	}
	drainCmds(t, m, sendSpecial(t, m, tea.KeyEsc))
	if m.modal != modalNone {
		t.Fatalf("expected modal closed on Esc")
	}
}

// TestBackgroundCopyMoveAndDelete testa operações assíncronas em segundo plano via tea.Cmd
// para cópia múltipla (c/F5) com mensagens intermediárias fileOpProgressMsg, movimentação de
// diretório (F6) e remoção confirmada (d/F8 + y) com remoção em SearchRegistry (RF-ARQ-03).
func TestBackgroundCopyMoveAndDelete(t *testing.T) {
	root := createSampleTree(t)
	destDir := filepath.Join(root, "dest")
	search := newMockSearchRegistry()

	m := New(Config{
		Styles:   newTestStyles(t, false),
		Search:   search,
		StartDir: root,
	})
	m.lsblkRunner = func(ctx context.Context) ([]byte, error) {
		return []byte(`{"blockdevices":[]}`), nil
	}
	drainCmds(t, m, m.Init())

	// Switch to right pane and enter dest/.
	drainCmds(t, m, sendSpecial(t, m, tea.KeyTab))
	m.right.cursor = findEntryIndex(m.right.entries, "dest")
	drainCmds(t, m, sendSpecial(t, m, tea.KeyEnter))
	if m.right.dir != destDir {
		t.Fatalf("expected right pane in %q, got %q", destDir, m.right.dir)
	}
	drainCmds(t, m, sendSpecial(t, m, tea.KeyTab))

	// Select 2 files in left pane using Space and copy via 'c', verifying intermediate progress.
	m.left.cursor = findEntryIndex(m.left.entries, "aula_04.md")
	drainCmds(t, m, sendSpecial(t, m, tea.KeySpace))
	m.left.cursor = findEntryIndex(m.left.entries, "notas.csv")
	drainCmds(t, m, sendSpecial(t, m, tea.KeySpace))

	var sawProgress bool
	var progressView string
	cmd := sendRune(t, m, 'c')
	if !m.bgOp.active || m.bgOp.kind != opCopy {
		t.Fatalf("expected active background copy immediately after 'c'")
	}
	drainCmdsWithHook(t, m, cmd, func(msg tea.Msg) {
		if pm, ok := msg.(fileOpProgressMsg); ok && pm.percent > 0 && pm.percent < 100 {
			sawProgress = true
			progressView = assertViewDimensionsAndRNF02(t, m, 80, 24)
		}
	})
	if !sawProgress {
		t.Fatalf("expected intermediate fileOpProgressMsg during multi-file copy")
	}
	_ = progressView
	if m.bgOp.active {
		t.Fatalf("expected bgOp inactive after copy finished")
	}

	for _, name := range []string{"aula_04.md", "notas.csv"} {
		if _, err := os.Stat(filepath.Join(destDir, name)); err != nil {
			t.Fatalf("expected %s copied to dest: %v", name, err)
		}
	}

	// Copy single file via F5.
	m.left.cursor = findEntryIndex(m.left.entries, "exemplo.go")
	drainCmds(t, m, sendSpecial(t, m, tea.KeyF5))
	if _, err := os.Stat(filepath.Join(destDir, "exemplo.go")); err != nil {
		t.Fatalf("expected exemplo.go copied via F5: %v", err)
	}

	// Move docs/ subdirectory via 'v' (or F6) after deleting dest/exemplo.go first? No, move docs/ to dest/.
	m.left.cursor = findEntryIndex(m.left.entries, "docs")
	drainCmds(t, m, sendSpecial(t, m, tea.KeyF6))
	if _, err := os.Stat(filepath.Join(root, "docs")); !os.IsNotExist(err) {
		t.Fatalf("expected docs removed from source after move")
	}
	if _, err := os.Stat(filepath.Join(destDir, "docs", "sub.txt")); err != nil {
		t.Fatalf("expected docs/sub.txt moved to dest: %v", err)
	}

	// Delete with confirmation (cancel on 'n', confirm on 'y').
	// First index aula_04.md in search to verify delete removes from search too.
	_ = search.Upsert(contracts.SearchItem{ID: "file:" + filepath.Join(root, "aula_04.md"), Module: contracts.ModFiles, Title: "aula_04.md"})
	m.left.cursor = findEntryIndex(m.left.entries, "aula_04.md")
	drainCmds(t, m, sendRune(t, m, 'd'))
	if m.modal != modalConfirmDelete {
		t.Fatalf("expected modalConfirmDelete on 'd'")
	}
	vModal := ui.StripANSI(assertViewDimensionsAndRNF02(t, m, 80, 24))
	if !strings.Contains(vModal, "CONFIRMAR REMOCAO") {
		t.Fatalf("expected delete confirmation modal:\n%s", vModal)
	}

	// Cancel with 'n'.
	drainCmds(t, m, sendRune(t, m, 'n'))
	if m.modal != modalNone {
		t.Fatalf("expected modal closed on 'n'")
	}
	if _, err := os.Stat(filepath.Join(root, "aula_04.md")); err != nil {
		t.Fatalf("file should still exist after cancel: %v", err)
	}

	// Confirm delete with F8 + 'y'.
	drainCmds(t, m, sendSpecial(t, m, tea.KeyF8))
	drainCmds(t, m, sendRune(t, m, 'y'))
	if _, err := os.Stat(filepath.Join(root, "aula_04.md")); !os.IsNotExist(err) {
		t.Fatalf("expected aula_04.md deleted after confirmation")
	}
	if _, exists := search.items["file:"+filepath.Join(root, "aula_04.md")]; exists {
		t.Fatalf("expected deleted file removed from SearchRegistry")
	}
}

// TestBookmarksAndClinicalVaultSearchIsolation testa favoritos ('b'/'B'), indexação de arquivos
// comuns no SearchRegistry, exclusão estrita do VaultMountPoint da busca global (RF-PSI-06) e salto
// de diretório via Enter (RF-ARQ-04).
func TestBookmarksAndClinicalVaultSearchIsolation(t *testing.T) {
	base := t.TempDir()
	normalDir := filepath.Join(base, "work")
	vaultDir := filepath.Join(base, "cofre_clinico")
	if err := os.MkdirAll(normalDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(vaultDir, 0o755); err != nil {
		t.Fatal(err)
	}
	normalFile := filepath.Join(normalDir, "plano.md")
	vaultFile := filepath.Join(vaultDir, "paciente_014.md")
	if err := os.WriteFile(normalFile, []byte("# Plano\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(vaultFile, []byte("# Sigilo\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	bmStore := &mockBookmarkStore{}
	search := newMockSearchRegistry()

	m := New(Config{
		Styles:          newTestStyles(t, false),
		Bookmarks:       bmStore,
		Search:          search,
		StartDir:        normalDir,
		VaultMountPoint: vaultDir,
	})
	m.lsblkRunner = func(ctx context.Context) ([]byte, error) {
		return []byte(`{"blockdevices":[]}`), nil
	}
	drainCmds(t, m, m.Init())

	// Bookmark normal file -> stored in BookmarkStore AND indexed in SearchRegistry.
	m.left.cursor = findEntryIndex(m.left.entries, "plano.md")
	drainCmds(t, m, sendRune(t, m, 'b'))

	bms, _ := bmStore.ListBookmarks()
	if len(bms) != 1 || bms[0].Path != normalFile {
		t.Fatalf("expected bookmark for %q, got %+v", normalFile, bms)
	}
	if _, ok := search.items["file:"+normalFile]; !ok {
		t.Fatalf("expected normal file indexed in SearchRegistry")
	}

	// Navigate to VaultMountPoint and bookmark a clinical file -> stored in BookmarkStore, NEVER indexed in SearchRegistry!
	m.left.dir = vaultDir
	drainCmds(t, m, m.reloadPaneCmd(focusLeft, ""))
	m.left.cursor = findEntryIndex(m.left.entries, "paciente_014.md")
	drainCmds(t, m, sendRune(t, m, 'b'))

	bms, _ = bmStore.ListBookmarks()
	if len(bms) != 2 {
		t.Fatalf("expected 2 bookmarks, got %d", len(bms))
	}
	for id, item := range search.items {
		if strings.Contains(id, "cofre_clinico") || strings.Contains(item.Snippet, "cofre_clinico") || strings.Contains(item.Title, "paciente") {
			t.Fatalf("CLINICAL PRIVACY VIOLATION: vault file leaked to SearchRegistry: %+v", item)
		}
	}

	// Open bookmarks modal with 'B', select first bookmark (normalDir/plano.md), press Enter -> jumps back to normalDir.
	drainCmds(t, m, sendRune(t, m, 'B'))
	if m.modal != modalBookmarks {
		t.Fatalf("expected modalBookmarks on 'B'")
	}
	vBm := ui.StripANSI(assertViewDimensionsAndRNF02(t, m, 100, 30))
	if !strings.Contains(vBm, "FAVORITOS / BOOKMARKS") || !strings.Contains(vBm, "[LOCK]") {
		t.Fatalf("expected bookmarks modal with vault [LOCK] marker:\n%s", vBm)
	}

	m.bookmarkCursor = 0
	drainCmds(t, m, sendSpecial(t, m, tea.KeyEnter))
	if m.modal != modalNone {
		t.Fatalf("expected modal closed after Enter")
	}
	if m.left.dir != normalDir {
		t.Fatalf("expected jump to %q, got %q", normalDir, m.left.dir)
	}
	if cur, ok := m.left.currentEntry(); !ok || cur.Name != "plano.md" {
		t.Fatalf("expected cursor focused on plano.md after jump, got %+v", cur)
	}
}

// TestResponsiveSmallAndTinyDimensions garante renderização segura sem panics nem violação
// de RNF-02 nas dimensões 80x24, 100x30, 80x22, 100x28, 40x12, 18x6 e no caso limite 0x0 (RNF-02).
func TestResponsiveSmallAndTinyDimensions(t *testing.T) {
	m := New(Config{
		Styles:   newTestStyles(t, true),
		StartDir: t.TempDir(),
	})
	m.lsblkRunner = func(ctx context.Context) ([]byte, error) {
		return []byte(fmt.Sprintf(`{"blockdevices":[{"name":"vda","mountpoint":"/","size":"100G","fssize":"100G","fsused":"50G","fsuse%%":"50%%"}]}`)), nil
	}
	drainCmds(t, m, m.Init())

	for _, dims := range [][2]int{{80, 24}, {100, 30}, {80, 22}, {100, 28}, {40, 12}, {18, 6}} {
		assertViewDimensionsAndRNF02(t, m, dims[0], dims[1])
	}
	if got := m.View(0, 0); got != "" {
		t.Fatalf("expected empty view for 0x0, got %q", got)
	}
}

// TestBinaryPreviewDiskFocusAndBookmarkRemoval verifica a detecção de arquivo binário
// no preview, o foco na zona de discos com Shift+Tab, a montagem via mock de udisksRunner ('m')
// e a remoção de favoritos ('d') com limpeza em SearchRegistry (RF-ARQ-02, RF-ARQ-04, RF-ARQ-05).
func TestBinaryPreviewDiskFocusAndBookmarkRemoval(t *testing.T) {
	root := t.TempDir()
	binPath := filepath.Join(root, "app.bin")
	if err := os.WriteFile(binPath, []byte{0x7f, 'E', 'L', 'F', 0x00, 0x01, 0x02}, 0o644); err != nil {
		t.Fatal(err)
	}
	notePath := filepath.Join(root, "readme.txt")
	if err := os.WriteFile(notePath, []byte("hello world\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	emptyMounts := filepath.Join(t.TempDir(), "mounts")
	_ = os.WriteFile(emptyMounts, []byte(""), 0o644)

	bmStore := &mockBookmarkStore{}
	search := newMockSearchRegistry()
	var mounted bool
	m := New(Config{
		Styles:     newTestStyles(t, false),
		Bookmarks:  bmStore,
		Search:     search,
		StartDir:   root,
		MountsFile: emptyMounts,
	})
	m.lsblkRunner = func(ctx context.Context) ([]byte, error) {
		mp := "null"
		used := "null"
		pct := "null"
		if mounted {
			mp = `"/mnt/usb"`
			used = `"1G"`
			pct = `"10%"`
		}
		return []byte(fmt.Sprintf(`{"blockdevices":[
			{"name":"nvme0n1p1","mountpoint":"/","size":"100G","fssize":"100G","fsused":"25G","fsuse%%":"25%%"},
			{"name":"sdb1","mountpoint":%s,"size":"10G","fssize":"10G","fsused":%s,"fsuse%%":%s}
		]}`, mp, used, pct)), nil
	}
	m.udisksRunner = func(ctx context.Context, doMount bool, dev string) (string, error) {
		if dev != "/dev/sdb1" {
			return "", fmt.Errorf("unexpected dev %s", dev)
		}
		mounted = doMount
		return "Mounted /dev/sdb1", nil
	}

	drainCmds(t, m, m.Init())

	// Binary preview check
	m.left.cursor = findEntryIndex(m.left.entries, "app.bin")
	drainCmds(t, m, sendSpecial(t, m, tea.KeyEnter))
	if m.preview.kind != previewBinary {
		t.Fatalf("expected previewBinary, got %v", m.preview.kind)
	}
	vBin := ui.StripANSI(assertViewDimensionsAndRNF02(t, m, 80, 24))
	if !strings.Contains(vBin, "Arquivo binario") {
		t.Fatalf("expected binary file notice in preview:\n%s", vBin)
	}

	// Shift+Tab focuses top disk panel, 'j' moves to /dev/sdb1, 'm' mounts /dev/sdb1
	drainCmds(t, m, sendSpecial(t, m, tea.KeyShiftTab))
	if m.focus != focusDisks {
		t.Fatalf("expected focusDisks on Shift+Tab, got %v", m.focus)
	}
	drainCmds(t, m, sendRune(t, m, 'j'))
	drainCmds(t, m, sendRune(t, m, 'm'))
	if !mounted || len(m.disks) < 2 || !m.disks[1].Mounted {
		t.Fatalf("expected /dev/sdb1 mounted after 'm' in disk focus, disks=%+v", m.disks)
	}
	vMounted := ui.StripANSI(assertViewDimensionsAndRNF02(t, m, 100, 30))
	if !strings.Contains(vMounted, "/mnt/usb") || !strings.Contains(vMounted, "[MONTADO]") {
		t.Fatalf("expected mounted /mnt/usb in view:\n%s", vMounted)
	}

	// Return to left pane via Tab, bookmark readme.txt, open bookmarks modal, delete bookmark
	drainCmds(t, m, sendSpecial(t, m, tea.KeyTab))
	m.left.cursor = findEntryIndex(m.left.entries, "readme.txt")
	drainCmds(t, m, sendRune(t, m, 'b'))
	drainCmds(t, m, sendRune(t, m, 'B'))
	if m.modal != modalBookmarks || len(m.bookmarks) != 1 {
		t.Fatalf("expected 1 bookmark in modal, got modal=%v len=%d", m.modal, len(m.bookmarks))
	}
	drainCmds(t, m, sendRune(t, m, 'd'))
	if len(m.bookmarks) != 0 {
		t.Fatalf("expected bookmark removed after 'd', got %d", len(m.bookmarks))
	}
	if _, ok := search.items["file:"+notePath]; ok {
		t.Fatalf("expected search entry removed when bookmark deleted")
	}
	drainCmds(t, m, sendSpecial(t, m, tea.KeyEsc))
}

// TestRealSystemLsblkAndMissingExternalBinaries valida a execução real do detector
// lsblk do sistema operacional e a degradação graciosa do executor padrão de pdftotext
// quando binários externos não estão disponíveis ou falham (RF-ARQ-02, RF-ARQ-05).
func TestRealSystemLsblkAndMissingExternalBinaries(t *testing.T) {
	root := t.TempDir()
	pdfPath := filepath.Join(root, "doc.pdf")
	if err := os.WriteFile(pdfPath, []byte("%PDF-1.4"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Uses default runners (real lsblk on Linux; graceful degradation if pdftotext/udisksctl missing).
	m := New(Config{
		Styles:   newTestStyles(t, false),
		StartDir: root,
	})
	drainCmds(t, m, m.Init())
	assertViewDimensionsAndRNF02(t, m, 100, 30)

	// Run real defaultPdftotextRunner check when pdftotext is absent or fails gracefully.
	m.left.cursor = findEntryIndex(m.left.entries, "doc.pdf")
	drainCmds(t, m, sendSpecial(t, m, tea.KeyEnter))
	v := assertViewDimensionsAndRNF02(t, m, 80, 24)
	_ = v
}

// TestCopyMoveSameFileSymlinkCyclicAndFIFO valida protecao contra autotruncamento por SameFile,
// preservacao de symlinks ciclicos, rejeicao de FIFO e fallback estrito a EXDEV (RF-ARQ-01).
func TestCopyMoveSameFileSymlinkCyclicAndFIFO(t *testing.T) {
	base := t.TempDir()
	dirA := filepath.Join(base, "a")
	dirB := filepath.Join(base, "b")
	if err := os.MkdirAll(dirA, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dirB, 0o755); err != nil {
		t.Fatal(err)
	}

	origPath := filepath.Join(dirA, "orig.txt")
	if err := os.WriteFile(origPath, []byte("INTACT_CONTENT"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Symlink em dirB com mesmo nome apontando para dirA/orig.txt -> copiar para dirA NAO deve truncar!
	linkSame := filepath.Join(dirB, "orig.txt")
	if err := os.Symlink(origPath, linkSame); err != nil {
		t.Fatal(err)
	}
	if err := executeCopyTarget(fileOpTarget{Path: linkSame, Name: "orig.txt"}, dirA); err == nil {
		t.Fatalf("expected error copying symlink onto its own target")
	}
	got, err := os.ReadFile(origPath)
	if err != nil || string(got) != "INTACT_CONTENT" {
		t.Fatalf("source file corrupted after SameFile copy attempt: %q err=%v", string(got), err)
	}

	// Symlink cíclico copiado via copyRecursive preserva o link em vez de entrar em recursão infinita.
	loopSrc := filepath.Join(dirB, "loop_dir")
	if err := os.Symlink(dirB, loopSrc); err != nil {
		t.Fatal(err)
	}
	loopDst := filepath.Join(dirA, "loop_copy")
	if err := copyRecursive(loopSrc, loopDst); err != nil {
		t.Fatalf("expected cyclic symlink to be preserved safely, got: %v", err)
	}
	if fi, err := os.Lstat(loopDst); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("expected destination %s to remain symlink, fi=%v err=%v", loopDst, fi, err)
	}

	// FIFO (named pipe) deve ser rejeitado sem bloquear os.Open.
	fifoPath := filepath.Join(dirB, "pipe.fifo")
	if err := syscall.Mkfifo(fifoPath, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := copyRecursive(fifoPath, filepath.Join(dirA, "pipe.fifo")); err == nil {
		t.Fatalf("expected error copying non-regular FIFO file")
	}

	// executeMoveTarget com erro não-EXDEV (ex.: diretório destino sem permissão de escrita) mantém origem intacta.
	roDir := filepath.Join(base, "readonly")
	if err := os.MkdirAll(roDir, 0o755); err != nil {
		t.Fatal(err)
	}
	srcMove := filepath.Join(dirB, "keep.txt")
	if err := os.WriteFile(srcMove, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(roDir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(roDir, 0o755) })
	if err := executeMoveTarget(fileOpTarget{Path: srcMove, Name: "keep.txt"}, roDir); err == nil {
		t.Fatalf("expected permission error moving into readonly dir")
	}
	if _, err := os.Stat(srcMove); err != nil {
		t.Fatalf("expected source file preserved on non-EXDEV error, stat err=%v", err)
	}
}

// TestDeleteProtectionAndOppositePanePreviewInvalidation valida bloqueio de remoção para '/',
// VaultMountPoint e ancestrais, além de recarga do painel oposto e invalidação de preview (RF-ARQ-01, RF-PSI-01).
func TestDeleteProtectionAndOppositePanePreviewInvalidation(t *testing.T) {
	base := t.TempDir()
	parentDir := filepath.Join(base, "mnt")
	vaultDir := filepath.Join(parentDir, "cofre_clinico")
	workDir := filepath.Join(base, "work")
	if err := os.MkdirAll(vaultDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatal(err)
	}

	for _, protected := range []string{"/", vaultDir, parentDir} {
		msg := runFileOpStepCmd(fileOpJob{
			id:      1,
			kind:    opDelete,
			targets: []fileOpTarget{{Path: protected, Name: filepath.Base(protected), IsDir: true}},
		}, nil, vaultDir)()
		done, ok := msg.(fileOpDoneMsg)
		if !ok || done.err == "" {
			t.Fatalf("expected deletion of %q to be blocked, got %+v", protected, msg)
		}
	}
	if _, err := os.Stat(vaultDir); err != nil {
		t.Fatalf("vaultDir should remain intact: %v", err)
	}

	noteA := filepath.Join(workDir, "alpha.txt")
	noteB := filepath.Join(workDir, "beta.txt")
	if err := os.WriteFile(noteA, []byte("alpha"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(noteB, []byte("beta"), 0o644); err != nil {
		t.Fatal(err)
	}

	m := New(Config{
		Styles:          newTestStyles(t, false),
		StartDir:        workDir,
		VaultMountPoint: vaultDir,
	})
	m.lsblkRunner = func(ctx context.Context) ([]byte, error) { return []byte(`{"blockdevices":[]}`), nil }
	drainCmds(t, m, m.Init())

	// Ambos painéis mostram workDir: deletar alpha.txt no painel esquerdo deve atualizar o direito também.
	m.left.cursor = findEntryIndex(m.left.entries, "alpha.txt")
	drainCmds(t, m, sendRune(t, m, 'd'))
	drainCmds(t, m, sendRune(t, m, 'y'))
	if findEntryIndex(m.right.entries, "alpha.txt") >= 0 {
		t.Fatalf("expected opposite pane to reload and remove alpha.txt after delete")
	}

	// Em modo preview exibindo beta.txt, deletar beta.txt no painel esquerdo invalida o preview antigo.
	m.left.cursor = findEntryIndex(m.left.entries, "beta.txt")
	drainCmds(t, m, sendRune(t, m, 'p'))
	if !strings.Contains(strings.Join(m.preview.lines, "\n"), "beta") {
		t.Fatalf("expected beta.txt loaded in preview")
	}
	drainCmds(t, m, sendRune(t, m, 'd'))
	drainCmds(t, m, sendRune(t, m, 'y'))
	if m.preview.path == noteB {
		t.Fatalf("expected deleted file preview path %q to be invalidated", noteB)
	}
}

// TestVaultSymlinkUnmountedFailsClosed garante que atalhos para o Cofre Clínico sejam detectados
// mesmo quando o cofre está desmontado e seu diretório não existe no disco (RF-PSI-06).
func TestVaultSymlinkUnmountedFailsClosed(t *testing.T) {
	base := t.TempDir()
	unmountedVault := filepath.Join(base, "mnt", "cofre_clinico") // propositalmente não criado
	workDir := filepath.Join(base, "work")
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatal(err)
	}

	directLink := filepath.Join(workDir, "atalho_cofre")
	if err := os.Symlink(unmountedVault, directLink); err != nil {
		t.Fatal(err)
	}
	if !isInsideVault(directLink, unmountedVault) {
		t.Fatalf("expected broken symlink directly to unmounted vault to fail closed (true)")
	}
	nestedThroughLink := filepath.Join(directLink, "pacientes", "p01.md")
	if !isInsideVault(nestedThroughLink, unmountedVault) {
		t.Fatalf("expected path traversing symlink to unmounted vault to return true")
	}

	normalFile := filepath.Join(workDir, "normal.txt")
	if isInsideVault(normalFile, unmountedVault) {
		t.Fatalf("expected unrelated path %q NOT to be inside vault", normalFile)
	}
}

// TestPreviewFIFODirCountAndLsblkPathPercent testa preview de FIFO sem travar, contagem exata
// de itens excedentes em diretórios e leitura de path e fsuse% numérico do lsblk (RF-ARQ-02, RF-ARQ-03).
func TestPreviewFIFODirCountAndLsblkPathPercent(t *testing.T) {
	dir := t.TempDir()
	fifoPath := filepath.Join(dir, "fifo.pipe")
	if err := syscall.Mkfifo(fifoPath, 0o600); err != nil {
		t.Fatal(err)
	}

	styles := newTestStyles(t, false)
	m := New(Config{
		Styles:   styles,
		StartDir: dir,
	})
	m.lsblkRunner = func(ctx context.Context) ([]byte, error) {
		return []byte(`{"blockdevices":[{"name":"dm-0","path":"/dev/mapper/cryptroot","mountpoint":"/mnt/cofre_clinico","size":"2G","fssize":"2G","fsused":"960M","fsuse%":48}]}`), nil
	}
	m.cfg.VaultMountPoint = "/mnt/cofre_clinico"
	drainCmds(t, m, m.Init())

	if len(m.disks) == 0 || m.disks[0].Device != "/dev/mapper/cryptroot" || m.disks[0].UsePercent != 48 {
		t.Fatalf("expected lsblk PATH=/dev/mapper/cryptroot and numeric fsuse%%=48, got %+v", m.disks)
	}

	// Seleciona fifo.pipe e dispara preview: não pode bloquear e deve exibir aviso de arquivo especial.
	m.left.cursor = findEntryIndex(m.left.entries, "fifo.pipe")
	doneCh := make(chan struct{})
	go func() {
		defer close(doneCh)
		drainCmds(t, m, m.previewSelectedInLeft())
	}()
	doneWait := doneCh
	<-doneWait
	if !strings.Contains(strings.Join(m.preview.lines, "\n"), "nao regular") {
		t.Fatalf("expected non-regular file preview notice, got: %v", m.preview.lines)
	}

	// Diretório com 42 arquivos deve indicar "... (+2 itens)".
	manyDir := t.TempDir()
	for i := 0; i < 42; i++ {
		if err := os.WriteFile(filepath.Join(manyDir, fmt.Sprintf("f-%02d.txt", i)), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	lines := buildDirPreviewLines(manyDir, styles)
	joined := ui.StripANSI(strings.Join(lines, "\n"))
	if !strings.Contains(joined, "(+2 itens)") {
		t.Fatalf("expected (+2 itens) overflow marker, got:\n%s", joined)
	}
}

// TestBookmarkDedupAsyncJumpAndRuneTitleTruncation garante deduplicação de bookmarks carregados,
// salto assíncrono via bookmarkJumpMsg e truncamento seguro por runas UTF-8 (RF-ARQ-04, RNF-02).
func TestBookmarkDedupAsyncJumpAndRuneTitleTruncation(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "pasta")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	store := &mockBookmarkStore{
		items: []contracts.FileBookmark{
			{ID: 1, Path: sub, Alias: "pasta"},
			{ID: 2, Path: sub + string(filepath.Separator) + ".", Alias: "pasta-dup"},
		},
	}

	m := New(Config{
		Styles:    newTestStyles(t, false),
		Bookmarks: store,
		StartDir:  dir,
	})
	m.lsblkRunner = func(ctx context.Context) ([]byte, error) { return []byte(`{"blockdevices":[]}`), nil }
	drainCmds(t, m, m.Init())

	if len(m.bookmarks) != 1 {
		t.Fatalf("expected deduplicated bookmarks (1), got %d: %+v", len(m.bookmarks), m.bookmarks)
	}

	drainCmds(t, m, m.jumpToBookmark(m.bookmarks[0]))
	if m.left.dir != sub {
		t.Fatalf("expected async bookmark jump to %q, got %q", sub, m.left.dir)
	}

	short := shortenPathForTitle("/tmp/diretório_acentuação_longo/subpasta_final", 16)
	if !strings.HasPrefix(short, "...") || len([]rune(short)) > 16 {
		t.Fatalf("expected valid UTF-8 rune-sliced title <= 16 runes with '...' prefix, got %q (len=%d)", short, len([]rune(short)))
	}
}
