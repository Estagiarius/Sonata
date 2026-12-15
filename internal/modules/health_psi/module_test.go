package healthpsi

import (
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"tui-workspace/internal/contracts"
	"tui-workspace/internal/ui"
)

// --- Mocks thread-safe (utilizando exclusivamente contratos de internal/contracts) ---

// testBus simula contracts.EventBus em memória com proteção de mutex para validar
// publicação e assinatura de EvtVaultLocked e EvtHealthEnergyLogged.
type testBus struct {
	mu       sync.RWMutex
	handlers map[contracts.EventTopic][]contracts.EventHandler
	events   []contracts.DomainEvent
}

// newTestBus instancia um testBus vazio para testes unitários.
func newTestBus() *testBus {
	return &testBus{
		handlers: make(map[contracts.EventTopic][]contracts.EventHandler),
	}
}

// Subscribe registra um handler para o tópico informado sob proteção de mutex.
func (b *testBus) Subscribe(topic contracts.EventTopic, handler contracts.EventHandler) {
	if handler == nil {
		return
	}
	b.mu.Lock()
	b.handlers[topic] = append(b.handlers[topic], handler)
	b.mu.Unlock()
}

// Publish registra o evento emitido e dispara os handlers inscritos fora da seção crítica.
func (b *testBus) Publish(event contracts.DomainEvent) {
	if event.Timestamp.IsZero() {
		event.Timestamp = time.Now()
	}
	b.mu.Lock()
	b.events = append(b.events, event)
	reg := b.handlers[event.Topic]
	copied := make([]contracts.EventHandler, len(reg))
	copy(copied, reg)
	b.mu.Unlock()

	for _, h := range copied {
		if h != nil {
			h(event)
		}
	}
}

// Events devolve uma cópia segura dos eventos publicados no barramento de teste.
func (b *testBus) Events() []contracts.DomainEvent {
	b.mu.RLock()
	defer b.mu.RUnlock()
	out := make([]contracts.DomainEvent, len(b.events))
	copy(out, b.events)
	return out
}

// mockVault simula contracts.ClinicalVault em memória com controle de disco,
// senha mestre, auto-lock e contadores de chamadas para verificar isolamento.
type mockVault struct {
	mu           sync.Mutex
	status       contracts.VaultStatus
	mountPoint   string
	deviceStatus string
	passphrase   string
	lockSecs     int
	touchCount   int
	lockCount    int
	listPatCalls int
	patients     []contracts.Patient
	sessions     map[int64][]contracts.ClinicalSession
	nextPatID    int64
	nextSessID   int64
}

// newMockVault cria um mockVault com pacientes e sessões fictícias no estado inicial informado.
func newMockVault(status contracts.VaultStatus) *mockVault {
	return &mockVault{
		status:       status,
		mountPoint:   "/mnt/cofre_clinico",
		deviceStatus: "/dev/sda1",
		passphrase:   "segredo123",
		lockSecs:     300,
		patients: []contracts.Patient{
			{ID: 1, CodeAlias: "PCT-014", Status: "Ativo"},
			{ID: 2, CodeAlias: "PCT-019", Status: "Ativo"},
		},
		sessions: map[int64][]contracts.ClinicalSession{
			1: {
				{
					ID:                   10,
					PatientID:            1,
					SessionDate:          "2026-12-14",
					Attendance:           true,
					EncryptedEvolutionMD: "## Evolucao\nQueixa/Foco: Manejo de ansiedade frente a mudancas de rotina profissional e planejamento editorial em modo zen de ate 78 colunas.",
				},
			},
			2: {
				{
					ID:                   20,
					PatientID:            2,
					SessionDate:          "2026-12-10",
					Attendance:           false,
					EncryptedEvolutionMD: "Sessao de acompanhamento PCT-019.",
				},
			},
		},
		nextPatID:  3,
		nextSessID: 30,
	}
}

// Status retorna o estado atual simulado do cofre (VaultDiskMissing, VaultLocked ou VaultUnlocked).
func (v *mockVault) Status() contracts.VaultStatus {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.status
}

// SetStatus altera o estado do mockVault para simular desmontagem ou auto-lock externo.
func (v *mockVault) SetStatus(st contracts.VaultStatus) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.status = st
}

// MountPoint retorna o ponto de montagem simulado (/mnt/cofre_clinico).
func (v *mockVault) MountPoint() string {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.mountPoint
}

// DeviceStatus retorna o rótulo do dispositivo de bloco ou "DESMONTADO" quando ausente.
func (v *mockVault) DeviceStatus() string {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.status == contracts.VaultDiskMissing {
		return "DESMONTADO"
	}
	return v.deviceStatus
}

// RemainingLockSeconds retorna os segundos simulados restantes até o auto-lock.
func (v *mockVault) RemainingLockSeconds() int {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.lockSecs
}

// Unlock valida a senha mestre simulada e transita o cofre para VaultUnlocked.
func (v *mockVault) Unlock(passphrase string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.status == contracts.VaultDiskMissing {
		return errors.New("disco clinico nao montado")
	}
	if passphrase != v.passphrase {
		return errors.New("senha mestre invalida")
	}
	v.status = contracts.VaultUnlocked
	return nil
}

// Lock tranca o cofre simulado (quando montado) e incrementa lockCount.
func (v *mockVault) Lock() {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.status != contracts.VaultDiskMissing {
		v.status = contracts.VaultLocked
	}
	v.lockCount++
}

// TouchActivity contabiliza chamadas de renovação do temporizador de inatividade.
func (v *mockVault) TouchActivity() {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.touchCount++
}

// TouchCount informa quantas vezes TouchActivity foi invocado nos testes.
func (v *mockVault) TouchCount() int {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.touchCount
}

// LockCount informa quantas vezes Lock foi invocado nos testes.
func (v *mockVault) LockCount() int {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.lockCount
}

// ListPatCalls informa quantas vezes ListPatients foi consultado (deve ser 0 se bloqueado).
func (v *mockVault) ListPatCalls() int {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.listPatCalls
}

// ListPatients retorna os pacientes apenas quando VaultUnlocked, falhando caso contrário.
func (v *mockVault) ListPatients() ([]contracts.Patient, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.listPatCalls++
	if v.status != contracts.VaultUnlocked {
		return nil, errors.New("cofre trancado")
	}
	out := make([]contracts.Patient, len(v.patients))
	copy(out, v.patients)
	return out, nil
}

