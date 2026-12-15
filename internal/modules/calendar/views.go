package calendar

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"

	"tui-workspace/internal/contracts"
	"tui-workspace/internal/ui/components"
)

// renderBaseView seleciona e renderiza a visão ativa (Diário, Semanal ou Mensal) respeitando width x height (RF-CAL-01, RNF-04).
func (m *Module) renderBaseView(width, height int) string {
	if width <= 0 || height <= 0 {
		return ""
	}
	switch m.mode {
	case modeWeekly:
		return m.viewWeekly(width, height)
	case modeMonthly:
		return m.viewMonthly(width, height)
	default:
		return m.viewDaily(width, height)
	}
}

// viewDaily renderiza a visão diária em dois painéis (timeline à esquerda e detalhes/alertas à direita),
// empilhando verticalmente em terminais estreitos (< 64 colunas) conforme RNF-04 (RF-CAL-01 a RF-CAL-04).
func (m *Module) viewDaily(width, height int) string {
	rows := buildDailyRows(m.selectedDate, m.events, m.transitionMinutes)
	cursor := m.clampDailyCursor(rows)
	metrics := computeDayMetrics(m.selectedDate, m.events, m.dailyLimitHours)

	if width < 64 {
		topH := height / 2
		if topH < 4 {
			topH = height
		}
		botH := height - topH
		leftContent := m.renderDailyTimelineContent(rows, cursor, width-4, topH-2)
		leftCard := components.RenderCard(m.styles, formatDayHeader(m.selectedDate), leftContent, width, topH, true, m.ContextColorToken())
		if botH < 4 {
			return leftCard
		}
		rightContent := m.renderDetailsContent(rows, cursor, metrics, width-4, botH-2)
		rightCard := components.RenderCard(m.styles, "DETALHES & TIME-BLOCKING", rightContent, width, botH, false, "")
		return leftCard + "\n" + rightCard
	}

	leftW := (width * 58) / 100
	if leftW < 34 {
		leftW = 34
	}
	rightW := width - 1 - leftW
	if rightW < 26 {
		rightW = 26
		leftW = width - 1 - rightW
	}

	leftContent := m.renderDailyTimelineContent(rows, cursor, leftW-4, height-2)
	rightContent := m.renderDetailsContent(rows, cursor, metrics, rightW-4, height-2)

	leftCard := components.RenderCard(
		m.styles,
		formatDayHeader(m.selectedDate),
		leftContent,
		leftW,
		height,
		true,
		m.ContextColorToken(),
	)
	rightCard := components.RenderCard(
		m.styles,
		"DETALHES & TIME-BLOCKING",
		rightContent,
		rightW,
		height,
		false,
		"",
	)

	return lipgloss.JoinHorizontal(lipgloss.Top, leftCard, " ", rightCard)
}

// renderDailyTimelineContent aplica rolagem à lista de timelineRow e anexa a linha de status quando houver espaço (RF-CAL-01).
func (m *Module) renderDailyTimelineContent(rows []timelineRow, cursor, innerW, innerH int) string {
	if innerW < 4 || innerH <= 0 {
		return ""
	}

	reserveStatus := 0
	statusLine := m.renderInlineStatusLine(innerW)
	if statusLine != "" && innerH >= 3 {
		reserveStatus = 1
	}

	availRows := innerH - reserveStatus
	if availRows < 1 {
		availRows = 1
	}

	scroll := m.dailyScroll
	if scroll < 0 {
		scroll = 0
	}
	if cursor < scroll {
		scroll = cursor
	}
	if cursor >= scroll+availRows {
		scroll = cursor - availRows + 1
	}
	if maxScroll := len(rows) - availRows; maxScroll >= 0 && scroll > maxScroll {
		scroll = maxScroll
	}
	if scroll < 0 {
		scroll = 0
	}

	endIdx := scroll + availRows
	if endIdx > len(rows) {
		endIdx = len(rows)
	}

	lines := make([]string, 0, innerH)
	for i := scroll; i < endIdx; i++ {
		lines = append(lines, m.formatTimelineRow(rows[i], i == cursor, innerW))
	}

	if reserveStatus > 0 {
		for len(lines) < availRows {
			lines = append(lines, "")
		}
		lines = append(lines, statusLine)
	}

	return strings.Join(lines, "\n")
}

