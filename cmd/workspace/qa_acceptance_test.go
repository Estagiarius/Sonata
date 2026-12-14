package main

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"tui-workspace/internal/contracts"
	"tui-workspace/internal/infra/ollama"
	"tui-workspace/internal/infra/vault"
	"tui-workspace/internal/ui"
)

func executeAppCmds(t *testing.T, app *coreAppWrapper, cmd tea.Cmd, maxRounds int) {
	t.Helper()
	if cmd == nil {
		return
	}
	queue := []tea.Cmd{cmd}
	for round := 0; round < maxRounds && len(queue) > 0; round++ {
		cur := queue[0]
		queue = queue[1:]
		if cur == nil {
			continue
		}
		msg := cur()
		if msg == nil {
			continue
		}
		switch m := msg.(type) {
		case tea.BatchMsg:
			for _, sub := range m {
				if sub != nil {
					queue = append(queue, sub)
				}
			}
		default:
			_, next := app.update(msg)
			if next != nil {
				queue = append(queue, next)
			}
		}
	}
}

type coreAppWrapper struct {
	bundle *workspaceBundle
}

func (w *coreAppWrapper) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	return w.bundle.app.Update(msg)
}

func newTestBundle(t *testing.T, mountsFile, vaultPath, ollamaURL string, autoLock time.Duration) *workspaceBundle {
	t.Helper()
	tmp := t.TempDir()
	opts := workspaceOptions{
		dataDir:   filepath.Join(tmp, "data"),
		configDir: filepath.Join(tmp, "cfg"),
		vaultPath: vaultPath,
		ollamaURL: ollamaURL,
	}
	b, err := buildWorkspace(opts, mountsFile, autoLock)
	if err != nil {
		t.Fatalf("buildWorkspace failed: %v", err)
	}
	t.Cleanup(func() {
		b.vault.Lock()
		_ = b.store.Close()
	})
	return b
}

// QA 1 (SRS Section 7.1): Pure TTY mode (TERM=linux, COLORTERM="") and strict RNF-02 compliance
// across all 7 modules, global modals (Ctrl+Space, Ctrl+K, ?), and Tunnel Mode (F11) in 80x24 and 100x30.
func TestQA1_PureTTYAndStrictRNF02(t *testing.T) {
	t.Setenv("TERM", "linux")
	t.Setenv("COLORTERM", "")

	mountsFile := filepath.Join(t.TempDir(), "mounts")
	if err := os.WriteFile(mountsFile, []byte("/dev/nvme0n1p2 / ext4 rw 0 0\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	b := newTestBundle(t, mountsFile, "/mnt/cofre_clinico", "http://127.0.0.1:1", vault.DefaultAutoLockDuration)
	if !b.theme.IsANSI16 {
		t.Fatalf("expected IsANSI16=true when TERM=linux and COLORTERM=''")
	}

	if code, err := runDryRunUI(b); err != nil || code != 0 {
		t.Fatalf("runDryRunUI failed (code=%d): %v", code, err)
	}

	wrap := &coreAppWrapper{bundle: b}
	for _, sz := range []struct{ w, h int }{{80, 24}, {100, 30}} {
		_, cmd := b.app.Update(tea.WindowSizeMsg{Width: sz.w, Height: sz.h})
		executeAppCmds(t, wrap, cmd, 8)

		for idx := 0; idx < b.app.Registry().Count(); idx++ {
			_, tabCmd := b.app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{rune('1' + idx)}, Alt: true})
			executeAppCmds(t, wrap, tabCmd, 8)
			view := b.app.View()
			if err := ui.ValidateRNF02(view); err != nil {
				t.Fatalf("tab %d failed RNF-02 at %dx%d: %v", idx+1, sz.w, sz.h, err)
			}
			if strings.Contains(view, "\u25a1") {
				t.Fatalf("found replacement glyph U+25A1 on tab %d", idx+1)
			}
		}

		// Quick Capture modal (Ctrl+Space)
		_, _ = b.app.Update(tea.KeyMsg{Type: tea.KeyCtrlAt})
		if err := ui.ValidateRNF02(b.app.View()); err != nil {
			t.Fatalf("Ctrl+Space modal failed RNF-02 at %dx%d: %v", sz.w, sz.h, err)
		}
		_, _ = b.app.Update(tea.KeyMsg{Type: tea.KeyEsc})

		// Command Palette modal (Ctrl+K)
		_, pCmd := b.app.Update(tea.KeyMsg{Type: tea.KeyCtrlK})
		executeAppCmds(t, wrap, pCmd, 4)
		if err := ui.ValidateRNF02(b.app.View()); err != nil {
			t.Fatalf("Ctrl+K modal failed RNF-02 at %dx%d: %v", sz.w, sz.h, err)
		}
		_, _ = b.app.Update(tea.KeyMsg{Type: tea.KeyEsc})

		// Help modal (?)
		_, _ = b.app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'?'}})
		if err := ui.ValidateRNF02(b.app.View()); err != nil {
			t.Fatalf("Help modal failed RNF-02 at %dx%d: %v", sz.w, sz.h, err)
		}
		_, _ = b.app.Update(tea.KeyMsg{Type: tea.KeyEsc})

		// Tunnel Mode (F11)
		_, _ = b.app.Update(tea.KeyMsg{Type: tea.KeyF11})
		if !b.app.IsTunnelMode() {
			t.Fatalf("expected Tunnel Mode active after F11")
		}
		if err := ui.ValidateRNF02(b.app.View()); err != nil {
			t.Fatalf("Tunnel Mode failed RNF-02 at %dx%d: %v", sz.w, sz.h, err)
		}
		_, _ = b.app.Update(tea.KeyMsg{Type: tea.KeyF11})
	}
}