// CreatePatient cria um novo paciente por código quando o cofre simulado está aberto.
func (v *mockVault) CreatePatient(codeAlias, status string) (contracts.Patient, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.status != contracts.VaultUnlocked {
		return contracts.Patient{}, errors.New("cofre trancado")
	}
	p := contracts.Patient{
		ID:        v.nextPatID,
		CodeAlias: codeAlias,
		Status:    status,
		CreatedAt: time.Now(),
	}
	v.nextPatID++
	v.patients = append(v.patients, p)
	return p, nil
}

// ListSessions retorna as sessões do paciente quando o cofre simulado está aberto.
func (v *mockVault) ListSessions(patientID int64) ([]contracts.ClinicalSession, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.status != contracts.VaultUnlocked {
		return nil, errors.New("cofre trancado")
	}
	list := v.sessions[patientID]
	out := make([]contracts.ClinicalSession, len(list))
	copy(out, list)
	return out, nil
}

// SaveSession cria ou atualiza uma sessão clínica quando o cofre simulado está aberto.
func (v *mockVault) SaveSession(s contracts.ClinicalSession) (contracts.ClinicalSession, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.status != contracts.VaultUnlocked {
		return contracts.ClinicalSession{}, errors.New("cofre trancado")
	}
	list := v.sessions[s.PatientID]
	if s.ID == 0 {
		s.ID = v.nextSessID
		v.nextSessID++
		list = append(list, s)
		v.sessions[s.PatientID] = list
		return s, nil
	}
	for i := range list {
		if list[i].ID == s.ID {
			list[i] = s
			v.sessions[s.PatientID] = list
			return s, nil
		}
	}
	list = append(list, s)
	v.sessions[s.PatientID] = list
	return s, nil
}

// mockHealthStore simula contracts.PersonalHealthStore em memória para testes de
// sparkline, energia e publicação de EvtHealthEnergyLogged (RF-PSI-05).
type mockHealthStore struct {
	mu     sync.Mutex
	logs   []contracts.HealthPersonalLog
	nextID int64
}

// newMockHealthStore inicializa o store simulado de saúde pessoal com histórico de 5 dias.
func newMockHealthStore() *mockHealthStore {
	return &mockHealthStore{
		nextID: 10,
		logs: []contracts.HealthPersonalLog{
			{ID: 1, Date: "2026-12-09", SleepHours: 6.0, SleepQuality: 3, EnergyLevel: 3, MoodScore: 3},
			{ID: 2, Date: "2026-12-10", SleepHours: 7.0, SleepQuality: 4, EnergyLevel: 4, MoodScore: 4},
			{ID: 3, Date: "2026-12-11", SleepHours: 5.5, SleepQuality: 2, EnergyLevel: 2, MoodScore: 3},
			{ID: 4, Date: "2026-12-12", SleepHours: 8.0, SleepQuality: 5, EnergyLevel: 5, MoodScore: 4},
			{ID: 5, Date: "2026-12-13", SleepHours: 7.5, SleepQuality: 4, EnergyLevel: 4, MoodScore: 4, MedicationTaken: true},
		},
	}
}

// UpsertHealthLog cria ou atualiza o registro diário correspondente à data informada.
func (h *mockHealthStore) UpsertHealthLog(log contracts.HealthPersonalLog) (contracts.HealthPersonalLog, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for i := range h.logs {
		if h.logs[i].Date == log.Date {
			log.ID = h.logs[i].ID
			h.logs[i] = log
			return log, nil
		}
	}
	h.nextID++
	log.ID = h.nextID
	h.logs = append(h.logs, log)
	return log, nil
}

// ListRecentHealthLogs retorna os últimos limit registros diários de saúde pessoal.
func (h *mockHealthStore) ListRecentHealthLogs(limit int) ([]contracts.HealthPersonalLog, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if limit <= 0 || limit >= len(h.logs) {
		out := make([]contracts.HealthPersonalLog, len(h.logs))
		copy(out, h.logs)
		return out, nil
	}
	start := len(h.logs) - limit
	out := make([]contracts.HealthPersonalLog, limit)
	copy(out, h.logs[start:])
	return out, nil
}

// GetHealthLogByDate busca o registro de saúde pessoal para a data exata informada.
func (h *mockHealthStore) GetHealthLogByDate(date string) (*contracts.HealthPersonalLog, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for i := range h.logs {
		if h.logs[i].Date == date {
			cp := h.logs[i]
			return &cp, nil
		}
	}
	return nil, nil
}

// --- Helpers de Teste ---

// newTestStyles carrega estilos TrueColor ou ANSI-16 isolados em diretório temporário.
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

// fixedNow fornece data e hora fixas para tornar os testes determinísticos.
func fixedNow() time.Time {
	return time.Date(2026, 12, 14, 19, 25, 0, 0, time.UTC)
}

// runCmd executa recursivamente comandos e batches TEA gerados pelo módulo.
func runCmd(t *testing.T, mod *Module, cmd tea.Cmd) {
	t.Helper()
	if cmd == nil {
		return
	}
	msg := cmd()
	if msg == nil {
		return
	}
	if _, isTick := msg.(vaultTickMsg); isTick {
		return
	}
	if batch, ok := msg.(tea.BatchMsg); ok {
		for _, sub := range batch {
			if sub != nil {
				runCmd(t, mod, sub)
			}
		}
		return
	}
	_, nextCmd := mod.Update(msg)
	if nextCmd != nil {
		runCmd(t, mod, nextCmd)
	}
}

// sendKey envia uma tecla ao módulo e processa integralmente os comandos retornados.
func sendKey(t *testing.T, mod *Module, msg tea.KeyMsg) {
	t.Helper()
	_, cmd := mod.Update(msg)
	runCmd(t, mod, cmd)
}