// formatTimelineRow formata uma linha da timeline diária com blocos █/░, badge semântico,
// marcações de aula concluída ([OK]), conflito ([!]) e sugestão de transição ([t]) conforme RNF-02.
func (m *Module) formatTimelineRow(row timelineRow, selected bool, innerW int) string {
	prefix := "  "
	if selected {
		prefix = "> "
	}
	loc := m.localLoc()
	timeStr := row.startTime.In(loc).Format("15:04")

	if row.isSlot {
		head := prefix + timeStr + " "
		dashCount := innerW - len(head)
		if dashCount < 3 {
			dashCount = 3
		}
		plain := components.Truncate(head+strings.Repeat("┄", dashCount), innerW)
		if selected {
			return m.styles.SelectedRow.Render(padASCII(plain, innerW))
		}
		return m.styles.TextMuted.Render(plain)
	}

	ev := row.event
	block := "█"
	normCtx := normalizeContextCode(ev.Context, ev.IsTransitionBuffer)
	if ev.IsTransitionBuffer || normCtx == contracts.CtxPESSOAL {
		block = "░"
	}
	badge := m.styles.ContextBadge(normCtx)
	if ev.IsTransitionBuffer {
		badge = "[---]"
	}

	title := sanitizeRNF02(ev.Title)
	if ev.IsTransitionBuffer && strings.TrimSpace(ev.Title) != "" {
		dur := formatDurationCompact(ev.EndTime.Sub(ev.StartTime))
		if !strings.Contains(title, "(") {
			title = fmt.Sprintf("%s (%s)", title, dur)
		}
	}
	if m.completedLessons[ev.ID] && !ev.IsTransitionBuffer {
		title = "[OK] " + title
	}
	if row.conflict {
		title = "[!] " + title
	} else if row.needsTransition {
		title = title + " [t]"
	}

	if selected {
		plain := fmt.Sprintf("%s%s %s %s %s", prefix, timeStr, block, badge, title)
		plain = components.Truncate(plain, innerW)
		return m.styles.SelectedRow.Render(padASCII(plain, innerW))
	}

	var ctxStyle lipgloss.Style
	var titleStyle lipgloss.Style
	if ev.IsTransitionBuffer {
		ctxStyle = m.styles.TextMuted
		titleStyle = m.styles.TextMuted
	} else if normCtx == contracts.CtxPESSOAL {
		ctxStyle = m.styles.TextSecondary
		titleStyle = m.styles.TextSecondary
	} else {
		ctxStyle = m.styles.ContextStyle(normCtx)
		titleStyle = m.styles.TextPrimary
	}

	headPlain := prefix + timeStr + " "
	badgePart := block + " " + badge
	used := len(headPlain) + lipgloss.Width(badgePart) + 1
	rem := innerW - used
	if rem < 0 {
		rem = 0
	}
	truncTitle := components.Truncate(title, rem)

	rendered := m.styles.TextSecondary.Render(headPlain) +
		ctxStyle.Render(badgePart) +
		" " +
		titleStyle.Render(truncTitle)
	return components.Truncate(rendered, innerW)
}

