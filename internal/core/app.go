package core

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"tui-workspace/internal/contracts"
	"tui-workspace/internal/ui"
	"tui-workspace/internal/ui/components"
)

// modalMode identifica qual modal global está sobreposto à tela principal.
type modalMode int

const (
	// modalNone indica que nenhum modal global está aberto.
	modalNone modalMode = iota
	// modalQuickCapture indica que a Captura Rápida TDAH (Ctrl+Space) está aberta (RF-TDAH-01).
	modalQuickCapture
	// modalPalette indica que a Paleta de Comandos e Busca Global (Ctrl+K) está aberta (RF-CORE-02).
	modalPalette
	// modalHelp indica que o modal de Ajuda Global (?) está aberto.
	modalHelp
)

// AppConfig reúne todas as dependências injetadas no modelo raiz App pelo
// ponto de entrada (cmd/workspace), mantendo o núcleo desacoplado das
// implementações concretas de banco, cofre e IA.
type AppConfig struct {
	// Styles fornece os tokens e estilos Lipgloss adaptados para TrueColor ou ANSI 16 (RNF-01).
	Styles *ui.Styles
	// Bus conecta App aos eventos assíncronos intermodulares (RF-CORE-04).
	Bus *InMemoryBus
	// Registry mantém os módulos de domínio ordenados e residentes em memória (RF-CORE-01).
	Registry *Registry
	// Tasks persiste tarefas capturadas via Ctrl+Space na Inbox TDAH (RF-TDAH-01).
	Tasks contracts.TaskStore
	// Calendar cria blocos de agenda quando a captura rápida inclui @hoje (RF-CORE-04).
	Calendar contracts.CalendarStore
	// Search alimenta a busca unificada da Paleta de Comandos Ctrl+K (RF-CORE-02).
	Search contracts.SearchRegistry
	// Vault expõe o status e o bloqueio manual do Cofre Clínico no cabeçalho e na Paleta (RF-PSI-01).
	Vault contracts.ClinicalVault
	// AI consulta disponibilidade e modelos do Ollama local sem bloquear a UI (RNF-05, RNF-06).
	AI contracts.AIService
	// InitialWidth define a largura inicial antes do primeiro WindowSizeMsg.
	InitialWidth int
	// InitialHeight define a altura inicial antes do primeiro WindowSizeMsg.
	InitialHeight int
}

// App é o modelo raiz do Bubble Tea (tea.Model) que gerencia as abas via
// Registry, propaga SIGWINCH (tea.WindowSizeMsg), aplica atalhos globais,
// sobrepõe modais (Captura Rápida, Paleta, Ajuda) e coordena atualizações
// vindas do EventBus (RF-CORE-01, RF-CORE-02, RF-CORE-04, RNF-04).
type App struct {
	// Dependências injetadas.
	styles   *ui.Styles
	bus      *InMemoryBus
	registry *Registry
	tasks    contracts.TaskStore
	calendar contracts.CalendarStore
	search   contracts.SearchRegistry
	vault    contracts.ClinicalVault
	ai       contracts.AIService

	// Estado de viewport, modal e Modo Túnel.
	width      int
	height     int
	modal      modalMode
	tunnelMode bool
	// lastTabIdx guarda o índice da última aba visitada para retorno rápido com Alt+0/F12 (RF-CORE-01).
	lastTabIdx int

	// Estado dos modais de Captura Rápida e Paleta de Comandos.
	quickInput     lineInput
	paletteInput   lineInput
	paletteCursor  int
	paletteResults []contracts.SearchItem

	// Estado assíncrono de IA, relógio do cabeçalho e status discreto no rodapé (RF-TDAH-01, RNF-02).
	ollamaOnline bool
	ollamaModel  string
	now          time.Time
	tickCount    int
	// statusText guarda a mensagem discreta temporária de feedback/erro exibida no rodapé (RF-TDAH-01, RNF-02).
	statusText string
	// statusIsErr indica se statusText representa um erro operacional (RF-TDAH-01).
	statusIsErr bool
	// statusTTL controla quantos ticks de 1s restam antes de limpar statusText.
	statusTTL int

	// Controle de encerramento limpo para liberar goroutines de waitBusEventCmd (RNF-05).
	// quitCh sinaliza o encerramento da aplicação para waitBusEventCmd.
	quitCh chan struct{}
	// quitOnce garante fechamento único e idempotente de quitCh em Close() e tea.Quit.
	quitOnce sync.Once

	// Estado compartilhado com listeners do EventBus protegido por mu.
	mu          sync.Mutex
	pomodoro    contracts.PomodoroStatusPayload
	hasPomodoro bool
	pendingNavs []contracts.NavigateModulePayload
	eventSignal chan struct{}
	// vaultStatus armazena em cache o último estado consultado do Cofre Clínico (RF-PSI-01, RF-PSI-03).
	vaultStatus contracts.VaultStatus
	// vaultAutoLockSecs armazena em cache os segundos restantes até o auto-lock do cofre (RF-PSI-03).
	vaultAutoLockSecs int
	// pendingVaultSync indica que EvtVaultLocked foi recebido e exige ressincronização no loop TEA (RF-PSI-03).
	pendingVaultSync bool
	// vaultEvtSeq contabiliza eventos EvtVaultLocked recebidos para evitar sobrescrita concorrente obsoleta (RF-PSI-03).
	vaultEvtSeq uint64
}

// coreTickMsg transporta o pulso periódico de 1s do loop principal.
type coreTickMsg time.Time

// busWakeupMsg acorda o loop do Bubble Tea quando eventos do EventBus chegam em background.
type busWakeupMsg struct{}

// ollamaStatusMsg traz o resultado assíncrono da sondagem de disponibilidade do Ollama.
type ollamaStatusMsg struct {
	// online indica se o daemon respondeu dentro do timeout curto.
	online bool
	// model informa o primeiro modelo retornado por /api/tags.
	model string
}

// paletteSearchResultMsg carrega o retorno assíncrono de SearchRegistry.Query para a Paleta.
type paletteSearchResultMsg struct {
	// query guarda o termo consultado para descartar respostas obsoletas (race-free).
	query string
	// items contém os itens compatíveis retornados pela busca.
	items []contracts.SearchItem
	// err guarda eventual falha de consulta.
	err error
}

// quickCaptureDoneMsg confirma a persistência assíncrona de uma captura rápida.
type quickCaptureDoneMsg struct {
	// taskID é o ID da tarefa criada no TaskStore.
	taskID int64
	// title é o título processado sem tags de controle.
	title string
	// context é o contexto atribuído à tarefa.
	context string
	// today indica se houve agendamento automático no Calendário.
	today bool
}

// quickCaptureErrMsg sinaliza erro ao persistir uma captura rápida TDAH.
type quickCaptureErrMsg struct {
	// err descreve a falha de persistência.
	err error
}

// NewApp constrói o modelo raiz App a partir de cfg, aplicando valores padrão
// seguros (100x30, estilos padrão e Registry vazio se omitidos), inicializando
// o cache do Cofre Clínico e assinando EvtNavigateModule, EvtPomodoroUpdated e
// EvtVaultLocked no EventBus (RF-CORE-04, RF-PSI-03, RNF-05).
func NewApp(cfg AppConfig) *App {
	styles := cfg.Styles
	if styles == nil {
		styles = ui.NewStyles(nil)
	}
	registry := cfg.Registry
	if registry == nil {
		registry = NewRegistry()
	}
	width := cfg.InitialWidth
	if width <= 0 {
		width = 100
	}
	height := cfg.InitialHeight
	if height <= 0 {
		height = 30
	}

	app := &App{
		styles:       styles,
		bus:          cfg.Bus,
		registry:     registry,
		tasks:        cfg.Tasks,
		calendar:     cfg.Calendar,
		search:       cfg.Search,
		vault:        cfg.Vault,
		ai:           cfg.AI,
		width:        width,
		height:       height,
		quickInput:   newLineInput("> "),
		paletteInput: newLineInput("> "),
		now:          time.Now(),
		eventSignal:  make(chan struct{}, 1),
		quitCh:       make(chan struct{}),
		vaultStatus:  contracts.VaultDiskMissing,
		lastTabIdx:   -1,
	}

	if app.bus != nil {
		// Enfileira solicitações de navegação de outros módulos para drenagem segura no ciclo TEA.
		app.bus.Subscribe(contracts.EvtNavigateModule, func(ev contracts.DomainEvent) {
			payload, ok := ev.Payload.(contracts.NavigateModulePayload)
			if !ok {
				return
			}
			app.mu.Lock()
			app.pendingNavs = append(app.pendingNavs, payload)
			app.mu.Unlock()
			app.notifyBusSignal()
		})

		// Atualiza o indicador global de Pomodoro exibido no cabeçalho e no Modo Túnel.
		app.bus.Subscribe(contracts.EvtPomodoroUpdated, func(ev contracts.DomainEvent) {
			payload, ok := ev.Payload.(contracts.PomodoroStatusPayload)
			if !ok {
				return
			}
			app.mu.Lock()
			app.pomodoro = payload
			app.hasPomodoro = true
			app.mu.Unlock()
			app.notifyBusSignal()
		})

		// Atualiza imediatamente o cache quando o Cofre Clínico é trancado via EventBus (RF-PSI-03).
		app.bus.Subscribe(contracts.EvtVaultLocked, func(ev contracts.DomainEvent) {
			app.mu.Lock()
			app.vaultEvtSeq++
			app.pendingVaultSync = true
			if app.vaultStatus == contracts.VaultUnlocked {
				app.vaultStatus = contracts.VaultLocked
				app.vaultAutoLockSecs = 0
			}
			app.mu.Unlock()
			app.notifyBusSignal()
		})
	}

	app.refreshVaultStatus()
	return app
}

