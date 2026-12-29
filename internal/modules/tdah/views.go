package tdah

import (
	"fmt"
	"strings"
	"unicode"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"tui-workspace/internal/contracts"
	"tui-workspace/internal/ui"
	"tui-workspace/internal/ui/components"
)

// View renderiza o Modo Túnel (quando ativo) ou a grade principal de 3 painéis
// com eventual modal sobreposto respeitando exatamente width x height e RNF-02/RNF-04.
func (m *Module) View(width, height int) string {
	if width <= 0 || height <= 0 {
		return ""
	}
	if m.tunnelMode {
		return m.RenderTunnelView(width, height)
	}

	base := m.renderMainGrid(width, height)

	switch m.mode {
	case modeFocusPicker:
		modalW := clampInt(64, 28, maxInt(28, width-4))
		if modalW > width {
			modalW = width
		}
		return fitExactBox(
			components.OverlayModal(
				m.styles,
				base,
				"SELECIONAR FOCO (MAX. 3)",
				m.renderFocusPickerBody(modalW-4, height-6),
				width,
				height,
				modalW,
			),
			width,
			height,
		)

	case modeInboxTriage:
		modalW := clampInt(68, 28, maxInt(28, width-4))
		if modalW > width {
			modalW = width
		}
		return fitExactBox(
			components.OverlayModal(
				m.styles,
				base,
				"TRIAGEM DA INBOX (TDAH)",
				m.renderInboxTriageBody(modalW-4, height-6),
				width,
				height,
				modalW,
			),
			width,
			height,
		)

	case modeRitual:
		modalW := clampInt(72, 30, maxInt(30, width-4))
		if modalW > width {
			modalW = width
		}
		return fitExactBox(
			components.OverlayModal(
				m.styles,
				base,
				"RITUAL DE ENCERRAMENTO",
				m.renderRitualBody(modalW-4, height-6),
				width,
				height,
				modalW,
			),
			width,
			height,
		)

	case modeAddSubtask:
		modalW := clampInt(62, 26, maxInt(26, width-4))
		if modalW > width {
			modalW = width
		}
		body := strings.Join([]string{
			m.styles.TextSecondary.Render(components.Truncate("Foco: "+sanitizeRNF02(m.subtaskParent.Title), maxInt(8, modalW-4))),
			"",
			m.textInput.View(m.styles, maxInt(8, modalW-4), "Descreva o proximo micro-passo..."),
			"",
			m.styles.TextMuted.Render("[Enter] Adicionar   [Esc] Cancelar"),
		}, "\n")
		return fitExactBox(
			components.OverlayModal(m.styles, base, "NOVO MICRO-PASSO", body, width, height, modalW),
			width,
			height,
		)

	case modeNewTask:
		modalW := clampInt(62, 26, maxInt(26, width-4))
		if modalW > width {
			modalW = width
		}
		dest := "Backlog TODO (3 focos ja ocupados)"
		if len(m.focusTasks) < maxDailyFocuses {
			dest = fmt.Sprintf("Focos de Hoje (%d/3)", len(m.focusTasks))
		}
		body := strings.Join([]string{
			m.styles.TextSecondary.Render(components.Truncate("Destino: "+dest, maxInt(8, modalW-4))),
			"",
			m.textInput.View(m.styles, maxInt(8, modalW-4), "Titulo da tarefa..."),
			"",
			m.styles.TextMuted.Render("[Enter] Criar   [Esc] Cancelar"),
		}, "\n")
		return fitExactBox(
			components.OverlayModal(m.styles, base, "NOVA TAREFA (TDAH)", body, width, height, modalW),
			width,
			height,
		)

	case modeAddRoutine:
		modalW := clampInt(60, 26, maxInt(26, width-4))
		if modalW > width {
			modalW = width
		}
		body := strings.Join([]string{
			m.styles.TextSecondary.Render("Item recorrente com reset diario automatico:"),
			"",
			m.textInput.View(m.styles, maxInt(8, modalW-4), "Ex.: Hidratacao e revisao do dia"),
			"",
			m.styles.TextMuted.Render("[Enter] Salvar Rotina   [Esc] Cancelar"),
		}, "\n")
		return fitExactBox(
			components.OverlayModal(m.styles, base, "NOVA ROTINA DIARIA", body, width, height, modalW),
			width,
			height,
		)
	}

	return fitExactBox(base, width, height)
}