// typeRunes simula a digitação caractere a caractere de uma string no módulo.
func typeRunes(t *testing.T, mod *Module, s string) {
	t.Helper()
	for _, r := range s {
		if r == ' ' {
			sendKey(t, mod, tea.KeyMsg{Type: tea.KeySpace, Runes: []rune{' '}})
		} else {
			sendKey(t, mod, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
		}
	}
}

// assertViewContract verifica dimensões exatas, conformidade RNF-02 e quantidade de ContextualHints.
func assertViewContract(t *testing.T, mod *Module, label string) {
	t.Helper()
	for _, dims := range [][2]int{{80, 24}, {100, 30}, {80, 22}, {100, 28}, {38, 12}} {
		w, h := dims[0], dims[1]
		view := mod.View(w, h)
		if err := ui.ValidateRNF02(view); err != nil {
			t.Fatalf("[%s %dx%d] RNF-02 violation: %v\n%s", label, w, h, err, ui.StripANSI(view))
		}
		lines := strings.Split(view, "\n")
		if len(lines) != h {
			t.Fatalf("[%s %dx%d] line count = %d, want %d\n%s", label, w, h, len(lines), h, ui.StripANSI(view))
		}
		for i, ln := range lines {
			if lw := lipgloss.Width(ln); lw != w {
				t.Fatalf("[%s %dx%d] line %d width = %d, want %d\nline: %q", label, w, h, i, lw, w, ui.StripANSI(ln))
			}
		}
	}
	hints := mod.ContextualHints()
	if len(hints) < 4 || len(hints) > 5 {
		t.Fatalf("[%s] ContextualHints count = %d, want 4..5 (%+v)", label, len(hints), hints)
	}
}

// --- Testes Unitários ---

// TestContractsAndPrivacyBarrierConfig verifica por reflexão que Config omite
// SearchRegistry e AIService (RF-PSI-06) e valida a identidade do módulo (Alt+4).
func TestContractsAndPrivacyBarrierConfig(t *testing.T) {
	cfgType := reflect.TypeOf(Config{})
	for i := 0; i < cfgType.NumField(); i++ {
		f := cfgType.Field(i)
		name := strings.ToLower(f.Name)
		typeStr := strings.ToLower(f.Type.String())
		if strings.Contains(name, "search") || strings.Contains(typeStr, "searchregistry") {
			t.Fatalf("Config must NOT contain SearchRegistry field (%s %s)", f.Name, f.Type)
		}
		if strings.Contains(name, "ai") || strings.Contains(typeStr, "aiservice") {
			t.Fatalf("Config must NOT contain AIService field (%s %s)", f.Name, f.Type)
		}
	}

	mod := New(Config{Styles: newTestStyles(t, false)})
	if mod.ID() != contracts.ModHealthPsi {
		t.Fatalf("ID() = %q, want %q", mod.ID(), contracts.ModHealthPsi)
	}
	if mod.Title() != "SAUDE & PSICOLOGIA" {
		t.Fatalf("Title() = %q, want SAUDE & PSICOLOGIA", mod.Title())
	}
	if mod.ContextColorToken() != "ctx_psi" {
		t.Fatalf("ContextColorToken() = %q, want ctx_psi", mod.ContextColorToken())
	}
}

// TestEstadoADiskMissingAndPersonalOnlyIsolation valida modo fail-closed com disco
// /mnt/cofre_clinico desmontado e acesso isolado a Minha Saúde Pessoal via 's' (RF-PSI-01, RF-PSI-05).
func TestEstadoADiskMissingAndPersonalOnlyIsolation(t *testing.T) {
	vault := newMockVault(contracts.VaultDiskMissing)
	health := newMockHealthStore()
	bus := newTestBus()

	mod := New(Config{
		Styles: newTestStyles(t, false),
		Bus:    bus,
		Vault:  vault,
		Health: health,
	})
	mod.nowFn = fixedNow
	mod.tickInterval = time.Millisecond
	runCmd(t, mod, mod.Init())

	assertViewContract(t, mod, "disk_missing")
	plain := ui.StripANSI(mod.View(100, 30))

	for _, want := range []string{
		"COFRE CLINICO ISOLADO - ACESSO RESTRITO",
		"/mnt/cofre_clinico",
		"[NO-DISK] DESMONTADO",
		"[X] TRANCADO",
		"[OK] ISOLAMENTO ATIVO",
	} {
		if !strings.Contains(plain, want) {
			t.Fatalf("Estado A disk missing view missing %q:\n%s", want, plain)
		}
	}
	if strings.Contains(plain, "PCT-014") || strings.Contains(plain, "Manejo de ansiedade") {
		t.Fatalf("Estado A leaked clinical data when disk missing:\n%s", plain)
	}
	if vault.ListPatCalls() != 0 {
		t.Fatalf("expected 0 ListPatients calls when disk missing, got %d", vault.ListPatCalls())
	}

	// 'Enter' when disk missing must NOT enable password capture.
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyEnter})
	if mod.IsCapturingText() {
		t.Fatalf("expected IsCapturingText() == false when disk missing")
	}

	// 's' opens personalOnlyView keeping clinical data strictly inaccessible.
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'s'}})
	assertViewContract(t, mod, "personal_only_from_disk_missing")
	pView := ui.StripANSI(mod.View(100, 30))
	if !strings.Contains(pView, "MINHA SAUDE PESSOAL") || !strings.Contains(pView, "[NO-DISK]") {
		t.Fatalf("expected personalOnlyView with [NO-DISK] banner:\n%s", pView)
	}
	if strings.Contains(pView, "PCT-014") || vault.ListPatCalls() != 0 {
		t.Fatalf("clinical vault accessed or leaked in personalOnlyView")
	}

	// 'Esc' returns to Estado A.
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyEsc})
	if !strings.Contains(ui.StripANSI(mod.View(80, 24)), "COFRE CLINICO ISOLADO") {
		t.Fatalf("expected Esc from personalOnlyView to return to Estado A")
	}
}