// renderDetailsContent exibe metadados do evento/slot selecionado, vínculos cruzados (LinkGraph)
// e o alerta cognitivo de sobrecarga e conflitos do dia (RF-CAL-02, RF-CAL-03, RF-CAL-04, RF-CORE-03).
func (m *Module) renderDetailsContent(rows []timelineRow, cursor int, metrics dayMetrics, innerW, innerH int) string {
	if innerW < 4 || innerH <= 0 {
		return ""
	}
	loc := m.localLoc()

	var lines []string
	var selRow *timelineRow
	if cursor >= 0 && cursor < len(rows) {
		selRow = &rows[cursor]
	}

	lines = append(lines, m.styles.TextSecondary.Bold(true).Render("Evento Selecionado:"))
	if selRow != nil && !selRow.isSlot {
		ev := selRow.event
		normCtx := normalizeContextCode(ev.Context, ev.IsTransitionBuffer)
		badge := m.styles.ContextBadge(normCtx)
		if ev.IsTransitionBuffer {
			badge = "[---]"
		}
		lines = append(lines, m.styles.TextPrimary.Bold(true).Render(components.Truncate(sanitizeRNF02(ev.Title), innerW)))
		dur := formatDurationCompact(ev.EndTime.Sub(ev.StartTime))
		timeRange := fmt.Sprintf("%s - %s (%s)", ev.StartTime.In(loc).Format("15:04"), ev.EndTime.In(loc).Format("15:04"), dur)
		lines = append(lines, m.styles.TextSecondary.Render(components.Truncate(timeRange, innerW)))

		ctxDesc := contextDescription(normCtx, ev.IsTransitionBuffer)
		ctxLine := m.styles.TextSecondary.Render("Contexto: ") + m.styles.ContextStyle(normCtx).Render(badge+" ("+ctxDesc+")")
		lines = append(lines, components.Truncate(ctxLine, innerW))

		if selRow.conflict {
			lines = append(lines, m.styles.StateErr.Render(components.Truncate("[!] Conflito de horario", innerW)))
		}
		if selRow.needsTransition {
			lines = append(lines, m.styles.StateWarn.Render(components.Truncate(fmt.Sprintf("[!] Transicao -> [%s]", selRow.nextContext), innerW)))
			lines = append(lines, m.styles.StateWarn.Render(components.Truncate("Use [t] para margem 15m", innerW)))
		} else if normCtx == contracts.CtxDOC && !ev.IsTransitionBuffer {
			if m.completedLessons[ev.ID] {
				lines = append(lines, m.styles.StateOK.Render(components.Truncate("[OK] Aula ministrada", innerW)))
			} else {
				lines = append(lines, m.styles.TextMuted.Render(components.Truncate("[x] Concluir aula DOC", innerW)))
			}
		}
	} else if selRow != nil && selRow.isSlot {
		dur := formatDurationCompact(selRow.endTime.Sub(selRow.startTime))
		lines = append(lines, m.styles.TextMuted.Render("Horario livre"))
		lines = append(lines, m.styles.TextSecondary.Render(components.Truncate(fmt.Sprintf("%s - %s (%s)", selRow.startTime.In(loc).Format("15:04"), selRow.endTime.In(loc).Format("15:04"), dur), innerW)))
		lines = append(lines, m.styles.TextMuted.Render(components.Truncate("[n] Agendar neste horario", innerW)))
	} else {
		lines = append(lines, m.styles.TextMuted.Render("(Nenhum evento)"))
	}

	lines = append(lines, "")
	lines = append(lines, m.styles.TextSecondary.Bold(true).Render("Vinculos (Cross-Links):"))
	if selRow != nil && !selRow.isSlot {
		ev := selRow.event
		links := m.linksByEventID[ev.ID]
		if len(links) > 0 {
			limit := len(links)
			maxLinks := 3
			if innerH < 16 {
				maxLinks = 1
			}
			if limit > maxLinks {
				limit = maxLinks
			}
			for i := 0; i < limit; i++ {
				title := sanitizeRNF02(links[i].Title)
				if title == "" {
					title = sanitizeRNF02(links[i].ID)
				}
				lines = append(lines, m.styles.CtxFiles.Render(components.Truncate("-> "+title, innerW)))
			}
		} else if ev.LinkedTaskID != nil {
			lines = append(lines, m.styles.CtxTDAH.Render(components.Truncate(fmt.Sprintf("-> Tarefa #%d", *ev.LinkedTaskID), innerW)))
		} else {
			lines = append(lines, m.styles.TextMuted.Render("  (Nenhum vinculo)"))
		}
	} else {
		lines = append(lines, m.styles.TextMuted.Render("  (Nenhum vinculo)"))
	}

	lines = append(lines, "")
	lines = append(lines, m.styles.TextSecondary.Bold(true).Render("Alerta Cognitivo:"))
	if metrics.overloaded {
		warn1 := fmt.Sprintf("[!] %.1fh alocadas (> %.1fh!)", metrics.totalHours, m.dailyLimitHours)
		warn2 := "Sobrecarga cognitiva!"
		lines = append(lines, m.styles.StateWarn.Bold(true).Render(components.Truncate(warn1, innerW)))
		lines = append(lines, m.styles.StateWarn.Render(components.Truncate(warn2, innerW)))
	} else {
		okLine := fmt.Sprintf("[OK] %.1fh / %.1fh (Dentro do teto)", metrics.totalHours, m.dailyLimitHours)
		lines = append(lines, m.styles.StateOK.Render(components.Truncate(okLine, innerW)))
	}

	if metrics.conflictCount > 0 {
		lines = append(lines, m.styles.StateErr.Render(components.Truncate(fmt.Sprintf("[!] %d conflito(s) no dia", metrics.conflictCount), innerW)))
	}
	if m.transitionBanner != "" {
		lines = append(lines, m.styles.StateWarn.Render(components.Truncate("[!] "+m.transitionBanner, innerW)))
	}

	if len(lines) > innerH {
		lines = lines[:innerH]
	}
	return strings.Join(lines, "\n")
}

