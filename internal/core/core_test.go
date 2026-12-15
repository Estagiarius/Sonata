package core

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"tui-workspace/internal/contracts"
	"tui-workspace/internal/ui"
)

// --- Mocks e auxiliares de teste ---

// mockModule simula um contracts.WorkspaceModule completo implementando
// também SubTabsProvider, InputCaptureChecker e TunnelCapable para testar
// troca de abas, preservação de estado, redimensionamento e Modo Túnel.
type mockModule struct {
	id            contracts.ModuleID
	title         string
	token         string
	subTabs       string
	counter       int
	typed         string
	capturingText bool
	tunnelMode    bool
	focusCount    int
	blurCount     int
	lastWidth     int
	lastHeight    int
	hints         []contracts.KeyHint
}

// ID devolve o identificador simulado do módulo.
func (m *mockModule) ID() contracts.ModuleID { return m.id }

// Title devolve o título simulado do módulo.
func (m *mockModule) Title() string { return m.title }

// ContextColorToken devolve o token de cor semântica do módulo simulado.
func (m *mockModule) ContextColorToken() string { return m.token }

// Init não dispara comandos assíncronos no mock.
func (m *mockModule) Init() tea.Cmd { return nil }

// ContextualHints devolve os atalhos configurados para o rodapé dinâmico.
func (m *mockModule) ContextualHints() []contracts.KeyHint { return m.hints }

// SubTabsHeader devolve a barra de sub-abas simulada.
func (m *mockModule) SubTabsHeader() string { return m.subTabs }

// IsCapturingText informa se o mock simula um campo de texto em foco.
func (m *mockModule) IsCapturingText() bool { return m.capturingText }

// IsTunnelMode informa se o Modo Túnel está ativo neste mock.
func (m *mockModule) IsTunnelMode() bool { return m.tunnelMode }

// SetTunnelMode altera a flag de Modo Túnel do mock.
func (m *mockModule) SetTunnelMode(active bool) { m.tunnelMode = active }

// OnFocus contabiliza entradas de foco na aba do módulo.
func (m *mockModule) OnFocus() tea.Cmd {
	m.focusCount++
	return nil
}

// OnBlur contabiliza saídas de foco da aba do módulo.
func (m *mockModule) OnBlur() tea.Cmd {
	m.blurCount++
	return nil
}

// Update registra dimensões recebidas, incrementa counter com '+' e acumula
// caracteres digitados para verificar isolamento de entrada.
func (m *mockModule) Update(msg tea.Msg) (contracts.WorkspaceModule, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.lastWidth = msg.Width
		m.lastHeight = msg.Height
	case tea.KeyMsg:
		switch msg.String() {
		case "+":
			m.counter++
		default:
			if msg.Type == tea.KeyRunes && len(msg.Runes) > 0 {
				m.typed += string(msg.Runes)
			}
		}
	}
	return m, nil
}

// View renderiza um resumo textual do estado atual do mock dentro de width x height.
func (m *mockModule) View(width, height int) string {
	return fmt.Sprintf("MOD:%s counter=%d typed=%s size=%dx%d", m.id, m.counter, m.typed, width, height)
}

// RenderTunnelView renderiza a visão dedicada de Modo Túnel do mock.
func (m *mockModule) RenderTunnelView(width, height int) string {
	return fmt.Sprintf("TUNNEL:%s size=%dx%d", m.id, width, height)
}

// mockPlainModule implementa apenas WorkspaceModule (sem TunnelCapable nem
// interfaces opcionais) para testar o cartão de fallback do Modo Túnel em App.
type mockPlainModule struct {
	id    contracts.ModuleID
	title string
	state int
}

// ID devolve o identificador do módulo simples.
func (m *mockPlainModule) ID() contracts.ModuleID { return m.id }

// Title devolve o título do módulo simples.
func (m *mockPlainModule) Title() string { return m.title }

// ContextColorToken devolve o token padrão ctx_doc.
func (m *mockPlainModule) ContextColorToken() string { return "ctx_doc" }

// Init retorna nil para o módulo simples.
func (m *mockPlainModule) Init() tea.Cmd { return nil }

// OnFocus retorna nil para o módulo simples.
func (m *mockPlainModule) OnFocus() tea.Cmd { return nil }

// OnBlur retorna nil para o módulo simples.
func (m *mockPlainModule) OnBlur() tea.Cmd { return nil }

// ContextualHints retorna nil para validar o fallback de hints do App.
func (m *mockPlainModule) ContextualHints() []contracts.KeyHint { return nil }

// View renderiza o estado mínimo do módulo simples.
func (m *mockPlainModule) View(width, height int) string {
	return fmt.Sprintf("PLAIN:%s state=%d", m.id, m.state)
}

// Update incrementa state ao receber a tecla 'x'.
func (m *mockPlainModule) Update(msg tea.Msg) (contracts.WorkspaceModule, tea.Cmd) {
	if km, ok := msg.(tea.KeyMsg); ok && km.String() == "x" {
		m.state++
	}
	return m, nil
}

// mockTaskStore simula contracts.TaskStore em memória protegido por mutex para
// validar a persistência da Captura Rápida TDAH sem depender de SQLite.
type mockTaskStore struct {
	mu     sync.Mutex
	nextID int64
	tasks  []contracts.Task
}

// CreateTask armazena t atribuindo ID incremental.
func (s *mockTaskStore) CreateTask(t contracts.Task) (contracts.Task, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.nextID++
	t.ID = s.nextID
	s.tasks = append(s.tasks, t)
	return t, nil
}

// UpdateTask é um no-op no mock.
func (s *mockTaskStore) UpdateTask(t contracts.Task) error { return nil }