// TestEstadoAUnlockTransitionToEstadoBAndPasswordZeroing valida máscara da senha mestre,
// zeragem imediata do buffer ao enviar e transição assíncrona do Estado A para o Estado B (RF-PSI-02, RF-PSI-03).
func TestEstadoAUnlockTransitionToEstadoBAndPasswordZeroing(t *testing.T) {
	vault := newMockVault(contracts.VaultLocked)
	health := newMockHealthStore()
	bus := newTestBus()

	mod := New(Config{
		Styles: newTestStyles(t, false),
		Bus:    bus,
		Vault:  vault,
		Health: health,
	})
	mod.nowFn = fixedNow
	mod.tickInterval = time.Millisecond
	runCmd(t, mod, mod.Init())

	assertViewContract(t, mod, "vault_locked_idle")
	plainLocked := ui.StripANSI(mod.View(100, 30))
	for _, want := range []string{
		"COFRE CLINICO ISOLADO - ACESSO RESTRITO",
		"[OK] MONTADO (/dev/sda1)",
		"[X] TRANCADO",
		"[OK] ISOLAMENTO ATIVO",
		"Senha Mestre:",
	} {
		if !strings.Contains(plainLocked, want) {
			t.Fatalf("Estado A locked view missing %q:\n%s", want, plainLocked)
		}
	}

	// Enter focuses password box -> IsCapturingText() == true.
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyEnter})
	if !mod.IsCapturingText() {
		t.Fatalf("expected IsCapturingText() == true while typing password")
	}

	// Wrong passphrase fails and clears password buffer.
	typeRunes(t, mod, "errada")
	maskedView := ui.StripANSI(mod.View(100, 30))
	if strings.Contains(maskedView, "errada") || !strings.Contains(maskedView, "******") {
		t.Fatalf("password must be masked with '*' and never shown in plaintext:\n%s", maskedView)
	}
	_, wrongCmd := mod.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if mod.passwordInput.Len() != 0 {
		t.Fatalf("expected password buffer to be cleared immediately upon Enter")
	}
	runCmd(t, mod, wrongCmd)
	if vault.Status() != contracts.VaultLocked {
		t.Fatalf("expected vault to remain locked on wrong passphrase")
	}
	if !strings.Contains(ui.StripANSI(mod.View(100, 30)), "[X]") {
		t.Fatalf("expected error indicator after wrong passphrase")
	}

	// Correct passphrase unlocks via async tea.Cmd, wipes buffer, and loads Estado B.
	typeRunes(t, mod, "segredo123")
	_, unlockCmd := mod.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if mod.passwordInput.Len() != 0 {
		t.Fatalf("expected password buffer cleared immediately after Enter")
	}
	if unlockCmd == nil {
		t.Fatalf("expected async unlock tea.Cmd")
	}
	runCmd(t, mod, unlockCmd)

	if vault.Status() != contracts.VaultUnlocked {
		t.Fatalf("expected vault status VaultUnlocked after correct passphrase")
	}
	assertViewContract(t, mod, "estado_b_unlocked")

	viewB := ui.StripANSI(mod.View(100, 30))
	for _, want := range []string{
		"PACIENTES (CODIGOS)",
		"PCT-014",
		"MINHA SAUDE (HOJE)",
		"EVOLUCAO CLINICA - PCT-014 (MODO ZEN)",
		"Sessao #1 - 2026-12-14 | Comparecimento: [x]",
		"Manejo de ansiedade",
	} {
		if !strings.Contains(viewB, want) {
			t.Fatalf("Estado B view missing %q:\n%s", want, viewB)
		}
	}
}

// TestEstadoBClinicalWorkflowsAndZenWrapping valida cadastro por código, criação de
// sessões, alternância de comparecimento, edição Markdown com quebra editorial em
// 78 colunas (Modo Zen) e renovação de TouchActivity durante o uso clínico (RF-PSI-03, RF-PSI-04).
func TestEstadoBClinicalWorkflowsAndZenWrapping(t *testing.T) {
	vault := newMockVault(contracts.VaultUnlocked)
	health := newMockHealthStore()
	bus := newTestBus()

	mod := New(Config{
		Styles: newTestStyles(t, false),
		Bus:    bus,
		Vault:  vault,
		Health: health,
	})
	mod.nowFn = fixedNow
	mod.tickInterval = time.Millisecond
	runCmd(t, mod, mod.Init())

	initialTouches := vault.TouchCount()

	// Select second patient with 'j', then back with 'k'.
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'j'}})
	if vault.TouchCount() <= initialTouches {
		t.Fatalf("expected key event in Estado B to call TouchActivity()")
	}
	viewP2 := ui.StripANSI(mod.View(100, 30))
	if !strings.Contains(viewP2, "EVOLUCAO CLINICA - PCT-019 (MODO ZEN)") {
		t.Fatalf("expected j to select PCT-019, got:\n%s", viewP2)
	}

	// Create new patient code PCT-025 via 'a'.
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'a'}})
	if !mod.IsCapturingText() {
		t.Fatalf("expected IsCapturingText() == true in new patient modal")
	}
	assertViewContract(t, mod, "new_patient_modal")
	typeRunes(t, mod, "PCT-025")
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyEnter})

	viewP3 := ui.StripANSI(mod.View(100, 30))
	if !strings.Contains(viewP3, "PCT-025") || !strings.Contains(viewP3, "EVOLUCAO CLINICA - PCT-025 (MODO ZEN)") {
		t.Fatalf("expected new patient PCT-025 created and selected:\n%s", viewP3)
	}

	// Create new session with 'n'.
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'n'}})
	viewSess := ui.StripANSI(mod.View(100, 30))
	if !strings.Contains(viewSess, "Sessao #1 - 2026-12-14 | Comparecimento: [x]") {
		t.Fatalf("expected new session created for PCT-025:\n%s", viewSess)
	}

	// Toggle attendance with 'v' -> [ ].
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'v'}})
	viewAbsent := ui.StripANSI(mod.View(100, 30))
	if !strings.Contains(viewAbsent, "Comparecimento: [ ]") {
		t.Fatalf("expected 'v' to toggle attendance to [ ]:\n%s", viewAbsent)
	}

	// Edit evolution Markdown with 'e' -> type long line -> save with Ctrl+S.
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'e'}})
	if !mod.IsCapturingText() {
		t.Fatalf("expected IsCapturingText() == true while editing evolution")
	}
	assertViewContract(t, mod, "edit_evolution")
	typeRunes(t, mod, "Linha longa de evolucao clinica para validar quebra editorial automatica no modo zen respeitando o limite de setenta e oito colunas por linha sem corromper o layout.")
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyCtrlS})
	if mod.IsCapturingText() {
		t.Fatalf("expected IsCapturingText() == false after Ctrl+S save")
	}

	// Verify saved evolution and check Zen wrapping <= 78 cols on wide terminal (120x30).
	wideRaw := mod.View(120, 30)
	if err := ui.ValidateRNF02(wideRaw); err != nil {
		t.Fatalf("wideView RNF-02 error: %v", err)
	}
	wideView := ui.StripANSI(wideRaw)
	if !strings.Contains(wideView, "Linha longa de evolucao clinica") {
		t.Fatalf("expected saved evolution markdown in view:\n%s", wideView)
	}
	if strings.Contains(wideView, "respeitando o limite de setenta e oito colunas por linha sem corromper") {
		t.Fatalf("expected RenderZen(..., 78, ...) to wrap long line before 78 columns:\n%s", wideView)
	}

	// Create second session and switch between sessions with '[' and ']'.
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'n'}})
	if !strings.Contains(ui.StripANSI(mod.View(100, 30)), "Sessao #2") {
		t.Fatalf("expected second session created and selected")
	}
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'['}})
	if !strings.Contains(ui.StripANSI(mod.View(100, 30)), "Sessao #1") {
		t.Fatalf("expected '[' to switch back to Sessao #1")
	}
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{']'}})
	if !strings.Contains(ui.StripANSI(mod.View(100, 30)), "Sessao #2") {
		t.Fatalf("expected ']' to switch forward to Sessao #2")
	}

	// Tab switches focus to right panel and Up/Down scrolls ZenView.
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyTab})
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyDown})
	if mod.zenScrollOffset == 0 {
		t.Fatalf("expected Down in right panel to increment zenScrollOffset")
	}
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyUp})
	if mod.zenScrollOffset != 0 {
		t.Fatalf("expected Up in right panel to decrement zenScrollOffset")
	}
}