// Close encerra de forma idempotente o canal quitCh de App para desbloquear e
// evitar vazamento permanente de goroutines de waitBusEventCmd ao finalizar a
// aplicação ou testes (RNF-05).
func (a *App) Close() {
	if a == nil || a.quitCh == nil {
		return
	}
	a.quitOnce.Do(func() {
		close(a.quitCh)
	})
}

// isClosed informa de forma não bloqueante se quitCh já foi fechado por Close()
// ou pelo tratamento de tea.Quit (RNF-05).
func (a *App) isClosed() bool {
	if a == nil || a.quitCh == nil {
		return false
	}
	select {
	case <-a.quitCh:
		return true
	default:
		return false
	}
}

// refreshVaultStatus consulta a.vault.Status() e RemainingLockSeconds() uma única
// vez por atualização/tick e armazena os valores cacheados em App, eliminando
// leituras repetidas de /proc/mounts em View() e mantendo o auto-lock ativo no
// Modo Túnel (RF-PSI-01, RF-PSI-03, RNF-05).
func (a *App) refreshVaultStatus() {
	a.mu.Lock()
	beforeSeq := a.vaultEvtSeq
	a.pendingVaultSync = false
	a.mu.Unlock()

	status := contracts.VaultDiskMissing
	secs := 0
	if a.vault != nil {
		status = a.vault.Status()
		if status == contracts.VaultUnlocked {
			secs = a.vault.RemainingLockSeconds()
		}
	}

	a.mu.Lock()
	if status == contracts.VaultUnlocked && a.vaultEvtSeq != beforeSeq {
		// EvtVaultLocked concorrente chegou enquanto Status() era consultado;
		// preserva o estado trancado e agenda ressincronização no próximo ciclo.
		a.pendingVaultSync = true
		a.vaultStatus = contracts.VaultLocked
		a.vaultAutoLockSecs = 0
	} else {
		a.vaultStatus = status
		a.vaultAutoLockSecs = secs
		a.pendingVaultSync = false
	}
	a.mu.Unlock()
}

// drainPendingVaultSync consome atomicamente a sinalização pendente de
// EvtVaultLocked para ressincronizar o cache do cofre no ciclo TEA (RF-PSI-03).
func (a *App) drainPendingVaultSync() bool {
	a.mu.Lock()
	pending := a.pendingVaultSync
	a.pendingVaultSync = false
	a.mu.Unlock()
	return pending
}

// setStatus registra uma mensagem discreta temporária no rodapé da aplicação
// aplicando sanitização estrita RNF-02 e tempo de exibição em ticks de 1s
// (RF-TDAH-01, RNF-02).
func (a *App) setStatus(text string, isErr bool, ttlTicks int) {
	clean := strings.ReplaceAll(strings.ReplaceAll(sanitizeRNF02(text), "\n", " "), "\t", " ")
	clean = strings.TrimSpace(clean)
	a.statusText = clean
	a.statusIsErr = isErr
	if clean == "" || ttlTicks <= 0 {
		a.statusTTL = 0
	} else {
		a.statusTTL = ttlTicks
	}
}

// notifyBusSignal envia um sinal não bloqueante em eventSignal para acordar
// waitBusEventCmd caso eventos tenham sido publicados fora do loop principal.
func (a *App) notifyBusSignal() {
	select {
	case a.eventSignal <- struct{}{}:
	default:
	}
}

// Registry retorna o Registry de módulos gerenciado pela aplicação.
func (a *App) Registry() *Registry {
	return a.registry
}

// Bus retorna o barramento de eventos configurado na aplicação.
func (a *App) Bus() *InMemoryBus {
	return a.bus
}

// IsTunnelMode informa se o Modo Túnel livre de distrações está ativo (RF-TDAH-05).
func (a *App) IsTunnelMode() bool {
	return a.tunnelMode
}

// Init implementa tea.Model, atualizando o cache do Cofre Clínico,
// inicializando todos os módulos registrados, focando a aba inicial e
// disparando a sondagem assíncrona do Ollama, a escuta do EventBus e o ticker
// de 1s (RF-PSI-03, RNF-05).
func (a *App) Init() tea.Cmd {
	var cmds []tea.Cmd

	a.refreshVaultStatus()

	for _, mod := range a.registry.All() {
		if cmd := mod.Init(); cmd != nil {
			cmds = append(cmds, cmd)
		}
	}
	if active := a.registry.Active(); active != nil {
		if cmd := active.OnFocus(); cmd != nil {
			cmds = append(cmds, cmd)
		}
	}
	if a.ai != nil {
		cmds = append(cmds, a.checkOllamaCmd())
	}
	if a.bus != nil {
		cmds = append(cmds, a.waitBusEventCmd())
	}
	cmds = append(cmds, a.tickCmd())

	return tea.Batch(cmds...)
}

// Update implementa tea.Model, drenando navegações pendentes e eventos do
// EventBus, atualizando o cache do Cofre Clínico em coreTickMsg (inclusive no
// Modo Túnel), mantendo feedback discreto de Captura Rápida e roteando
// SIGWINCH (WindowSizeMsg), teclado, mouse (bloqueado no Modo Túnel) e
// encerramento limpo via Close() (RF-CORE-01, RF-CORE-04, RF-PSI-03, RNF-03, RNF-04, RNF-05).
func (a *App) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmds []tea.Cmd

	if navCmd := a.drainPendingNavs(); navCmd != nil {
		cmds = append(cmds, navCmd)
	}

	switch m := msg.(type) {
	case tea.WindowSizeMsg:
		a.width = m.Width
		a.height = m.Height
		// Reserva 2 linhas fixas para Header e Footer ao calcular a altura útil dos módulos (RNF-04).
		innerHeight := m.Height - 2
		if innerHeight < 1 {
			innerHeight = 1
		}
		innerMsg := tea.WindowSizeMsg{Width: m.Width, Height: innerHeight}
		for i, mod := range a.registry.All() {
			updated, cmd := mod.Update(innerMsg)
			a.registry.UpdateModule(i, updated)
			if cmd != nil {
				cmds = append(cmds, cmd)
			}
		}

	case busWakeupMsg:
		if navCmd := a.drainPendingNavs(); navCmd != nil {
			cmds = append(cmds, navCmd)
		}
		if a.bus != nil && !a.isClosed() {
			cmds = append(cmds, a.waitBusEventCmd())
		}

	case coreTickMsg:
		a.now = time.Time(m)
		a.tickCount++
		// Atualiza o cache do Cofre Clínico a cada tick, inclusive durante o Modo Túnel (RF-PSI-03).
		a.refreshVaultStatus()
		if a.statusTTL > 0 {
			a.statusTTL--
			if a.statusTTL == 0 {
				a.statusText = ""
				a.statusIsErr = false
			}
		}
		// Revalida o status do Ollama a cada 30s sem bloquear o loop de renderização (RNF-06).
		if a.ai != nil && a.tickCount%30 == 0 {
			cmds = append(cmds, a.checkOllamaCmd())
		}
		cmds = append(cmds, a.tickCmd())

	case ollamaStatusMsg:
		a.ollamaOnline = m.online
		a.ollamaModel = m.model

	case paletteSearchResultMsg:
		// Só aplica resultados cuja query ainda corresponda ao texto digitado na Paleta.
		if m.query == a.paletteInput.Value() {
			if m.err != nil {
				a.paletteResults = nil
			} else {
				a.paletteResults = m.items
			}
			entries := a.paletteEntries()
			if len(entries) == 0 {
				a.paletteCursor = 0
			} else if a.paletteCursor >= len(entries) {
				a.paletteCursor = len(entries) - 1
			}
		}

	case quickCaptureDoneMsg:
		if m.today {
			a.setStatus(fmt.Sprintf("Capturado [%s] + @hoje: %s", m.context, m.title), false, 4)
		} else {
			a.setStatus(fmt.Sprintf("Capturado [%s]: %s", m.context, m.title), false, 4)
		}

	case quickCaptureErrMsg:
		errText := "falha desconhecida"
		if m.err != nil {
			errText = m.err.Error()
		}
		a.setStatus(fmt.Sprintf("Captura falhou: %s", errText), true, 6)

	case tea.QuitMsg:
		a.Close()

	case tea.KeyMsg:
		if IsQuitKey(m) {
			a.Close()
			return a, tea.Quit
		}
		if cmd := a.handleKeyMsg(m); cmd != nil {
			cmds = append(cmds, cmd)
		}

	case tea.MouseMsg:
		// Suporte opcional a mouse (RNF-03) repassado apenas ao módulo ativo sem modal aberto e fora do Modo Túnel.
		if a.modal == modalNone && !a.tunnelMode {
			if idx := a.registry.ActiveIndex(); idx >= 0 {
				if active := a.registry.Active(); active != nil {
					updated, cmd := active.Update(m)
					a.registry.UpdateModule(idx, updated)
					if cmd != nil {
						cmds = append(cmds, cmd)
					}
				}
			}
		}

	default:
		// Encaminha mensagens assíncronas a todos os módulos registrados para que
		// comandos em segundo plano continuem funcionando mesmo após trocar de aba (RNF-05).
		for i, mod := range a.registry.All() {
			updated, cmd := mod.Update(msg)
			a.registry.UpdateModule(i, updated)
			if cmd != nil {
				cmds = append(cmds, cmd)
			}
		}
	}

	if navCmd := a.drainPendingNavs(); navCmd != nil {
		cmds = append(cmds, navCmd)
	}
	if a.drainPendingVaultSync() {
		a.refreshVaultStatus()
	}

	return a, tea.Batch(cmds...)
}