// renderMainGrid organiza a tela normal em coluna esquerda (Os 3 Focos de Hoje)
// e coluna direita dividida entre Rotinas Diárias e Tarefas Zumbis (RF-TDAH-02, RF-TDAH-06, RF-TDAH-07, RNF-04).
func (m *Module) renderMainGrid(width, height int) string {
	if width < 10 {
		card := components.RenderCard(m.styles, "TDAH", m.renderFocusPanelBody(maxInt(1, width-4), maxInt(1, height-2)), width, height, true, "ctx_tdah")
		return fitExactBox(card, width, height)
	}

	var rightW int
	if width >= 78 {
		rightW = (width * 42) / 100
		if rightW < 34 {
			rightW = 34
		}
	} else {
		rightW = (width - 1) / 2
	}
	leftW := width - 1 - rightW
	if leftW < 10 {
		leftW = (width - 1) / 2
		rightW = width - 1 - leftW
	}

	topRightH := height / 2
	if topRightH < 3 && height >= 6 {
		topRightH = 3
	}
	if topRightH < 1 {
		topRightH = 1
	}
	botRightH := height - topRightH
	if botRightH < 1 {
		botRightH = 1
		if topRightH > 1 {
			topRightH = height - 1
		}
	}

	leftBody := m.renderFocusPanelBody(maxInt(1, leftW-4), maxInt(1, height-2))
	routinesBody := m.renderRoutinesPanelBody(maxInt(1, rightW-4), maxInt(1, topRightH-2))
	zombiesBody := m.renderZombiesPanelBody(maxInt(1, rightW-4), maxInt(1, botRightH-2))

	leftCard := components.RenderCard(
		m.styles,
		"OS 3 FOCOS DE HOJE (MAX. 3)",
		leftBody,
		leftW,
		height,
		m.activePanel == panelFocus,
		"ctx_tdah",
	)
	topRightCard := components.RenderCard(
		m.styles,
		"ROTINAS DIARIAS (RESET)",
		routinesBody,
		rightW,
		topRightH,
		m.activePanel == panelRoutines,
		"ctx_tdah",
	)
	botRightCard := components.RenderCard(
		m.styles,
		"TAREFAS ZUMBIS (ADIADAS)",
		zombiesBody,
		rightW,
		botRightH,
		m.activePanel == panelZombies,
		"ctx_tdah",
	)

	leftLines := strings.Split(leftCard, "\n")
	rightLines := append(strings.Split(topRightCard, "\n"), strings.Split(botRightCard, "\n")...)

	rows := make([]string, height)
	for i := 0; i < height; i++ {
		l := ""
		r := ""
		if i < len(leftLines) {
			l = leftLines[i]
		}
		if i < len(rightLines) {
			r = rightLines[i]
		}
		rows[i] = l + " " + r
	}
	return strings.Join(rows, "\n")
}

// renderFocusPanelBody monta o painel principal com eventual alerta de baixa energia
// (RF-PSI-05/RF-CORE-04), árvore dos 3 focos e micro-passos, barra Pomodoro e resumo da Inbox.
func (m *Module) renderFocusPanelBody(innerW, innerH int) string {
	if innerH <= 0 || innerW <= 0 {
		return ""
	}

	var topAlerts []string
	if energy, ok := m.snapshotEnergy(); ok && (energy.Date == "" || energy.Date == m.todayStr()) && (energy.EnergyLevel <= 2 || energy.SleepHours < 6) {
		alert := fmt.Sprintf("[!] Baixa energia (E:%d/5 S:%.1fh): 1-2 focos leves", energy.EnergyLevel, energy.SleepHours)
		if lipgloss.Width(alert) > innerW {
			alert = "[!] Baixa energia: prefira 1-2 focos leves"
		}
		if lipgloss.Width(alert) > innerW {
			alert = "[!] Baixa energia: 1-2 focos leves"
		}
		topAlerts = append(topAlerts, m.styles.StateWarn.Render(components.Truncate(alert, innerW)))
	}

	var bottomLines []string
	if m.aiLoading {
		spin := components.SpinnerFrame(m.spinnerTick)
		bottomLines = append(bottomLines, m.styles.StateAI.Render(components.Truncate(fmt.Sprintf("[%s] Gerando 3 micro-passos...", spin), innerW)))
	} else if m.statusMsg != "" {
		st := m.styles.StateOK
		if m.statusIsErr {
			st = m.styles.StateWarn
		}
		bottomLines = append(bottomLines, st.Render(components.Truncate(m.statusMsg, innerW)))
	}

	inboxCount := len(m.effectiveInboxTasks())
	if innerH >= 8 {
		infoLine := fmt.Sprintf("Inbox: %d [i] | [v] Focos (%d/3) | [r] Ritual", inboxCount, len(m.focusTasks))
		bottomLines = append(bottomLines, m.styles.TextMuted.Render(components.Truncate(infoLine, innerW)))
	}

	bottomLines = append(bottomLines, m.renderTimerLine(innerW))
	if innerH >= 6 {
		hintLine := "[a] Passo [b] IA [p] Adiar [t] Timer [c] Ciclo"
		bottomLines = append(bottomLines, m.styles.TextSecondary.Render(components.Truncate(hintLine, innerW)))
	}

	availRows := innerH - len(topAlerts) - len(bottomLines)
	if availRows < 1 {
		availRows = 1
	}

	var taskLines []string
	rows := m.visibleFocusRows()
	if len(rows) == 0 {
		taskLines = append(taskLines, m.styles.TextMuted.Render(components.Truncate("(Nenhum foco ativo para hoje)", innerW)))
		taskLines = append(taskLines, m.styles.TextSecondary.Render(components.Truncate("[v] Escolher focos   [n] Novo foco", innerW)))
		if inboxCount > 0 {
			taskLines = append(taskLines, m.styles.StateAI.Render(components.Truncate(fmt.Sprintf("%d item(ns) na Inbox -> [i] Triar", inboxCount), innerW)))
		}
	} else {
		focusNumByID := make(map[int64]int, len(m.focusTasks))
		for i, ft := range m.focusTasks {
			focusNumByID[ft.ID] = i + 1
		}

		start := 0
		if m.focusCursor >= availRows {
			start = m.focusCursor - availRows + 1
		}
		end := start + availRows
		if end > len(rows) {
			end = len(rows)
		}

		for idx := start; idx < end; idx++ {
			r := rows[idx]
			selected := m.activePanel == panelFocus && idx == m.focusCursor
			taskLines = append(taskLines, m.renderFocusRowLine(r, focusNumByID[r.task.ID], selected, innerW))
		}
	}

	out := make([]string, 0, innerH)
	out = append(out, topAlerts...)
	out = append(out, taskLines...)

	for len(out)+len(bottomLines) < innerH {
		out = append(out, "")
	}
	if len(out)+len(bottomLines) > innerH {
		keep := innerH - len(bottomLines)
		if keep < 0 {
			keep = 0
		}
		out = out[:keep]
	}
	out = append(out, bottomLines...)
	if len(out) > innerH {
		out = out[:innerH]
	}
	return strings.Join(out, "\n")
}

