package calendar

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	tea "github.com/charmbracelet/bubbletea"

	"tui-workspace/internal/contracts"
	"tui-workspace/internal/ui"
)

// Garantias em tempo de compilação dos contratos implementados por Module.
var (
	_ contracts.WorkspaceModule     = (*Module)(nil)
	_ contracts.SubTabsProvider     = (*Module)(nil)
	_ contracts.InputCaptureChecker = (*Module)(nil)
)

// viewMode identifica o modo de visualização ativo da agenda (RF-CAL-01).
type viewMode int

// Modos de renderização alternáveis via teclas d, s/w e m (RF-CAL-01).
const (
	// modeDaily exibe a timeline diária com blocos horários e painel lateral de detalhes.
	modeDaily viewMode = iota
	// modeWeekly exibe a grade semanal em 7 colunas de segunda a domingo.
	modeWeekly
	// modeMonthly exibe a grade mensal compacta acompanhada dos eventos do dia selecionado.
	modeMonthly
)

// modalState identifica qual modal interativo está sobreposto à agenda.
type modalState int

// Modais suportados pelo módulo Calendário (RNF-03).
const (
	// modalNone indica ausência de modal ativo.
	modalNone modalState = iota
	// modalNewEvent exibe o formulário de criação de evento com contexto e duração (RF-CAL-02).
	modalNewEvent
	// modalImportICS solicita o caminho do arquivo .ics para importação RFC 5545 (RF-CAL-05).
	modalImportICS
)

// Índices dos campos navegáveis por Tab/Shift+Tab no formulário de novo evento.
const (
	// fieldTitle seleciona o campo de título do evento.
	fieldTitle = iota
	// fieldContext seleciona o seletor de contexto semântico (RF-CAL-02).
	fieldContext
	// fieldStart seleciona o horário inicial no formato HH:MM.
	fieldStart
	// fieldDuration seleciona a duração em minutos.
	fieldDuration
	// fieldCount representa o total de campos do formulário.
	fieldCount
)

// Config agrupa as dependências, diretório de exportação e limiares do módulo Calendário (RF-CAL-01 a RF-CAL-05).
type Config struct {
	// Styles define os estilos visuais e cores semânticas por contexto (RF-CAL-02).
	Styles *ui.Styles
	// Bus recebe eventos agendados por outros módulos e publica aulas concluídas (RF-CORE-04).
	Bus contracts.EventBus
	// Calendar persiste eventos e alterações de agenda (degrada para cache em memória se nil).
	Calendar contracts.CalendarStore
	// Links consulta vínculos cruzados entre eventos e outros domínios (RF-CORE-03).
	Links contracts.LinkGraph
	// ICSExportDir especifica o diretório padrão para exportar e importar arquivos .ics (RF-CAL-05).
	ICSExportDir string
	// DailyLimitHours define o limite diário de carga cognitiva em horas antes do alerta (padrão 8.0, RF-CAL-04).
	DailyLimitHours float64
	// TransitionMinutes define a duração padrão da margem de transição entre contextos (padrão 15, RF-CAL-03).
	TransitionMinutes int
}

// Module implementa o módulo Calendário (Alt+2) satisfazendo contracts.WorkspaceModule,
// contracts.SubTabsProvider e contracts.InputCaptureChecker. Gerencia eventos por
// tea.Cmd assíncronos (RNF-05), detecta transições e sobrecarga cognitiva (RF-CAL-03,
// RF-CAL-04) e comunica-se com outros módulos apenas via EventBus e LinkGraph.
type Module struct {
	styles            *ui.Styles
	bus               contracts.EventBus
	calendar          contracts.CalendarStore
	links             contracts.LinkGraph
	icsExportDir      string
	dailyLimitHours   float64
	transitionMinutes int
	nowFn             func() time.Time

	mode             viewMode
	modal            modalState
	selectedDate     time.Time
	events           []contracts.CalendarEvent
	dailyCursor      int
	dailyScroll      int
	dayEventCursor   int
	preferFirstEvent bool
	selectEventID    int64
	nextLocalID      int64
	loadSeq          uint64

	linksByEventID   map[int64][]contracts.SearchItem
	completedLessons map[int64]bool

	form        newEventForm
	importInput textInput
	importErr   string

	lastExportPath   string
	statusMsg        string
	errMsg           string
	transitionBanner string

	width  int
	height int

	reloadPending atomic.Bool
	busMu         sync.Mutex
	listenerArmed bool
	eventSignal   chan struct{}
	quitCh        chan struct{}
	quitOnce      sync.Once
}

// busWakeupMsg sinaliza ao loop TEA que eventos pendentes do EventBus foram recebidos em background (RF-CORE-04, RNF-05).
type busWakeupMsg struct{}

// newEventForm mantém o estado dos campos e erro de validação do modal de novo evento.
type newEventForm struct {
	field    int
	title    textInput
	ctxIdx   int
	start    textInput
	duration textInput
	errText  string
}

// eventsLoadedMsg entrega a lista mensal de eventos carregada assincronamente por loadEventsCmd (RNF-05).
type eventsLoadedMsg struct {
	seq    uint64
	events []contracts.CalendarEvent
	err    error
}

// eventCreatedMsg confirma a criação de um evento (persistido ou em memória) e informa se é transição (RF-CAL-03).
type eventCreatedMsg struct {
	event        contracts.CalendarEvent
	isTransition bool
	persisted    bool
}

// eventDeletedMsg confirma a remoção de um evento na store ou apenas em memória.
type eventDeletedMsg struct {
	id        int64
	persisted bool
}