// isActiveCapturingText verifica se o módulo ativo implementa
// contracts.InputCaptureChecker e está capturando entrada textual (RNF-03).
func (a *App) isActiveCapturingText() bool {
	if active := a.registry.Active(); active != nil {
		if icc, ok := active.(contracts.InputCaptureChecker); ok && icc.IsCapturingText() {
			return true
		}
	}
	return false
}

// handleKeyMsg aplica a hierarquia de roteamento de teclado: modal ativo tem
// precedência total; em seguida avalia atalhos globais (Ctrl+Space, Ctrl+K,
// F11 sempre global e Ctrl+F sujeito a InputCaptureChecker, Alt+1..7/Esc+dígito,
// F9/F10 e '?' sujeito a InputCaptureChecker); por fim delega ao Modo Túnel
// (saindo com Esc e ressincronizando IsTunnelMode) ou ao módulo ativo
// (RF-CORE-01, RF-TDAH-05, RNF-03).
func (a *App) handleKeyMsg(msg tea.KeyMsg) tea.Cmd {
	if a.modal != modalNone {
		return a.handleModalKey(msg)
	}

	if IsQuickCaptureKey(msg) {
		a.modal = modalQuickCapture
		a.quickInput.Reset()
		a.quickInput.Focus()
		return nil
	}

	if IsPaletteKey(msg) {
		a.modal = modalPalette
		a.paletteInput.Reset()
		a.paletteInput.Focus()
		a.paletteCursor = 0
		a.paletteResults = nil
		if a.search != nil {
			return a.searchQueryCmd("")
		}
		return nil
	}

	capturing := a.isActiveCapturingText()

	if IsTunnelKey(msg) && (!capturing || IsTunnelPrimaryKey(msg)) {
		a.toggleTunnelMode()
		return nil
	}

	if idx, ok := ParseAltTabIndex(msg); ok {
		a.exitTunnelMode()
		return a.switchToIndex(idx)
	}

	if IsPrevTabKey(msg) {
		count := a.registry.Count()
		if count > 0 {
			a.exitTunnelMode()
			prevIdx := (a.registry.ActiveIndex() - 1 + count) % count
			return a.switchToIndex(prevIdx)
		}
		return nil
	}

	if IsNextTabKey(msg) {
		count := a.registry.Count()
		if count > 0 {
			a.exitTunnelMode()
			nextIdx := (a.registry.ActiveIndex() + 1) % count
			return a.switchToIndex(nextIdx)
		}
		return nil
	}

	if IsLastTabKey(msg) {
		if a.lastTabIdx >= 0 && a.lastTabIdx < a.registry.Count() {
			a.exitTunnelMode()
			return a.switchToIndex(a.lastTabIdx)
		}
		return nil
	}

	// Só abre a Ajuda com '?' se o módulo ativo não estiver digitando em um input textual.
	if IsHelpKey(msg) && !capturing {
		a.modal = modalHelp
		return nil
	}

	if a.tunnelMode {
		if msg.Type == tea.KeyEsc {
			a.exitTunnelMode()
			return nil
		}
		if tc, tcIdx := a.findTunnelCapable(); tc != nil && tcIdx >= 0 {
			updated, cmd := tc.(contracts.WorkspaceModule).Update(msg)
			a.registry.UpdateModule(tcIdx, updated)
			if updatedTC, ok := updated.(contracts.TunnelCapable); ok {
				a.tunnelMode = updatedTC.IsTunnelMode()
			} else {
				a.tunnelMode = tc.IsTunnelMode()
			}
			return cmd
		}
		return nil
	}

	if idx := a.registry.ActiveIndex(); idx >= 0 {
		if active := a.registry.Active(); active != nil {
			updated, cmd := active.Update(msg)
			a.registry.UpdateModule(idx, updated)
			return cmd
		}
	}
	return nil
}

// handleModalKey trata a entrada de teclado enquanto um modal global está
// sobreposto (Captura Rápida, Paleta ou Ajuda). No Quick Capture, Enter fecha
// o modal imediatamente e dispara a persistência assíncrona para devolver o
// foco ao módulo anterior sem perda de contexto (RF-TDAH-01, RF-CORE-02).
func (a *App) handleModalKey(msg tea.KeyMsg) tea.Cmd {
	switch a.modal {
	case modalQuickCapture:
		if msg.Type == tea.KeyEsc {
			a.modal = modalNone
			a.quickInput.Blur()
			a.quickInput.Reset()
			return nil
		}
		if msg.Type == tea.KeyEnter {
			raw := strings.TrimSpace(a.quickInput.Value())
			if raw == "" {
				return nil
			}
			a.modal = modalNone
			a.quickInput.Blur()
			a.quickInput.Reset()
			return a.submitQuickCaptureCmd(raw, time.Now())
		}
		if IsQuickCaptureKey(msg) {
			return nil
		}
		a.quickInput.Update(msg)
		return nil

	case modalPalette:
		if msg.Type == tea.KeyEsc {
			a.modal = modalNone
			a.paletteInput.Blur()
			a.paletteInput.Reset()
			a.paletteResults = nil
			return nil
		}
		entries := a.paletteEntries()
		switch {
		case msg.Type == tea.KeyUp || msg.Type == tea.KeyCtrlP:
			if a.paletteCursor > 0 {
				a.paletteCursor--
			}
			return nil
		case msg.Type == tea.KeyDown || msg.Type == tea.KeyCtrlN:
			if len(entries) > 0 && a.paletteCursor < len(entries)-1 {
				a.paletteCursor++
			}
			return nil
		case msg.Type == tea.KeyEnter:
			return a.executePaletteSelection(entries)
		case IsPaletteKey(msg):
			return nil
		default:
			prevVal := a.paletteInput.Value()
			a.paletteInput.Update(msg)
			newVal := a.paletteInput.Value()
			if newVal != prevVal {
				a.paletteCursor = 0
				a.paletteResults = nil
				if a.search != nil {
					return a.searchQueryCmd(newVal)
				}
			}
			return nil
		}

	case modalHelp:
		if msg.Type == tea.KeyEsc || msg.Type == tea.KeyEnter || IsHelpKey(msg) || msg.String() == "q" {
			a.modal = modalNone
		}
		return nil
	}
	return nil
}