// viewWeekly renderiza a grade semanal em 7 colunas (Seg a Dom) com carga, badges e resumo inferior,
// degradando para lista vertical compacta quando innerW < 34 (RF-CAL-01, RF-CAL-02, RF-CAL-04, RNF-04).
func (m *Module) viewWeekly(width, height int) string {
	weekStart := weekStartMonday(m.selectedDate)
	weekEnd := weekStart.AddDate(0, 0, 6)
	title := fmt.Sprintf(
		"SEMANA: %02d %s - %02d %s %04d",
		weekStart.Day(), monthShortUpper(weekStart.Month()),
		weekEnd.Day(), monthShortUpper(weekEnd.Month()), weekEnd.Year(),
	)

	innerW := width - 4
	innerH := height - 2
	if innerW < 14 || innerH < 4 {
		return components.RenderCard(m.styles, title, "Terminal muito estreito", width, height, true, m.ContextColorToken())
	}

	// Calcula as larguras das 7 colunas somando exatamente innerW - 6 (para 6 separadores '|').
	if innerW < 34 {
		var compact []string
		for d := 0; d < 7; d++ {
			day := weekStart.AddDate(0, 0, d)
			evs := eventsForDay(day, m.events)
			prefix := "  "
			if sameDay(day, m.selectedDate) {
				prefix = "> "
			}
			compact = append(compact, components.Truncate(fmt.Sprintf("%s%s %02d (%d ev)", prefix, weekdayShort(day.Weekday()), day.Day(), len(evs)), innerW))
		}
		return components.RenderCard(m.styles, title, strings.Join(compact, "\n"), width, height, true, m.ContextColorToken())
	}

	avail := innerW - 6
	baseW := avail / 7
	rem := avail % 7
	colWidths := make([]int, 7)
	for i := 0; i < 7; i++ {
		colWidths[i] = baseW
		if i < rem {
			colWidths[i]++
		}
	}

	dayEvents := make([][]contracts.CalendarEvent, 7)
	dayLoad := make([]dayMetrics, 7)
	for i := 0; i < 7; i++ {
		d := weekStart.AddDate(0, 0, i)
		dayEvents[i] = eventsForDay(d, m.events)
		dayLoad[i] = computeDayMetrics(d, m.events, m.dailyLimitHours)
	}

	// Linha de cabeçalho e linha divisória em Box-Drawing (RNF-02).
	var hdrCols []string
	var divCols []string
	for i := 0; i < 7; i++ {
		d := weekStart.AddDate(0, 0, i)
		cw := colWidths[i]
		mark := " "
		if sameDay(d, m.selectedDate) {
			mark = ">"
		} else if dayLoad[i].overloaded {
			mark = "!"
		}
		label := fmt.Sprintf("%s%s %02d", mark, weekdayShort(d.Weekday()), d.Day())
		if len(label) > cw {
			label = components.Truncate(label, cw)
		}
		cell := padASCII(label, cw)
		if sameDay(d, m.selectedDate) {
			hdrCols = append(hdrCols, m.styles.SelectedRow.Render(cell))
		} else if dayLoad[i].overloaded {
			hdrCols = append(hdrCols, m.styles.StateWarn.Render(cell))
		} else {
			hdrCols = append(hdrCols, m.styles.TextSecondary.Render(cell))
		}
		divCols = append(divCols, strings.Repeat("─", cw))
	}
	vSep := m.styles.BorderMuted.Render("│")
	headerLine := strings.Join(hdrCols, vSep)
	dividerLine := m.styles.BorderMuted.Render(strings.Join(divCols, "┼"))

	// Resumo inferior ocupa 2 linhas quando innerH >= 6.
	footerLines := 0
	if innerH >= 6 {
		footerLines = 2
	}
	bodyH := innerH - 2 - footerLines
	if bodyH < 1 {
		bodyH = 1
	}

	// Constrói as linhas renderizadas das células por coluna diária.
	colCells := make([][]string, 7)
	for i := 0; i < 7; i++ {
		cw := colWidths[i]
		d := weekStart.AddDate(0, 0, i)
		isSelectedDay := sameDay(d, m.selectedDate)
		evs := dayEvents[i]

		var cells []string
		twoLinesPerEv := bodyH >= len(evs)*2 && bodyH >= 4
		maxEvs := bodyH
		if twoLinesPerEv {
			maxEvs = bodyH / 2
		}

		for idx, ev := range evs {
			if idx >= maxEvs {
				if len(cells) > 0 {
					hidden := len(evs) - idx
					if !twoLinesPerEv {
						hidden = len(evs) - idx + 1
					}
					more := fmt.Sprintf("+%d mais", hidden)
					cells[len(cells)-1] = m.styles.TextMuted.Render(padASCII(components.Truncate(more, cw), cw))
				}
				break
			}
			normCtx := normalizeContextCode(ev.Context, ev.IsTransitionBuffer)
			badge := m.styles.ContextBadge(normCtx)
			if ev.IsTransitionBuffer {
				badge = "[---]"
			}
			isSelEv := isSelectedDay && idx == m.clampDayEventCursor(evs)
			prefix := ""
			if isSelEv {
				prefix = ">"
			}

			var line1 string
			if cw >= 11 {
				line1 = prefix + ev.StartTime.In(m.localLoc()).Format("15:04") + " " + badge
			} else {
				line1 = prefix + ev.StartTime.In(m.localLoc()).Format("15:04") + badge
			}
			line1 = padASCII(components.Truncate(line1, cw), cw)

			style := m.styles.ContextStyle(normCtx)
			if ev.IsTransitionBuffer {
				style = m.styles.TextMuted
			}
			if isSelEv {
				cells = append(cells, m.styles.SelectedRow.Render(line1))
			} else {
				cells = append(cells, style.Render(line1))
			}

			if twoLinesPerEv {
				line2 := " " + sanitizeRNF02(ev.Title)
				line2 = padASCII(components.Truncate(line2, cw), cw)
				if isSelEv {
					cells = append(cells, m.styles.SelectedRow.Render(line2))
				} else {
					cells = append(cells, m.styles.TextPrimary.Render(line2))
				}
			}
		}

		if len(evs) == 0 && bodyH > 0 {
			cells = append(cells, m.styles.TextMuted.Render(padASCII("  ---", cw)))
		}
		for len(cells) < bodyH {
			cells = append(cells, strings.Repeat(" ", cw))
		}
		colCells[i] = cells[:bodyH]
	}

	out := make([]string, 0, innerH)
	out = append(out, headerLine, dividerLine)
	for r := 0; r < bodyH; r++ {
		rowParts := make([]string, 7)
		for c := 0; c < 7; c++ {
			rowParts[c] = colCells[c][r]
		}
		out = append(out, strings.Join(rowParts, vSep))
	}

	if footerLines == 2 {
		out = append(out, m.styles.BorderMuted.Render(strings.Repeat("─", innerW)))
		selMetrics := computeDayMetrics(m.selectedDate, m.events, m.dailyLimitHours)
		selEvs := eventsForDay(m.selectedDate, m.events)
		loadTag := fmt.Sprintf("[OK] %.1fh/%.1fh", selMetrics.totalHours, m.dailyLimitHours)
		loadStyle := m.styles.StateOK
		if selMetrics.overloaded {
			loadTag = fmt.Sprintf("[!] %.1fh/%.1fh", selMetrics.totalHours, m.dailyLimitHours)
			loadStyle = m.styles.StateWarn
		}

		evDetail := "Sem eventos"
		if len(selEvs) > 0 {
			evIdx := m.clampDayEventCursor(selEvs)
			ev := selEvs[evIdx]
			evDetail = fmt.Sprintf("%s %s %s", ev.StartTime.In(m.localLoc()).Format("15:04"), m.styles.ContextBadge(normalizeContextCode(ev.Context, ev.IsTransitionBuffer)), sanitizeRNF02(ev.Title))
		}
		if status := m.renderInlineStatusPlain(); status != "" {
			evDetail = status
		}
		summary := m.styles.TextPrimary.Render(fmt.Sprintf("%s %02d/%02d | ", weekdayShort(m.selectedDate.Weekday()), m.selectedDate.Day(), m.selectedDate.Month())) +
			loadStyle.Render(loadTag) +
			m.styles.TextSecondary.Render(" | "+evDetail)
		out = append(out, components.Truncate(summary, innerW))
	}

	return components.RenderCard(m.styles, title, strings.Join(out, "\n"), width, height, true, m.ContextColorToken())
}