// TestCtrlLAndEvtVaultLockedAndExternalLockWipeMemory verifica bloqueio manual via
// Ctrl+L, reação thread-safe a EvtVaultLocked, detecção silenciosa de auto-lock
// e descarte de mensagens assíncronas tardias sem vazar dados clínicos (RF-PSI-03).
func TestCtrlLAndEvtVaultLockedAndExternalLockWipeMemory(t *testing.T) {
	vault := newMockVault(contracts.VaultUnlocked)
	health := newMockHealthStore()
	bus := newTestBus()

	mod := New(Config{
		Styles: newTestStyles(t, false),
		Bus:    bus,
		Vault:  vault,
		Health: health,
	})
	mod.nowFn = fixedNow
	mod.tickInterval = time.Millisecond
	runCmd(t, mod, mod.Init())

	if len(mod.patients) == 0 || len(mod.sessions) == 0 {
		t.Fatalf("expected clinical data loaded in Estado B")
	}

	// 1. Ctrl+L locks vault, wipes memory immediately, publishes EvtVaultLocked, returns Estado A.
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyCtrlL})
	if vault.Status() != contracts.VaultLocked {
		t.Fatalf("expected Ctrl+L to call vault.Lock()")
	}
	if len(mod.patients) != 0 || len(mod.sessions) != 0 {
		t.Fatalf("expected patients and sessions wiped immediately on Ctrl+L")
	}
	viewAfterCtrlL := ui.StripANSI(mod.View(100, 30))
	if !strings.Contains(viewAfterCtrlL, "COFRE CLINICO ISOLADO") {
		t.Fatalf("expected Estado A after Ctrl+L:\n%s", viewAfterCtrlL)
	}
	if strings.Contains(viewAfterCtrlL, "PCT-014") || strings.Contains(viewAfterCtrlL, "Manejo de ansiedade") {
		t.Fatalf("clinical data leaked after Ctrl+L:\n%s", viewAfterCtrlL)
	}

	// 2. Re-unlock, then test EvtVaultLocked published externally (including concurrent race check).
	vault.SetStatus(contracts.VaultUnlocked)
	runCmd(t, mod, mod.OnFocus())
	if len(mod.patients) == 0 {
		t.Fatalf("expected patients reloaded on OnFocus after unlock")
	}

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		bus.Publish(contracts.DomainEvent{
			Topic:  contracts.EvtVaultLocked,
			Source: contracts.ModHealthPsi,
		})
	}()
	go func() {
		defer wg.Done()
		_ = mod.View(100, 30)
	}()
	wg.Wait()

	mod.mu.Lock()
	patLen := len(mod.patients)
	sessLen := len(mod.sessions)
	mod.mu.Unlock()
	if patLen != 0 || sessLen != 0 {
		t.Fatalf("expected EvtVaultLocked to wipe clinical memory immediately, got pat=%d sess=%d", patLen, sessLen)
	}
	viewAfterEvt := ui.StripANSI(mod.View(100, 30))
	if !strings.Contains(viewAfterEvt, "COFRE CLINICO ISOLADO") || strings.Contains(viewAfterEvt, "PCT-014") {
		t.Fatalf("expected Estado A with zero leaked data after EvtVaultLocked:\n%s", viewAfterEvt)
	}

	// 3. Re-unlock via passphrase flow, then simulate silent auto-lock (vault.Status() != VaultUnlocked without event).
	vault.SetStatus(contracts.VaultLocked)
	_ = mod.View(80, 24) // module observes VaultLocked
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyEnter})
	typeRunes(t, mod, "segredo123")
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyEnter})
	if len(mod.patients) == 0 {
		t.Fatalf("expected patients loaded before auto-lock check")
	}

	vault.SetStatus(contracts.VaultLocked)
	viewAutoLock := ui.StripANSI(mod.View(100, 30))
	if len(mod.patients) != 0 || len(mod.sessions) != 0 {
		t.Fatalf("expected detecting vault.Status() != VaultUnlocked to wipe memory")
	}
	if !strings.Contains(viewAutoLock, "COFRE CLINICO ISOLADO") || strings.Contains(viewAutoLock, "PCT-014") {
		t.Fatalf("expected Estado A when vault auto-locked:\n%s", viewAutoLock)
	}

	// 4. Stale async clinical message arriving after lock must NOT repopulate state.
	mod.Update(clinicalDataLoadedMsg{
		patients: []contracts.Patient{{ID: 99, CodeAlias: "PCT-LEAK", Status: "Ativo"}},
		sessions: []contracts.ClinicalSession{{ID: 99, PatientID: 99, EncryptedEvolutionMD: "SECRET LEAK"}},
	})
	if len(mod.patients) != 0 || len(mod.sessions) != 0 {
		t.Fatalf("stale clinical message repopulated memory after lock")
	}
}

