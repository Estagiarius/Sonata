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

type modalMode int

const (
	modalNone modalMode = iota
	modalQuickCapture
	modalPalette
	modalHelp
)

// AppConfig wires all dependencies required by the root Bubble Tea model.
type AppConfig struct {
	Styles        *ui.Styles
	Bus           *InMemoryBus
	Registry      *Registry
	Tasks         contracts.TaskStore
	Calendar      contracts.CalendarStore
	Search        contracts.SearchRegistry
	Vault         contracts.ClinicalVault
	AI            contracts.AIService
	InitialWidth  int
	InitialHeight int
}

// App is the root Bubble Tea model managing modules, global keybindings, modals, and event routing.
type App struct {
	styles   *ui.Styles
	bus      *InMemoryBus
	registry *Registry
	tasks    contracts.TaskStore
	calendar contracts.CalendarStore
	search   contracts.SearchRegistry
	vault    contracts.ClinicalVault
	ai       contracts.AIService

	width      int
	height     int
	modal      modalMode
	tunnelMode bool

	quickInput     lineInput
	paletteInput   lineInput
	paletteCursor  int
	paletteResults []contracts.SearchItem

	ollamaOnline bool
	ollamaModel  string
	now          time.Time
	tickCount    int

	mu          sync.Mutex
	pomodoro    contracts.PomodoroStatusPayload
	hasPomodoro bool
	pendingNavs []contracts.NavigateModulePayload
	eventSignal chan struct{}
}

type coreTickMsg time.Time
type busWakeupMsg struct{}

type ollamaStatusMsg struct {
	online bool
	model  string
}

type paletteSearchResultMsg struct {
	query string
	items []contracts.SearchItem
	err   error
}

type quickCaptureDoneMsg struct {
	taskID  int64
	title   string
	context string
	today   bool
}

type quickCaptureErrMsg struct {
	err error
}

// NewApp constructs a root App model from cfg.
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
	}

	if app.bus != nil {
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
	}

	return app
}

func (a *App) notifyBusSignal() {
	select {
	case a.eventSignal <- struct{}{}:
	default:
	}
}

// Registry returns the underlying module registry.
func (a *App) Registry() *Registry {
	return a.registry
}

// Bus returns the configured event bus.
func (a *App) Bus() *InMemoryBus {
	return a.bus
}

// IsTunnelMode reports whether distraction-free Tunnel Mode is active.
func (a *App) IsTunnelMode() bool {
	return a.tunnelMode
}