// GetTask devolve uma tarefa vazia no mock.
func (s *mockTaskStore) GetTask(id int64) (contracts.Task, error) { return contracts.Task{}, nil }

// ListTasks retorna todas as tarefas gravadas em memória.
func (s *mockTaskStore) ListTasks(filter contracts.TaskFilter) ([]contracts.Task, error) {
	return s.tasks, nil
}

// DeleteTask é um no-op no mock.
func (s *mockTaskStore) DeleteTask(id int64) error { return nil }

// IncrementPostpone é um no-op no mock.
func (s *mockTaskStore) IncrementPostpone(id int64) (contracts.Task, error) {
	return contracts.Task{}, nil
}

// ListSubtasks retorna nil no mock.
func (s *mockTaskStore) ListSubtasks(parentID int64) ([]contracts.Task, error) { return nil, nil }

// ListRoutines retorna nil no mock.
func (s *mockTaskStore) ListRoutines(today string) ([]contracts.RoutineItem, error) { return nil, nil }

// ToggleRoutine é um no-op no mock.
func (s *mockTaskStore) ToggleRoutine(id int64, today string) error { return nil }

// ResetRoutinesIfNewDay é um no-op no mock.
func (s *mockTaskStore) ResetRoutinesIfNewDay(today string) error { return nil }

// CreateRoutine retorna um item vazio no mock.
func (s *mockTaskStore) CreateRoutine(title string, today string) (contracts.RoutineItem, error) {
	return contracts.RoutineItem{}, nil
}

// mockCalendarStore simula contracts.CalendarStore em memória para verificar
// agendamentos automáticos gerados por @hoje na Captura Rápida.
type mockCalendarStore struct {
	mu     sync.Mutex
	nextID int64
	events []contracts.CalendarEvent
}

// CreateEvent registra ev em memória com ID incremental.
func (c *mockCalendarStore) CreateEvent(ev contracts.CalendarEvent) (contracts.CalendarEvent, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.nextID++
	ev.ID = c.nextID
	c.events = append(c.events, ev)
	return ev, nil
}

// UpdateEvent é um no-op no mock.
func (c *mockCalendarStore) UpdateEvent(ev contracts.CalendarEvent) error { return nil }

// DeleteEvent é um no-op no mock.
func (c *mockCalendarStore) DeleteEvent(id int64) error { return nil }

// ListEventsBetween retorna nil no mock.
func (c *mockCalendarStore) ListEventsBetween(start, end time.Time) ([]contracts.CalendarEvent, error) {
	return nil, nil
}

// FindByICSUID retorna nil no mock.
func (c *mockCalendarStore) FindByICSUID(uid string) (*contracts.CalendarEvent, error) {
	return nil, nil
}

// mockSearchRegistry simula contracts.SearchRegistry em memória para testar
// indexação e busca na Paleta de Comandos (Ctrl+K).
type mockSearchRegistry struct {
	mu    sync.Mutex
	items []contracts.SearchItem
}

// Upsert adiciona item ao índice em memória.
func (s *mockSearchRegistry) Upsert(item contracts.SearchItem) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.items = append(s.items, item)
	return nil
}

// Delete é um no-op no mock.
func (s *mockSearchRegistry) Delete(id string) error { return nil }

// Query filtra itens por correspondência case-insensitive em Title ou Snippet.
func (s *mockSearchRegistry) Query(text string, limit int) ([]contracts.SearchItem, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	q := strings.ToLower(strings.TrimSpace(text))
	var res []contracts.SearchItem
	for _, it := range s.items {
		if q == "" || strings.Contains(strings.ToLower(it.Title), q) || strings.Contains(strings.ToLower(it.Snippet), q) {
			res = append(res, it)
			if limit > 0 && len(res) >= limit {
				break
			}
		}
	}
	return res, nil
}

// mockVault simula contracts.ClinicalVault para testar o comando global de
// bloqueio manual pela Paleta e a renderização do status no cabeçalho.
type mockVault struct {
	mu     sync.Mutex
	status contracts.VaultStatus
	locked int
}

// Status devolve o estado atual simulado do cofre protegido por mutex.
func (v *mockVault) Status() contracts.VaultStatus {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.status
}

// MountPoint devolve o caminho padrão do cofre simulado.
func (v *mockVault) MountPoint() string { return "/mnt/cofre_clinico" }

// DeviceStatus devolve "MOUNTED" no mock.
func (v *mockVault) DeviceStatus() string { return "MOUNTED" }

// RemainingLockSeconds devolve 240s no mock.
func (v *mockVault) RemainingLockSeconds() int { return 240 }

// Unlock é um no-op no mock.
func (v *mockVault) Unlock(passphrase string) error { return nil }

// Lock muda o status para VaultLocked e contabiliza quantas vezes foi trancado.
func (v *mockVault) Lock() { v.mu.Lock(); v.status = contracts.VaultLocked; v.locked++; v.mu.Unlock() }

// TouchActivity é um no-op no mock.
func (v *mockVault) TouchActivity() {}

// ListPatients retorna nil no mock.
func (v *mockVault) ListPatients() ([]contracts.Patient, error) { return nil, nil }

// CreatePatient retorna um paciente vazio no mock.
func (v *mockVault) CreatePatient(codeAlias, status string) (contracts.Patient, error) {
	return contracts.Patient{}, nil
}

// ListSessions retorna nil no mock.
func (v *mockVault) ListSessions(patientID int64) ([]contracts.ClinicalSession, error) {
	return nil, nil
}

// SaveSession retorna uma sessão vazia no mock.
func (v *mockVault) SaveSession(s contracts.ClinicalSession) (contracts.ClinicalSession, error) {
	return contracts.ClinicalSession{}, nil
}