// TestPersonalHealthFormPublishesEvtHealthEnergyLogged valida o submódulo Minha
// Saúde Pessoal em perfil ANSI-16, captura de texto em Notas, persistência em
// PersonalHealthStore, emissão de EvtHealthEnergyLogged e atualização de sparkline (RF-PSI-05, RNF-01).
func TestPersonalHealthFormPublishesEvtHealthEnergyLogged(t *testing.T) {
	vault := newMockVault(contracts.VaultUnlocked)
	health := newMockHealthStore()
	bus := newTestBus()

	mod := New(Config{
		Styles: newTestStyles(t, true), // Also exercise ANSI-16 profile!
		Bus:    bus,
		Vault:  vault,
		Health: health,
	})
	mod.nowFn = fixedNow
	mod.tickInterval = time.Millisecond
	runCmd(t, mod, mod.Init())

	// Open Personal Health submodule with 'h'.
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'h'}})
	assertViewContract(t, mod, "personal_health_ansi16")

	// Field 0: SleepHours -> replace "7.0" with "8.5".
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyCtrlU})
	typeRunes(t, mod, "8.5")

	// Field 1: SleepQuality -> set 5.
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyTab})
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'5'}})

	// Field 2: EnergyLevel -> set 2 (low energy to alert TDAH).
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyTab})
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'2'}})

	// Field 3: MoodScore -> set 4.
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyTab})
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'4'}})

	// Field 4: Medication -> press 's' (taken).
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyTab})
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'s'}})

	// Field 5: Notes -> verify IsCapturingText() == true and '?' is accepted cleanly.
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyTab})
	if !mod.IsCapturingText() {
		t.Fatalf("expected IsCapturingText() == true on Notes field")
	}
	typeRunes(t, mod, "Cansado hoje?")

	// Save with Ctrl+S -> persists to PersonalHealthStore and emits EvtHealthEnergyLogged.
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyCtrlS})

	saved, err := health.GetHealthLogByDate("2026-12-14")
	if err != nil || saved == nil {
		t.Fatalf("expected saved health log for 2026-12-14, got %+v err=%v", saved, err)
	}
	if saved.SleepHours != 8.5 || saved.SleepQuality != 5 || saved.EnergyLevel != 2 || saved.MoodScore != 4 || !saved.MedicationTaken || saved.Notes != "Cansado hoje?" {
		t.Fatalf("unexpected saved health log: %+v", *saved)
	}

	var matched *contracts.HealthEnergyPayload
	for _, ev := range bus.Events() {
		if ev.Topic == contracts.EvtHealthEnergyLogged {
			if ev.Source != contracts.ModHealthPsi {
				t.Fatalf("expected Source ModHealthPsi, got %v", ev.Source)
			}
			p, ok := ev.Payload.(contracts.HealthEnergyPayload)
			if !ok {
				t.Fatalf("unexpected payload type %T", ev.Payload)
			}
			matched = &p
		}
	}
	if matched == nil {
		t.Fatalf("expected EvtHealthEnergyLogged published on Bus")
	}
	if matched.Date != "2026-12-14" || matched.SleepHours != 8.5 || matched.EnergyLevel != 2 || !matched.MedicationTaken {
		t.Fatalf("unexpected HealthEnergyPayload: %+v", *matched)
	}

	// Return to Estado B and verify MINHA SAUDE (HOJE) reflects updated stats & sparkline.
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyEsc})
	viewB := ui.StripANSI(mod.View(80, 24))
	for _, want := range []string{"Sono: 8.5h", "2/5", "[x] Tomada"} {
		if !strings.Contains(viewB, want) {
			t.Fatalf("Estado B MINHA SAUDE card missing %q:\n%s", want, viewB)
		}
	}
}

// interceptVault envolve mockVault para injetar falhas pontuais e publicar EvtVaultLocked no Lock().
type interceptVault struct {
	*mockVault
	listPatErr  error
	saveSessErr error
	lockBus     contracts.EventBus
}

// ListPatients injeta listPatErr antes de delegar para o mockVault subjacente.
func (v *interceptVault) ListPatients() ([]contracts.Patient, error) {
	if v.listPatErr != nil {
		return nil, v.listPatErr
	}
	return v.mockVault.ListPatients()
}

// SaveSession injeta saveSessErr antes de delegar para o mockVault subjacente.
func (v *interceptVault) SaveSession(s contracts.ClinicalSession) (contracts.ClinicalSession, error) {
	if v.saveSessErr != nil {
		return contracts.ClinicalSession{}, v.saveSessErr
	}
	return v.mockVault.SaveSession(s)
}

// Lock tranca o mockVault subjacente e opcionalmente publica EvtVaultLocked como EncryptedVault real.
func (v *interceptVault) Lock() {
	v.mockVault.Lock()
	if v.lockBus != nil {
		v.lockBus.Publish(contracts.DomainEvent{
			Topic:  contracts.EvtVaultLocked,
			Source: contracts.ModHealthPsi,
		})
	}
}

// TestVaultTickAutoLockAndDiskMissingWipe valida que vaultTickMsg zera a RAM clínica após
// auto-lock externo e que VaultDiskMissing limpa passwordInput/passwordFocused (RF-PSI-01, RF-PSI-03).
func TestVaultTickAutoLockAndDiskMissingWipe(t *testing.T) {
	vault := newMockVault(contracts.VaultUnlocked)
	health := newMockHealthStore()
	bus := newTestBus()

	mod := New(Config{
		Styles: newTestStyles(t, false),
		Bus:    bus,
		Vault:  vault,
		Health: health,
	})
	mod.nowFn = fixedNow
	mod.tickInterval = time.Millisecond
	runCmd(t, mod, mod.Init())

	// Abre editor de evolução para popular buffer em RAM antes do auto-lock.
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'e'}})
	if len(mod.patients) == 0 || len(mod.sessions) == 0 || mod.evolutionEditor.Value() == "" {
		t.Fatalf("expected clinical RAM populated before tick auto-lock")
	}

	// Simula expiração externa do cofre e chegada do vaultTickMsg periódico.
	vault.SetStatus(contracts.VaultLocked)
	_, _ = mod.Update(vaultTickMsg{})

	if len(mod.patients) != 0 || len(mod.sessions) != 0 || mod.evolutionEditor.Value() != "" || mod.clinicalLoaded {
		t.Fatalf("expected clinical state wiped after vaultTickMsg auto-lock, got patients=%d sessions=%d editor=%q",
			len(mod.patients), len(mod.sessions), mod.evolutionEditor.Value())
	}
	if !strings.Contains(ui.StripANSI(mod.View(100, 30)), "COFRE CLINICO ISOLADO") {
		t.Fatalf("expected Estado A after vaultTickMsg lock")
	}

	// Em VaultLocked com senha digitada em foco, VaultDiskMissing deve zerar tudo e cancelar captura.
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyEnter})
	typeRunes(t, mod, "seg")
	if !mod.IsCapturingText() || mod.passwordInput.Len() != 3 {
		t.Fatalf("expected focused 3-rune password before disk missing")
	}
	vault.SetStatus(contracts.VaultDiskMissing)
	_, _ = mod.Update(vaultTickMsg{})
	if mod.passwordInput.Len() != 0 || mod.passwordFocused || mod.IsCapturingText() {
		t.Fatalf("expected passwordInput zeroed and blurred on VaultDiskMissing, got len=%d focused=%v cap=%v",
			mod.passwordInput.Len(), mod.passwordFocused, mod.IsCapturingText())
	}
}