// linksLoadedMsg entrega os vínculos cruzados consultados no LinkGraph para um evento (RF-CORE-03).
type linksLoadedMsg struct {
	eventID int64
	items   []contracts.SearchItem
	err     error
}

// icsExportedMsg confirma a gravação assíncrona do arquivo .ics no diretório configurado (RF-CAL-05).
type icsExportedMsg struct {
	path  string
	count int
}

// icsImportedMsg reporta a importação assíncrona de arquivo .ics com contagem de novos e atualizados (RF-CAL-05).
type icsImportedMsg struct {
	path     string
	events   []contracts.CalendarEvent
	imported int
	updated  int
}

// lessonCompletedMsg confirma que um evento [DOC] teve conclusão publicada em EvtLessonCompleted (RF-CORE-04).
type lessonCompletedMsg struct {
	eventID int64
	title   string
}

// calendarErrMsg encapsula falhas ocorridas em operações assíncronas de calendário ou .ics (RNF-06).
type calendarErrMsg struct {
	err error
}

// New constrói um Module de Calendário aplicando padrões seguros (teto de 8h, margem de 15m)
// e assinando contracts.EvtTaskScheduled para recarregar bloqueios vindos de outros módulos (RF-CORE-04).
func New(cfg Config) *Module {
	styles := cfg.Styles
	if styles == nil {
		styles = ui.NewStyles(nil)
	}
	exportDir := strings.TrimSpace(cfg.ICSExportDir)
	if exportDir == "" {
		exportDir = os.TempDir()
	}
	dailyLimit := cfg.DailyLimitHours
	if dailyLimit <= 0 {
		dailyLimit = 8.0
	}
	transMins := cfg.TransitionMinutes
	if transMins <= 0 {
		transMins = 15
	}

	m := &Module{
		styles:            styles,
		bus:               cfg.Bus,
		calendar:          cfg.Calendar,
		links:             cfg.Links,
		icsExportDir:      exportDir,
		dailyLimitHours:   dailyLimit,
		transitionMinutes: transMins,
		nowFn:             time.Now,
		mode:              modeDaily,
		selectedDate:      normalizeDate(time.Now()),
		preferFirstEvent:  true,
		linksByEventID:    make(map[int64][]contracts.SearchItem),
		completedLessons:  make(map[int64]bool),
		width:             100,
		height:            28,
		eventSignal:       make(chan struct{}, 1),
		quitCh:            make(chan struct{}),
	}

	if m.bus != nil {
		m.bus.Subscribe(contracts.EvtTaskScheduled, func(ev contracts.DomainEvent) {
			m.reloadPending.Store(true)
			m.signalBus()
		})
	}

	return m
}

// Close encerra de forma idempotente o listener assíncrono de eventos do barramento (RNF-05).
func (m *Module) Close() {
	if m == nil || m.quitCh == nil {
		return
	}
	m.quitOnce.Do(func() {
		close(m.quitCh)
	})
}

// signalBus desperta armBusListenerCmd sem bloquear o publicador do EventBus (RF-CORE-04).
func (m *Module) signalBus() {
	select {
	case m.eventSignal <- struct{}{}:
	default:
	}
}

// localLoc retorna o fuso horário ativo do módulo (nowFn().Location() ou time.Local).
func (m *Module) localLoc() *time.Location {
	if m != nil && m.nowFn != nil {
		if loc := m.nowFn().Location(); loc != nil {
			return loc
		}
	}
	return time.Local
}

// ID retorna o identificador único do módulo Calendário (contracts.ModCalendar).
func (m *Module) ID() contracts.ModuleID {
	return contracts.ModCalendar
}

// Title retorna o título do módulo exibido no cabeçalho global em ASCII (RNF-02).
func (m *Module) Title() string {
	return "CALENDARIO"
}

// ContextColorToken retorna o token de cor semântica do módulo ("ctx_doc").
func (m *Module) ContextColorToken() string {
	return "ctx_doc"
}

// SubTabsHeader retorna o indicador das visões Diário/Semanal/Mensal compatível com RNF-02 (RF-CAL-01).
func (m *Module) SubTabsHeader() string {
	switch m.mode {
	case modeWeekly:
		return "[d]Diario [s]Semanal* [m]Mensal"
	case modeMonthly:
		return "[d]Diario [s]Semanal [m]Mensal*"
	default:
		return "[d]Diario* [s]Semanal [m]Mensal"
	}
}

// IsCapturingText informa ao roteador global se há modal digitando texto para não interceptar atalhos simples (RNF-03).
func (m *Module) IsCapturingText() bool {
	return m.modal != modalNone
}

// Init inicia o módulo carregando assincronamente os eventos do período e armando o listener do EventBus (RNF-05).
func (m *Module) Init() tea.Cmd {
	cmds := []tea.Cmd{m.loadEventsCmd()}
	if busCmd := m.armBusListenerCmd(); busCmd != nil {
		cmds = append(cmds, busCmd)
	}
	if len(cmds) == 1 {
		return cmds[0]
	}
	return tea.Batch(cmds...)
}

// OnFocus limpa pendências de recarga e dispara atualização assíncrona ao entrar na aba (RF-CORE-01, RNF-05).
func (m *Module) OnFocus() tea.Cmd {
	m.reloadPending.Store(false)
	return m.loadEventsCmd()
}

// OnBlur preserva data selecionada, modo e cursores ao alternar de aba (RF-CORE-01).
func (m *Module) OnBlur() tea.Cmd {
	return nil
}