// mockAIService simula contracts.AIService para validar sondagens assíncronas
// de disponibilidade e modelo no Init/Update de App.
type mockAIService struct {
	available bool
	models    []string
	calls     int32
}

// IsAvailable incrementa o contador atômico de chamadas e retorna available.
func (a *mockAIService) IsAvailable(ctx context.Context) bool {
	atomic.AddInt32(&a.calls, 1)
	return a.available
}

// ListModels retorna os nomes de modelos simulados.
func (a *mockAIService) ListModels(ctx context.Context) ([]string, error) { return a.models, nil }

// Generate retorna string vazia no mock.
func (a *mockAIService) Generate(ctx context.Context, req contracts.AIRequest) (string, error) {
	return "", nil
}

// Embed retorna nil no mock.
func (a *mockAIService) Embed(ctx context.Context, caller contracts.ModuleID, text string) ([]float32, error) {
	return nil, nil
}

// newTestStyles carrega o tema padrão em diretório temporário para construir
// estilos determinísticos nos testes do pacote core.
func newTestStyles(t *testing.T) *ui.Styles {
	t.Helper()
	theme, err := ui.LoadTheme(t.TempDir())
	if err != nil {
		t.Fatalf("LoadTheme failed: %v", err)
	}
	return ui.NewStyles(theme)
}

// typeText envia cada rune de s como tea.KeyMsg para App.Update e combina os
// comandos resultantes em um tea.Batch.
func typeText(t *testing.T, app *App, s string) tea.Cmd {
	t.Helper()
	var cmds []tea.Cmd
	for _, r := range s {
		var msg tea.KeyMsg
		if r == ' ' {
			msg = tea.KeyMsg{Type: tea.KeySpace, Runes: []rune{' '}}
		} else {
			msg = tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}}
		}
		_, cmd := app.Update(msg)
		if cmd != nil {
			cmds = append(cmds, cmd)
		}
	}
	return tea.Batch(cmds...)
}

// --- Testes unitários do núcleo ---

// TestInMemoryBusConcurrentAndReentry valida a segurança concorrente do
// InMemoryBus sob o detector -race e comprova ausência de deadlock quando um
// handler publica ou assina novos tópicos de forma reentrante (RF-CORE-04, RNF-05).
func TestInMemoryBusConcurrentAndReentry(t *testing.T) {
	bus := NewEventBus()

	var (
		mu       sync.Mutex
		received []contracts.EventTopic
		chained  int32
	)

	bus.Subscribe(contracts.EvtQuickCaptureCreated, func(ev contracts.DomainEvent) {
		if ev.Timestamp.IsZero() {
			t.Errorf("expected Timestamp to be populated automatically")
		}
		mu.Lock()
		received = append(received, ev.Topic)
		mu.Unlock()

		// Republica dentro do próprio handler para confirmar ausência de deadlock sob RLock/Lock.
		bus.Publish(contracts.DomainEvent{
			Topic:  contracts.EvtTaskScheduled,
			Source: contracts.ModTDAH,
		})
		// Assina dinamicamente outro tópico dentro do handler em execução.
		bus.Subscribe(contracts.EvtEntityLinked, func(ev2 contracts.DomainEvent) {
			atomic.AddInt32(&chained, 1)
		})
	})

	bus.Subscribe(contracts.EvtTaskScheduled, func(ev contracts.DomainEvent) {
		mu.Lock()
		received = append(received, ev.Topic)
		mu.Unlock()
	})

	bus.Publish(contracts.DomainEvent{
		Topic:  contracts.EvtQuickCaptureCreated,
		Source: contracts.ModDashboard,
	})

	mu.Lock()
	if len(received) != 2 {
		t.Fatalf("expected 2 received events, got %d (%v)", len(received), received)
	}
	mu.Unlock()

	// Teste de estresse concorrente para validação com CGO_ENABLED=1 go test -race.
	var wg sync.WaitGroup
	for g := 0; g < 16; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 25; i++ {
				if i%5 == 0 {
					bus.Subscribe(contracts.EvtHealthEnergyLogged, func(ev contracts.DomainEvent) {})
				}
				bus.Publish(contracts.DomainEvent{
					Topic:   contracts.EvtHealthEnergyLogged,
					Source:  contracts.ModHealthPsi,
					Payload: id*100 + i,
				})
				bus.Publish(contracts.DomainEvent{
					Topic:  contracts.EvtEntityLinked,
					Source: contracts.ModDashboard,
				})
			}
		}(g)
	}
	wg.Wait()

	if atomic.LoadInt32(&chained) == 0 {
		t.Fatalf("expected chained subscriber on EvtEntityLinked to receive events")
	}
}