// renderFocusRowLine formata uma tarefa principal (numerada 1..3 com badge de contexto)
// ou um micro-passo filho com conector Box-Drawing (`└─ `) compatível com RNF-02 (RF-TDAH-02, RF-TDAH-03).
func (m *Module) renderFocusRowLine(r focusRow, focusNum int, selected bool, innerW int) string {
	prefix := "  "
	if selected {
		prefix = "> "
	}

	isTimerTarget := m.timerRunning && m.activeTimerID == r.task.ID

	if r.isSubtask {
		box := "[ ]"
		boxStyle := m.styles.TextMuted
		titleStyle := m.styles.TextSecondary
		if r.task.Status == contracts.TaskStatusDone {
			box = "[x]"
			boxStyle = m.styles.StateOK
			titleStyle = m.styles.TextMuted
		} else if isTimerTarget || selected {
			box = "[>]"
			boxStyle = m.styles.CtxTDAH
			titleStyle = m.styles.TextPrimary
		}

		branch := "   \u2514\u2500 "
		availTitle := innerW - lipgloss.Width(prefix) - lipgloss.Width(branch) - lipgloss.Width(box) - 1
		if availTitle < 1 {
			availTitle = 1
		}
		title := components.Truncate(sanitizeRNF02(r.task.Title), availTitle)

		if selected {
			plain := components.Truncate(prefix+branch+box+" "+sanitizeRNF02(r.task.Title), innerW)
			return m.styles.SelectedRow.Render(plain)
		}
		return m.styles.TextMuted.Render(prefix+branch) + boxStyle.Render(box) + " " + titleStyle.Render(title)
	}

	box := "[ ]"
	boxStyle := m.styles.TextSecondary
	if r.task.Status == contracts.TaskStatusDone {
		box = "[x]"
		boxStyle = m.styles.StateOK
	} else if isTimerTarget || (!m.timerRunning && selected) || (!m.timerRunning && m.activePanel != panelFocus && focusNum == 1) {
		box = "[>]"
		boxStyle = m.styles.CtxTDAH
	}

	numLabel := fmt.Sprintf("%d. ", focusNum)
	badge := m.styles.ContextBadge(r.task.Context)
	badgeW := lipgloss.Width(badge)

	leftFixedW := lipgloss.Width(prefix) + lipgloss.Width(numLabel) + lipgloss.Width(box) + 1
	availTitle := innerW - leftFixedW - badgeW - 1
	if availTitle < 4 {
		availTitle = 4
	}
	title := components.Truncate(sanitizeRNF02(r.task.Title), availTitle)
	gap := innerW - leftFixedW - lipgloss.Width(title) - badgeW
	if gap < 1 {
		gap = 1
	}

	if selected {
		plain := fmt.Sprintf("%s%s%s %s%s%s", prefix, numLabel, box, title, strings.Repeat(" ", gap), badge)
		return m.styles.SelectedRow.Render(components.Truncate(plain, innerW))
	}

	ctxStyle := m.styles.ContextStyle(r.task.Context)
	return m.styles.TextPrimary.Render(prefix+numLabel) +
		boxStyle.Render(box) + " " +
		m.styles.TextPrimary.Render(title) +
		strings.Repeat(" ", gap) +
		ctxStyle.Render(badge)
}