// TestSecretInputGrowthZeroingBytesAndTabClear valida zeragem ao realocar slice de runas,
// codificação UTF-8 em BytesAndZero e limpeza da senha ao pressionar Tab (RF-PSI-02, RF-PSI-03).
func TestSecretInputGrowthZeroingBytesAndTabClear(t *testing.T) {
	var s secretInput
	// Preenche até atingir a capacidade inicial do buffer (16) para observar a realocação.
	for _, r := range "0123456789abcdef" {
		s.HandleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	prevBacking := s.runes[:cap(s.runes)]
	prevCap := cap(s.runes)

	// Inserção seguinte força crescimento e deve zerar prevBacking antes da troca de slice.
	for _, r := range "ghiÁ" {
		s.HandleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	if cap(s.runes) > prevCap {
		for i, r := range prevBacking {
			if r != 0 {
				t.Fatalf("expected old backing rune[%d] zeroed on growth, got %q", i, r)
			}
		}
	}

	gotBytes := s.BytesAndZero()
	if string(gotBytes) != "0123456789abcdefghiÁ" {
		t.Fatalf("BytesAndZero() = %q, want UTF-8 passphrase", string(gotBytes))
	}
	if s.Len() != 0 {
		t.Fatalf("expected secretInput empty after BytesAndZero, got len=%d", s.Len())
	}

	// Verifica que Tab enquanto digita senha no cofre trancado zera o buffer imediatamente.
	vault := newMockVault(contracts.VaultLocked)
	mod := New(Config{Styles: newTestStyles(t, false), Vault: vault, Health: newMockHealthStore()})
	mod.nowFn = fixedNow
	mod.tickInterval = time.Millisecond
	runCmd(t, mod, mod.Init())

	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyEnter})
	typeRunes(t, mod, "abc123")
	if mod.passwordInput.Len() != 6 {
		t.Fatalf("expected 6 runes in passwordInput before Tab")
	}
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyTab})
	if mod.passwordInput.Len() != 0 || mod.passwordFocused {
		t.Fatalf("expected Tab to zero passwordInput and release focus")
	}
}

// TestSaveSessionFailurePreservesEditorAndUnlockRollback valida que erro em SaveSession
// preserva o texto no editor Zen e que erro em ListPatients reverte Unlock com Lock() (RF-PSI-02, RF-PSI-04).
func TestSaveSessionFailurePreservesEditorAndUnlockRollback(t *testing.T) {
	base := newMockVault(contracts.VaultUnlocked)
	iv := &interceptVault{mockVault: base}
	mod := New(Config{
		Styles: newTestStyles(t, false),
		Bus:    newTestBus(),
		Vault:  iv,
		Health: newMockHealthStore(),
	})
	mod.nowFn = fixedNow
	mod.tickInterval = time.Millisecond
	runCmd(t, mod, mod.Init())

	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'e'}})
	typeRunes(t, mod, " trecho importante")
	iv.saveSessErr = errors.New("disco protegido")

	_, saveCmd := mod.Update(tea.KeyMsg{Type: tea.KeyCtrlS})
	runCmd(t, mod, saveCmd)

	if mod.mode != clinicalModeEditEvolution {
		t.Fatalf("expected editor to stay open on SaveSession error, got mode=%v", mod.mode)
	}
	if !strings.Contains(mod.evolutionEditor.Value(), "trecho importante") {
		t.Fatalf("expected editor content preserved after SaveSession failure, got %q", mod.evolutionEditor.Value())
	}
	if mod.savingSession || mod.clinicalErrMsg == "" {
		t.Fatalf("expected savingSession=false and clinicalErrMsg populated, got saving=%v err=%q",
			mod.savingSession, mod.clinicalErrMsg)
	}
	if !strings.Contains(ui.StripANSI(mod.View(100, 30)), "disco protegido") {
		t.Fatalf("expected clinical error rendered inside evolution card:\n%s", ui.StripANSI(mod.View(100, 30)))
	}

	// Testa rollback de unlockVaultCmd quando Unlock funciona mas ListPatients falha.
	baseLocked := newMockVault(contracts.VaultLocked)
	ivLocked := &interceptVault{
		mockVault:  baseLocked,
		listPatErr: errors.New("db corrompido"),
	}
	modLocked := New(Config{
		Styles: newTestStyles(t, false),
		Bus:    newTestBus(),
		Vault:  ivLocked,
		Health: newMockHealthStore(),
	})
	modLocked.nowFn = fixedNow
	modLocked.tickInterval = time.Millisecond
	runCmd(t, modLocked, modLocked.Init())

	sendKey(t, modLocked, tea.KeyMsg{Type: tea.KeyEnter})
	typeRunes(t, modLocked, "segredo123")
	_, unlockCmd := modLocked.Update(tea.KeyMsg{Type: tea.KeyEnter})
	runCmd(t, modLocked, unlockCmd)

	if ivLocked.Status() != contracts.VaultLocked || ivLocked.LockCount() != 1 {
		t.Fatalf("expected Lock() rollback on ListPatients error, got status=%v lockCount=%d",
			ivLocked.Status(), ivLocked.LockCount())
	}
}