// TestRegistryAndAppPreserveModuleState comprova que alternar entre os 7
// módulos via Alt+1..7, F9/F10 (com wrap-around) e SwitchToID preserva o
// estado interno em memória e dispara OnBlur/OnFocus corretamente (RF-CORE-01, RNF-03).
func TestRegistryAndAppPreserveModuleState(t *testing.T) {
	mods := []*mockModule{
		{id: contracts.ModDashboard, title: "Inicio", token: "ctx_tdah"},
		{id: contracts.ModCalendar, title: "Calendario", token: "ctx_doc"},
		{id: contracts.ModFiles, title: "Arquivos", token: "ctx_files"},
		{id: contracts.ModHealthPsi, title: "Saude & PSI", token: "ctx_psi"},
		{id: contracts.ModTeaching, title: "Docencia", token: "ctx_doc"},
		{id: contracts.ModCoding, title: "Programacao", token: "ctx_dev"},
		{id: contracts.ModTDAH, title: "TDAH", token: "ctx_tdah"},
	}

	ifaces := make([]contracts.WorkspaceModule, len(mods))
	for i, m := range mods {
		ifaces[i] = m
	}

	reg := NewRegistry(ifaces...)
	if reg.Count() != 7 {
		t.Fatalf("expected 7 modules, got %d", reg.Count())
	}
	if reg.ActiveIndex() != 0 || reg.Active().ID() != contracts.ModDashboard {
		t.Fatalf("expected active index 0 (dashboard), got %d", reg.ActiveIndex())
	}

	app := NewApp(AppConfig{
		Styles:        newTestStyles(t),
		Bus:           NewEventBus(),
		Registry:      reg,
		InitialWidth:  100,
		InitialHeight: 30,
	})

	// Altera estado interno no Dashboard (aba 1).
	app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'+'}})
	app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'+'}})
	if mods[0].counter != 2 {
		t.Fatalf("expected dashboard counter 2, got %d", mods[0].counter)
	}

	// Alterna para Docência via Alt+5 (índice 4).
	app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'5'}, Alt: true})
	if reg.ActiveIndex() != 4 || reg.Active().ID() != contracts.ModTeaching {
		t.Fatalf("expected active module teaching (idx 4), got idx=%d id=%v", reg.ActiveIndex(), reg.Active().ID())
	}
	if mods[0].blurCount != 1 || mods[4].focusCount != 1 {
		t.Fatalf("expected OnBlur on mod0 (%d) and OnFocus on mod4 (%d)", mods[0].blurCount, mods[4].focusCount)
	}

	// Altera estado interno em Docência.
	app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'+'}})
	if mods[4].counter != 1 {
		t.Fatalf("expected teaching counter 1, got %d", mods[4].counter)
	}

	// F10 avança para próxima aba (índice 5: coding) e F9 volta para Docência (índice 4).
	app.Update(tea.KeyMsg{Type: tea.KeyF10})
	if reg.ActiveIndex() != 5 {
		t.Fatalf("expected F10 to switch to index 5, got %d", reg.ActiveIndex())
	}
	app.Update(tea.KeyMsg{Type: tea.KeyF9})
	if reg.ActiveIndex() != 4 {
		t.Fatalf("expected F9 to switch back to index 4, got %d", reg.ActiveIndex())
	}

	// Alt+7 ativa TDAH (índice 6) e F10 faz wrap-around para o Dashboard (índice 0).
	app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'7'}, Alt: true})
	if reg.ActiveIndex() != 6 || reg.Active().ID() != contracts.ModTDAH {
		t.Fatalf("expected Alt+7 to activate TDAH (idx 6), got %d", reg.ActiveIndex())
	}
	app.Update(tea.KeyMsg{Type: tea.KeyF10})
	if reg.ActiveIndex() != 0 {
		t.Fatalf("expected F10 wrap-around to idx 0, got %d", reg.ActiveIndex())
	}
	if mods[0].counter != 2 || mods[4].counter != 1 {
		t.Fatalf("module state was lost on tab switching: mod0=%d mod4=%d", mods[0].counter, mods[4].counter)
	}

	// Verifica navegação direta por ModuleID via SwitchToID.
	if _, _, changed := reg.SwitchToID(contracts.ModCoding); !changed || reg.Active().ID() != contracts.ModCoding {
		t.Fatalf("expected SwitchToID(ModCoding) to change active module")
	}
}

// TestParseQuickCapture verifica a extração de contextos (#dev, #psi, #doc, #arq,
// padrão #tdah), marcador @hoje/@today, múltiplas tags e preservação de tokens
// numéricos como "#14" no título (RF-TDAH-01).
func TestParseQuickCapture(t *testing.T) {
	now := time.Date(2026, 12, 14, 15, 0, 0, 0, time.UTC)

	tests := []struct {
		name     string
		input    string
		wantTit  string
		wantCtx  string
		wantDay  bool
		wantTags []string
	}{
		{
			name:     "dev and today",
			input:    "Refatorar parser PR #14 #dev @hoje",
			wantTit:  "Refatorar parser PR #14",
			wantCtx:  contracts.CtxDEV,
			wantDay:  true,
			wantTags: []string{"dev"},
		},
		{
			name:     "psi context",
			input:    "Agendar supervisao clinica #psi",
			wantTit:  "Agendar supervisao clinica",
			wantCtx:  contracts.CtxPSI,
			wantDay:  false,
			wantTags: []string{"psi"},
		},
		{
			name:     "doc with multiple tags",
			input:    "Corrigir prova Turma B #doc #algoritmos #urgente @HOJE",
			wantTit:  "Corrigir prova Turma B",
			wantCtx:  contracts.CtxDOC,
			wantDay:  true,
			wantTags: []string{"doc", "algoritmos", "urgente"},
		},
		{
			name:     "arq context",
			input:    "Organizar pdfs #arq",
			wantTit:  "Organizar pdfs",
			wantCtx:  "ARQ",
			wantDay:  false,
			wantTags: []string{"arq"},
		},
		{
			name:     "default tdah context",
			input:    "Comprar filtro de cafe",
			wantTit:  "Comprar filtro de cafe",
			wantCtx:  contracts.CtxTDAH,
			wantDay:  false,
			wantTags: nil,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tit, ctx, today, tags := ParseQuickCapture(tc.input, now)
			if tit != tc.wantTit || ctx != tc.wantCtx || today != tc.wantDay {
				t.Fatalf("got (%q, %q, %v), want (%q, %q, %v)", tit, ctx, today, tc.wantTit, tc.wantCtx, tc.wantDay)
			}
			if len(tags) != len(tc.wantTags) {
				t.Fatalf("tags len got %v, want %v", tags, tc.wantTags)
			}
			for i := range tags {
				if tags[i] != tc.wantTags[i] {
					t.Fatalf("tag[%d] = %q, want %q", i, tags[i], tc.wantTags[i])
				}
			}
		})
	}
}