// executePaletteSelection fecha a Paleta e executa a entrada selecionada,
// navegando até o módulo de um item encontrado com entrega de
// NavigateModulePayload contextual ou disparando o comando global correspondente
// (troca de aba, Modo Túnel, trancar Cofre Clínico sem evento redundante,
// checar Ollama, Captura Rápida ou Ajuda; RF-CORE-02, RF-CORE-04, RF-PSI-03).
func (a *App) executePaletteSelection(entries []paletteEntry) tea.Cmd {
	a.modal = modalNone
	a.paletteInput.Blur()
	a.paletteInput.Reset()
	a.paletteResults = nil

	if len(entries) == 0 {
		return nil
	}
	idx := a.paletteCursor
	if idx < 0 {
		idx = 0
	}
	if idx >= len(entries) {
		idx = len(entries) - 1
	}
	sel := entries[idx]

	if sel.kind == paletteKindSearch {
		a.exitTunnelMode()
		if sel.searchItem.Module != "" {
			var cmds []tea.Cmd
			if cmd := a.switchToID(sel.searchItem.Module); cmd != nil {
				cmds = append(cmds, cmd)
			}
			if activeIdx := a.registry.ActiveIndex(); activeIdx >= 0 {
				if active := a.registry.Active(); active != nil && active.ID() == sel.searchItem.Module {
					payload := contracts.NavigateModulePayload{
						Target:    sel.searchItem.Module,
						SubAction: sel.searchItem.EntityType,
						EntityID:  sel.searchItem.ID,
					}
					updated, modCmd := active.Update(payload)
					a.registry.UpdateModule(activeIdx, updated)
					if modCmd != nil {
						cmds = append(cmds, modCmd)
					}
				}
			}
			return tea.Batch(cmds...)
		}
		return nil
	}

	switch sel.cmdType {
	case paletteCmdSwitchTab:
		a.exitTunnelMode()
		return a.switchToIndex(sel.modIndex)
	case paletteCmdToggleTunnel:
		a.toggleTunnelMode()
		return nil
	case paletteCmdLockVault:
		if a.vault != nil {
			a.vault.Lock()
			a.refreshVaultStatus()
		} else if a.bus != nil {
			a.bus.Publish(contracts.DomainEvent{
				Topic:     contracts.EvtVaultLocked,
				Source:    contracts.ModHealthPsi,
				Timestamp: time.Now(),
			})
		}
		return nil
	case paletteCmdCheckOllama:
		if a.ai != nil {
			return a.checkOllamaCmd()
		}
		return nil
	case paletteCmdQuickCapture:
		a.modal = modalQuickCapture
		a.quickInput.Reset()
		a.quickInput.Focus()
		return nil
	case paletteCmdHelp:
		a.modal = modalHelp
		return nil
	}
	return nil
}

// switchToIndex alterna o módulo ativo no Registry para idx, atualiza o cache
// do Cofre Clínico e dispara os hooks ergonômicos OnBlur (aba anterior) e
// OnFocus (nova aba) preservando o estado em memória de ambas (RF-CORE-01, RF-PSI-03).
func (a *App) switchToIndex(idx int) tea.Cmd {
	prevIdx := a.registry.ActiveIndex()
	prev, next, changed := a.registry.SwitchToIndex(idx)
	if !changed {
		return nil
	}
	if prevIdx >= 0 {
		a.lastTabIdx = prevIdx
	}
	a.refreshVaultStatus()
	var cmds []tea.Cmd
	if prev != nil {
		if cmd := prev.OnBlur(); cmd != nil {
			cmds = append(cmds, cmd)
		}
	}
	if next != nil {
		if cmd := next.OnFocus(); cmd != nil {
			cmds = append(cmds, cmd)
		}
	}
	return tea.Batch(cmds...)
}

// switchToID localiza o índice de id no Registry e delega para switchToIndex.
func (a *App) switchToID(id contracts.ModuleID) tea.Cmd {
	idx := a.registry.IndexByID(id)
	if idx < 0 {
		return nil
	}
	return a.switchToIndex(idx)
}

// drainPendingNavs consome de forma thread-safe as solicitações de navegação
// enfileiradas por listeners de EvtNavigateModule, saindo do Modo Túnel,
// focando o módulo destino e entregando NavigateModulePayload quando SubAction
// ou EntityID estiverem preenchidos (RF-CORE-04).
func (a *App) drainPendingNavs() tea.Cmd {
	a.mu.Lock()
	if len(a.pendingNavs) == 0 {
		a.mu.Unlock()
		return nil
	}
	navs := make([]contracts.NavigateModulePayload, len(a.pendingNavs))
	copy(navs, a.pendingNavs)
	a.pendingNavs = a.pendingNavs[:0]
	a.mu.Unlock()

	var cmds []tea.Cmd
	for _, nav := range navs {
		if nav.Target != "" {
			a.exitTunnelMode()
			if cmd := a.switchToID(nav.Target); cmd != nil {
				cmds = append(cmds, cmd)
			}
			if nav.SubAction != "" || nav.EntityID != "" {
				if activeIdx := a.registry.ActiveIndex(); activeIdx >= 0 {
					if active := a.registry.Active(); active != nil && active.ID() == nav.Target {
						updated, modCmd := active.Update(nav)
						a.registry.UpdateModule(activeIdx, updated)
						if modCmd != nil {
							cmds = append(cmds, modCmd)
						}
					}
				}
			}
		}
	}
	return tea.Batch(cmds...)
}

// findTunnelCapable procura um módulo apto para renderizar o Modo Túnel,
// priorizando o módulo ativo e usando ModTDAH como fallback padrão (RF-TDAH-05).
func (a *App) findTunnelCapable() (contracts.TunnelCapable, int) {
	if idx := a.registry.ActiveIndex(); idx >= 0 {
		if active := a.registry.Active(); active != nil {
			if tc, ok := active.(contracts.TunnelCapable); ok {
				return tc, idx
			}
		}
	}
	if tdahIdx := a.registry.IndexByID(contracts.ModTDAH); tdahIdx >= 0 {
		all := a.registry.All()
		if tc, ok := all[tdahIdx].(contracts.TunnelCapable); ok {
			return tc, tdahIdx
		}
	}
	return nil, -1
}

// toggleTunnelMode alterna a flag de Modo Túnel e sincroniza o módulo
// TunnelCapable associado (RF-TDAH-05).
func (a *App) toggleTunnelMode() {
	a.tunnelMode = !a.tunnelMode
	if tc, _ := a.findTunnelCapable(); tc != nil {
		tc.SetTunnelMode(a.tunnelMode)
	}
}

// exitTunnelMode desativa o Modo Túnel caso esteja ativo, usado ao trocar de
// aba ou navegar por comando (RF-TDAH-05).
func (a *App) exitTunnelMode() {
	if !a.tunnelMode {
		return
	}
	a.tunnelMode = false
	if tc, _ := a.findTunnelCapable(); tc != nil {
		tc.SetTunnelMode(false)
	}
}

// View implementa tea.Model, renderizando a tela completa estritamente dentro
// das dimensões a.width x a.height e sobrepondo modais globais com dim no fundo
// (RNF-02, RNF-04, Seção 4.3).
func (a *App) View() string {
	if a.width <= 0 || a.height <= 0 {
		return ""
	}

	var baseView string
	if a.tunnelMode {
		baseView = a.renderTunnelBase()
	} else {
		baseView = a.renderWorkspaceBase()
	}

	switch a.modal {
	case modalQuickCapture:
		modalW := clampInt(70, 26, maxInt(26, a.width-4))
		if modalW > a.width {
			modalW = a.width
		}
		return fitExactHeight(
			components.OverlayModal(
				a.styles,
				baseView,
				"CAPTURA RAPIDA (TDAH)",
				a.renderQuickCaptureBody(modalW-4),
				a.width,
				a.height,
				modalW,
			),
			a.width,
			a.height,
		)

	case modalPalette:
		modalW := clampInt(76, 30, maxInt(30, a.width-4))
		if modalW > a.width {
			modalW = a.width
		}
		return fitExactHeight(
			components.OverlayModal(
				a.styles,
				baseView,
				"PALETA DE COMANDOS & BUSCA",
				a.renderPaletteBody(modalW-4),
				a.width,
				a.height,
				modalW,
			),
			a.width,
			a.height,
		)

	case modalHelp:
		modalW := clampInt(74, 30, maxInt(30, a.width-4))
		if modalW > a.width {
			modalW = a.width
		}
		return fitExactHeight(
			components.OverlayModal(
				a.styles,
				baseView,
				"AJUDA GLOBAL & ATALHOS",
				a.renderHelpBody(modalW-4),
				a.width,
				a.height,
				modalW,
			),
			a.width,
			a.height,
		)
	}

	return baseView
}