// viewMonthly renderiza a grade mensal compacta e, em larguras >= 74, o painel lateral do dia selecionado (RF-CAL-01, RNF-04).
func (m *Module) viewMonthly(width, height int) string {
	monthTitle := fmt.Sprintf("MES: %s %04d", monthShortUpper(m.selectedDate.Month()), m.selectedDate.Year())
	weeks := monthGrid(m.selectedDate)

	if width < 74 {
		content := m.renderMonthGridContent(weeks, width-4, height-2)
		return components.RenderCard(m.styles, monthTitle, content, width, height, true, m.ContextColorToken())
	}

	leftW := (width * 56) / 100
	if leftW > 48 {
		leftW = 48
	}
	if leftW < 39 {
		leftW = 39
	}
	rightW := width - 1 - leftW

	leftContent := m.renderMonthGridContent(weeks, leftW-4, height-2)
	rightContent := m.renderMonthDaySidebar(rightW-4, height-2)

	leftCard := components.RenderCard(m.styles, monthTitle, leftContent, leftW, height, true, m.ContextColorToken())
	rightCard := components.RenderCard(m.styles, formatDayHeader(m.selectedDate), rightContent, rightW, height, false, "")
	return lipgloss.JoinHorizontal(lipgloss.Top, leftCard, " ", rightCard)
}