// renderTimerLine renderiza a barra visual de progresso em blocos do Pomodoro com
// tempo restante, fase [F]/[B] e estado ON/PAUSA (RF-TDAH-04, RNF-02).
func (m *Module) renderTimerLine(innerW int) string {
	total := m.totalSecs
	if total <= 0 {
		total = m.currentPhaseTotalSecs()
	}
	rem := m.remainingSecs
	if rem < 0 {
		rem = 0
	}
	if rem > total {
		rem = total
	}
	elapsed := total - rem
	pct := 0.0
	if total > 0 {
		pct = (float64(elapsed) / float64(total)) * 100.0
	}

	phaseCode := "F"
	if strings.EqualFold(m.timerPhase, "BREAK") {
		phaseCode = "B"
	}
	stateStr := "PAUSA"
	if m.timerRunning {
		stateStr = "ON"
	}

	label := fmt.Sprintf("%02d:%02d/%02d:%02d [%s:%s]", rem/60, rem%60, total/60, total%60, phaseCode, stateStr)
	prefix := "Timer: "
	barW := innerW - lipgloss.Width(prefix) - 1 - lipgloss.Width(label)
	if barW > 20 {
		barW = 20
	}
	if barW < 6 {
		return m.styles.CtxTDAH.Render(components.Truncate(prefix+label, innerW))
	}
	return m.styles.TextSecondary.Render(prefix) + components.RenderProgress(m.styles, pct, barW, label)
}

// renderRoutinesPanelBody desenha o checklist diário de rotinas recorrentes com checkboxes
// e rolagem automática ao cursor (RF-TDAH-06).
func (m *Module) renderRoutinesPanelBody(innerW, innerH int) string {
	if innerH <= 0 || innerW <= 0 {
		return ""
	}
	if len(m.routines) == 0 {
		lines := []string{
			m.styles.TextMuted.Render(components.Truncate("(Sem rotinas hoje)", innerW)),
			m.styles.TextSecondary.Render(components.Truncate("[n] Adicionar rotina", innerW)),
		}
		return strings.Join(lines, "\n")
	}

	reserveHint := 0
	if innerH >= 3 {
		reserveHint = 1
	}
	listH := innerH - reserveHint
	start := 0
	if m.routineCursor >= listH {
		start = m.routineCursor - listH + 1
	}
	end := start + listH
	if end > len(m.routines) {
		end = len(m.routines)
	}

	var lines []string
	for i := start; i < end; i++ {
		r := m.routines[i]
		selected := m.activePanel == panelRoutines && i == m.routineCursor
		prefix := "  "
		if selected {
			prefix = "> "
		}
		box := "[ ]"
		boxStyle := m.styles.TextSecondary
		titleStyle := m.styles.TextPrimary
		if r.Done {
			box = "[x]"
			boxStyle = m.styles.StateOK
			titleStyle = m.styles.TextMuted
		}

		avail := innerW - 6
		if avail < 1 {
			avail = 1
		}
		title := components.Truncate(sanitizeRNF02(r.Title), avail)
		if selected {
			lines = append(lines, m.styles.SelectedRow.Render(components.Truncate(prefix+box+" "+title, innerW)))
		} else {
			lines = append(lines, m.styles.TextPrimary.Render(prefix)+boxStyle.Render(box)+" "+titleStyle.Render(title))
		}
	}

	if reserveHint == 1 {
		for len(lines) < innerH-1 {
			lines = append(lines, "")
		}
		lines = append(lines, m.styles.TextMuted.Render(components.Truncate("[Space] Marcar  [n] Nova rotina", innerW)))
	}
	return strings.Join(lines, "\n")
}

// renderZombiesPanelBody lista as tarefas adiadas >= 3 vezes com badge [!] e
// contagem de adiamentos, oferecendo atalhos de quebra ou arquivamento (RF-TDAH-07).
func (m *Module) renderZombiesPanelBody(innerW, innerH int) string {
	if innerH <= 0 || innerW <= 0 {
		return ""
	}
	if len(m.zombieTasks) == 0 {
		lines := []string{
			m.styles.StateOK.Render(components.Truncate("(Nenhuma tarefa zumbi!)", innerW)),
			m.styles.TextMuted.Render(components.Truncate("Adiadas >= 3x aparecem aqui.", innerW)),
		}
		return strings.Join(lines, "\n")
	}

	reserveHint := 0
	if innerH >= 3 {
		reserveHint = 1
	}
	listH := innerH - reserveHint
	start := 0
	if m.zombieCursor >= listH {
		start = m.zombieCursor - listH + 1
	}
	end := start + listH
	if end > len(m.zombieTasks) {
		end = len(m.zombieTasks)
	}

	var lines []string
	for i := start; i < end; i++ {
		z := m.zombieTasks[i]
		selected := m.activePanel == panelZombies && i == m.zombieCursor
		prefix := "  "
		if selected {
			prefix = "> "
		}
		cnt := z.PostponeCount
		if cnt < zombieThreshold {
			cnt = zombieThreshold
		}
		suffix := fmt.Sprintf(" (%dx)", cnt)
		avail := innerW - lipgloss.Width(prefix) - 4 - len(suffix)
		if avail < 1 {
			avail = 1
		}
		title := components.Truncate(sanitizeRNF02(z.Title), avail)
		if selected {
			lines = append(lines, m.styles.SelectedRow.Render(components.Truncate(prefix+"[!] "+title+suffix, innerW)))
		} else {
			lines = append(lines, m.styles.TextPrimary.Render(prefix)+m.styles.StateWarn.Render("[!]")+" "+m.styles.TextPrimary.Render(title)+m.styles.TextMuted.Render(suffix))
		}
	}

	if reserveHint == 1 {
		for len(lines) < innerH-1 {
			lines = append(lines, "")
		}
		lines = append(lines, m.styles.TextMuted.Render(components.Truncate("[k] Quebrar/Reativar  [x] Arquivar", innerW)))
	}
	return strings.Join(lines, "\n")
}