// renderWorkspaceBase compõe o layout padrão de 3 regiões: Header fixo (1 linha),
// corpo do módulo ativo (height-2 linhas) e Footer dinâmico estilo which-key
// (1 linha), consumindo o cache do cofre sem I/O em View(), exibindo status
// discreto quando ativo e degradando com segurança em alturas extremas
// (RF-PSI-03, RF-TDAH-01, RNF-02, RNF-04).
func (a *App) renderWorkspaceBase() string {
	active := a.registry.Active()
	activeIdx := a.registry.ActiveIndex()
	if activeIdx < 0 {
		activeIdx = 0
	}

	moduleTitle := "WORKSPACE"
	subTabs := ""
	var hints []contracts.KeyHint
	if active != nil {
		moduleTitle = sanitizeRNF02(active.Title())
		if stp, ok := active.(contracts.SubTabsProvider); ok {
			subTabs = sanitizeRNF02(stp.SubTabsHeader())
		}
		hints = active.ContextualHints()
	}
	if len(hints) == 0 {
		hints = []contracts.KeyHint{
			{Key: "Alt+1..7/0", Desc: "Abas/Voltar"},
			{Key: "Ctrl+Space", Desc: "Captura"},
			{Key: "Ctrl+K", Desc: "Busca"},
			{Key: "?", Desc: "Ajuda"},
		}
	}

	a.mu.Lock()
	vaultStatus := a.vaultStatus
	autoLockSecs := a.vaultAutoLockSecs
	a.mu.Unlock()

	pomodoroText := a.formattedPomodoro()
	now := a.now
	if now.IsZero() {
		now = time.Now()
	}

	header := components.RenderHeader(
		a.styles,
		activeIdx,
		moduleTitle,
		subTabs,
		vaultStatus,
		autoLockSecs,
		a.ollamaOnline,
		sanitizeRNF02(a.ollamaModel),
		pomodoroText,
		now,
		a.width,
	)
	header = firstLine(header)

	if a.height == 1 {
		return fitExactHeight(header, a.width, 1)
	}

	effectiveHints := make([]contracts.KeyHint, 0, len(hints)+2)
	if a.statusText != "" {
		tag := "INFO"
		if a.statusIsErr {
			tag = "ERRO"
		}
		effectiveHints = append(effectiveHints, contracts.KeyHint{
			Key:  tag,
			Desc: a.statusText,
		})
	}
	hasGlobalTabHint := false
	for _, h := range hints {
		if strings.Contains(h.Key, "Alt+1") {
			hasGlobalTabHint = true
		}
		effectiveHints = append(effectiveHints, h)
	}
	if a.statusText == "" && !hasGlobalTabHint {
		effectiveHints = append(effectiveHints, contracts.KeyHint{
			Key:  "Alt+1..7/0",
			Desc: "Abas/Voltar",
		})
	}

	footer := components.RenderFooter(a.styles, effectiveHints, a.width)
	footer = firstLine(footer)

	if a.height == 2 {
		return header + "\n" + footer
	}

	innerHeight := a.height - 2
	body := ""
	if active != nil {
		body = active.View(a.width, innerHeight)
	}
	body = fitExactHeight(body, a.width, innerHeight)

	return header + "\n" + body + "\n" + footer
}

// renderTunnelBase renderiza o Modo Túnel ocultando header e footer para foco
// extremo (RF-TDAH-05). Delega a RenderTunnelView quando existe módulo
// TunnelCapable ou exibe um cartão centralizado de fallback limitado às
// dimensões reais da tela (RNF-04).
func (a *App) renderTunnelBase() string {
	if tc, _ := a.findTunnelCapable(); tc != nil {
		return fitExactHeight(tc.RenderTunnelView(a.width, a.height), a.width, a.height)
	}

	focusTitle := "Sem foco ativo selecionado"
	a.mu.Lock()
	hasPomo := a.hasPomodoro
	pomo := a.pomodoro
	a.mu.Unlock()
	if hasPomo && strings.TrimSpace(pomo.ActiveTitle) != "" {
		focusTitle = sanitizeRNF02(pomo.ActiveTitle)
	} else if active := a.registry.Active(); active != nil {
		focusTitle = fmt.Sprintf("Modulo ativo: %s", sanitizeRNF02(active.Title()))
	}

	pomoLine := "Timer: --:--"
	if txt := a.formattedPomodoro(); txt != "" {
		pomoLine = "Timer: " + txt
	}

	content := strings.Join([]string{
		"",
		"  [ MODO TUNEL - FOCO UNICO ]",
		"",
		"  > " + focusTitle,
		"  " + pomoLine,
		"",
		"  [F11 / Ctrl+F / Esc] Sair do Modo Tunel",
		"",
	}, "\n")

	cardW := a.width
	if a.width > 12 {
		cardW = a.width - 4
	} else if a.width > 4 {
		cardW = a.width - 2
	}
	if cardW > 64 {
		cardW = 64
	}

	cardH := a.height
	if a.height > 6 {
		cardH = a.height - 2
	}
	if cardH > 10 {
		cardH = 10
	}

	card := components.RenderCard(a.styles, "MODO TUNEL", content, cardW, cardH, true, "ctx_tdah")
	placed := lipgloss.Place(a.width, a.height, lipgloss.Center, lipgloss.Center, card)
	return fitExactHeight(placed, a.width, a.height)
}

// renderQuickCaptureBody renderiza o conteúdo interno do modal de Captura
// Rápida TDAH com pré-visualização em tempo real do contexto e @hoje (RF-TDAH-01).
func (a *App) renderQuickCaptureBody(contentWidth int) string {
	if contentWidth < 8 {
		contentWidth = 8
	}
	inputLine := a.quickInput.View(a.styles, contentWidth, "Digite tarefa ou ideia...")
	raw := strings.TrimSpace(a.quickInput.Value())

	previewLine := a.styles.TextMuted.Render("Destino: [TDAH]  Hoje: nao")
	if raw != "" {
		_, ctx, today, tags := ParseQuickCapture(raw, time.Now())
		todayLabel := "nao"
		if today {
			todayLabel = "sim (Calendario)"
		}
		tagInfo := ""
		if len(tags) > 0 {
			tagInfo = "  Tags: " + sanitizeRNF02(strings.Join(tags, ", "))
		}
		previewLine = a.styles.TextSecondary.Render(
			components.Truncate(fmt.Sprintf("Destino: [%s]  Hoje: %s%s", ctx, todayLabel, tagInfo), contentWidth),
		)
	}

	lines := []string{
		inputLine,
		"",
		previewLine,
		a.styles.TextMuted.Render(components.Truncate("Tags: #psi #doc #dev #tdah #arq @hoje", contentWidth)),
		a.styles.TextSecondary.Render(components.Truncate("[Enter] Salvar Inbox   [Esc] Cancelar", contentWidth)),
	}
	return strings.Join(lines, "\n")
}

// renderPaletteBody renderiza o campo de filtro, a lista rolável de comandos e
// resultados do SearchRegistry e as dicas de navegação da Paleta (RF-CORE-02).
func (a *App) renderPaletteBody(contentWidth int) string {
	if contentWidth < 8 {
		contentWidth = 8
	}
	inputLine := a.paletteInput.View(a.styles, contentWidth, "Filtrar comando ou buscar...")
	sep := a.styles.BorderMuted.Render(strings.Repeat("-", contentWidth))

	entries := a.paletteEntries()
	maxRows := 8
	if a.height > 20 {
		maxRows = 10
	}

	var rows []string
	if len(entries) == 0 {
		rows = append(rows, a.styles.TextMuted.Render("  (Nenhum comando ou resultado)"))
	} else {
		cursor := a.paletteCursor
		if cursor < 0 {
			cursor = 0
		}
		if cursor >= len(entries) {
			cursor = len(entries) - 1
		}
		start := 0
		if cursor >= maxRows {
			start = cursor - maxRows + 1
		}
		end := start + maxRows
		if end > len(entries) {
			end = len(entries)
		}
		for i := start; i < end; i++ {
			e := entries[i]
			prefix := "  "
			if i == cursor {
				prefix = "> "
			}
			text := components.Truncate(fmt.Sprintf("%s%s %s", prefix, e.badge, e.label), contentWidth)
			if i == cursor {
				rows = append(rows, a.styles.SelectedRow.Render(text))
			} else {
				rows = append(rows, a.styles.TextPrimary.Render(text))
			}
		}
	}

	footerHint := a.styles.TextMuted.Render(components.Truncate("[Up/Down] Mover  [Enter] Executar  [Esc] Fechar", contentWidth))

	out := make([]string, 0, 3+len(rows))
	out = append(out, inputLine, sep)
	out = append(out, rows...)
	out = append(out, sep, footerHint)
	return strings.Join(out, "\n")
}