// ContextualHints retorna de 4 a 5 atalhos principais para o rodapé dinâmico conforme o modal ativo (RNF-02, RNF-03).
func (m *Module) ContextualHints() []contracts.KeyHint {
	switch m.modal {
	case modalNewEvent:
		return []contracts.KeyHint{
			{Key: "Tab", Desc: "Campo"},
			{Key: "Space", Desc: "Contexto"},
			{Key: "Enter", Desc: "Salvar"},
			{Key: "Esc", Desc: "Cancelar"},
		}
	case modalImportICS:
		return []contracts.KeyHint{
			{Key: "Enter", Desc: "Importar"},
			{Key: "Esc", Desc: "Cancelar"},
		}
	default:
		return []contracts.KeyHint{
			{Key: "h/j/k/l", Desc: "Nav"},
			{Key: "d/s/m", Desc: "Modo"},
			{Key: "n", Desc: "Novo"},
			{Key: "t", Desc: "Transicao"},
			{Key: "e/i/x", Desc: "ICS/Aula"},
		}
	}
}

// Update processa eventos TEA (SIGWINCH, DomainEvent, NavigateModulePayload, busWakeupMsg, respostas assíncronas e teclas),
// disparando novos tea.Cmd quando necessário sem bloquear a UI (RNF-04, RNF-05).
func (m *Module) Update(msg tea.Msg) (contracts.WorkspaceModule, tea.Cmd) {
	var cmds []tea.Cmd

	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		if msg.Width > 0 {
			m.width = msg.Width
		}
		if msg.Height > 0 {
			m.height = msg.Height
		}

	case busWakeupMsg:
		if busCmd := m.armBusListenerCmd(); busCmd != nil {
			cmds = append(cmds, busCmd)
		}

	case contracts.DomainEvent:
		if msg.Topic == contracts.EvtTaskScheduled {
			m.reloadPending.Store(false)
			cmds = append(cmds, m.loadEventsCmd())
		}

	case contracts.NavigateModulePayload:
		if msg.Target == contracts.ModCalendar && msg.SubAction == "select_event" && strings.TrimSpace(msg.EntityID) != "" {
			if targetID, err := strconv.ParseInt(strings.TrimSpace(msg.EntityID), 10, 64); err == nil && targetID > 0 {
				m.mode = modeDaily
				m.selectEventID = targetID
				m.preferFirstEvent = false
				matched := false
				for _, ev := range m.events {
					if ev.ID == targetID {
						m.selectedDate = normalizeDate(ev.StartTime.In(m.localLoc()))
						matched = true
						break
					}
				}
				if matched {
					m.syncSelectionAfterLoad(&cmds)
				} else {
					m.selectedDate = normalizeDate(m.nowTime())
					cmds = append(cmds, m.loadEventsCmd())
				}
			}
		}

	case eventsLoadedMsg:
		if msg.seq != 0 && msg.seq != m.loadSeq {
			break
		}
		if msg.err != nil {
			m.errMsg = msg.err.Error()
		} else {
			m.errMsg = ""
			m.events = normalizeEventsLocation(msg.events, m.localLoc())
			m.syncSelectionAfterLoad(&cmds)
		}

	case eventCreatedMsg:
		m.errMsg = ""
		ev := normalizeEventLocation(msg.event, m.localLoc())
		if !msg.persisted {
			m.events = append(m.events, ev)
		}
		m.selectEventID = ev.ID
		m.preferFirstEvent = false
		if !msg.isTransition {
			dayEvs := eventsForDay(m.selectedDate, m.events)
			if diff, otherCtx := detectAdjacentContextDiff(ev, dayEvs, m.transitionMinutes); diff {
				norm := normalizeContextCode(ev.Context, false)
				m.transitionBanner = fmt.Sprintf("Contexto %s/%s: use [t] para margem %dm", norm, otherCtx, m.transitionMinutes)
			} else {
				m.transitionBanner = ""
			}
			m.statusMsg = "Evento criado: " + sanitizeRNF02(ev.Title)
		}
		if msg.persisted {
			cmds = append(cmds, m.loadEventsCmd())
		} else {
			m.syncSelectionAfterLoad(&cmds)
		}

	case eventDeletedMsg:
		m.errMsg = ""
		if !msg.persisted {
			filtered := m.events[:0]
			for _, ev := range m.events {
				if ev.ID != msg.id {
					filtered = append(filtered, ev)
				}
			}
			m.events = filtered
		}
		m.statusMsg = "Evento removido"
		if msg.persisted {
			cmds = append(cmds, m.loadEventsCmd())
		} else {
			m.syncSelectionAfterLoad(&cmds)
		}

	case linksLoadedMsg:
		if msg.err == nil {
			m.linksByEventID[msg.eventID] = msg.items
		}

	case icsExportedMsg:
		m.errMsg = ""
		m.lastExportPath = msg.path
		m.statusMsg = fmt.Sprintf("Exportado (%d ev): %s", msg.count, msg.path)

	case icsImportedMsg:
		m.errMsg = ""
		importedCount := msg.imported
		updatedCount := msg.updated
		if m.calendar == nil && len(msg.events) > 0 {
			importedCount = 0
			updatedCount = 0
			loc := m.localLoc()
			for _, rawEv := range msg.events {
				ev := normalizeEventLocation(rawEv, loc)
				uid := strings.TrimSpace(ev.ICSUID)
				replaced := false
				if uid != "" {
					for i := range m.events {
						if strings.TrimSpace(m.events[i].ICSUID) == uid {
							ev.ID = m.events[i].ID
							if ev.LinkedTaskID == nil {
								ev.LinkedTaskID = m.events[i].LinkedTaskID
							}
							m.events[i] = ev
							updatedCount++
							replaced = true
							break
						}
					}
				}
				if !replaced {
					m.nextLocalID++
					ev.ID = m.nextLocalID
					m.events = append(m.events, ev)
					importedCount++
				}
			}
		}
		m.statusMsg = fmt.Sprintf("Importado .ics: %d novo(s), %d atualizados", importedCount, updatedCount)
		if m.calendar != nil {
			cmds = append(cmds, m.loadEventsCmd())
		} else {
			m.syncSelectionAfterLoad(&cmds)
		}

	case lessonCompletedMsg:
		m.errMsg = ""
		m.completedLessons[msg.eventID] = true
		m.statusMsg = "Aula ministrada: " + sanitizeRNF02(msg.title)

	case calendarErrMsg:
		if msg.err != nil {
			m.errMsg = msg.err.Error()
		}

	case tea.KeyMsg:
		if cmd := m.handleKey(msg); cmd != nil {
			cmds = append(cmds, cmd)
		}
	}

	if m.reloadPending.Swap(false) {
		cmds = append(cmds, m.loadEventsCmd())
	}

	if len(cmds) == 0 {
		return m, nil
	}
	if len(cmds) == 1 {
		return m, cmds[0]
	}
	return m, tea.Batch(cmds...)
}