// TestQuickCaptureFlow valida o fluxo completo de Captura Rápida TDAH via
// Ctrl+Space: abertura sobre módulo ativo, conformidade RNF-02, não interferência
// de '?', retorno imediato de foco no Enter, gravação em TaskStore/CalendarStore/
// SearchRegistry, publicação no EventBus e cancelamento limpo via Esc (RF-TDAH-01, RF-CORE-04).
func TestQuickCaptureFlow(t *testing.T) {
	bus := NewEventBus()
	tasks := &mockTaskStore{}
	cal := &mockCalendarStore{}
	search := &mockSearchRegistry{}
	docMod := &mockModule{id: contracts.ModTeaching, title: "Docencia", token: "ctx_doc"}

	var capturedEvts []contracts.DomainEvent
	var schedEvts []contracts.DomainEvent
	var mu sync.Mutex
	bus.Subscribe(contracts.EvtQuickCaptureCreated, func(ev contracts.DomainEvent) {
		mu.Lock()
		capturedEvts = append(capturedEvts, ev)
		mu.Unlock()
	})
	bus.Subscribe(contracts.EvtTaskScheduled, func(ev contracts.DomainEvent) {
		mu.Lock()
		schedEvts = append(schedEvts, ev)
		mu.Unlock()
	})

	app := NewApp(AppConfig{
		Styles:        newTestStyles(t),
		Bus:           bus,
		Registry:      NewRegistry(docMod),
		Tasks:         tasks,
		Calendar:      cal,
		Search:        search,
		InitialWidth:  100,
		InitialHeight: 30,
	})

	// Simula estado alterado no módulo ativo antes de abrir a Captura Rápida.
	app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'+'}})
	if docMod.counter != 1 {
		t.Fatalf("expected docMod counter=1, got %d", docMod.counter)
	}

	// Abre a Captura Rápida usando Ctrl+Space (ctrl+@).
	app.Update(tea.KeyMsg{Type: tea.KeyCtrlAt})
	if app.modal != modalQuickCapture {
		t.Fatalf("expected modalQuickCapture, got %v", app.modal)
	}

	// Valida que a renderização do modal obedece estritamente ao RNF-02.
	modalView := app.View()
	if err := ui.ValidateRNF02(modalView); err != nil {
		t.Fatalf("QuickCapture modal RNF-02 error: %v", err)
	}

	// Digita tarefa contendo '?' (não deve abrir modal de Ajuda) e espaços.
	typeText(t, app, "Revisar questao? #dev @hoje")

	// Confirma com Enter: o modal fecha imediatamente devolvendo o foco a docMod.
	_, cmd := app.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if app.modal != modalNone {
		t.Fatalf("expected modal to close immediately on Enter, got %v", app.modal)
	}
	if cmd == nil {
		t.Fatalf("expected async tea.Cmd from Quick Capture Enter")
	}

	// Executa o comando assíncrono e devolve a mensagem ao ciclo do App.
	msg := cmd()
	app.Update(msg)

	if len(tasks.tasks) != 1 {
		t.Fatalf("expected 1 created task, got %d", len(tasks.tasks))
	}
	if tasks.tasks[0].Title != "Revisar questao?" || tasks.tasks[0].Context != contracts.CtxDEV || tasks.tasks[0].Status != contracts.TaskStatusInbox {
		t.Fatalf("unexpected created task: %+v", tasks.tasks[0])
	}
	if len(cal.events) != 1 || cal.events[0].Title != "Revisar questao?" {
		t.Fatalf("expected 1 scheduled calendar event for @hoje, got %+v", cal.events)
	}
	if len(search.items) != 1 || search.items[0].Title != "Revisar questao?" {
		t.Fatalf("expected 1 indexed SearchItem, got %+v", search.items)
	}
	mu.Lock()
	if len(capturedEvts) != 1 || len(schedEvts) != 1 {
		mu.Unlock()
		t.Fatalf("expected 1 EvtQuickCaptureCreated and 1 EvtTaskScheduled, got %d and %d", len(capturedEvts), len(schedEvts))
	}
	mu.Unlock()

	// Confirma preservação de estado e foco imediato no módulo anterior.
	app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'+'}})
	if docMod.counter != 2 || docMod.typed != "" {
		t.Fatalf("expected docMod counter=2 and no leaked text, got counter=%d typed=%q", docMod.counter, docMod.typed)
	}

	// Testa cancelamento com Esc sem criar tarefa nem vazar entrada.
	app.Update(tea.KeyMsg{Type: tea.KeyCtrlAt})
	typeText(t, app, "Descartar isso")
	_, escCmd := app.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if app.modal != modalNone || escCmd != nil {
		t.Fatalf("expected Esc to close modal cleanly without cmd")
	}
	if len(tasks.tasks) != 1 {
		t.Fatalf("expected Esc not to create task, got %d", len(tasks.tasks))
	}
}