// renderHelpBody renderiza o conteúdo do modal de ajuda unificando os atalhos
// globais e os atalhos contextuais do módulo ativo no momento (RNF-03).
func (a *App) renderHelpBody(contentWidth int) string {
	if contentWidth < 20 {
		contentWidth = 20
	}
	lines := []string{
		"ATALHOS GLOBAIS:",
		"  Alt+1..Alt+7   Alternar entre modulos (sem perder estado)",
		"  F9 / F10       Aba anterior / Proxima aba (TTY Linux)",
		"  Alt+0 / F12    Voltar para a ultima aba visitada",
		"  Ctrl+Space     Captura Rapida TDAH (Brain Dump)",
		"  Ctrl+K         Paleta de Comandos & Busca Global",
		"  F11 / Ctrl+F   Alternar Modo Tunel (Foco Unico)",
		"  ?              Abrir/fechar esta ajuda",
		"  Ctrl+C/Ctrl+Q  Encerrar aplicacao",
	}

	if active := a.registry.Active(); active != nil {
		hints := active.ContextualHints()
		if len(hints) > 0 {
			lines = append(lines, "", fmt.Sprintf("MODULO ATUAL (%s):", sanitizeRNF02(active.Title())))
			for _, h := range hints {
				lines = append(lines, fmt.Sprintf("  %-13s  %s", sanitizeRNF02(h.Key), sanitizeRNF02(h.Desc)))
			}
		}
	}

	lines = append(lines, "", "[Esc / ? / Enter] Fechar ajuda")
	for i := range lines {
		lines[i] = components.Truncate(lines[i], contentWidth)
	}
	return strings.Join(lines, "\n")
}

// formattedPomodoro formata o último estado do Pomodoro recebido via
// EvtPomodoroUpdated para exibição compacta no header ou Modo Túnel (RF-TDAH-04).
func (a *App) formattedPomodoro() string {
	a.mu.Lock()
	has := a.hasPomodoro
	p := a.pomodoro
	a.mu.Unlock()

	if !has || (!p.Running && p.RemainingSecs <= 0) {
		return ""
	}
	phase := sanitizeRNF02(strings.ToUpper(strings.TrimSpace(p.Phase)))
	if phase == "" {
		phase = "FOCUS"
	}
	mins := p.RemainingSecs / 60
	secs := p.RemainingSecs % 60
	if mins < 0 {
		mins = 0
	}
	if secs < 0 {
		secs = 0
	}
	if !p.Running {
		return fmt.Sprintf("%s %02d:%02d [PAUSA]", phase, mins, secs)
	}
	return fmt.Sprintf("%s %02d:%02d", phase, mins, secs)
}

// submitQuickCaptureCmd executa assincronamente (RNF-05) o fluxo completo da
// Captura Rápida TDAH (RF-TDAH-01, RF-CORE-04): extrai tags/contexto, persiste
// na Inbox, indexa na busca global (Ctrl+K), publica EvtQuickCaptureCreated e,
// caso @hoje/@today esteja presente, cria um bloco de 30min no Calendário e
// publica EvtTaskScheduled, retornando quickCaptureErrMsg em caso de falha na
// criação da tarefa ou do evento de agenda.
func (a *App) submitQuickCaptureCmd(raw string, now time.Time) tea.Cmd {
	return func() tea.Msg {
		title, ctx, today, tags := ParseQuickCapture(raw, now)
		if title == "" {
			title = raw
		}

		var dueDate *time.Time
		if today {
			d := now
			dueDate = &d
		}

		var taskID int64
		if a.tasks != nil {
			created, err := a.tasks.CreateTask(contracts.Task{
				Title:     title,
				Context:   ctx,
				Status:    contracts.TaskStatusInbox,
				Priority:  1,
				DueDate:   dueDate,
				CreatedAt: now,
			})
			if err != nil {
				return quickCaptureErrMsg{err: err}
			}
			taskID = created.ID
		}

		if a.search != nil {
			searchID := fmt.Sprintf("task:%d", taskID)
			if taskID == 0 {
				searchID = fmt.Sprintf("task:%d", now.UnixNano())
			}
			_ = a.search.Upsert(contracts.SearchItem{
				ID:         searchID,
				Module:     contracts.ModTDAH,
				EntityType: "task",
				Title:      title,
				Snippet:    fmt.Sprintf("[%s] %s", ctx, title),
				Tags:       tags,
			})
		}

		if a.bus != nil {
			a.bus.Publish(contracts.DomainEvent{
				Topic:     contracts.EvtQuickCaptureCreated,
				Source:    contracts.ModTDAH,
				Timestamp: now,
				Payload: contracts.QuickCapturePayload{
					TaskID:  taskID,
					Title:   title,
					Context: ctx,
					Today:   today,
					Tags:    tags,
				},
			})
		}

		if today && a.calendar != nil {
			// Agenda na próxima hora cheia do dia (ou às 23h se o próximo bloco viraria o dia).
			start := time.Date(now.Year(), now.Month(), now.Day(), now.Hour(), 0, 0, 0, now.Location()).Add(time.Hour)
			if start.Day() != now.Day() {
				start = time.Date(now.Year(), now.Month(), now.Day(), 23, 0, 0, 0, now.Location())
			}
			end := start.Add(30 * time.Minute)
			var linkedID *int64
			if taskID > 0 {
				id := taskID
				linkedID = &id
			}
			ev, err := a.calendar.CreateEvent(contracts.CalendarEvent{
				Title:        title,
				Context:      ctx,
				StartTime:    start,
				EndTime:      end,
				LinkedTaskID: linkedID,
			})
			if err != nil {
				return quickCaptureErrMsg{err: fmt.Errorf("tarefa salva, erro ao agendar @hoje: %w", err)}
			}
			if a.bus != nil {
				a.bus.Publish(contracts.DomainEvent{
					Topic:     contracts.EvtTaskScheduled,
					Source:    contracts.ModTDAH,
					Timestamp: now,
					Payload: contracts.TaskScheduledPayload{
						TaskID:    taskID,
						Title:     title,
						Context:   ctx,
						StartTime: ev.StartTime,
						EndTime:   ev.EndTime,
					},
				})
			}
		}

		return quickCaptureDoneMsg{
			taskID:  taskID,
			title:   title,
			context: ctx,
			today:   today,
		}
	}
}

// searchQueryCmd consulta o SearchRegistry em goroutine separada para alimentar
// a Paleta de Comandos sem bloquear a digitação (RF-CORE-02, RNF-05).
func (a *App) searchQueryCmd(query string) tea.Cmd {
	return func() tea.Msg {
		if a.search == nil {
			return paletteSearchResultMsg{query: query}
		}
		items, err := a.search.Query(query, 10)
		return paletteSearchResultMsg{
			query: query,
			items: items,
			err:   err,
		}
	}
}