// View implementa contracts.WorkspaceModule renderizando o modo selecionado e sobrepondo modais ativos (RF-CAL-01, RNF-02, RNF-04).
func (m *Module) View(width, height int) string {
	if width <= 0 || height <= 0 {
		return ""
	}
	base := m.renderBaseView(width, height)
	switch m.modal {
	case modalNewEvent:
		return m.renderNewEventModal(base, width, height)
	case modalImportICS:
		return m.renderImportICSModal(base, width, height)
	default:
		return base
	}
}

// handleKey direciona atalhos de teclado 100% sem mouse para modais, modos de exibição e ações (RNF-03).
func (m *Module) handleKey(msg tea.KeyMsg) tea.Cmd {
	switch m.modal {
	case modalNewEvent:
		return m.handleNewEventModalKey(msg)
	case modalImportICS:
		return m.handleImportModalKey(msg)
	}

	m.errMsg = ""

	switch msg.String() {
	case "d", "D":
		m.mode = modeDaily
		m.preferFirstEvent = true
		return m.loadEventsCmd()
	case "s", "S", "w", "W":
		m.mode = modeWeekly
		m.dayEventCursor = 0
		return m.loadEventsCmd()
	case "m", "M":
		m.mode = modeMonthly
		m.dayEventCursor = 0
		return m.loadEventsCmd()

	case "j", "down":
		return m.moveVertical(1)
	case "k", "up":
		return m.moveVertical(-1)
	case "h", "left":
		return m.moveDay(-1)
	case "l", "right":
		return m.moveDay(1)
	case "enter":
		if m.mode != modeDaily {
			m.mode = modeDaily
			m.preferFirstEvent = true
			return m.loadEventsCmd()
		}

	case "n":
		m.openNewEventModal()
		return nil

	case "t":
		return m.insertTransitionBuffer()

	case "e":
		eventsCopy := append([]contracts.CalendarEvent(nil), m.events...)
		return exportICSCmd(m.calendar, eventsCopy, m.icsExportDir, m.selectedDate)

	case "i":
		m.openImportICSModal()
		return nil

	case "x":
		return m.completeSelectedDOCLesson()

	case "delete":
		return m.deleteSelectedEvent()
	}

	return nil
}

// moveVertical move o cursor vertical na timeline diária, nos eventos do dia (semanal) ou entre semanas (mensal),
// carregando vínculos cruzados sob demanda via LinkGraph (RF-CORE-03, RNF-03, RNF-05).
func (m *Module) moveVertical(delta int) tea.Cmd {
	switch m.mode {
	case modeDaily:
		rows := buildDailyRows(m.selectedDate, m.events, m.transitionMinutes)
		if len(rows) == 0 {
			return nil
		}
		m.preferFirstEvent = false
		m.selectEventID = 0
		m.dailyCursor += delta
		if m.dailyCursor < 0 {
			m.dailyCursor = 0
		}
		if m.dailyCursor >= len(rows) {
			m.dailyCursor = len(rows) - 1
		}
		if !rows[m.dailyCursor].isSlot && m.links != nil {
			ev := rows[m.dailyCursor].event
			if _, ok := m.linksByEventID[ev.ID]; !ok {
				return loadLinksCmd(m.links, ev.ID)
			}
		}
		return nil

	case modeWeekly:
		evs := eventsForDay(m.selectedDate, m.events)
		if len(evs) == 0 {
			return nil
		}
		m.dayEventCursor += delta
		if m.dayEventCursor < 0 {
			m.dayEventCursor = 0
		}
		if m.dayEventCursor >= len(evs) {
			m.dayEventCursor = len(evs) - 1
		}
		return nil

	case modeMonthly:
		return m.moveDay(delta * 7)
	}
	return nil
}

// moveDay avança ou recua selectedDate em deltaDays e recarrega do banco ao mudar de mês/ano (RF-CAL-01, RNF-05).
func (m *Module) moveDay(deltaDays int) tea.Cmd {
	prevMonth := m.selectedDate.Month()
	prevYear := m.selectedDate.Year()
	m.selectedDate = m.selectedDate.AddDate(0, 0, deltaDays)
	m.dailyCursor = 0
	m.dailyScroll = 0
	m.dayEventCursor = 0
	m.selectEventID = 0
	m.preferFirstEvent = true
	m.transitionBanner = ""

	if m.selectedDate.Month() != prevMonth || m.selectedDate.Year() != prevYear {
		return m.loadEventsCmd()
	}
	var cmds []tea.Cmd
	m.syncSelectionAfterLoad(&cmds)
	if len(cmds) == 1 {
		return cmds[0]
	}
	if len(cmds) > 1 {
		return tea.Batch(cmds...)
	}
	return nil
}