// renderMonthGridContent gera a grade mensal com marcadores '>' (selecionado), '*' (há eventos) e '!' (sobrecarga) em RNF-02.
func (m *Module) renderMonthGridContent(weeks [][]time.Time, innerW, innerH int) string {
	if innerW < 21 || innerH <= 0 {
		return ""
	}
	cellW := innerW / 7
	if cellW < 3 {
		cellW = 3
	}

	days := []string{"Seg", "Ter", "Qua", "Qui", "Sex", "Sab", "Dom"}
	var hdr strings.Builder
	for _, d := range days {
		hdr.WriteString(padCenterASCII(d, cellW))
	}

	var lines []string
	lines = append(lines, m.styles.TextSecondary.Bold(true).Render(components.Truncate(hdr.String(), innerW)))
	lines = append(lines, m.styles.BorderMuted.Render(strings.Repeat("─", minInt(innerW, cellW*7))))

	monthEventsCount := 0
	for _, wk := range weeks {
		var row strings.Builder
		for _, day := range wk {
			inMonth := day.Month() == m.selectedDate.Month()
			dm := computeDayMetrics(day, m.events, m.dailyLimitHours)
			if inMonth {
				monthEventsCount += dm.eventCount
			}

			marker := " "
			if dm.overloaded {
				marker = "!"
			} else if dm.eventCount > 0 {
				marker = "*"
			}

			var raw string
			if sameDay(day, m.selectedDate) {
				if cellW >= 6 {
					raw = fmt.Sprintf(">%02d%s ", day.Day(), marker)
				} else {
					raw = fmt.Sprintf(">%02d", day.Day())
				}
			} else {
				if cellW >= 6 {
					raw = fmt.Sprintf(" %02d%s ", day.Day(), marker)
				} else {
					raw = fmt.Sprintf("%2d%s", day.Day(), marker)
				}
			}
			cell := padCenterASCII(components.Truncate(raw, cellW), cellW)

			switch {
			case sameDay(day, m.selectedDate):
				row.WriteString(m.styles.SelectedRow.Render(cell))
			case !inMonth:
				row.WriteString(m.styles.TextMuted.Render(cell))
			case dm.overloaded:
				row.WriteString(m.styles.StateWarn.Render(cell))
			case dm.eventCount > 0:
				row.WriteString(m.styles.CtxDoc.Render(cell))
			default:
				row.WriteString(m.styles.TextPrimary.Render(cell))
			}
		}
		lines = append(lines, row.String())
		if innerH >= 15 {
			lines = append(lines, "")
		}
	}

	if len(lines)+2 <= innerH {
		lines = append(lines, m.styles.TextMuted.Render(components.Truncate("> sel  * evento  ! >"+fmt.Sprintf("%.0fh", m.dailyLimitHours), innerW)))
		lines = append(lines, m.styles.TextSecondary.Render(components.Truncate(fmt.Sprintf("Eventos no mes: %d", monthEventsCount), innerW)))
	}
	if status := m.renderInlineStatusLine(innerW); status != "" && len(lines) < innerH {
		lines = append(lines, status)
	}

	if len(lines) > innerH {
		lines = lines[:innerH]
	}
	return strings.Join(lines, "\n")
}