// checkOllamaCmd sonda a disponibilidade do Ollama com timeout curto (1.5s) para
// atualizar o indicador do header sem travar o startup nem a UI (RNF-05, RNF-06).
func (a *App) checkOllamaCmd() tea.Cmd {
	return func() tea.Msg {
		if a.ai == nil {
			return ollamaStatusMsg{online: false}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
		defer cancel()
		online := a.ai.IsAvailable(ctx)
		model := ""
		if online {
			if models, err := a.ai.ListModels(ctx); err == nil && len(models) > 0 {
				model = models[0]
			}
		}
		return ollamaStatusMsg{online: online, model: model}
	}
}

// waitBusEventCmd aguarda em background pelo próximo sinal de eventSignal ou
// encerramento em quitCh, devolvendo busWakeupMsg ao loop do Bubble Tea ou nil
// ao encerrar para evitar vazamento permanente de goroutine (RNF-05).
func (a *App) waitBusEventCmd() tea.Cmd {
	return func() tea.Msg {
		if a.quitCh == nil {
			<-a.eventSignal
			return busWakeupMsg{}
		}
		select {
		case <-a.quitCh:
			return nil
		default:
		}
		select {
		case <-a.eventSignal:
			return busWakeupMsg{}
		case <-a.quitCh:
			return nil
		}
	}
}

// tickCmd agenda o próximo pulso de 1 segundo para o relógio do cabeçalho e
// sondagens periódicas de status do Ollama.
func (a *App) tickCmd() tea.Cmd {
	return tea.Tick(time.Second, func(t time.Time) tea.Msg {
		return coreTickMsg(t)
	})
}

// ParseQuickCapture interpreta o texto bruto digitado na Captura Rápida TDAH
// (Ctrl+Space), extraindo contexto (#psi, #doc, #dev, #tdah, #arq, #pessoal),
// marcador de agendamento imediato (@hoje ou @today) e tags adicionais para
// indexação (RF-TDAH-01). Tokens numéricos como "#14" são mantidos no título
// para preservar referências a issues/PRs. Quando nenhuma tag de contexto é
// informada, assume CtxTDAH por padrão.
func ParseQuickCapture(input string, now time.Time) (title string, context string, today bool, tags []string) {
	_ = now
	fields := strings.Fields(strings.TrimSpace(input))
	if len(fields) == 0 {
		return "", contracts.CtxTDAH, false, nil
	}

	context = contracts.CtxTDAH
	hasContext := false
	seenTags := make(map[string]bool)
	titleParts := make([]string, 0, len(fields))

	for _, tok := range fields {
		lower := strings.ToLower(tok)
		if lower == "@hoje" || lower == "@today" {
			today = true
			continue
		}
		if strings.HasPrefix(tok, "#") && len(tok) > 1 {
			tag := strings.TrimPrefix(lower, "#")
			// Hashtags puramente numéricas (ex.: #14) permanecem no título em vez de virarem tags.
			if isAllDigits(tag) {
				titleParts = append(titleParts, tok)
				continue
			}
			if !seenTags[tag] {
				seenTags[tag] = true
				tags = append(tags, tag)
			}
			// O primeiro marcador de domínio válido define o contexto da tarefa.
			if mapped, ok := mapContextTag(tag); ok && !hasContext {
				context = mapped
				hasContext = true
			}
			continue
		}
		titleParts = append(titleParts, tok)
	}

	title = strings.Join(titleParts, " ")
	return title, context, today, tags
}

// mapContextTag converte uma hashtag de domínio em minúsculas para a constante
// de contexto correspondente usada no TaskStore e CalendarStore (RF-CAL-02).
func mapContextTag(tag string) (string, bool) {
	switch tag {
	case "psi":
		return contracts.CtxPSI, true
	case "doc":
		return contracts.CtxDOC, true
	case "dev":
		return contracts.CtxDEV, true
	case "tdah":
		return contracts.CtxTDAH, true
	case "pessoal":
		return contracts.CtxPESSOAL, true
	case "arq":
		return "ARQ", true
	default:
		return "", false
	}
}

// isAllDigits verifica se s é não vazia e composta exclusivamente por dígitos ASCII.
func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// paletteEntryKind distingue comandos internos de resultados de busca na Paleta (RF-CORE-02).
type paletteEntryKind int

const (
	// paletteKindCommand identifica uma ação nativa ou salto direto para aba.
	paletteKindCommand paletteEntryKind = iota
	// paletteKindSearch identifica um item retornado pelo SearchRegistry.
	paletteKindSearch
)

// paletteCmdType enumera os comandos globais acionáveis pela Paleta (Ctrl+K).
type paletteCmdType int

const (
	// paletteCmdSwitchTab alterna para a aba de índice modIndex.
	paletteCmdSwitchTab paletteCmdType = iota
	// paletteCmdToggleTunnel ativa ou desativa o Modo Túnel (F11).
	paletteCmdToggleTunnel
	// paletteCmdLockVault tranca imediatamente o Cofre Clínico e publica EvtVaultLocked (RF-PSI-03).
	paletteCmdLockVault
	// paletteCmdCheckOllama dispara nova verificação de disponibilidade do Ollama (RNF-06).
	paletteCmdCheckOllama
	// paletteCmdQuickCapture abre o modal de Captura Rápida TDAH (RF-TDAH-01).
	paletteCmdQuickCapture
	// paletteCmdHelp abre o modal de Ajuda Global.
	paletteCmdHelp
)

// paletteEntry representa uma linha selecionável na lista da Paleta de Comandos.
type paletteEntry struct {
	// kind define se a entrada é comando global ou item de busca.
	kind paletteEntryKind
	// label é o texto exibido na linha da paleta.
	label string
	// badge é o prefixo categórico ([MOD], [CMD] ou [módulo]).
	badge string
	// cmdType identifica a ação quando kind == paletteKindCommand.
	cmdType paletteCmdType
	// modIndex guarda o índice da aba para paletteCmdSwitchTab.
	modIndex int
	// modID guarda o identificador do módulo associado ao comando.
	modID contracts.ModuleID
	// searchItem guarda o registro encontrado quando kind == paletteKindSearch.
	searchItem contracts.SearchItem
}

// paletteEntries combina os comandos globais filtrados pelo texto atual com os
// resultados vindos do SearchRegistry para exibição na Paleta (RF-CORE-02).
func (a *App) paletteEntries() []paletteEntry {
	q := strings.ToLower(strings.TrimSpace(a.paletteInput.Value()))

	var sysCmds []paletteEntry
	for i, m := range a.registry.All() {
		sysCmds = append(sysCmds, paletteEntry{
			kind:     paletteKindCommand,
			label:    fmt.Sprintf("Ir para [%d] %s", i+1, sanitizeRNF02(m.Title())),
			badge:    "[MOD]",
			cmdType:  paletteCmdSwitchTab,
			modIndex: i,
			modID:    m.ID(),
		})
	}
	sysCmds = append(sysCmds,
		paletteEntry{kind: paletteKindCommand, label: "Modo Tunel (F11)", badge: "[CMD]", cmdType: paletteCmdToggleTunnel},
		paletteEntry{kind: paletteKindCommand, label: "Trancar Cofre Clinico", badge: "[CMD]", cmdType: paletteCmdLockVault},
		paletteEntry{kind: paletteKindCommand, label: "Verificar Ollama", badge: "[CMD]", cmdType: paletteCmdCheckOllama},
		paletteEntry{kind: paletteKindCommand, label: "Captura Rapida TDAH (Ctrl+Space)", badge: "[CMD]", cmdType: paletteCmdQuickCapture},
		paletteEntry{kind: paletteKindCommand, label: "Ajuda Global (?)", badge: "[CMD]", cmdType: paletteCmdHelp},
	)

	var out []paletteEntry
	for _, cmd := range sysCmds {
		if q == "" ||
			strings.Contains(strings.ToLower(cmd.label), q) ||
			strings.Contains(strings.ToLower(string(cmd.modID)), q) ||
			strings.Contains(strings.ToLower(cmd.badge), q) {
			out = append(out, cmd)
		}
	}

	for _, item := range a.paletteResults {
		modBadge := sanitizeRNF02(string(item.Module))
		if modBadge == "" {
			modBadge = "ITEM"
		}
		entType := sanitizeRNF02(item.EntityType)
		if entType == "" {
			entType = "item"
		}
		out = append(out, paletteEntry{
			kind:       paletteKindSearch,
			label:      fmt.Sprintf("%s: %s", entType, sanitizeRNF02(item.Title)),
			badge:      fmt.Sprintf("[%s]", modBadge),
			searchItem: item,
		})
	}

	return out
}

// lineInput implementa um campo de edição de linha única compatível com RNF-02,
// evitando dependências extras e garantindo corte horizontal previsível com
// atalhos estilo readline (Ctrl+A/E/B/F/H/D/U/W, RNF-03).
type lineInput struct {
	// prompt é o prefixo fixo exibido antes do texto digitado (ex.: "> ").
	prompt string
	// runes armazena o buffer editável de caracteres.
	runes []rune
	// pos indica a posição atual do cursor em runes.
	pos int
	// focused controla se o campo aceita eventos de teclado.
	focused bool
}

// newLineInput cria um lineInput com o prompt informado.
func newLineInput(prompt string) lineInput {
	return lineInput{prompt: prompt}
}

// Focus ativa o recebimento de teclas no campo.
func (li *lineInput) Focus() {
	li.focused = true
}

// Blur desativa o recebimento de teclas no campo.
func (li *lineInput) Blur() {
	li.focused = false
}

// Reset limpa o conteúdo digitado e reposiciona o cursor no início.
func (li *lineInput) Reset() {
	li.runes = nil
	li.pos = 0
}

// Value devolve o texto atual como string.
func (li *lineInput) Value() string {
	return string(li.runes)
}

// SetValue substitui o texto do buffer e move o cursor para o final.
func (li *lineInput) SetValue(s string) {
	li.runes = []rune(s)
	li.pos = len(li.runes)
}

// Update processa teclas de edição e navegação no buffer quando focado (RNF-03).
func (li *lineInput) Update(msg tea.KeyMsg) {
	if !li.focused {
		return
	}
	switch msg.Type {
	case tea.KeyLeft, tea.KeyCtrlB:
		if li.pos > 0 {
			li.pos--
		}
	case tea.KeyRight, tea.KeyCtrlF:
		if li.pos < len(li.runes) {
			li.pos++
		}
	case tea.KeyHome, tea.KeyCtrlA:
		li.pos = 0
	case tea.KeyEnd, tea.KeyCtrlE:
		li.pos = len(li.runes)
	case tea.KeyBackspace, tea.KeyCtrlH:
		if li.pos > 0 {
			li.runes = append(li.runes[:li.pos-1], li.runes[li.pos:]...)
			li.pos--
		}
	case tea.KeyDelete, tea.KeyCtrlD:
		if li.pos < len(li.runes) {
			li.runes = append(li.runes[:li.pos], li.runes[li.pos+1:]...)
		}
	case tea.KeyCtrlU:
		if li.pos > 0 {
			li.runes = append([]rune{}, li.runes[li.pos:]...)
			li.pos = 0
		}
	case tea.KeyCtrlW:
		if li.pos > 0 {
			i := li.pos
			for i > 0 && unicode.IsSpace(li.runes[i-1]) {
				i--
			}
			for i > 0 && !unicode.IsSpace(li.runes[i-1]) {
				i--
			}
			li.runes = append(li.runes[:i], li.runes[li.pos:]...)
			li.pos = i
		}
	case tea.KeySpace:
		li.insertRunes([]rune{' '})
	case tea.KeyRunes:
		if len(msg.Runes) > 0 {
			li.insertRunes(msg.Runes)
		}
	}
}

// insertRunes sanitiza caracteres de controle, converte quebras/tabs em espaço
// e insere o texto na posição atual do cursor.
func (li *lineInput) insertRunes(in []rune) {
	cleaned := make([]rune, 0, len(in))
	for _, r := range in {
		if r == '\n' || r == '\r' || r == '\t' {
			cleaned = append(cleaned, ' ')
			continue
		}
		if r < 0x20 || r == 0x7f {
			continue
		}
		cleaned = append(cleaned, r)
	}
	if len(cleaned) == 0 {
		return
	}
	head := make([]rune, li.pos)
	copy(head, li.runes[:li.pos])
	tail := make([]rune, len(li.runes)-li.pos)
	copy(tail, li.runes[li.pos:])
	li.runes = append(append(head, cleaned...), tail...)
	li.pos += len(cleaned)
}

// View renderiza o campo com janela deslizante horizontal dentro de maxWidth,
// aplicando sanitizeRNF02 para evitar glifos incompatíveis em TTY (RNF-02).
func (li *lineInput) View(styles *ui.Styles, maxWidth int, placeholder string) string {
	prompt := styles.StateAI.Render(li.prompt)
	avail := maxWidth - len(li.prompt)
	if avail < 4 {
		avail = 4
	}
	cursorStyle := lipgloss.NewStyle().Reverse(true)

	if len(li.runes) == 0 {
		ph := components.Truncate(sanitizeRNF02(placeholder), avail-1)
		if ph == "" {
			return prompt + cursorStyle.Render(" ")
		}
		return prompt + cursorStyle.Render(" ") + styles.TextMuted.Render(ph)
	}

	start := 0
	if li.pos >= avail {
		start = li.pos - avail + 1
	}
	end := start + avail
	if end > len(li.runes) {
		end = len(li.runes)
	}
	vis := li.runes[start:end]
	cur := li.pos - start

	var b strings.Builder
	b.WriteString(prompt)
	if cur > 0 {
		b.WriteString(styles.TextPrimary.Render(sanitizeRNF02(string(vis[:cur]))))
	}
	if cur < len(vis) {
		b.WriteString(cursorStyle.Render(sanitizeRNF02(string(vis[cur : cur+1]))))
		if cur+1 < len(vis) {
			b.WriteString(styles.TextPrimary.Render(sanitizeRNF02(string(vis[cur+1:]))))
		}
	} else {
		b.WriteString(cursorStyle.Render(" "))
	}
	return b.String()
}

// firstLine extrai exclusivamente a primeira linha de s, protegendo o layout
// contra quebras acidentais em barras de cabeçalho e rodapé (RNF-04).
func firstLine(s string) string {
	s = strings.TrimRight(s, "\n")
	if idx := strings.IndexByte(s, '\n'); idx >= 0 {
		return s[:idx]
	}
	return s
}

// fitExactHeight normaliza a saída s para ter exatamente height linhas e
// largura máxima maxWidth, evitando estouro ou corrupção do buffer ao
// redimensionar o terminal (RNF-04).
func fitExactHeight(s string, maxWidth, height int) string {
	if height <= 0 {
		return ""
	}
	var lines []string
	if s == "" {
		lines = make([]string, 0, height)
	} else {
		lines = strings.Split(strings.TrimSuffix(s, "\n"), "\n")
	}
	if len(lines) > height {
		lines = lines[:height]
	}
	for i := range lines {
		if maxWidth > 0 && lipgloss.Width(lines[i]) > maxWidth {
			lines[i] = components.Truncate(lines[i], maxWidth)
		}
	}
	for len(lines) < height {
		lines = append(lines, "")
	}
	return strings.Join(lines, "\n")
}

// sanitizeRNF02 converte textos dinâmicos (ex.: títulos ou itens de busca)
// para o conjunto permitido pelo RNF-02: ASCII imprimível, quebras/tabs,
// Box-Drawing (U+2500..U+257F) e Block Elements (U+2580..U+259F). Caracteres
// acentuados são transliterados e glifos incompatíveis viram espaço para nunca
// renderizar '□' em TTYs Linux (RNF-01, RNF-02).
func sanitizeRNF02(s string) string {
	if s == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case (r >= 0x20 && r <= 0x7E) || r == '\n' || r == '\t':
			b.WriteRune(r)
		case r >= 0x2500 && r <= 0x257F:
			b.WriteRune(r)
		case r >= 0x2580 && r <= 0x259F:
			b.WriteRune(r)
		default:
			if ascii, ok := asciiTranslit[r]; ok {
				b.WriteString(ascii)
			} else {
				b.WriteByte(' ')
			}
		}
	}
	return b.String()
}