// QA 2 (SRS Section 7.2): Clinical isolation with missing/mounted disk, encrypted clinica.db,
// inactivity auto-lock UI wipe, SearchRegistry isolation, and Ollama ModHealthPsi barrier.
func TestQA2_ClinicalVaultIsolationAndPrivacyBarrier(t *testing.T) {
	tmp := t.TempDir()
	vaultDir := filepath.Join(tmp, "cofre_clinico")
	if err := os.MkdirAll(vaultDir, 0o755); err != nil {
		t.Fatal(err)
	}
	mountsFile := filepath.Join(tmp, "proc_mounts")

	// Step 1: Unmounted vault -> VaultDiskMissing and health_psi stays locked.
	if err := os.WriteFile(mountsFile, []byte("/dev/nvme0n1p2 / ext4 rw 0 0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	b := newTestBundle(t, mountsFile, vaultDir, "http://127.0.0.1:1", 40*time.Millisecond)
	if b.vault.Status() != contracts.VaultDiskMissing {
		t.Fatalf("expected VaultDiskMissing, got %v", b.vault.Status())
	}

	// Switch to Alt+4 (health_psi) and verify blocked screen.
	_, _ = b.app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'4'}, Alt: true})
	lockedView := b.app.View()
	if !strings.Contains(lockedView, "ACESSO RESTRITO") || !strings.Contains(lockedView, "DESMONTADO") {
		t.Fatalf("expected clinical lock screen with DESMONTADO, got:\n%s", lockedView)
	}

	// Step 2: Mount vault on separate device, unlock, write patient & secret evolution.
	mountsContent := "/dev/nvme0n1p2 / ext4 rw 0 0\n/dev/sda1 " + vaultDir + " ext4 rw 0 0\n"
	if err := os.WriteFile(mountsFile, []byte(mountsContent), 0o644); err != nil {
		t.Fatal(err)
	}
	if b.vault.Status() != contracts.VaultLocked {
		t.Fatalf("expected VaultLocked once mounted, got %v", b.vault.Status())
	}

	secretPass := "MestraClinica#2026"
	if err := b.vault.Unlock(secretPass); err != nil {
		t.Fatalf("unlock failed: %v", err)
	}
	pat, err := b.vault.CreatePatient("PCT-999", "Ativo")
	if err != nil {
		t.Fatalf("CreatePatient failed: %v", err)
	}
	secretNote := "EVOLUCAO_SIGILOSA_ANSIEDADE_999"
	if _, err := b.vault.SaveSession(contracts.ClinicalSession{
		PatientID:            pat.ID,
		SessionDate:          "2026-12-14",
		Attendance:           true,
		EncryptedEvolutionMD: secretNote,
	}); err != nil {
		t.Fatalf("SaveSession failed: %v", err)
	}

	// Refresh health_psi view while unlocked -> should display patient code.
	wrap := &coreAppWrapper{bundle: b}
	fCmd := b.health.OnFocus()
	executeAppCmds(t, wrap, fCmd, 8)
	unlockedView := b.app.View()
	if !strings.Contains(unlockedView, "PCT-999") {
		t.Fatalf("expected PCT-999 visible while vault unlocked, got:\n%s", unlockedView)
	}

	// Wait for auto-lock expiry (40ms) -> Status transitions to VaultLocked and UI wipes clinical state.
	time.Sleep(80 * time.Millisecond)
	if b.vault.Status() != contracts.VaultLocked {
		t.Fatalf("expected auto-lock after inactivity, got %v", b.vault.Status())
	}
	_, _ = b.app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'4'}, Alt: true})
	wipedView := b.app.View()
	if strings.Contains(wipedView, "PCT-999") || strings.Contains(wipedView, "EVOLUCAO_SIGILOSA") {
		t.Fatalf("clinical data leaked into UI after auto-lock:\n%s", wipedView)
	}

	// Verify raw clinica.db bytes contain zero plaintext clinical strings.
	rawDB, err := os.ReadFile(filepath.Join(vaultDir, "clinica.db"))
	if err != nil {
		t.Fatalf("read clinica.db: %v", err)
	}
	if strings.Contains(string(rawDB), "PCT-999") || strings.Contains(string(rawDB), secretNote) {
		t.Fatalf("plaintext clinical data found in clinica.db")
	}

	// Verify SearchRegistry refuses ModHealthPsi and returns nothing on Ctrl+K query.
	_ = b.store.Upsert(contracts.SearchItem{
		ID:         "psi:999",
		Module:     contracts.ModHealthPsi,
		EntityType: "patient",
		Title:      "PCT-999",
		Snippet:    secretNote,
	})
	results, err := b.store.Query("PCT-999", 10)
	if err != nil {
		t.Fatalf("SearchRegistry Query failed: %v", err)
	}
	if len(results) != 0 {
		t.Fatalf("expected zero search results for clinical data, got %+v", results)
	}

	// Verify AIService blocks ModHealthPsi.
	ai := ollama.NewClient("http://127.0.0.1:1", nil)
	if _, err := ai.Generate(context.Background(), contracts.AIRequest{
		CallerModule: contracts.ModHealthPsi,
		UserPrompt:   "Resumir prontuario",
	}); !errors.Is(err, contracts.ErrClinicalPrivacyViolation) {
		t.Fatalf("expected ErrClinicalPrivacyViolation on Generate, got %v", err)
	}
	if _, err := ai.Embed(context.Background(), contracts.ModHealthPsi, secretNote); !errors.Is(err, contracts.ErrClinicalPrivacyViolation) {
		t.Fatalf("expected ErrClinicalPrivacyViolation on Embed, got %v", err)
	}
}