// RenderTunnelView implementa contracts.TunnelCapable (Wireframe 6B, RNF-02)
// ocultando painéis e menus secundários para centralizar apenas a tarefa em foco
// e o cronômetro regressivo como visão minimalista equivalente ao ZenView (RF-TDAH-05).
func (m *Module) RenderTunnelView(width, height int) string {
	if width <= 0 || height <= 0 {
		return ""
	}

	_, title, _, _, ok := m.currentFocusTarget()
	if !ok || strings.TrimSpace(title) == "" {
		title = "Sem foco ativo selecionado"
	}
	title = sanitizeRNF02(title)

	total := m.totalSecs
	if total <= 0 {
		total = m.currentPhaseTotalSecs()
	}
	rem := m.remainingSecs
	if rem < 0 {
		rem = 0
	}
	if rem > total {
		rem = total
	}
	elapsed := total - rem
	pct := 0.0
	if total > 0 {
		pct = (float64(elapsed) / float64(total)) * 100.0
	}

	timeLabel := fmt.Sprintf("%02d:%02d / %02d:%02d", rem/60, rem%60, total/60, total%60)
	if !m.timerRunning {
		timeLabel += " [PAUSA]"
	} else if strings.EqualFold(m.timerPhase, "BREAK") {
		timeLabel += " [BREAK]"
	}

	innerW := width - 2
	if innerW < 1 {
		innerW = 1
	}
	barW := 24
	if innerW < 46 {
		barW = maxInt(6, innerW-len(timeLabel)-4)
	}

	headerText := "[ MODO TUNEL - FOCO UNICO ]"
	taskText := "> " + title
	progressText := components.RenderProgress(m.styles, pct, barW, timeLabel)
	hintsText := "[Space] Pausar/Retomar  [x] Concluir  [F11] Sair do Tunel"

	if width < 4 || height < 4 {
		compact := strings.Join([]string{
			components.Truncate(headerText, width),
			components.Truncate(taskText, width),
			components.Truncate(progressText, width),
			components.Truncate(hintsText, width),
		}, "\n")
		return fitExactBox(compact, width, height)
	}

	centerLine := func(s string, st lipgloss.Style, alreadyStyled bool) string {
		s = components.Truncate(s, innerW)
		w := lipgloss.Width(s)
		leftPad := (innerW - w) / 2
		if leftPad < 0 {
			leftPad = 0
		}
		rightPad := innerW - leftPad - w
		if rightPad < 0 {
			rightPad = 0
		}
		rendered := s
		if !alreadyStyled {
			rendered = st.Render(s)
		}
		return strings.Repeat(" ", leftPad) + rendered + strings.Repeat(" ", rightPad)
	}

	blankRow := strings.Repeat(" ", innerW)
	contentLines := []string{
		centerLine(headerText, m.styles.CtxTDAH.Bold(true), false),
		blankRow,
		centerLine(taskText, m.styles.TitleFocused, false),
		blankRow,
		centerLine(progressText, m.styles.TextPrimary, true),
		blankRow,
		blankRow,
		centerLine(hintsText, m.styles.TextSecondary, false),
	}

	innerH := height - 2
	if len(contentLines) > innerH {
		contentLines = []string{
			centerLine(headerText, m.styles.CtxTDAH.Bold(true), false),
			centerLine(taskText, m.styles.TitleFocused, false),
			centerLine(progressText, m.styles.TextPrimary, true),
			centerLine(hintsText, m.styles.TextSecondary, false),
		}
		if len(contentLines) > innerH {
			contentLines = contentLines[:innerH]
		}
	}

	topPad := (innerH - len(contentLines)) / 2
	if topPad < 0 {
		topPad = 0
	}

	borderSt := m.styles.BorderMuted
	topBorder := borderSt.Render("\u250c" + strings.Repeat("\u2500", innerW) + "\u2510")
	botBorder := borderSt.Render("\u2514" + strings.Repeat("\u2500", innerW) + "\u2518")
	vert := borderSt.Render("\u2502")
	emptyRow := vert + strings.Repeat(" ", innerW) + vert

	rows := make([]string, 0, height)
	rows = append(rows, topBorder)
	for i := 0; i < topPad && len(rows) < height-1; i++ {
		rows = append(rows, emptyRow)
	}
	for _, cl := range contentLines {
		if len(rows) >= height-1 {
			break
		}
		rows = append(rows, vert+cl+vert)
	}
	for len(rows) < height-1 {
		rows = append(rows, emptyRow)
	}
	rows = append(rows, botBorder)

	return fitExactBox(strings.Join(rows, "\n"), width, height)
}