// TestCommandPaletteAndGlobalSearch valida a Paleta de Comandos (Ctrl+K):
// filtragem em tempo real, consulta ao SearchRegistry com salto para o módulo
// dono do item e execução do comando global de trancar o Cofre Clínico
// (RF-CORE-02, RF-PSI-03).
func TestCommandPaletteAndGlobalSearch(t *testing.T) {
	dash := &mockModule{id: contracts.ModDashboard, title: "Inicio", token: "ctx_tdah"}
	coding := &mockModule{id: contracts.ModCoding, title: "Programacao", token: "ctx_dev"}
	search := &mockSearchRegistry{
		items: []contracts.SearchItem{
			{ID: "snip:1", Module: contracts.ModCoding, EntityType: "snippet", Title: "SQLite WAL Mode", Snippet: "PRAGMA journal_mode=WAL"},
		},
	}
	vault := &mockVault{status: contracts.VaultUnlocked}
	reg := NewRegistry(dash, coding)

	app := NewApp(AppConfig{
		Styles:        newTestStyles(t),
		Bus:           NewEventBus(),
		Registry:      reg,
		Search:        search,
		Vault:         vault,
		InitialWidth:  100,
		InitialHeight: 30,
	})

	// Abre a Paleta com Ctrl+K.
	_, initSearchCmd := app.Update(tea.KeyMsg{Type: tea.KeyCtrlK})
	if app.modal != modalPalette {
		t.Fatalf("expected modalPalette, got %v", app.modal)
	}
	if initSearchCmd != nil {
		app.Update(initSearchCmd())
	}

	if err := ui.ValidateRNF02(app.View()); err != nil {
		t.Fatalf("Palette modal RNF-02 error: %v", err)
	}

	// Digita termo de busca correspondente ao snippet indexado no SearchRegistry.
	cmd := typeText(t, app, "WAL")
	if cmd != nil {
		// Executa os comandos assíncronos em lote da busca incremental.
		msg := cmd()
		if batch, ok := msg.(tea.BatchMsg); ok {
			for _, sub := range batch {
				if sub != nil {
					app.Update(sub())
				}
			}
		} else {
			app.Update(msg)
		}
	}

	entries := app.paletteEntries()
	if len(entries) == 0 || entries[0].kind != paletteKindSearch {
		t.Fatalf("expected search result for WAL, got %+v", entries)
	}

	// Enter fecha a paleta e navega automaticamente para ModCoding.
	app.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if app.modal != modalNone {
		t.Fatalf("expected palette to close on Enter")
	}
	if reg.Active().ID() != contracts.ModCoding {
		t.Fatalf("expected navigation to ModCoding, got %v", reg.Active().ID())
	}

	// Valida também a execução do comando global "Trancar Cofre Clinico" via Paleta.
	app.Update(tea.KeyMsg{Type: tea.KeyCtrlK})
	typeText(t, app, "Trancar Cofre")
	app.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if vault.Status() != contracts.VaultLocked {
		t.Fatalf("expected Trancar Cofre Clinico command to lock vault")
	}
}

// TestHelpModalAndInputCaptureChecker garante que '?' só abre a Ajuda Global
// quando o módulo ativo não está capturando texto (InputCaptureChecker) e que o
// modal resultante respeita RNF-02 (RNF-02, RNF-03).
func TestHelpModalAndInputCaptureChecker(t *testing.T) {
	mod := &mockModule{id: contracts.ModTeaching, title: "Docencia", token: "ctx_doc", capturingText: true}
	app := NewApp(AppConfig{
		Styles:        newTestStyles(t),
		Registry:      NewRegistry(mod),
		InitialWidth:  100,
		InitialHeight: 30,
	})

	// Enquanto IsCapturingText() == true, '?' deve ser repassado ao módulo, sem abrir Ajuda.
	app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'?'}})
	if app.modal != modalNone {
		t.Fatalf("expected Help modal NOT to open when active module captures text")
	}
	if mod.typed != "?" {
		t.Fatalf("expected '?' to be forwarded to module, got typed=%q", mod.typed)
	}

	// Com IsCapturingText() == false, '?' abre o modal de Ajuda Global.
	mod.capturingText = false
	app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'?'}})
	if app.modal != modalHelp {
		t.Fatalf("expected modalHelp to open on '?'")
	}
	if err := ui.ValidateRNF02(app.View()); err != nil {
		t.Fatalf("Help modal RNF-02 error: %v", err)
	}

	// Esc fecha o modal de Ajuda.
	app.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if app.modal != modalNone {
		t.Fatalf("expected modalHelp to close on Esc")
	}
}