// QA 3 (SRS Section 7.3): Pressing Ctrl+Space inside Teaching grades spreadsheet,
// submitting a task with "#dev @hoje", and verifying exact cell focus preservation
// while routing the task to Inbox and today's Calendar.
func TestQA3_TDAHQuickCapturePreservesTeachingGradeCell(t *testing.T) {
	mountsFile := filepath.Join(t.TempDir(), "mounts")
	_ = os.WriteFile(mountsFile, []byte("/dev/nvme0n1p2 / ext4 rw 0 0\n"), 0o644)

	b := newTestBundle(t, mountsFile, "/mnt/cofre_clinico", "http://127.0.0.1:1", vault.DefaultAutoLockDuration)
	wrap := &coreAppWrapper{bundle: b}

	// Seed a second student/grade row so we can move off (0,0) to verify non-zero cell preservation.
	nodes, err := b.store.ListAcademicNodes()
	if err != nil {
		t.Fatal(err)
	}
	var classID int64
	for _, n := range nodes {
		if n.Level == "CLASS" {
			classID = n.ID
			break
		}
	}
	if classID == 0 {
		t.Fatalf("expected seeded CLASS node")
	}
	_, _ = b.store.SaveStudentGrade(contracts.StudentGrade{
		ClassID:           classID,
		StudentIdentifier: "Bruno Costa",
		EvaluationName:    "P1",
		Score:             5.5,
		Weight:            3,
		Absences:          1,
	})
	_, _ = b.store.SaveStudentGrade(contracts.StudentGrade{
		ClassID:           classID,
		StudentIdentifier: "Bruno Costa",
		EvaluationName:    "P2",
		Score:             6.0,
		Weight:            3,
		Absences:          1,
	})

	// Resize and switch to Alt+5 (Teaching).
	_, cmd := b.app.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	executeAppCmds(t, wrap, cmd, 8)

	_, cmd = b.app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'5'}, Alt: true})
	executeAppCmds(t, wrap, cmd, 12)

	// Switch to sub-tab 3 (Notas), focus main panel (Tab), and move cell to (row=1, col=1).
	_, cmd = b.app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'3'}})
	executeAppCmds(t, wrap, cmd, 8)
	_, cmd = b.app.Update(tea.KeyMsg{Type: tea.KeyTab})
	executeAppCmds(t, wrap, cmd, 4)
	_, _ = b.app.Update(tea.KeyMsg{Type: tea.KeyDown})
	_, _ = b.app.Update(tea.KeyMsg{Type: tea.KeyRight})

	r0, c0 := b.teaching.SelectedGradeCell()
	if r0 == 0 && c0 == 0 {
		t.Fatalf("expected cursor to move to a non-(0,0) grade cell, got (%d,%d)", r0, c0)
	}

	// Open Ctrl+Space Quick Capture over the spreadsheet cell.
	_, _ = b.app.Update(tea.KeyMsg{Type: tea.KeyCtrlAt})
	captureText := "Revisar parser SQLite #dev @hoje"
	for _, ch := range captureText {
		_, _ = b.app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{ch}})
	}
	_, qcCmd := b.app.Update(tea.KeyMsg{Type: tea.KeyEnter})
	executeAppCmds(t, wrap, qcCmd, 12)

	// Verify active module and exact spreadsheet cell remained intact.
	if got := b.app.Registry().Active().ID(); got != contracts.ModTeaching {
		t.Fatalf("expected active module to stay ModTeaching, got %s", got)
	}
	r1, c1 := b.teaching.SelectedGradeCell()
	if r1 != r0 || c1 != c0 {
		t.Fatalf("expected grade cell (%d,%d) preserved after Ctrl+Space, got (%d,%d)", r0, c0, r1, c1)
	}

	// Verify task routed to TaskStore (DEV/INBOX) and scheduled in CalendarStore for today.
	tasks, err := b.store.ListTasks(contracts.TaskFilter{Context: contracts.CtxDEV, Status: contracts.TaskStatusInbox})
	if err != nil {
		t.Fatal(err)
	}
	foundTask := false
	for _, tk := range tasks {
		if strings.Contains(tk.Title, "Revisar parser SQLite") {
			foundTask = true
			break
		}
	}
	if !foundTask {
		t.Fatalf("expected captured task in DEV inbox, got %+v", tasks)
	}

	now := time.Now()
	dayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	dayEnd := dayStart.Add(24 * time.Hour)
	events, err := b.store.ListEventsBetween(dayStart, dayEnd)
	if err != nil {
		t.Fatal(err)
	}
	foundEvent := false
	for _, ev := range events {
		if strings.Contains(ev.Title, "Revisar parser SQLite") && ev.Context == contracts.CtxDEV {
			foundEvent = true
			break
		}
	}
	if !foundEvent {
		t.Fatalf("expected scheduled DEV event in today's calendar, got %+v", events)
	}
}