// openNewEventModal inicializa o formulário de criação pré-preenchendo o horário local a partir do slot ou fim do evento selecionado.
func (m *Module) openNewEventModal() {
	m.modal = modalNewEvent
	m.form = newEventForm{
		field:    fieldTitle,
		ctxIdx:   0,
		start:    newTextInput("09:00"),
		duration: newTextInput("60"),
	}

	if m.mode == modeDaily {
		loc := m.localLoc()
		rows := buildDailyRows(m.selectedDate, m.events, m.transitionMinutes)
		idx := m.clampDailyCursor(rows)
		if idx >= 0 && idx < len(rows) {
			if rows[idx].isSlot {
				m.form.start.SetValue(rows[idx].startTime.In(loc).Format("15:04"))
			} else if !rows[idx].event.EndTime.IsZero() {
				m.form.start.SetValue(rows[idx].event.EndTime.In(loc).Format("15:04"))
			}
		}
	}
}

// handleNewEventModalKey gerencia navegação de campos, seleção de contexto e submissão do modal de novo evento (RNF-03).
func (m *Module) handleNewEventModalKey(msg tea.KeyMsg) tea.Cmd {
	switch msg.Type {
	case tea.KeyEsc:
		m.modal = modalNone
		m.form.errText = ""
		return nil

	case tea.KeyTab, tea.KeyDown:
		m.form.field = (m.form.field + 1) % fieldCount
		return nil

	case tea.KeyShiftTab, tea.KeyUp:
		m.form.field = (m.form.field - 1 + fieldCount) % fieldCount
		return nil

	case tea.KeyEnter:
		return m.submitNewEventForm()
	}

	switch m.form.field {
	case fieldTitle:
		m.form.title.Update(msg)
	case fieldContext:
		switch {
		case msg.Type == tea.KeyRight || msg.Type == tea.KeySpace || msg.String() == " " || msg.String() == "l":
			m.form.ctxIdx = (m.form.ctxIdx + 1) % len(validContexts)
		case msg.Type == tea.KeyLeft || msg.String() == "h":
			m.form.ctxIdx = (m.form.ctxIdx - 1 + len(validContexts)) % len(validContexts)
		}
	case fieldStart:
		m.form.start.Update(msg)
	case fieldDuration:
		m.form.duration.Update(msg)
	}
	return nil
}

// submitNewEventForm valida título, horário HH:MM e duração positiva, fechando o modal e disparando createEventCmd (RNF-05).
func (m *Module) submitNewEventForm() tea.Cmd {
	title := strings.TrimSpace(m.form.title.Value())
	if title == "" {
		m.form.errText = "Titulo obrigatorio"
		m.form.field = fieldTitle
		return nil
	}

	hh, mm, err := parseHHMM(m.form.start.Value())
	if err != nil {
		m.form.errText = "Hora invalida (use HH:MM)"
		m.form.field = fieldStart
		return nil
	}

	durStr := strings.TrimSpace(m.form.duration.Value())
	durMins, err := strconv.Atoi(durStr)
	if err != nil || durMins <= 0 || durMins > 24*60 {
		m.form.errText = "Duracao invalida (min > 0)"
		m.form.field = fieldDuration
		return nil
	}

	d := normalizeDate(m.selectedDate)
	start := time.Date(d.Year(), d.Month(), d.Day(), hh, mm, 0, 0, m.localLoc())
	end := start.Add(time.Duration(durMins) * time.Minute)
	ctx := validContexts[m.form.ctxIdx%len(validContexts)]

	ev := contracts.CalendarEvent{
		Title:     title,
		Context:   ctx,
		StartTime: start,
		EndTime:   end,
	}

	m.modal = modalNone
	m.form.errText = ""
	return m.createEventCmd(ev, false)
}

// openImportICSModal abre o modal de importação .ics sugerindo o último arquivo exportado ou o nome mensal padrão (RF-CAL-05).
func (m *Module) openImportICSModal() {
	m.modal = modalImportICS
	m.importErr = ""
	defaultPath := m.lastExportPath
	if defaultPath == "" {
		defaultPath = filepath.Join(m.icsExportDir, fmt.Sprintf("agenda-%s.ics", m.selectedDate.Format("2006-01")))
	}
	m.importInput = newTextInput(defaultPath)
}

// handleImportModalKey captura o caminho do arquivo .ics e dispara importICSCmd ao pressionar Enter (RF-CAL-05, RNF-05).
func (m *Module) handleImportModalKey(msg tea.KeyMsg) tea.Cmd {
	switch msg.Type {
	case tea.KeyEsc:
		m.modal = modalNone
		m.importErr = ""
		return nil
	case tea.KeyEnter:
		path := strings.TrimSpace(m.importInput.Value())
		if path == "" {
			m.importErr = "Informe o caminho do arquivo .ics"
			return nil
		}
		m.modal = modalNone
		m.importErr = ""
		return importICSCmd(m.calendar, path)
	default:
		m.importInput.Update(msg)
		return nil
	}
}