// TestTunnelModeAndBusNavigationAndSizing verifica propagação de WindowSizeMsg
// (RNF-04), contagem exata de linhas, atualização do Pomodoro via EventBus,
// navegação via EvtNavigateModule, delegação do Modo Túnel (F11/Ctrl+F) para
// TunnelCapable e renderização de fallback (RF-TDAH-04, RF-TDAH-05, RF-CORE-04).
func TestTunnelModeAndBusNavigationAndSizing(t *testing.T) {
	bus := NewEventBus()
	dash := &mockPlainModule{id: contracts.ModDashboard, title: "Inicio"}
	tdah := &mockModule{id: contracts.ModTDAH, title: "TDAH", token: "ctx_tdah"}
	ai := &mockAIService{available: true, models: []string{"llama3:8b"}}
	reg := NewRegistry(dash, tdah)

	app := NewApp(AppConfig{
		Styles:        newTestStyles(t),
		Bus:           bus,
		Registry:      reg,
		AI:            ai,
		InitialWidth:  80,
		InitialHeight: 24,
	})

	// Verifica cálculo de altura interna (height - 2) repassado aos módulos.
	app.Update(tea.WindowSizeMsg{Width: 90, Height: 28})
	if tdah.lastWidth != 90 || tdah.lastHeight != 26 {
		t.Fatalf("expected inner size 90x26 propagated to modules, got %dx%d", tdah.lastWidth, tdah.lastHeight)
	}

	// Garante que View() gera exatamente a quantidade de linhas do terminal.
	view := app.View()
	if err := ui.ValidateRNF02(view); err != nil {
		t.Fatalf("normal View RNF-02 error: %v", err)
	}
	lines := strings.Split(view, "\n")
	if len(lines) != 28 {
		t.Fatalf("expected exact 28 lines in View(), got %d", len(lines))
	}

	// Publica EvtPomodoroUpdated e EvtNavigateModule no barramento.
	bus.Publish(contracts.DomainEvent{
		Topic:  contracts.EvtPomodoroUpdated,
		Source: contracts.ModTDAH,
		Payload: contracts.PomodoroStatusPayload{
			Running:       true,
			ActiveTitle:   "Escrever testes",
			RemainingSecs: 900,
			TotalSecs:     1500,
			Phase:         "FOCUS",
		},
	})
	bus.Publish(contracts.DomainEvent{
		Topic:  contracts.EvtNavigateModule,
		Source: contracts.ModDashboard,
		Payload: contracts.NavigateModulePayload{
			Target: contracts.ModTDAH,
		},
	})

	// O próximo Update drena a fila de navegação e exibe o timer no cabeçalho.
	app.Update(coreTickMsg(time.Now()))
	if reg.Active().ID() != contracts.ModTDAH {
		t.Fatalf("expected EvtNavigateModule to switch active module to ModTDAH, got %v", reg.Active().ID())
	}
	headerView := ui.StripANSI(app.View())
	if !strings.Contains(headerView, "FOCUS 15:00") {
		t.Fatalf("expected header to contain pomodoro timer 'FOCUS 15:00', got:\n%s", headerView)
	}

	// F11 ativa o Modo Túnel delegando à visão TunnelCapable sem Header/Footer.
	app.Update(tea.KeyMsg{Type: tea.KeyF11})
	if !app.IsTunnelMode() || !tdah.IsTunnelMode() {
		t.Fatalf("expected Tunnel Mode active on App and ModTDAH")
	}
	tunnelView := ui.StripANSI(app.View())
	if err := ui.ValidateRNF02(app.View()); err != nil {
		t.Fatalf("Tunnel View RNF-02 error: %v", err)
	}
	if strings.Contains(tunnelView, "WORKSPACE //") {
		t.Fatalf("expected Tunnel Mode view NOT to render Header, got:\n%s", tunnelView)
	}
	if !strings.Contains(tunnelView, "TUNNEL:tdah size=90x28") {
		t.Fatalf("expected RenderTunnelView(90, 28), got:\n%s", tunnelView)
	}

	// Ctrl+F alterna de volta para o modo normal.
	app.Update(tea.KeyMsg{Type: tea.KeyCtrlF})
	if app.IsTunnelMode() || tdah.IsTunnelMode() {
		t.Fatalf("expected Ctrl+F to exit Tunnel Mode")
	}

	// Valida o fallback do Modo Túnel quando nenhum módulo implementa TunnelCapable.
	plainOnlyApp := NewApp(AppConfig{
		Styles:        newTestStyles(t),
		Registry:      NewRegistry(&mockPlainModule{id: contracts.ModDashboard, title: "Inicio"}),
		InitialWidth:  80,
		InitialHeight: 24,
	})
	plainOnlyApp.Update(tea.KeyMsg{Type: tea.KeyF11})
	fallbackTunnel := plainOnlyApp.View()
	if err := ui.ValidateRNF02(fallbackTunnel); err != nil {
		t.Fatalf("Fallback Tunnel RNF-02 error: %v", err)
	}
	if !strings.Contains(ui.StripANSI(fallbackTunnel), "MODO TUNEL") {
		t.Fatalf("expected fallback tunnel screen, got:\n%s", ui.StripANSI(fallbackTunnel))
	}
}

// TestKeymapClassifications valida a classificação de todos os atalhos globais
// (Alt+1..7, rejeição de Alt+8, F9/F10, variações de Ctrl+Space, Ctrl+K,
// F11/Ctrl+F, '?', Ctrl+C e Ctrl+Q) em keymap.go (RF-CORE-01, RNF-01, RNF-03).
func TestKeymapClassifications(t *testing.T) {
	for i := 0; i < 7; i++ {
		msg := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{rune('1' + i)}, Alt: true}
		act, idx := ClassifyGlobalKey(msg)
		if act != ActionSwitchTab || idx != i {
			t.Fatalf("Alt+%d expected ActionSwitchTab(%d), got (%v, %d)", i+1, i, act, idx)
		}
	}
	if _, ok := ParseAltTabIndex(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'8'}, Alt: true}); ok {
		t.Fatalf("Alt+8 must not match Alt+1..7")
	}

	if act, _ := ClassifyGlobalKey(tea.KeyMsg{Type: tea.KeyF9}); act != ActionPrevTab {
		t.Fatalf("F9 expected ActionPrevTab, got %v", act)
	}
	if act, _ := ClassifyGlobalKey(tea.KeyMsg{Type: tea.KeyF10}); act != ActionNextTab {
		t.Fatalf("F10 expected ActionNextTab, got %v", act)
	}
	if !IsQuickCaptureKey(tea.KeyMsg{Type: tea.KeyCtrlAt}) {
		t.Fatalf("ctrl+@ expected IsQuickCaptureKey")
	}
	if !IsQuickCaptureKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("ctrl+space")}) {
		t.Fatalf("ctrl+space expected IsQuickCaptureKey")
	}
	if !IsQuickCaptureKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("ctrl+ ")}) {
		t.Fatalf("ctrl+  expected IsQuickCaptureKey")
	}
	if act, _ := ClassifyGlobalKey(tea.KeyMsg{Type: tea.KeyCtrlK}); act != ActionPalette {
		t.Fatalf("Ctrl+K expected ActionPalette, got %v", act)
	}
	if act, _ := ClassifyGlobalKey(tea.KeyMsg{Type: tea.KeyF11}); act != ActionToggleTunnel {
		t.Fatalf("F11 expected ActionToggleTunnel, got %v", act)
	}
	if act, _ := ClassifyGlobalKey(tea.KeyMsg{Type: tea.KeyCtrlF}); act != ActionToggleTunnel {
		t.Fatalf("Ctrl+F expected ActionToggleTunnel, got %v", act)
	}
	if act, _ := ClassifyGlobalKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'?'}}); act != ActionHelp {
		t.Fatalf("'?' expected ActionHelp, got %v", act)
	}
	if act, _ := ClassifyGlobalKey(tea.KeyMsg{Type: tea.KeyCtrlC}); act != ActionQuit {
		t.Fatalf("Ctrl+C expected ActionQuit, got %v", act)
	}
	if act, _ := ClassifyGlobalKey(tea.KeyMsg{Type: tea.KeyCtrlQ}); act != ActionQuit {
		t.Fatalf("Ctrl+Q expected ActionQuit, got %v", act)
	}
}