// renderFocusPickerBody desenha o modal de escolha dos 3 focos diários, exibindo
// a etapa 1 (candidatos TODO/INBOX) ou etapa 2 (substituição de foco existente) (RF-TDAH-02).
func (m *Module) renderFocusPickerBody(innerW, maxBodyH int) string {
	if innerW < 8 {
		innerW = 8
	}
	maxList := clampInt(maxBodyH-5, 3, 10)

	if m.pickerStep == pickerStepReplace {
		lines := []string{
			m.styles.StateWarn.Render(components.Truncate("3/3 focos ocupados. Escolha qual foco mover para TODO:", innerW)),
			m.styles.TextSecondary.Render(components.Truncate("Novo foco: "+sanitizeRNF02(m.selectedCandidate.Title), innerW)),
			"",
		}
		for i, ft := range m.focusTasks {
			prefix := "  "
			if i == m.replaceCursor {
				prefix = "> "
			}
			line := fmt.Sprintf("%s%d. %s %s", prefix, i+1, sanitizeRNF02(ft.Title), m.styles.ContextBadge(ft.Context))
			line = components.Truncate(line, innerW)
			if i == m.replaceCursor {
				lines = append(lines, m.styles.SelectedRow.Render(line))
			} else {
				lines = append(lines, m.styles.TextPrimary.Render(line))
			}
		}
		lines = append(lines, "", m.styles.TextMuted.Render(components.Truncate("[Enter] Trocar foco   [Esc] Voltar", innerW)))
		return strings.Join(lines, "\n")
	}

	cands := m.focusCandidates()
	lines := []string{
		m.styles.TextSecondary.Render(components.Truncate(fmt.Sprintf("Focos atuais: %d/3 | Selecione tarefa TODO/INBOX:", len(m.focusTasks)), innerW)),
		"",
	}
	if len(cands) == 0 {
		lines = append(lines, m.styles.TextMuted.Render("  (Nenhuma tarefa disponivel em TODO ou INBOX)"))
	} else {
		start := 0
		if m.pickerCursor >= maxList {
			start = m.pickerCursor - maxList + 1
		}
		end := start + maxList
		if end > len(cands) {
			end = len(cands)
		}
		for i := start; i < end; i++ {
			c := cands[i]
			prefix := "  "
			if i == m.pickerCursor {
				prefix = "> "
			}
			line := fmt.Sprintf("%s[%s] %s %s", prefix, c.Status, sanitizeRNF02(c.Title), m.styles.ContextBadge(c.Context))
			line = components.Truncate(line, innerW)
			if i == m.pickerCursor {
				lines = append(lines, m.styles.SelectedRow.Render(line))
			} else {
				lines = append(lines, m.styles.TextPrimary.Render(line))
			}
		}
	}
	hint := "[n] Nova tarefa  [Enter/Esc] Fechar"
	if len(cands) > 0 {
		actionDesc := "[Enter] Promover"
		if len(m.focusTasks) >= maxDailyFocuses {
			actionDesc = "[Enter] Substituir foco"
		}
		hint = actionDesc + "  [n] Nova tarefa  [Esc] Fechar"
	}
	lines = append(lines, "", m.styles.TextMuted.Render(components.Truncate(hint, innerW)))
	return strings.Join(lines, "\n")
}

// renderInboxTriageBody exibe os itens capturados via Ctrl+Space pendentes na Inbox
// com ações de triagem imediata para Foco, TODO ou Arquivo (RF-TDAH-01).
func (m *Module) renderInboxTriageBody(innerW, maxBodyH int) string {
	if innerW < 8 {
		innerW = 8
	}
	items := m.effectiveInboxTasks()
	maxList := clampInt(maxBodyH-5, 3, 10)

	lines := []string{
		m.styles.TextSecondary.Render(components.Truncate(fmt.Sprintf("Itens na Inbox (Ctrl+Space): %d | Focos: %d/3", len(items), len(m.focusTasks)), innerW)),
		"",
	}
	if len(items) == 0 {
		lines = append(lines, m.styles.StateOK.Render("  [x] Inbox vazia! Tudo organizado."))
	} else {
		cursor := clampInt(m.inboxCursor, 0, len(items)-1)
		start := 0
		if cursor >= maxList {
			start = cursor - maxList + 1
		}
		end := start + maxList
		if end > len(items) {
			end = len(items)
		}
		for i := start; i < end; i++ {
			it := items[i]
			prefix := "  "
			if i == cursor {
				prefix = "> "
			}
			line := fmt.Sprintf("%s%s %s", prefix, m.styles.ContextBadge(it.Context), sanitizeRNF02(it.Title))
			line = components.Truncate(line, innerW)
			if i == cursor {
				lines = append(lines, m.styles.SelectedRow.Render(line))
			} else {
				lines = append(lines, m.styles.TextPrimary.Render(line))
			}
		}
	}
	if m.statusMsg != "" && m.statusIsErr {
		lines = append(lines, m.styles.StateWarn.Render(components.Truncate(m.statusMsg, innerW)))
	}
	lines = append(lines, "", m.styles.TextMuted.Render(components.Truncate("[f/Enter] Foco  [t] Backlog TODO  [x] Arquivar  [Esc] Fechar", innerW)))
	return strings.Join(lines, "\n")
}