// insertTransitionBuffer cria uma margem de descompressão (padrão 15m, IsTransitionBuffer=true)
// logo após o evento selecionado, verificando duplicidade em todo m.events (inclusive buffers após meia-noite) (RF-CAL-03).
func (m *Module) insertTransitionBuffer() tea.Cmd {
	sel := m.selectedEvent()
	if sel == nil {
		m.statusMsg = "Selecione um evento para inserir transicao"
		return nil
	}
	if sel.IsTransitionBuffer {
		m.statusMsg = "Evento selecionado ja e margem de transicao"
		return nil
	}

	for _, ev := range m.events {
		if ev.IsTransitionBuffer && ev.StartTime.Equal(sel.EndTime) {
			m.statusMsg = "Margem de transicao ja existe apos este evento"
			m.transitionBanner = ""
			return nil
		}
	}

	dur := time.Duration(m.transitionMinutes) * time.Minute
	trans := contracts.CalendarEvent{
		Title:              "Margem de Transicao",
		Context:            "---",
		StartTime:          sel.EndTime,
		EndTime:            sel.EndTime.Add(dur),
		IsTransitionBuffer: true,
	}
	m.transitionBanner = ""
	m.statusMsg = fmt.Sprintf("Margem de Transicao (%dm) inserida", m.transitionMinutes)
	return m.createEventCmd(trans, true)
}

// completeSelectedDOCLesson publica contracts.EvtLessonCompleted para aulas [DOC] via tea.Cmd
// com data normalizada no fuso local, consultando o LinkGraph para resolver PlanID quando disponível (RF-CORE-03, RF-CORE-04, RNF-05).
func (m *Module) completeSelectedDOCLesson() tea.Cmd {
	sel := m.selectedEvent()
	if sel == nil {
		m.statusMsg = "Selecione um evento [DOC]"
		return nil
	}
	if normalizeContextCode(sel.Context, sel.IsTransitionBuffer) != contracts.CtxDOC || sel.IsTransitionBuffer {
		m.statusMsg = "Acao [x] disponivel apenas para eventos [DOC]"
		return nil
	}
	evCopy := *sel
	loc := m.localLoc()
	evCopy.StartTime = evCopy.StartTime.In(loc)
	evCopy.EndTime = evCopy.EndTime.In(loc)
	bus := m.bus
	links := m.links

	return func() tea.Msg {
		var planID int64
		var classID int64
		if links != nil {
			if items, err := links.GetLinks("event", strconv.FormatInt(evCopy.ID, 10)); err == nil {
				for _, item := range items {
					if strings.EqualFold(item.EntityType, "lesson") {
						if parsed, ok := parseTrailingInt64(item.ID); ok {
							planID = parsed
							break
						}
					}
				}
			}
		}

		if bus != nil {
			bus.Publish(contracts.DomainEvent{
				Topic:     contracts.EvtLessonCompleted,
				Source:    contracts.ModCalendar,
				Timestamp: time.Now(),
				Payload: contracts.LessonCompletedPayload{
					PlanID:  planID,
					ClassID: classID,
					Date:    evCopy.StartTime,
					Topic:   evCopy.Title,
				},
			})
		}

		return lessonCompletedMsg{
			eventID: evCopy.ID,
			title:   evCopy.Title,
		}
	}
}

// deleteSelectedEvent remove assincronamente o evento selecionado na CalendarStore (ou em memória quando nil) (RNF-05, RNF-06).
func (m *Module) deleteSelectedEvent() tea.Cmd {
	sel := m.selectedEvent()
	if sel == nil {
		return nil
	}
	id := sel.ID
	store := m.calendar
	return func() tea.Msg {
		if store == nil {
			return eventDeletedMsg{id: id, persisted: false}
		}
		if err := store.DeleteEvent(id); err != nil {
			return calendarErrMsg{err: fmt.Errorf("remover evento: %w", err)}
		}
		return eventDeletedMsg{id: id, persisted: true}
	}
}

// loadEventsCmd consulta assincronamente via tea.Cmd os eventos do mês atual com margem de 7 dias,
// associando loadSeq crescente para ignorar respostas stale após navegações rápidas (RF-CAL-01, RNF-05).
func (m *Module) loadEventsCmd() tea.Cmd {
	m.loadSeq++
	seq := m.loadSeq
	store := m.calendar
	d := normalizeDate(m.selectedDate)
	firstOfMonth := time.Date(d.Year(), d.Month(), 1, 0, 0, 0, 0, d.Location())
	rangeStart := firstOfMonth.AddDate(0, 0, -7)
	rangeEnd := firstOfMonth.AddDate(0, 1, 7)
	memCopy := append([]contracts.CalendarEvent(nil), m.events...)

	return func() tea.Msg {
		if store == nil {
			return eventsLoadedMsg{seq: seq, events: memCopy}
		}
		events, err := store.ListEventsBetween(rangeStart, rangeEnd)
		if err != nil {
			return eventsLoadedMsg{seq: seq, err: fmt.Errorf("carregar agenda: %w", err)}
		}
		return eventsLoadedMsg{seq: seq, events: events}
	}
}

// createEventCmd atribui ICSUID único (quando vazio) e persiste assincronamente um novo evento
// via tea.Cmd, degradando para ID sequencial em memória se m.calendar for nulo (RF-CAL-03, RF-CAL-05, RNF-05, RNF-06).
func (m *Module) createEventCmd(ev contracts.CalendarEvent, isTransition bool) tea.Cmd {
	store := m.calendar
	m.nextLocalID++
	localSeq := m.nextLocalID
	if strings.TrimSpace(ev.ICSUID) == "" {
		ev.ICSUID = fmt.Sprintf("tui-ws-evt-%d-%d@local", m.nowTime().UTC().UnixNano(), localSeq)
	}
	if store == nil {
		ev.ID = localSeq
		return func() tea.Msg {
			return eventCreatedMsg{
				event:        ev,
				isTransition: isTransition,
				persisted:    false,
			}
		}
	}

	return func() tea.Msg {
		created, err := store.CreateEvent(ev)
		if err != nil {
			return calendarErrMsg{err: fmt.Errorf("salvar evento: %w", err)}
		}
		return eventCreatedMsg{
			event:        created,
			isTransition: isTransition,
			persisted:    true,
		}
	}
}