// QA 4 (SRS Section 7.4): Graceful degradation when local Ollama is stopped/offline
// while using Teaching AI features and TDAH micro-step decomposition.
func TestQA4_OllamaOfflineGracefulDegradation(t *testing.T) {
	mountsFile := filepath.Join(t.TempDir(), "mounts")
	_ = os.WriteFile(mountsFile, []byte("/dev/nvme0n1p2 / ext4 rw 0 0\n"), 0o644)

	b := newTestBundle(t, mountsFile, "/mnt/cofre_clinico", "http://127.0.0.1:1", vault.DefaultAutoLockDuration)
	wrap := &coreAppWrapper{bundle: b}

	ai := ollama.NewClient("http://127.0.0.1:1", &http.Client{Timeout: 200 * time.Millisecond})
	if ai.IsAvailable(context.Background()) {
		t.Fatalf("expected Ollama offline on port 1")
	}

	_, cmd := b.app.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	executeAppCmds(t, wrap, cmd, 8)

	// Switch to Teaching (Alt+5) and trigger RAG search ('r') and Generate ('g') while Ollama is offline.
	_, cmd = b.app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'5'}, Alt: true})
	executeAppCmds(t, wrap, cmd, 10)

	_, _ = b.app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'r'}})
	for _, ch := range "Arvores" {
		_, _ = b.app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{ch}})
	}
	_, ragCmd := b.app.Update(tea.KeyMsg{Type: tea.KeyEnter})
	executeAppCmds(t, wrap, ragCmd, 6)
	if err := ui.ValidateRNF02(b.app.View()); err != nil {
		t.Fatalf("Teaching RAG offline view violated RNF-02: %v", err)
	}
	_, _ = b.app.Update(tea.KeyMsg{Type: tea.KeyEsc})

	// Switch to TDAH (Alt+7) and trigger AI micro-step breakdown ('b') while Ollama is offline.
	_, cmd = b.app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'7'}, Alt: true})
	executeAppCmds(t, wrap, cmd, 10)

	// Ensure a FOCUS task exists.
	_, err := b.store.CreateTask(contracts.Task{
		Title:   "Preparar aula offline",
		Context: contracts.CtxDOC,
		Status:  contracts.TaskStatusFocus,
	})
	if err != nil {
		t.Fatal(err)
	}
	fCmd := b.tdah.OnFocus()
	executeAppCmds(t, wrap, fCmd, 8)

	_, bCmd := b.app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'b'}})
	executeAppCmds(t, wrap, bCmd, 8)

	view := b.app.View()
	if err := ui.ValidateRNF02(view); err != nil {
		t.Fatalf("TDAH offline micro-step view violated RNF-02: %v", err)
	}
	if !strings.Contains(view, "Ollama: off") {
		t.Fatalf("expected discrete offline Ollama status indicator in header, got:\n%s", view)
	}
}