// renderRitualBody renderiza o conteúdo da etapa ativa (1/3 a 3/3) do Ritual
// Guiado de Encerramento do dia (RF-TDAH-08).
func (m *Module) renderRitualBody(innerW, maxBodyH int) string {
	if innerW < 10 {
		innerW = 10
	}
	maxList := clampInt(maxBodyH-7, 3, 8)
	stepHeader := fmt.Sprintf("Etapa %d/3: ", int(m.ritualStep)+1)

	var lines []string
	switch m.ritualStep {
	case ritualStepReviewDone:
		doneRoutines := 0
		for _, r := range m.routines {
			if r.Done {
				doneRoutines++
			}
		}
		lines = append(lines,
			m.styles.CtxTDAH.Bold(true).Render(components.Truncate(stepHeader+"1. Revisar concluidas hoje", innerW)),
			m.styles.StateOK.Render(components.Truncate(fmt.Sprintf("Tarefas concluidas: %d | Rotinas: %d/%d", len(m.doneTasks), doneRoutines, len(m.routines)), innerW)),
			"",
		)
		if len(m.doneTasks) == 0 {
			lines = append(lines, m.styles.TextMuted.Render("  (Nenhuma tarefa marcada como concluida hoje)"))
		} else {
			start := 0
			if m.ritualCursor >= maxList {
				start = m.ritualCursor - maxList + 1
			}
			end := minInt(len(m.doneTasks), start+maxList)
			for i := start; i < end; i++ {
				t := m.doneTasks[i]
				line := fmt.Sprintf("  [x] %s %s", sanitizeRNF02(t.Title), m.styles.ContextBadge(t.Context))
				lines = append(lines, m.styles.TextPrimary.Render(components.Truncate(line, innerW)))
			}
		}
		lines = append(lines, "", m.styles.TextMuted.Render(components.Truncate("[Enter/n] Proxima etapa   [Esc] Fechar", innerW)))

	case ritualStepTriageInbox:
		items := m.effectiveInboxTasks()
		lines = append(lines,
			m.styles.CtxTDAH.Bold(true).Render(components.Truncate(stepHeader+"2. Triar Inbox pendente", innerW)),
			m.styles.TextSecondary.Render(components.Truncate(fmt.Sprintf("Pendentes na Inbox: %d", len(items)), innerW)),
			"",
		)
		if len(items) == 0 {
			lines = append(lines, m.styles.StateOK.Render("  [x] Inbox zerada! Pressione Enter para avancar."))
		} else {
			cur := clampInt(m.ritualCursor, 0, len(items)-1)
			start := 0
			if cur >= maxList {
				start = cur - maxList + 1
			}
			end := minInt(len(items), start+maxList)
			for i := start; i < end; i++ {
				it := items[i]
				prefix := "  "
				if i == cur {
					prefix = "> "
				}
				line := components.Truncate(fmt.Sprintf("%s%s %s", prefix, m.styles.ContextBadge(it.Context), sanitizeRNF02(it.Title)), innerW)
				if i == cur {
					lines = append(lines, m.styles.SelectedRow.Render(line))
				} else {
					lines = append(lines, m.styles.TextPrimary.Render(line))
				}
			}
		}
		if m.ritualMessage != "" {
			lines = append(lines, m.styles.StateWarn.Render(components.Truncate(m.ritualMessage, innerW)))
		}
		lines = append(lines, "", m.styles.TextMuted.Render(components.Truncate("[f] Foco [t] TODO [x] Arq | [n/Enter] Proxima | [Left] Voltar", innerW)))

	case ritualStepTomorrowFocus:
		cands := m.ritualTomorrowCandidates()
		lines = append(lines,
			m.styles.CtxTDAH.Bold(true).Render(components.Truncate(stepHeader+"3. Escolher os 3 focos de amanha", innerW)),
			m.styles.TextSecondary.Render(components.Truncate(fmt.Sprintf("Focos selecionados: %d/3", len(m.focusTasks)), innerW)),
			"",
		)
		if len(cands) == 0 {
			lines = append(lines, m.styles.TextMuted.Render("  (Nenhuma tarefa em Foco ou Backlog TODO)"))
		} else {
			cur := clampInt(m.ritualCursor, 0, len(cands)-1)
			start := 0
			if cur >= maxList {
				start = cur - maxList + 1
			}
			end := minInt(len(cands), start+maxList)
			for i := start; i < end; i++ {
				it := cands[i]
				prefix := "  "
				if i == cur {
					prefix = "> "
				}
				mark := "[ ]"
				if it.Status == contracts.TaskStatusFocus {
					mark = "[>]"
				}
				line := components.Truncate(fmt.Sprintf("%s%s %s %s", prefix, mark, sanitizeRNF02(it.Title), m.styles.ContextBadge(it.Context)), innerW)
				if i == cur {
					lines = append(lines, m.styles.SelectedRow.Render(line))
				} else {
					lines = append(lines, m.styles.TextPrimary.Render(line))
				}
			}
		}
		if m.ritualMessage != "" {
			lines = append(lines, m.styles.StateWarn.Render(components.Truncate(m.ritualMessage, innerW)))
		}
		lines = append(lines, "", m.styles.TextMuted.Render(components.Truncate("[Space/f] Alternar Foco  [Enter] Concluir Ritual  [Left] Voltar", innerW)))
	}

	return strings.Join(lines, "\n")
}