// asciiTranslit mapeia vogais acentuadas, cedilha e pontuação tipográfica para
// equivalentes ASCII seguros na renderização RNF-02.
var asciiTranslit = map[rune]string{
	'á': "a", 'à': "a", 'â': "a", 'ã': "a", 'ä': "a",
	'Á': "A", 'À': "A", 'Â': "A", 'Ã': "A", 'Ä': "A",
	'é': "e", 'è': "e", 'ê': "e", 'ë': "e",
	'É': "E", 'È': "E", 'Ê': "E", 'Ë': "E",
	'í': "i", 'ì': "i", 'î': "i", 'ï': "i",
	'Í': "I", 'Ì': "I", 'Î': "I", 'Ï': "I",
	'ó': "o", 'ò': "o", 'ô': "o", 'õ': "o", 'ö': "o",
	'Ó': "O", 'Ò': "O", 'Ô': "O", 'Õ': "O", 'Ö': "O",
	'ú': "u", 'ù': "u", 'û': "u", 'ü': "u",
	'Ú': "U", 'Ù': "U", 'Û': "U", 'Ü': "U",
	'ç': "c", 'Ç': "C",
	'ñ': "n", 'Ñ': "N",
	'—': "-", '–': "-", '•': "*", '…': "...",
}

// clampInt restringe v ao intervalo fechado [minVal, maxVal].
func clampInt(v, minVal, maxVal int) int {
	if v < minVal {
		return minVal
	}
	if v > maxVal {
		return maxVal
	}
	return v
}

// maxInt retorna o maior entre os inteiros a e b.
func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