// TestNarrowNewPatientModalAndWrappedZenCursorScroll valida o modal NOVO PACIENTE
// em largura <44 e o tracking do cursor em linhas longas com RenderWithSentinel (RNF-02, RNF-04).
func TestNarrowNewPatientModalAndWrappedZenCursorScroll(t *testing.T) {
	vault := newMockVault(contracts.VaultUnlocked)
	mod := New(Config{
		Styles: newTestStyles(t, false),
		Bus:    newTestBus(),
		Vault:  vault,
		Health: newMockHealthStore(),
	})
	mod.nowFn = fixedNow
	mod.tickInterval = time.Millisecond
	runCmd(t, mod, mod.Init())

	// Abre modal de novo paciente em tela estreita (<44 colunas).
	mod.mu.Lock()
	mod.mode = clinicalModeNewPatient
	mod.patientCodeInput.SetValue("PCT-099")
	mod.mu.Unlock()

	viewNarrow := mod.View(38, 16)
	if err := ui.ValidateRNF02(viewNarrow); err != nil {
		t.Fatalf("narrow new-patient modal violated RNF-02: %v", err)
	}
	plainNarrow := ui.StripANSI(viewNarrow)
	if !strings.Contains(plainNarrow, "NOVO PACIENTE") || !strings.Contains(plainNarrow, "PCT-099") {
		t.Fatalf("expected NOVO PACIENTE modal visible at 38x16:\n%s", plainNarrow)
	}

	// RenderWithSentinel deve manter sentinela SGR visível e compatível com RNF-02 no editor Zen longo.
	mod.mu.Lock()
	mod.mode = clinicalModeEditEvolution
	mod.editingSessionID = 10
	mod.evolutionEditor.SetValue(strings.Repeat("palavra ", 28))
	mod.mu.Unlock()

	withSentinel := mod.evolutionEditor.RenderWithSentinel()
	if !strings.Contains(withSentinel, "\x1b[7m_\x1b[0m") {
		t.Fatalf("expected SGR sentinel in RenderWithSentinel()")
	}
	zenView := mod.View(80, 24)
	if err := ui.ValidateRNF02(zenView); err != nil {
		t.Fatalf("wrapped Zen editor violated RNF-02: %v", err)
	}
	if !strings.Contains(ui.StripANSI(zenView), "_") {
		t.Fatalf("expected cursor sentinel visible inside wrapped Zen viewport:\n%s", ui.StripANSI(zenView))
	}
}

// TestPersonalViewEvtLockDedupStaleSeqsAndPatientCreatedMode valida preservação de
// personalView no EvtVaultLocked, deduplicação em lockVaultNow, sequências obsoletas
// e preservação de clinicalModeEditEvolution ao receber patientCreatedMsg (RF-PSI-03, RF-PSI-04, RF-PSI-05).
func TestPersonalViewEvtLockDedupStaleSeqsAndPatientCreatedMode(t *testing.T) {
	bus := newTestBus()
	base := newMockVault(contracts.VaultUnlocked)
	iv := &interceptVault{mockVault: base, lockBus: bus}

	mod := New(Config{
		Styles: newTestStyles(t, false),
		Bus:    bus,
		Vault:  iv,
		Health: newMockHealthStore(),
	})
	mod.nowFn = fixedNow
	mod.tickInterval = time.Millisecond
	runCmd(t, mod, mod.Init())

	// Entra em Minha Saúde a partir do Estado B e recebe EvtVaultLocked externo.
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'h'}})
	if !mod.personalView || !mod.personalFromUnlocked {
		t.Fatalf("expected personalView opened from unlocked Estado B")
	}
	bus.Publish(contracts.DomainEvent{Topic: contracts.EvtVaultLocked, Source: contracts.ModHealthPsi})
	if !mod.personalView || mod.personalFromUnlocked || len(mod.patients) != 0 {
		t.Fatalf("expected personalView kept with personalFromUnlocked=false and clinical RAM wiped")
	}
	sendKey(t, mod, tea.KeyMsg{Type: tea.KeyEsc})

	// Novo módulo com vault cujo Lock() já publica EvtVaultLocked -> lockVaultNow() não deve duplicar evento.
	bus2 := newTestBus()
	base2 := newMockVault(contracts.VaultUnlocked)
	iv2 := &interceptVault{mockVault: base2, lockBus: bus2}
	mod2 := New(Config{
		Styles: newTestStyles(t, false),
		Bus:    bus2,
		Vault:  iv2,
		Health: newMockHealthStore(),
	})
	mod2.nowFn = fixedNow
	mod2.tickInterval = time.Millisecond
	runCmd(t, mod2, mod2.Init())

	sendKey(t, mod2, tea.KeyMsg{Type: tea.KeyCtrlL})
	if got := len(bus2.Events()); got != 1 {
		t.Fatalf("expected exactly 1 EvtVaultLocked event on Ctrl+L, got %d", got)
	}

	// Novo módulo destrancado para testar sequências obsoletas e patientCreatedMsg durante edição Zen.
	mod3 := New(Config{
		Styles: newTestStyles(t, false),
		Bus:    newTestBus(),
		Vault:  newMockVault(contracts.VaultUnlocked),
		Health: newMockHealthStore(),
	})
	mod3.nowFn = fixedNow
	mod3.tickInterval = time.Millisecond
	runCmd(t, mod3, mod3.Init())

	// Mensagens com sessionsReqSeq / healthReqSeq obsoletas devem ser descartadas.
	mod3.mu.Lock()
	mod3.sessionsReqSeq = 5
	mod3.healthReqSeq = 4
	mod3.mu.Unlock()

	_, _ = mod3.Update(sessionsLoadedMsg{
		seq:       4,
		patientID: 1,
		sessions:  []contracts.ClinicalSession{{ID: 999, EncryptedEvolutionMD: "obsoleto"}},
	})
	_, _ = mod3.Update(healthLoadedMsg{
		seq:    3,
		recent: []contracts.HealthPersonalLog{{ID: 888, Date: "1999-01-01"}},
	})
	for _, s := range mod3.sessions {
		if s.ID == 999 {
			t.Fatalf("stale sessionsLoadedMsg should have been ignored")
		}
	}
	for _, h := range mod3.recentHealthLogs {
		if h.ID == 888 {
			t.Fatalf("stale healthLoadedMsg should have been ignored")
		}
	}

	// patientCreatedMsg atrasado não pode sobrescrever clinicalModeEditEvolution ativo.
	mod3.mu.Lock()
	mod3.mode = clinicalModeEditEvolution
	mod3.evolutionEditor.SetValue("rascunho ativo")
	mod3.mu.Unlock()

	_, _ = mod3.Update(patientCreatedMsg{
		patient:  contracts.Patient{ID: 77, CodeAlias: "PCT-077", Status: "Ativo"},
		patients: []contracts.Patient{{ID: 77, CodeAlias: "PCT-077", Status: "Ativo"}},
	})
	if mod3.mode != clinicalModeEditEvolution || mod3.evolutionEditor.Value() != "rascunho ativo" {
		t.Fatalf("patientCreatedMsg disrupted active clinicalModeEditEvolution: mode=%v val=%q",
			mod3.mode, mod3.evolutionEditor.Value())
	}
}
