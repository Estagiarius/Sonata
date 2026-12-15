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

// executeAppCmds drena deterministicamente uma cadeia de tea.Cmd (incluindo
// tea.BatchMsg aninhados) realimentando cada mensagem resultante em app.update
// até esgotar a fila ou atingir maxRounds, simulando o runtime assíncrono do
// Bubble Tea dentro dos testes de aceitação (RNF-05).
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

// coreAppWrapper adapta o workspaceBundle para o bombeamento de mensagens em
// executeAppCmds nos testes ponta a ponta.
type coreAppWrapper struct {
	bundle *workspaceBundle
}

// update encaminha msg ao modelo raiz core.App do bundle.
func (w *coreAppWrapper) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	return w.bundle.app.Update(msg)
}

// newTestBundle cria um workspace completo e isolado em diretório temporário
// com limpeza automática (Lock no cofre e Close no SQLite) ao final do teste.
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

// TestQA1_PureTTYAndStrictRNF02 implementa o Cenário QA 1 (Seção 7.1 da
// especificação / RNF-01, RNF-02, RNF-03, RNF-04): força ambiente de TTY puro
// (TERM=linux, COLORTERM=""), confirma ativação do perfil ANSI 16 cores, valida
// runDryRunUI e verifica estritamente RNF-02 (ausência de emojis e do glifo
// quebrado U+25A1) em todas as 7 abas, nos modais globais (Ctrl+Space, Ctrl+K,
// ?) e no Modo Túnel (F11) nas resoluções 80x24 e 100x30.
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

		// Valida o modal de Captura Rápida TDAH (Ctrl+Space).
		_, _ = b.app.Update(tea.KeyMsg{Type: tea.KeyCtrlAt})
		if err := ui.ValidateRNF02(b.app.View()); err != nil {
			t.Fatalf("Ctrl+Space modal failed RNF-02 at %dx%d: %v", sz.w, sz.h, err)
		}
		_, _ = b.app.Update(tea.KeyMsg{Type: tea.KeyEsc})

		// Valida o modal da Paleta de Comandos & Busca Global (Ctrl+K).
		_, pCmd := b.app.Update(tea.KeyMsg{Type: tea.KeyCtrlK})
		executeAppCmds(t, wrap, pCmd, 4)
		if err := ui.ValidateRNF02(b.app.View()); err != nil {
			t.Fatalf("Ctrl+K modal failed RNF-02 at %dx%d: %v", sz.w, sz.h, err)
		}
		_, _ = b.app.Update(tea.KeyMsg{Type: tea.KeyEsc})

		// Valida o modal de Ajuda Global (?).
		_, _ = b.app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'?'}})
		if err := ui.ValidateRNF02(b.app.View()); err != nil {
			t.Fatalf("Help modal failed RNF-02 at %dx%d: %v", sz.w, sz.h, err)
		}
		_, _ = b.app.Update(tea.KeyMsg{Type: tea.KeyEsc})

		// Valida o Modo Túnel sem distrações (F11).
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

// TestQA2_ClinicalVaultIsolationAndPrivacyBarrier implementa o Cenário QA 2
// (Seção 7.2 da especificação / RF-PSI-01 a RF-PSI-06): valida bloqueio com o
// disco desmontado (VaultDiskMissing), desbloqueio e gravação criptografada em
// clinica.db após montagem em dispositivo separado, auto-lock por inatividade
// com limpeza da UI, ausência de texto em claro nos bytes do clinica.db,
// exclusão no SearchRegistry (Ctrl+K) e bloqueio ErrClinicalPrivacyViolation no
// AIService (Ollama).
func TestQA2_ClinicalVaultIsolationAndPrivacyBarrier(t *testing.T) {
	tmp := t.TempDir()
	vaultDir := filepath.Join(tmp, "cofre_clinico")
	if err := os.MkdirAll(vaultDir, 0o755); err != nil {
		t.Fatal(err)
	}
	mountsFile := filepath.Join(tmp, "proc_mounts")

	// Passo 1: disco ausente -> VaultDiskMissing e aba health_psi bloqueada.
	if err := os.WriteFile(mountsFile, []byte("/dev/nvme0n1p2 / ext4 rw 0 0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	b := newTestBundle(t, mountsFile, vaultDir, "http://127.0.0.1:1", 40*time.Millisecond)
	if b.vault.Status() != contracts.VaultDiskMissing {
		t.Fatalf("expected VaultDiskMissing, got %v", b.vault.Status())
	}

	// Alterna para Alt+4 (health_psi) e confirma tela de acesso restrito.
	_, _ = b.app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'4'}, Alt: true})
	lockedView := b.app.View()
	if !strings.Contains(lockedView, "ACESSO RESTRITO") || !strings.Contains(lockedView, "DESMONTADO") {
		t.Fatalf("expected clinical lock screen with DESMONTADO, got:\n%s", lockedView)
	}

	// Passo 2: monta cofre em dispositivo distinto, destranca e grava paciente + evolução sigilosa.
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

	// Atualiza a visão de health_psi destrancada e confirma exibição do código do paciente.
	wrap := &coreAppWrapper{bundle: b}
	fCmd := b.health.OnFocus()
	executeAppCmds(t, wrap, fCmd, 8)
	unlockedView := b.app.View()
	if !strings.Contains(unlockedView, "PCT-999") {
		t.Fatalf("expected PCT-999 visible while vault unlocked, got:\n%s", unlockedView)
	}

	// Aguarda expiração do auto-lock (40ms no teste) e verifica retorno a VaultLocked com limpeza da UI.
	time.Sleep(80 * time.Millisecond)
	if b.vault.Status() != contracts.VaultLocked {
		t.Fatalf("expected auto-lock after inactivity, got %v", b.vault.Status())
	}
	_, _ = b.app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'4'}, Alt: true})
	wipedView := b.app.View()
	if strings.Contains(wipedView, "PCT-999") || strings.Contains(wipedView, "EVOLUCAO_SIGILOSA") {
		t.Fatalf("clinical data leaked into UI after auto-lock:\n%s", wipedView)
	}

	// Confirma que os bytes brutos de clinica.db não contêm texto clínico em claro.
	rawDB, err := os.ReadFile(filepath.Join(vaultDir, "clinica.db"))
	if err != nil {
		t.Fatalf("read clinica.db: %v", err)
	}
	if strings.Contains(string(rawDB), "PCT-999") || strings.Contains(string(rawDB), secretNote) {
		t.Fatalf("plaintext clinical data found in clinica.db")
	}

	// Confirma que SearchRegistry recusa ModHealthPsi e não retorna nada em buscas Ctrl+K.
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

	// Confirma que AIService bloqueia Generate e Embed para ModHealthPsi (RF-PSI-06).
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