// armBusListenerCmd arma uma única goroutine TEA aguardando sinais de EvtTaskScheduled em
// eventSignal (ou encerramento via quitCh) e emitindo busWakeupMsg para recarga reativa (RF-CORE-04, RNF-05).
func (m *Module) armBusListenerCmd() tea.Cmd {
	if m.bus == nil {
		return nil
	}
	m.busMu.Lock()
	if m.listenerArmed {
		m.busMu.Unlock()
		return nil
	}
	m.listenerArmed = true
	sig := m.eventSignal
	quit := m.quitCh
	m.busMu.Unlock()

	return func() tea.Msg {
		if quit == nil {
			<-sig
			m.busMu.Lock()
			m.listenerArmed = false
			m.busMu.Unlock()
			return busWakeupMsg{}
		}
		select {
		case <-quit:
			m.busMu.Lock()
			m.listenerArmed = false
			m.busMu.Unlock()
			return nil
		default:
		}
		select {
		case <-sig:
			m.busMu.Lock()
			m.listenerArmed = false
			m.busMu.Unlock()
			return busWakeupMsg{}
		case <-quit:
			m.busMu.Lock()
			m.listenerArmed = false
			m.busMu.Unlock()
			return nil
		}
	}
}

// nowTime retorna o instante atual usando nowFn (ou time.Now como fallback seguro).
func (m *Module) nowTime() time.Time {
	if m != nil && m.nowFn != nil {
		return m.nowFn()
	}
	return time.Now()
}

// normalizeEventLocation converte StartTime e EndTime de um evento para loc preservando valores zero.
func normalizeEventLocation(ev contracts.CalendarEvent, loc *time.Location) contracts.CalendarEvent {
	if loc == nil {
		loc = time.Local
	}
	if !ev.StartTime.IsZero() {
		ev.StartTime = ev.StartTime.In(loc)
	}
	if !ev.EndTime.IsZero() {
		ev.EndTime = ev.EndTime.In(loc)
	}
	return ev
}

// normalizeEventsLocation normaliza uma fatia de eventos para loc sem compartilhar o backing array original.
func normalizeEventsLocation(events []contracts.CalendarEvent, loc *time.Location) []contracts.CalendarEvent {
	if len(events) == 0 {
		return nil
	}
	out := make([]contracts.CalendarEvent, len(events))
	for i, ev := range events {
		out[i] = normalizeEventLocation(ev, loc)
	}
	return out
}

// loadLinksCmd busca assincronamente os vínculos cruzados de eventID no LinkGraph (RF-CORE-03, RNF-05).
func loadLinksCmd(graph contracts.LinkGraph, eventID int64) tea.Cmd {
	return func() tea.Msg {
		if graph == nil {
			return linksLoadedMsg{eventID: eventID}
		}
		items, err := graph.GetLinks("event", strconv.FormatInt(eventID, 10))
		return linksLoadedMsg{
			eventID: eventID,
			items:   items,
			err:     err,
		}
	}
}

// syncSelectionAfterLoad reposiciona dailyCursor (ajustando selectedDate quando selectEventID pertence a outro dia carregado)
// e dispara loadLinksCmd para o item focado (RF-CORE-03).
func (m *Module) syncSelectionAfterLoad(cmds *[]tea.Cmd) {
	if m.selectEventID != 0 {
		for _, ev := range m.events {
			if ev.ID == m.selectEventID {
				m.selectedDate = normalizeDate(ev.StartTime.In(m.localLoc()))
				break
			}
		}
	}

	rows := buildDailyRows(m.selectedDate, m.events, m.transitionMinutes)
	if len(rows) == 0 {
		m.dailyCursor = 0
		return
	}

	if m.selectEventID != 0 {
		for i, r := range rows {
			if !r.isSlot && r.event.ID == m.selectEventID {
				m.dailyCursor = i
				m.selectEventID = 0
				m.preferFirstEvent = false
				if m.links != nil {
					*cmds = append(*cmds, loadLinksCmd(m.links, r.event.ID))
				}
				return
			}
		}
		m.selectEventID = 0
	}

	if m.preferFirstEvent {
		found := false
		for i, r := range rows {
			if !r.isSlot {
				m.dailyCursor = i
				found = true
				break
			}
		}
		if !found {
			m.dailyCursor = 0
		}
	}

	m.dailyCursor = m.clampDailyCursor(rows)
	if !rows[m.dailyCursor].isSlot && m.links != nil {
		*cmds = append(*cmds, loadLinksCmd(m.links, rows[m.dailyCursor].event.ID))
	}
}

// selectedEvent retorna uma cópia do evento atualmente sob o cursor no modo ativo, ou nil se for lacuna livre.
func (m *Module) selectedEvent() *contracts.CalendarEvent {
	if m.mode == modeDaily {
		rows := buildDailyRows(m.selectedDate, m.events, m.transitionMinutes)
		idx := m.clampDailyCursor(rows)
		if idx >= 0 && idx < len(rows) && !rows[idx].isSlot {
			ev := rows[idx].event
			return &ev
		}
		return nil
	}

	evs := eventsForDay(m.selectedDate, m.events)
	if len(evs) == 0 {
		return nil
	}
	idx := m.clampDayEventCursor(evs)
	ev := evs[idx]
	return &ev
}

// clampDailyCursor restringe dailyCursor aos limites válidos de rows.
func (m *Module) clampDailyCursor(rows []timelineRow) int {
	if len(rows) == 0 {
		return 0
	}
	c := m.dailyCursor
	if c < 0 {
		c = 0
	}
	if c >= len(rows) {
		c = len(rows) - 1
	}
	return c
}