// --- Entrada textual segura e utilitários de dimensão conforme RNF-02 ---

// lineInput mantém um buffer de linha única com cursor para os modais de texto do módulo.
type lineInput struct {
	prompt  string
	runes   []rune
	pos     int
	focused bool
}

// newLineInput constrói um lineInput com o prefixo visual prompt informado.
func newLineInput(prompt string) lineInput {
	return lineInput{prompt: prompt}
}

// Focus ativa a captura de teclado no lineInput.
func (li *lineInput) Focus() { li.focused = true }

// Blur desativa a captura de teclado no lineInput.
func (li *lineInput) Blur() { li.focused = false }

// Reset limpa as runas digitadas e reposiciona o cursor em 0.
func (li *lineInput) Reset() {
	li.runes = nil
	li.pos = 0
}

// Value retorna o texto atual armazenado no buffer.
func (li *lineInput) Value() string { return string(li.runes) }

// Update trata teclas de navegação, exclusão (Backspace/Delete/Ctrl+U/Ctrl+W) e inserção de runas.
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

// insertRunes descarta caracteres de controle e insere runas imprimíveis na posição li.pos.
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

// View renderiza o campo com prompt, janela deslizante de cursor e placeholder sanitizados para RNF-02.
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

// fitExactBox ajusta s exatamente às dimensões width x height (truncando e
// preenchendo com espaços) para impedir distorção em redimensionamentos SIGWINCH (RNF-04).
func fitExactBox(s string, width, height int) string {
	if width <= 0 || height <= 0 {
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
	for len(lines) < height {
		lines = append(lines, "")
	}
	for i := range lines {
		w := lipgloss.Width(lines[i])
		if w > width {
			lines[i] = components.Truncate(lines[i], width)
			w = lipgloss.Width(lines[i])
		}
		if w < width {
			lines[i] += strings.Repeat(" ", width-w)
		}
	}
	return strings.Join(lines, "\n")
}

// sanitizeRNF02 garante que textos dinâmicos usem apenas ASCII imprimível,
// Box-Drawing (U+2500..U+257F) e Block Elements (U+2580..U+259F) (RNF-01, RNF-02).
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

// asciiTranslit mapeia acentos pt-BR e pontuações comuns para equivalentes ASCII (RNF-02).
var asciiTranslit = map[rune]string{
	'\u00e1': "a", '\u00e0': "a", '\u00e2': "a", '\u00e3': "a", '\u00e4': "a",
	'\u00c1': "A", '\u00c0': "A", '\u00c2': "A", '\u00c3': "A", '\u00c4': "A",
	'\u00e9': "e", '\u00e8': "e", '\u00ea': "e", '\u00eb': "e",
	'\u00c9': "E", '\u00c8': "E", '\u00ca': "E", '\u00cb': "E",
	'\u00ed': "i", '\u00ec': "i", '\u00ee': "i", '\u00ef': "i",
	'\u00cd': "I", '\u00cc': "I", '\u00ce': "I", '\u00cf': "I",
	'\u00f3': "o", '\u00f2': "o", '\u00f4': "o", '\u00f5': "o", '\u00f6': "o",
	'\u00d3': "O", '\u00d2': "O", '\u00d4': "O", '\u00d5': "O", '\u00d6': "O",
	'\u00fa': "u", '\u00f9': "u", '\u00fb': "u", '\u00fc': "u",
	'\u00da': "U", '\u00d9': "U", '\u00db': "U", '\u00dc': "U",
	'\u00e7': "c", '\u00c7': "C",
	'\u00f1': "n", '\u00d1': "N",
	'\u2014': "-", '\u2013': "-", '\u2022': "*", '\u2026': "...",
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

// maxInt retorna o maior entre a e b.
func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// minInt retorna o menor entre a e b.
func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