// TestQA3_TDAHQuickCapturePreservesTeachingGradeCell implementa o Cenário QA 3
// (Seção 7.3 da especificação / RF-TDAH-01, RF-CORE-04, RF-DOC-04): dentro da
// planilha de notas de Docência (Alt+5 -> [3]Notas) em célula não-nula,
// pressiona Ctrl+Space, captura tarefa com "#dev @hoje", confirma com Enter e
// comprova preservação exata da célula selecionada e do módulo ativo enquanto a
// tarefa é roteada para TaskStore (DEV/INBOX) e CalendarStore (hoje).
func TestQA3_TDAHQuickCapturePreservesTeachingGradeCell(t *testing.T) {
	mountsFile := filepath.Join(t.TempDir(), "mounts")
	_ = os.WriteFile(mountsFile, []byte("/dev/nvme0n1p2 / ext4 rw 0 0\n"), 0o644)

	b := newTestBundle(t, mountsFile, "/mnt/cofre_clinico", "http://127.0.0.1:1", vault.DefaultAutoLockDuration)
	wrap := &coreAppWrapper{bundle: b}

	// Popula notas extras para permitir mover o cursor para fora da célula (0,0).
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

	// Ajusta tamanho e navega para Alt+5 (Docência).
	_, cmd := b.app.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	executeAppCmds(t, wrap, cmd, 8)

	_, cmd = b.app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'5'}, Alt: true})
	executeAppCmds(t, wrap, cmd, 12)

	// Entra na sub-aba 3 (Notas), foca o painel principal (Tab) e desloca o cursor da célula.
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

	// Abre a Captura Rápida (Ctrl+Space) sobre a célula da planilha de notas.
	_, _ = b.app.Update(tea.KeyMsg{Type: tea.KeyCtrlAt})
	captureText := "Revisar parser SQLite #dev @hoje"
	for _, ch := range captureText {
		_, _ = b.app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{ch}})
	}
	_, qcCmd := b.app.Update(tea.KeyMsg{Type: tea.KeyEnter})
	executeAppCmds(t, wrap, qcCmd, 12)

	// Confirma que o módulo ativo e a célula exata da planilha permaneceram intactos.
	if got := b.app.Registry().Active().ID(); got != contracts.ModTeaching {
		t.Fatalf("expected active module to stay ModTeaching, got %s", got)
	}
	r1, c1 := b.teaching.SelectedGradeCell()
	if r1 != r0 || c1 != c0 {
		t.Fatalf("expected grade cell (%d,%d) preserved after Ctrl+Space, got (%d,%d)", r0, c0, r1, c1)
	}

	// Verifica o roteamento da tarefa para TaskStore (DEV/INBOX) e CalendarStore (hoje).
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

// TestQA4_OllamaOfflineGracefulDegradation implementa o Cenário QA 4 (Seção 7.4
// da especificação / RNF-05, RNF-06, RF-DOC-06, RF-TDAH-03): com o Ollama
// offline, aciona busca RAG ('r') em Docência e decomposição de micro-passos
// ('b') em TDAH, verificando UI responsiva, conformidade RNF-02 e indicador
// discreto "Ollama: off" no cabeçalho.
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

	// Alterna para Docência (Alt+5) e aciona busca RAG ('r') com Ollama indisponível.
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

	// Alterna para TDAH (Alt+7) e solicita quebra em micro-passos ('b') com Ollama offline.
	_, cmd = b.app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'7'}, Alt: true})
	executeAppCmds(t, wrap, cmd, 10)

	// Garante a existência de uma tarefa em foco para acionar a decomposição.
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