// renderMonthDaySidebar renderiza os compromissos e alerta cognitivo do dia selecionado ao lado da grade mensal (RF-CAL-01, RF-CAL-04).
func (m *Module) renderMonthDaySidebar(innerW, innerH int) string {
	if innerW < 4 || innerH <= 0 {
		return ""
	}
	dayEvs := eventsForDay(m.selectedDate, m.events)
	metrics := computeDayMetrics(m.selectedDate, m.events, m.dailyLimitHours)
	selIdx := m.clampDayEventCursor(dayEvs)

	var lines []string
	lines = append(lines, m.styles.TextSecondary.Bold(true).Render("Agenda do Dia:"))
	if len(dayEvs) == 0 {
		lines = append(lines, m.styles.TextMuted.Render("  (Nenhum evento)"))
	} else {
		maxRows := innerH - 5
		if maxRows < 1 {
			maxRows = 1
		}
		for i, ev := range dayEvs {
			if i >= maxRows {
				lines = append(lines, m.styles.TextMuted.Render(fmt.Sprintf("  +%d mais", len(dayEvs)-i)))
				break
			}
			prefix := "  "
			if i == selIdx {
				prefix = "> "
			}
			normCtx := normalizeContextCode(ev.Context, ev.IsTransitionBuffer)
			badge := m.styles.ContextBadge(normCtx)
			if ev.IsTransitionBuffer {
				badge = "[---]"
			}
			text := fmt.Sprintf("%s%s %s %s", prefix, ev.StartTime.In(m.localLoc()).Format("15:04"), badge, sanitizeRNF02(ev.Title))
			text = components.Truncate(text, innerW)
			if i == selIdx {
				lines = append(lines, m.styles.SelectedRow.Render(padASCII(text, innerW)))
			} else if ev.IsTransitionBuffer {
				lines = append(lines, m.styles.TextMuted.Render(text))
			} else {
				lines = append(lines, m.styles.ContextStyle(normCtx).Render(text))
			}
		}
	}

	if len(lines)+2 <= innerH {
		lines = append(lines, "")
		lines = append(lines, m.styles.TextSecondary.Bold(true).Render("Alerta Cognitivo:"))
		if metrics.overloaded {
			lines = append(lines, m.styles.StateWarn.Bold(true).Render(components.Truncate(fmt.Sprintf("[!] %.1fh / %.1fh (Sobrecarga)", metrics.totalHours, m.dailyLimitHours), innerW)))
		} else {
			lines = append(lines, m.styles.StateOK.Render(components.Truncate(fmt.Sprintf("[OK] %.1fh / %.1fh", metrics.totalHours, m.dailyLimitHours), innerW)))
		}
	}
	if m.transitionBanner != "" && len(lines) < innerH {
		lines = append(lines, m.styles.StateWarn.Render(components.Truncate("[!] "+m.transitionBanner, innerW)))
	}

	if len(lines) > innerH {
		lines = lines[:innerH]
	}
	return strings.Join(lines, "\n")
}