// Init implements tea.Model.
func (a *App) Init() tea.Cmd {
	var cmds []tea.Cmd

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

// Update implements tea.Model.
func (a *App) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmds []tea.Cmd

	if navCmd := a.drainPendingNavs(); navCmd != nil {
		cmds = append(cmds, navCmd)
	}

	switch m := msg.(type) {
	case tea.WindowSizeMsg:
		a.width = m.Width
		a.height = m.Height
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
		if a.bus != nil {
			cmds = append(cmds, a.waitBusEventCmd())
		}

	case coreTickMsg:
		a.now = time.Time(m)
		a.tickCount++
		if a.ai != nil && a.tickCount%30 == 0 {
			cmds = append(cmds, a.checkOllamaCmd())
		}
		cmds = append(cmds, a.tickCmd())

	case ollamaStatusMsg:
		a.ollamaOnline = m.online
		a.ollamaModel = m.model

	case paletteSearchResultMsg:
		if m.query == a.paletteInput.Value() && m.err == nil {
			a.paletteResults = m.items
			entries := a.paletteEntries()
			if len(entries) == 0 {
				a.paletteCursor = 0
			} else if a.paletteCursor >= len(entries) {
				a.paletteCursor = len(entries) - 1
			}
		}

	case quickCaptureDoneMsg, quickCaptureErrMsg:
		// Processed asynchronously; EventBus notifies interested modules.

	case tea.KeyMsg:
		if IsQuitKey(m) {
			return a, tea.Quit
		}
		if cmd := a.handleKeyMsg(m); cmd != nil {
			cmds = append(cmds, cmd)
		}

	case tea.MouseMsg:
		if a.modal == modalNone {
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
		// Forward async module/domain messages to all registered modules so
		// background commands keep working even after switching tabs.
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

	return a, tea.Batch(cmds...)
}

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

	if IsTunnelKey(msg) {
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

	if IsHelpKey(msg) {
		capturing := false
		if active := a.registry.Active(); active != nil {
			if icc, ok := active.(contracts.InputCaptureChecker); ok && icc.IsCapturingText() {
				capturing = true
			}
		}
		if !capturing {
			a.modal = modalHelp
			return nil
		}
	}

	if a.tunnelMode {
		if tc, tcIdx := a.findTunnelCapable(); tc != nil && tcIdx >= 0 {
			updated, cmd := tc.(contracts.WorkspaceModule).Update(msg)
			a.registry.UpdateModule(tcIdx, updated)
			return cmd
		}
		if msg.Type == tea.KeyEsc {
			a.exitTunnelMode()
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

func (a *App) executePaletteSelection(entries []paletteEntry) tea.Cmd {
	a.modal = modalNone
	a.paletteInput.Blur()
	a.paletteInput.Reset()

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
			return a.switchToID(sel.searchItem.Module)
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
			if a.bus != nil {
				a.bus.Publish(contracts.DomainEvent{
					Topic:     contracts.EvtVaultLocked,
					Source:    contracts.ModHealthPsi,
					Timestamp: time.Now(),
				})
			}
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

func (a *App) switchToIndex(idx int) tea.Cmd {
	prev, next, changed := a.registry.SwitchToIndex(idx)
	if !changed {
		return nil
	}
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

func (a *App) switchToID(id contracts.ModuleID) tea.Cmd {
	idx := a.registry.IndexByID(id)
	if idx < 0 {
		return nil
	}
	return a.switchToIndex(idx)
}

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
		}
	}
	return tea.Batch(cmds...)
}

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

func (a *App) toggleTunnelMode() {
	a.tunnelMode = !a.tunnelMode
	if tc, _ := a.findTunnelCapable(); tc != nil {
		tc.SetTunnelMode(a.tunnelMode)
	}
}

func (a *App) exitTunnelMode() {
	if !a.tunnelMode {
		return
	}
	a.tunnelMode = false
	if tc, _ := a.findTunnelCapable(); tc != nil {
		tc.SetTunnelMode(false)
	}
}

// View implements tea.Model, rendering strictly within configured width and height.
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
			{Key: "Alt+1..7", Desc: "Modulos"},
			{Key: "Ctrl+Space", Desc: "Captura"},
			{Key: "Ctrl+K", Desc: "Busca"},
			{Key: "?", Desc: "Ajuda"},
		}
	}

	vaultStatus := contracts.VaultDiskMissing
	autoLockSecs := 0
	if a.vault != nil {
		vaultStatus = a.vault.Status()
		if vaultStatus == contracts.VaultUnlocked {
			autoLockSecs = a.vault.RemainingLockSeconds()
		}
	}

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

	footer := components.RenderFooter(a.styles, hints, a.width)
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

	cardW := clampInt(64, 28, maxInt(28, a.width-4))
	cardH := clampInt(10, 6, maxInt(6, a.height-2))
	card := components.RenderCard(a.styles, "MODO TUNEL", content, cardW, cardH, true, "ctx_tdah")
	placed := lipgloss.Place(a.width, a.height, lipgloss.Center, lipgloss.Center, card)
	return fitExactHeight(placed, a.width, a.height)
}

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

func (a *App) renderHelpBody(contentWidth int) string {
	if contentWidth < 20 {
		contentWidth = 20
	}
	lines := []string{
		"ATALHOS GLOBAIS:",
		"  Alt+1..Alt+7   Alternar entre modulos (sem perder estado)",
		"  F9 / F10       Aba anterior / Proxima aba (TTY Linux)",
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
			if err == nil && a.bus != nil {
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

func (a *App) waitBusEventCmd() tea.Cmd {
	return func() tea.Msg {
		<-a.eventSignal
		return busWakeupMsg{}
	}
}

func (a *App) tickCmd() tea.Cmd {
	return tea.Tick(time.Second, func(t time.Time) tea.Msg {
		return coreTickMsg(t)
	})
}

// ParseQuickCapture parses a raw quick capture input string for inline context tags
// (#psi, #doc, #dev, #tdah, #arq, #pessoal), today marker (@hoje), and additional #tags.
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
			if isAllDigits(tag) {
				titleParts = append(titleParts, tok)
				continue
			}
			if !seenTags[tag] {
				seenTags[tag] = true
				tags = append(tags, tag)
			}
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

type paletteEntryKind int

const (
	paletteKindCommand paletteEntryKind = iota
	paletteKindSearch
)

type paletteCmdType int

const (
	paletteCmdSwitchTab paletteCmdType = iota
	paletteCmdToggleTunnel
	paletteCmdLockVault
	paletteCmdCheckOllama
	paletteCmdQuickCapture
	paletteCmdHelp
)

type paletteEntry struct {
	kind       paletteEntryKind
	label      string
	badge      string
	cmdType    paletteCmdType
	modIndex   int
	modID      contracts.ModuleID
	searchItem contracts.SearchItem
}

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

// lineInput is an ASCII-safe single-line text buffer with cursor editing.
type lineInput struct {
	prompt  string
	runes   []rune
	pos     int
	focused bool
}

func newLineInput(prompt string) lineInput {
	return lineInput{prompt: prompt}
}

func (li *lineInput) Focus() {
	li.focused = true
}

func (li *lineInput) Blur() {
	li.focused = false
}

func (li *lineInput) Reset() {
	li.runes = nil
	li.pos = 0
}

func (li *lineInput) Value() string {
	return string(li.runes)
}

func (li *lineInput) SetValue(s string) {
	li.runes = []rune(s)
	li.pos = len(li.runes)
}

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

func firstLine(s string) string {
	s = strings.TrimRight(s, "\n")
	if idx := strings.IndexByte(s, '\n'); idx >= 0 {
		return s[:idx]
	}
	return s
}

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

func clampInt(v, minVal, maxVal int) int {
	if v < minVal {
		return minVal
	}
	if v > maxVal {
		return maxVal
	}
	return v
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