// clampDayEventCursor restringe dayEventCursor aos limites da lista de eventos do dia.
func (m *Module) clampDayEventCursor(evs []contracts.CalendarEvent) int {
	if len(evs) == 0 {
		return 0
	}
	c := m.dayEventCursor
	if c < 0 {
		c = 0
	}
	if c >= len(evs) {
		c = len(evs) - 1
	}
	return c
}

// parseHHMM valida e extrai hora (0..23) e minuto (0..59) do formato "HH:MM".
func parseHHMM(raw string) (int, int, error) {
	s := strings.TrimSpace(raw)
	parts := strings.Split(s, ":")
	if len(parts) != 2 {
		return 0, 0, fmt.Errorf("invalid HH:MM")
	}
	hh, err1 := strconv.Atoi(strings.TrimSpace(parts[0]))
	mm, err2 := strconv.Atoi(strings.TrimSpace(parts[1]))
	if err1 != nil || err2 != nil || hh < 0 || hh > 23 || mm < 0 || mm > 59 {
		return 0, 0, fmt.Errorf("out of range")
	}
	return hh, mm, nil
}

// parseTrailingInt64 extrai o sufixo numérico de identificadores compostos como "lesson:12".
func parseTrailingInt64(raw string) (int64, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, false
	}
	if idx := strings.LastIndexByte(s, ':'); idx >= 0 {
		s = s[idx+1:]
	}
	v, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0, false
	}
	return v, true
}

// textInput implementa um buffer de entrada de texto de linha única compatível com RNF-02 e edição por teclado (RNF-03).
type textInput struct {
	runes []rune
	pos   int
}

// newTextInput cria um textInput inicializado com initial e cursor posicionado ao final.
func newTextInput(initial string) textInput {
	r := []rune(initial)
	return textInput{runes: r, pos: len(r)}
}

// Value retorna o texto atual armazenado no buffer.
func (ti *textInput) Value() string {
	return string(ti.runes)
}

// SetValue substitui o conteúdo do buffer e move o cursor para o fim.
func (ti *textInput) SetValue(s string) {
	ti.runes = []rune(s)
	ti.pos = len(ti.runes)
}

// Update processa teclas de edição e atalhos estilo Readline (setas, Home/End, Backspace, Delete, Ctrl+U, Ctrl+W) (RNF-03).
func (ti *textInput) Update(msg tea.KeyMsg) {
	switch msg.Type {
	case tea.KeyLeft, tea.KeyCtrlB:
		if ti.pos > 0 {
			ti.pos--
		}
	case tea.KeyRight, tea.KeyCtrlF:
		if ti.pos < len(ti.runes) {
			ti.pos++
		}
	case tea.KeyHome, tea.KeyCtrlA:
		ti.pos = 0
	case tea.KeyEnd, tea.KeyCtrlE:
		ti.pos = len(ti.runes)
	case tea.KeyBackspace, tea.KeyCtrlH:
		if ti.pos > 0 {
			ti.runes = append(ti.runes[:ti.pos-1], ti.runes[ti.pos:]...)
			ti.pos--
		}
	case tea.KeyDelete, tea.KeyCtrlD:
		if ti.pos < len(ti.runes) {
			ti.runes = append(ti.runes[:ti.pos], ti.runes[ti.pos+1:]...)
		}
	case tea.KeyCtrlU:
		if ti.pos > 0 {
			ti.runes = append([]rune{}, ti.runes[ti.pos:]...)
			ti.pos = 0
		}
	case tea.KeyCtrlW:
		if ti.pos > 0 {
			i := ti.pos
			for i > 0 && unicode.IsSpace(ti.runes[i-1]) {
				i--
			}
			for i > 0 && !unicode.IsSpace(ti.runes[i-1]) {
				i--
			}
			ti.runes = append(ti.runes[:i], ti.runes[ti.pos:]...)
			ti.pos = i
		}
	case tea.KeySpace:
		ti.insert([]rune{' '})
	case tea.KeyRunes:
		if len(msg.Runes) > 0 {
			ti.insert(msg.Runes)
		}
	}
}

// insert insere runas filtrando caracteres de controle na posição atual do cursor.
func (ti *textInput) insert(in []rune) {
	var clean []rune
	for _, r := range in {
		if r == '\n' || r == '\r' || r == '\t' {
			clean = append(clean, ' ')
			continue
		}
		if r < 0x20 || r == 0x7f {
			continue
		}
		clean = append(clean, r)
	}
	if len(clean) == 0 {
		return
	}
	head := make([]rune, ti.pos)
	copy(head, ti.runes[:ti.pos])
	tail := make([]rune, len(ti.runes)-ti.pos)
	copy(tail, ti.runes[ti.pos:])
	ti.runes = append(append(head, clean...), tail...)
	ti.pos += len(clean)
}

// ViewText renderiza o conteúdo sanitizado do campo com cursor ASCII '|' ou placeholder quando vazio (RNF-02).
func (ti *textInput) ViewText(placeholder string, focused bool) string {
	val := sanitizeRNF02(string(ti.runes))
	if val == "" {
		if focused {
			return "| " + sanitizeRNF02(placeholder)
		}
		return sanitizeRNF02(placeholder)
	}
	if !focused {
		return val
	}
	if ti.pos >= len(ti.runes) {
		return val + "|"
	}
	left := sanitizeRNF02(string(ti.runes[:ti.pos]))
	right := sanitizeRNF02(string(ti.runes[ti.pos:]))
	return left + "|" + right
}