// renderNewEventModal sobrepõe o formulário centralizado de criação de evento com borda dupla (RF-CAL-02, RNF-02).
func (m *Module) renderNewEventModal(bg string, width, height int) string {
	modalW := 60
	if width-4 < modalW {
		modalW = width - 4
	}
	if modalW < 28 {
		modalW = width
	}
	innerW := modalW - 4
	if innerW < 10 {
		innerW = 10
	}

	ctx := validContexts[m.form.ctxIdx%len(validContexts)]
	badge := m.styles.ContextBadge(ctx)

	rowPrefix := func(idx int) string {
		if m.form.field == idx {
			return "> "
		}
		return "  "
	}

	lines := []string{
		fmt.Sprintf("Data: %02d/%02d/%04d (%s)", m.selectedDate.Day(), m.selectedDate.Month(), m.selectedDate.Year(), weekdayShort(m.selectedDate.Weekday())),
		components.Truncate(fmt.Sprintf("%sTitulo:   [ %s ]", rowPrefix(fieldTitle), m.form.title.ViewText("Nome do evento", m.form.field == fieldTitle)), innerW),
		components.Truncate(fmt.Sprintf("%sContexto: < %s >  (Space/Setas)", rowPrefix(fieldContext), badge), innerW),
		components.Truncate(fmt.Sprintf("%sInicio:   [ %s ]  (HH:MM)", rowPrefix(fieldStart), m.form.start.ViewText("09:00", m.form.field == fieldStart)), innerW),
		components.Truncate(fmt.Sprintf("%sDuracao:  [ %s ]  (min)", rowPrefix(fieldDuration), m.form.duration.ViewText("60", m.form.field == fieldDuration)), innerW),
	}

	if m.form.errText != "" {
		lines = append(lines, m.styles.StateErr.Render(components.Truncate("[!] "+sanitizeRNF02(m.form.errText), innerW)))
	} else {
		lines = append(lines, "")
	}
	lines = append(lines, m.styles.TextMuted.Render(components.Truncate("[Tab] Campo  [Space] Contexto  [Enter] Salvar  [Esc] Cancelar", innerW)))

	return components.OverlayModal(
		m.styles,
		bg,
		"NOVO EVENTO",
		strings.Join(lines, "\n"),
		width,
		height,
		modalW,
	)
}

// renderImportICSModal sobrepõe o modal de entrada de caminho para importação .ics RFC 5545 (RF-CAL-05, RNF-02).
func (m *Module) renderImportICSModal(bg string, width, height int) string {
	modalW := 64
	if width-4 < modalW {
		modalW = width - 4
	}
	if modalW < 28 {
		modalW = width
	}
	innerW := modalW - 4
	if innerW < 10 {
		innerW = 10
	}

	lines := []string{
		"Caminho do arquivo .ics (RFC 5545):",
		components.Truncate("> [ "+m.importInput.ViewText("/tmp/agenda.ics", true)+" ]", innerW),
	}
	if m.importErr != "" {
		lines = append(lines, m.styles.StateErr.Render(components.Truncate("[!] "+sanitizeRNF02(m.importErr), innerW)))
	} else {
		lines = append(lines, "")
	}
	lines = append(lines, m.styles.TextMuted.Render(components.Truncate("[Enter] Importar  [Esc] Cancelar", innerW)))

	return components.OverlayModal(
		m.styles,
		bg,
		"IMPORTAR .ICS (RFC 5545)",
		strings.Join(lines, "\n"),
		width,
		height,
		modalW,
	)
}

// renderInlineStatusPlain devolve a mensagem de erro ou status já sanitizada sem códigos ANSI.
func (m *Module) renderInlineStatusPlain() string {
	if m.errMsg != "" {
		return "[!] " + sanitizeRNF02(m.errMsg)
	}
	if m.statusMsg != "" {
		return sanitizeRNF02(m.statusMsg)
	}
	return ""
}

// renderInlineStatusLine estiliza a mensagem de erro (StateErr) ou sucesso (StateOK) limitada a maxW colunas.
func (m *Module) renderInlineStatusLine(maxW int) string {
	if m.errMsg != "" {
		return m.styles.StateErr.Render(components.Truncate("[!] "+sanitizeRNF02(m.errMsg), maxW))
	}
	if m.statusMsg != "" {
		return m.styles.StateOK.Render(components.Truncate(sanitizeRNF02(m.statusMsg), maxW))
	}
	return ""
}

// padASCII preenche s com espaços à direita até atingir a largura visual width.
func padASCII(s string, width int) string {
	w := lipgloss.Width(s)
	if w >= width {
		return s
	}
	return s + strings.Repeat(" ", width-w)
}

// padCenterASCII centraliza s dentro de width colunas usando espaços ASCII.
func padCenterASCII(s string, width int) string {
	w := lipgloss.Width(s)
	if w >= width {
		return s
	}
	left := (width - w) / 2
	right := width - w - left
	return strings.Repeat(" ", left) + s + strings.Repeat(" ", right)
}

// sameDay informa se a e b representam o mesmo dia civil (ano, mês e dia).
func sameDay(a, b time.Time) bool {
	return a.Year() == b.Year() && a.Month() == b.Month() && a.Day() == b.Day()
}

// minInt retorna o menor valor entre a e b.
func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