// TestLineInputEditingAndRNF02LongOverflow valida as operações de edição do
// cursor em lineInput (Left, Ctrl+W, Home, Delete, End, Backspace) e a
// renderização truncada em RNF-02 quando o texto excede a largura visível.
func TestLineInputEditingAndRNF02LongOverflow(t *testing.T) {
	li := newLineInput("> ")
	li.Focus()
	for _, r := range "alpha beta gamma" {
		if r == ' ' {
			li.Update(tea.KeyMsg{Type: tea.KeySpace})
		} else {
			li.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
		}
	}
	if li.Value() != "alpha beta gamma" {
		t.Fatalf("unexpected value: %q", li.Value())
	}

	// Recua 5 posições (antes de 'gamma'), remove "beta " com Ctrl+W e testa Home/Delete/End/Backspace.
	for i := 0; i < 5; i++ {
		li.Update(tea.KeyMsg{Type: tea.KeyLeft})
	}
	li.Update(tea.KeyMsg{Type: tea.KeyCtrlW})
	if li.Value() != "alpha gamma" {
		t.Fatalf("expected 'alpha gamma' after Ctrl+W, got %q", li.Value())
	}
	li.Update(tea.KeyMsg{Type: tea.KeyHome})
	li.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'!'}})
	if li.Value() != "!alpha gamma" {
		t.Fatalf("expected '!alpha gamma', got %q", li.Value())
	}
	li.Update(tea.KeyMsg{Type: tea.KeyHome})
	li.Update(tea.KeyMsg{Type: tea.KeyDelete})
	if li.Value() != "alpha gamma" {
		t.Fatalf("expected 'alpha gamma' after Delete, got %q", li.Value())
	}
	li.Update(tea.KeyMsg{Type: tea.KeyEnd})
	li.Update(tea.KeyMsg{Type: tea.KeyBackspace})
	if li.Value() != "alpha gamm" {
		t.Fatalf("expected 'alpha gamm' after Backspace, got %q", li.Value())
	}

	styles := newTestStyles(t)
	rendered := li.View(styles, 10, "placeholder")
	if err := ui.ValidateRNF02(rendered); err != nil {
		t.Fatalf("lineInput RNF-02 error: %v", err)
	}
}

// TestNarrowLayoutInitAndQuit valida Init(), disparo inicial de OnFocus(),
// estabilidade visual em layouts estreitos (40x12 e 80x24) com RNF-02/RNF-04,
// renderização de atalhos do módulo no modal de Ajuda e encerramento por Ctrl+Q.
func TestNarrowLayoutInitAndQuit(t *testing.T) {
	mod := &mockModule{
		id:      contracts.ModDashboard,
		title:   "Inicio",
		token:   "ctx_tdah",
		subTabs: "[1]Geral [2]Hoje",
		hints:   []contracts.KeyHint{{Key: "Enter", Desc: "Abrir"}},
	}
	app := NewApp(AppConfig{
		Styles:   newTestStyles(t),
		Bus:      NewEventBus(),
		Registry: NewRegistry(mod),
		AI:       &mockAIService{available: true, models: []string{"llama3"}},
	})

	if initCmd := app.Init(); initCmd == nil {
		t.Fatalf("expected non-nil Init cmd")
	}
	if mod.focusCount != 1 {
		t.Fatalf("expected initial module OnFocus count=1, got %d", mod.focusCount)
	}

	for _, sz := range []struct{ w, h int }{{80, 24}, {40, 12}} {
		app.Update(tea.WindowSizeMsg{Width: sz.w, Height: sz.h})
		v := app.View()
		if err := ui.ValidateRNF02(v); err != nil {
			t.Fatalf("RNF-02 error at %dx%d: %v", sz.w, sz.h, err)
		}
		if got := len(strings.Split(v, "\n")); got != sz.h {
			t.Fatalf("at %dx%d expected %d lines, got %d", sz.w, sz.h, sz.h, got)
		}
	}

	// Abre modal de Ajuda com atalhos do módulo e valida RNF-02.
	app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'?'}})
	if err := ui.ValidateRNF02(app.View()); err != nil {
		t.Fatalf("Help modal with hints RNF-02 error: %v", err)
	}
	app.Update(tea.KeyMsg{Type: tea.KeyEsc})

	// Ctrl+Q deve emitir tea.QuitMsg.
	_, quitCmd := app.Update(tea.KeyMsg{Type: tea.KeyCtrlQ})
	if quitCmd == nil {
		t.Fatalf("expected non-nil quit cmd on Ctrl+Q")
	}
	if _, ok := quitCmd().(tea.QuitMsg); !ok {
		t.Fatalf("expected tea.QuitMsg on Ctrl+Q")
	}
}
