package dashboard

import (
	"fmt"
	"math"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/charmbracelet/lipgloss"

	"tui-workspace/internal/contracts"
	"tui-workspace/internal/ui"
	"tui-workspace/internal/ui/components"
)

// View implementa contracts.WorkspaceModule renderizando a grade 2x2 responsiva do Dashboard (RF-CORE-05, RNF-02, RNF-04).
func (m *Module) View(width, height int) string {
	if width <= 0 || height <= 0 {
		return ""
	}
	styles := m.styles
	if styles == nil {
		styles = ui.NewStyles(nil)
	}

	if width < 12 || height < 4 {
		return m.renderCompactFallback(styles, width, height)
	}

	leftW := (width - 1) / 2
	rightW := width - 1 - leftW
	topH := (height + 1) / 2
	botH := height - topH

	leftInnerW := maxInt(1, leftW-4)
	rightInnerW := maxInt(1, rightW-4)
	topInnerH := maxInt(0, topH-2)
	botInnerH := maxInt(0, botH-2)

	agendaCard := components.RenderCard(
		styles,
		"AGENDA DE HOJE",
		m.renderAgendaContent(styles, leftInnerW, topInnerH),
		leftW,
		topH,
		m.activeQuad == quadAgenda,
		"ctx_doc",
	)
	focusCard := components.RenderCard(
		styles,
		"FOCO ATUAL (TDAH)",
		m.renderFocusContent(styles, rightInnerW, topInnerH),
		rightW,
		topH,
		m.activeQuad == quadFocus,
		"ctx_tdah",
	)
	inboxTitle := fmt.Sprintf("INBOX RAPIDA (%d)", len(m.inboxTasks))
	inboxCard := components.RenderCard(
		styles,
		inboxTitle,
		m.renderInboxContent(styles, leftInnerW, botInnerH),
		leftW,
		botH,
		m.activeQuad == quadInbox,
		"ctx_tdah",
	)
	healthCard := components.RenderCard(
		styles,
		"SAUDE & SISTEMA",
		m.renderHealthSystemContent(styles, rightInnerW, botInnerH),
		rightW,
		botH,
		m.activeQuad == quadHealth,
		"ctx_psi",
	)

	topRow := lipgloss.JoinHorizontal(lipgloss.Top, agendaCard, " ", focusCard)
	botRow := lipgloss.JoinHorizontal(lipgloss.Top, inboxCard, " ", healthCard)
	return topRow + "\n" + botRow
}

// renderCompactFallback exibe um resumo mínimo em card único quando o terminal é muito pequeno (RNF-04).
func (m *Module) renderCompactFallback(styles *ui.Styles, width, height int) string {
	lines := []string{
		fmt.Sprintf("INICIO [Q%d]", m.activeQuad+1),
		fmt.Sprintf("Agenda: %d", len(m.agenda)),
		fmt.Sprintf("Inbox: %d", len(m.inboxTasks)),
		fmt.Sprintf("Vault: %s", vaultStatusBadgeText(m.vaultStatus)),
	}
	return components.RenderCard(styles, "INICIO", strings.Join(lines, "\n"), width, height, true, "ctx_tdah")
}

// renderAgendaContent monta a lista rolável de compromissos do dia e o indicador de carga horária (RF-CORE-05, RF-CAL-04).
func (m *Module) renderAgendaContent(styles *ui.Styles, innerW, innerH int) string {
	if innerH <= 0 || innerW <= 0 {
		return ""
	}

	hours := m.totalWorkloadHours()
	workloadTag := "[OK]"
	workloadStyle := styles.StateOK
	if hours > dailyWorkloadLimitHours {
		workloadTag = "[!]"
		workloadStyle = styles.StateWarn
	}

	var cargaLine string
	fullLabel := fmt.Sprintf("Carga: %.1fh / %.1fh ", hours, dailyWorkloadLimitHours)
	if len(fullLabel)+len(workloadTag) <= innerW {
		cargaLine = styles.TextSecondary.Render(fullLabel) + workloadStyle.Render(workloadTag)
	} else {
		shortLabel := fmt.Sprintf("Carga:%.1fh ", hours)
		cargaLine = styles.TextSecondary.Render(shortLabel) + workloadStyle.Render(workloadTag)
	}

	if innerH == 1 {
		return cargaLine
	}

	listH := innerH - 2
	if listH < 1 {
		listH = 1
	}

	rows := make([]string, 0, innerH)
	if len(m.agenda) == 0 {
		rows = append(rows, styles.TextMuted.Render(components.Truncate("  (Sem compromissos hoje)", innerW)))
	} else {
		start := 0
		if m.agendaCursor >= listH {
			start = m.agendaCursor - listH + 1
		}
		if start < 0 {
			start = 0
		}
		end := start + listH
		if end > len(m.agenda) {
			end = len(m.agenda)
		}

		for i := start; i < end; i++ {
			rows = append(rows, m.renderAgendaRow(styles, m.agenda[i], i == m.agendaCursor, innerW))
		}
	}

	for len(rows) < innerH-1 {
		if len(rows) == innerH-2 && len(m.agenda) > listH {
			rows = append(rows, styles.TextMuted.Render(components.Truncate(
				fmt.Sprintf("  (%d/%d) j/k selecionar", m.agendaCursor+1, len(m.agenda)),
				innerW,
			)))
			continue
		}
		rows = append(rows, "")
	}

	rows = append(rows, cargaLine)
	return strings.Join(rows, "\n")
}

// renderAgendaRow formata uma linha da agenda diária com horário, badge de contexto e título sanitizado (RF-CAL-02, RNF-02).
func (m *Module) renderAgendaRow(styles *ui.Styles, ev contracts.CalendarEvent, selected bool, innerW int) string {
	focused := m.activeQuad == quadAgenda

	prefix := "  "
	if selected {
		prefix = "> "
	}

	bullet := "*"
	if ev.IsTransitionBuffer {
		bullet = "-"
	}

	timeStr := "--:--"
	if !ev.StartTime.IsZero() {
		loc := time.Local
		if m.nowFn != nil && m.nowFn().Location() != nil {
			loc = m.nowFn().Location()
		}
		timeStr = ev.StartTime.In(loc).Format("15:04")
	}

	var badge string
	var badgeStyle lipgloss.Style
	if ev.IsTransitionBuffer || strings.TrimSpace(ev.Context) == "" || strings.TrimSpace(ev.Context) == "---" {
		badge = "[---]"
		badgeStyle = styles.TextMuted
	} else {
		badge = styles.ContextBadge(ev.Context)
		badgeStyle = styles.ContextStyle(ev.Context)
	}

	title := sanitizeSingleLine(ev.Title)
	if title == "" {
		if ev.IsTransitionBuffer {
			title = "Margem de transicao"
		} else {
			title = "(Sem titulo)"
		}
	}

	fixedLead := prefix + bullet + " " + timeStr + " " + badge + " "
	availTitle := innerW - len(fixedLead)
	if availTitle < 0 {
		availTitle = 0
	}
	truncTitle := components.Truncate(title, availTitle)

	prefixStyle := styles.TextMuted
	if selected {
		if focused {
			prefixStyle = styles.BorderFocus
		} else {
			prefixStyle = styles.TextSecondary
		}
	}

	timeStyle := styles.TextSecondary
	titleStyle := styles.TextPrimary
	if ev.IsTransitionBuffer {
		titleStyle = styles.TextMuted
	}
	if selected && focused {
		timeStyle = styles.TextPrimary.Bold(true)
		badgeStyle = badgeStyle.Bold(true)
		titleStyle = styles.SelectedRow
	}

	if availTitle == 0 {
		plain := prefix + bullet + " " + timeStr + " " + badge
		return prefixStyle.Render(components.Truncate(plain, innerW))
	}

	return prefixStyle.Render(prefix) +
		timeStyle.Render(bullet+" "+timeStr+" ") +
		badgeStyle.Render(badge) + " " +
		titleStyle.Render(truncTitle)
}

// totalWorkloadHours soma a duração dos eventos da agenda recortada ao dia atual
// ([dayStart, dayEnd) seguro para DST), excluindo margens de transição (RF-CAL-04).
func (m *Module) totalWorkloadHours() float64 {
	now := time.Now()
	if m.nowFn != nil {
		now = m.nowFn()
	}
	loc := now.Location()
	if loc == nil {
		loc = time.Local
	}
	dayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	dayEnd := dayStart.AddDate(0, 0, 1)

	var totalSec float64
	for _, ev := range m.agenda {
		if ev.IsTransitionBuffer || !ev.EndTime.After(ev.StartTime) {
			continue
		}
		s := ev.StartTime
		if s.Before(dayStart) {
			s = dayStart
		}
		e := ev.EndTime
		if e.After(dayEnd) {
			e = dayEnd
		}
		if e.After(s) {
			totalSec += e.Sub(s).Seconds()
		}
	}
	return totalSec / 3600.0
}

// renderFocusContent renderiza o quadrante de foco TDAH com tarefa atual, barra Pomodoro, próximo passo e dicas (RF-CORE-05, RF-TDAH-02, RF-TDAH-04).
func (m *Module) renderFocusContent(styles *ui.Styles, innerW, innerH int) string {
	if innerH <= 0 || innerW <= 0 {
		return ""
	}

	focusTitle := ""
	if m.focusTask != nil {
		focusTitle = sanitizeSingleLine(m.focusTask.Title)
	}
	if focusTitle == "" && m.hasPomodoro {
		focusTitle = sanitizeSingleLine(m.pomodoro.ActiveTitle)
	}

	var titleLine string
	if focusTitle != "" {
		avail := maxInt(1, innerW-4)
		titleLine = styles.CtxTDAH.Bold(true).Render("[>] ") +
			styles.TitleFocused.Render(components.Truncate(focusTitle, avail))
	} else {
		titleLine = styles.TextMuted.Render(components.Truncate("[ ] Nenhum foco ativo", innerW))
	}

	if innerH == 1 {
		return titleLine
	}

	percent, pomoLabel := m.pomodoroProgress()
	barW := innerW - len(pomoLabel) - 1
	if barW > 20 {
		barW = 20
	}
	if barW < 0 {
		barW = 0
	}
	pomoLine := components.RenderProgress(styles, percent, barW, pomoLabel)

	if innerH == 2 {
		return titleLine + "\n" + pomoLine
	}

	stepText := sanitizeSingleLine(m.nextStep)
	if stepText == "" {
		stepText = "(sem sub-passos)"
	}
	stepPrefix := "Proximo passo: "
	if innerW < 24 {
		stepPrefix = "Prox: "
	}
	stepLine := styles.TextSecondary.Render(stepPrefix) +
		styles.TextPrimary.Render(components.Truncate(stepText, maxInt(1, innerW-len(stepPrefix))))

	var hintText string
	if m.hasPomodoro && m.pomodoro.Running {
		hintText = "[Space] Pausar  [Enter] Abrir TDAH"
	} else {
		hintText = "[Space] Timer  [Enter] Abrir TDAH"
	}
	hintLine := styles.TextMuted.Render(components.Truncate(hintText, innerW))

	var stateLine string
	if m.hasPomodoro {
		phase := sanitizeSingleLine(strings.ToUpper(strings.TrimSpace(m.pomodoro.Phase)))
		if phase == "" {
			phase = "FOCUS"
		}
		if m.pomodoro.Running {
			stateLine = styles.StateOK.Render(components.Truncate(fmt.Sprintf("Estado: %s [ATIVO]", phase), innerW))
		} else {
			stateLine = styles.StateWarn.Render(components.Truncate(fmt.Sprintf("Estado: %s [PAUSADO]", phase), innerW))
		}
	}

	switch innerH {
	case 3:
		return strings.Join([]string{titleLine, pomoLine, stepLine}, "\n")
	case 4:
		return strings.Join([]string{titleLine, pomoLine, stepLine, hintLine}, "\n")
	case 5:
		return strings.Join([]string{titleLine, "", pomoLine, stepLine, hintLine}, "\n")
	default:
		rows := make([]string, 0, innerH)
		rows = append(rows, titleLine, "", pomoLine, stepLine)
		if stateLine != "" {
			rows = append(rows, stateLine)
		}
		for len(rows) < innerH-1 {
			rows = append(rows, "")
		}
		rows = append(rows, hintLine)
		return strings.Join(rows, "\n")
	}
}

// pomodoroProgress calcula o percentual concluído e o rótulo legível (em minutos ou segundos) do Pomodoro (RF-TDAH-04).
func (m *Module) pomodoroProgress() (float64, string) {
	if !m.hasPomodoro || m.pomodoro.TotalSecs <= 0 {
		return 0, "0% (0m/25m)"
	}
	total := m.pomodoro.TotalSecs
	rem := m.pomodoro.RemainingSecs
	if rem < 0 {
		rem = 0
	}
	if rem > total {
		rem = total
	}
	elapsed := total - rem
	percent := float64(elapsed) / float64(total) * 100.0
	pctInt := int(math.Round(percent))

	if total >= 60 {
		return percent, fmt.Sprintf("%d%% (%dm/%dm)", pctInt, elapsed/60, total/60)
	}
	return percent, fmt.Sprintf("%d%% (%ds/%ds)", pctInt, elapsed, total)
}

// renderInboxContent monta a lista rolável da Inbox Rápida e exibe o atalho de triagem (RF-CORE-05, RF-TDAH-01).
func (m *Module) renderInboxContent(styles *ui.Styles, innerW, innerH int) string {
	if innerH <= 0 || innerW <= 0 {
		return ""
	}

	hintLine := styles.TextMuted.Render(components.Truncate("[Enter] Triar itens", innerW))
	if innerH == 1 {
		if len(m.inboxTasks) == 0 {
			return styles.TextMuted.Render(components.Truncate("(Inbox vazia)", innerW))
		}
		return hintLine
	}

	listH := innerH - 2
	if listH < 1 {
		listH = 1
	}

	rows := make([]string, 0, innerH)
	if len(m.inboxTasks) == 0 {
		rows = append(rows, styles.TextMuted.Render(components.Truncate("  (Inbox vazia - Ctrl+Space captura)", innerW)))
	} else {
		start := 0
		if m.inboxCursor >= listH {
			start = m.inboxCursor - listH + 1
		}
		if start < 0 {
			start = 0
		}
		end := start + listH
		if end > len(m.inboxTasks) {
			end = len(m.inboxTasks)
		}

		for i := start; i < end; i++ {
			rows = append(rows, m.renderInboxRow(styles, m.inboxTasks[i], i == m.inboxCursor, innerW))
		}
	}

	for len(rows) < innerH-1 {
		if len(rows) == innerH-2 && len(m.inboxTasks) > listH {
			rows = append(rows, styles.TextMuted.Render(components.Truncate(
				fmt.Sprintf("  (%d/%d) j/k selecionar", m.inboxCursor+1, len(m.inboxTasks)),
				innerW,
			)))
			continue
		}
		rows = append(rows, "")
	}

	rows = append(rows, hintLine)
	return strings.Join(rows, "\n")
}

// renderInboxRow formata uma tarefa capturada na Inbox com badge de contexto e título sanitizado (RNF-02).
func (m *Module) renderInboxRow(styles *ui.Styles, task contracts.Task, selected bool, innerW int) string {
	focused := m.activeQuad == quadInbox

	prefix := "  "
	if selected {
		prefix = "> "
	}
	marker := "* "

	title := sanitizeSingleLine(task.Title)
	if title == "" {
		title = "(Sem titulo)"
	}

	badge := ""
	var badgeStyle lipgloss.Style
	if strings.TrimSpace(task.Context) != "" {
		badge = styles.ContextBadge(task.Context)
		badgeStyle = styles.ContextStyle(task.Context)
	}

	prefixStyle := styles.TextMuted
	if selected {
		if focused {
			prefixStyle = styles.BorderFocus
		} else {
			prefixStyle = styles.TextSecondary
		}
	}

	titleStyle := styles.TextPrimary
	if selected && focused {
		titleStyle = styles.SelectedRow
		badgeStyle = badgeStyle.Bold(true)
	}

	if badge == "" {
		avail := maxInt(0, innerW-len(prefix)-len(marker))
		return prefixStyle.Render(prefix) + styles.TextSecondary.Render(marker) + titleStyle.Render(components.Truncate(title, avail))
	}

	leadW := len(prefix) + len(marker) + len(badge) + 1
	if leadW >= innerW {
		plain := prefix + marker + badge + " " + title
		return prefixStyle.Render(components.Truncate(plain, innerW))
	}
	avail := innerW - leadW
	return prefixStyle.Render(prefix) +
		styles.TextSecondary.Render(marker) +
		badgeStyle.Render(badge) + " " +
		titleStyle.Render(components.Truncate(title, avail))
}

// renderHealthSystemContent compõe o quadrante inferior direito com sono/energia, disco, Cofre Clínico e Ollama (RF-CORE-05, RF-PSI-01, RF-PSI-05, RNF-06).
func (m *Module) renderHealthSystemContent(styles *ui.Styles, innerW, innerH int) string {
	if innerH <= 0 || innerW <= 0 {
		return ""
	}

	sleepLine := m.renderSleepEnergyLine(styles, innerW)
	diskLine := m.renderDiskLine(styles, innerW)
	vaultLine := m.renderVaultLine(styles, innerW)
	aiLine := m.renderAILine(styles, innerW)
	hintLine := styles.TextMuted.Render(components.Truncate("[r] Atualizar  [Enter] Saude/PSI", innerW))

	switch {
	case innerH == 1:
		return vaultLine
	case innerH == 2:
		return sleepLine + "\n" + vaultLine
	case innerH == 3:
		return strings.Join([]string{sleepLine, diskLine, vaultLine}, "\n")
	case innerH == 4:
		return strings.Join([]string{sleepLine, diskLine, vaultLine, aiLine}, "\n")
	case innerH == 5:
		return strings.Join([]string{sleepLine, diskLine, vaultLine, aiLine, hintLine}, "\n")
	case innerH == 6:
		return strings.Join([]string{sleepLine, "", diskLine, vaultLine, aiLine, hintLine}, "\n")
	default:
		rows := make([]string, 0, innerH)
		rows = append(rows, sleepLine, "", diskLine, vaultLine, aiLine)
		for len(rows) < innerH-1 {
			rows = append(rows, "")
		}
		rows = append(rows, hintLine)
		return strings.Join(rows, "\n")
	}
}

// renderSleepEnergyLine gera o sparkline semanal de horas de sono e o nível de energia mais recente (RF-PSI-05, RNF-02).
func (m *Module) renderSleepEnergyLine(styles *ui.Styles, innerW int) string {
	if len(m.healthLogs) == 0 {
		line := styles.TextSecondary.Render("Sono (7d): ") +
			styles.TextMuted.Render("--") +
			styles.TextSecondary.Render("  Energia: ") +
			styles.TextMuted.Render("-/5")
		if lipgloss.Width(line) > innerW {
			return components.Truncate(line, innerW)
		}
		return line
	}

	sleepVals := make([]float64, len(m.healthLogs))
	for i, l := range m.healthLogs {
		sleepVals[i] = l.SleepHours
	}
	spark := components.RenderSparkline(sleepVals, 0, 10)

	latest := m.healthLogs[len(m.healthLogs)-1]
	energyStr := "-/5"
	energyStyle := styles.TextMuted
	if latest.EnergyLevel > 0 {
		energyStr = fmt.Sprintf("%d/5", latest.EnergyLevel)
		switch {
		case latest.EnergyLevel >= 4:
			energyStyle = styles.StateOK
		case latest.EnergyLevel >= 2:
			energyStyle = styles.StateWarn
		default:
			energyStyle = styles.StateErr
		}
	}

	left := styles.TextSecondary.Render("Sono (7d): ") + styles.CtxPsi.Render(spark)
	right := styles.TextSecondary.Render("Energia: ") + energyStyle.Render(energyStr)

	if lipgloss.Width(left)+2+lipgloss.Width(right) <= innerW {
		return left + "  " + right
	}
	if lipgloss.Width(left)+1+lipgloss.Width(right) <= innerW {
		return left + " " + right
	}

	compact := styles.TextSecondary.Render("Sono:") + styles.CtxPsi.Render(spark) +
		" " + styles.TextSecondary.Render("E:") + energyStyle.Render(energyStr)
	if lipgloss.Width(compact) <= innerW {
		return compact
	}
	return components.Truncate(compact, innerW)
}

// renderDiskLine exibe a barra de utilização de rootPath ou "[N/D]" quando Statfs falha (RF-CORE-05, RNF-06).
func (m *Module) renderDiskLine(styles *ui.Styles, innerW int) string {
	rootLabel := sanitizeSingleLine(m.rootPath)
	if rootLabel == "" {
		rootLabel = "/"
	}
	if len(rootLabel) > 10 {
		rootLabel = components.Truncate(rootLabel, 10)
	}

	prefix := fmt.Sprintf("Disco (%s):", rootLabel)
	for len(prefix) < 15 && len(prefix)+12 <= innerW {
		prefix += " "
	}
	if !strings.HasSuffix(prefix, " ") {
		prefix += " "
	}

	if !m.diskOK {
		return styles.TextSecondary.Render(prefix) + styles.StateWarn.Render("[N/D]")
	}

	pctLabel := fmt.Sprintf("%.0f%%", m.diskPercent)
	barW := innerW - len(prefix) - len(pctLabel) - 1
	if barW > 12 {
		barW = 12
	}
	if barW < 0 {
		barW = 0
	}
	return styles.TextSecondary.Render(prefix) + components.RenderProgress(styles, m.diskPercent, barW, pctLabel)
}

// renderVaultLine renderiza o estado atual do Cofre Clínico com badge e cor semântica (RF-PSI-01).
func (m *Module) renderVaultLine(styles *ui.Styles, innerW int) string {
	prefix := "Cofre Clinico: "
	badge := vaultStatusBadgeText(m.vaultStatus)

	var badgeStyle lipgloss.Style
	switch m.vaultStatus {
	case contracts.VaultUnlocked:
		badgeStyle = styles.StateOK
	case contracts.VaultLocked:
		badgeStyle = styles.StateErr
	default:
		badgeStyle = styles.StateWarn
	}

	if len(prefix)+len(badge) <= innerW {
		return styles.TextSecondary.Render(prefix) + badgeStyle.Render(badge)
	}
	return styles.TextSecondary.Render("Cofre: ") + badgeStyle.Render(badge)
}

// vaultStatusBadgeText converte contracts.VaultStatus para o selo ASCII estrito exibido na UI (RNF-02).
func vaultStatusBadgeText(status contracts.VaultStatus) string {
	switch status {
	case contracts.VaultUnlocked:
		return "[OPEN]"
	case contracts.VaultLocked:
		return "[LOCK]"
	default:
		return "[NO-DISK]"
	}
}

// renderAILine exibe a disponibilidade do Ollama local e o modelo ativo sem falhar quando offline (RNF-06).
func (m *Module) renderAILine(styles *ui.Styles, innerW int) string {
	prefix := "Ollama Local:  "
	if innerW < 26 {
		prefix = "IA: "
	}

	if !m.aiOnline {
		return styles.TextSecondary.Render(prefix) + styles.TextMuted.Render("[off]")
	}

	status := "[* online]"
	model := sanitizeSingleLine(m.aiModel)
	if model != "" && len(prefix)+len(status)+1+len(model) <= innerW {
		return styles.TextSecondary.Render(prefix) + styles.StateOK.Render(status) + " " + styles.StateAI.Render(model)
	}
	return styles.TextSecondary.Render(prefix) + styles.StateOK.Render(status)
}

// sanitizeSingleLine remove códigos ANSI, converte quebras/tabs em espaços e aplica sanitizeRNF02 (RNF-02).
func sanitizeSingleLine(s string) string {
	if s == "" {
		return ""
	}
	s = ui.StripANSI(s)
	s = strings.ReplaceAll(s, "\r\n", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\t", " ")
	s = sanitizeRNF02(s)
	return strings.TrimSpace(s)
}

// sanitizeRNF02 restringe a string a ASCII imprimível, '\n', '\t' e blocos Box-Drawing/Block Elements (RNF-02).
func sanitizeRNF02(s string) string {
	if s == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(s))
	for pos := 0; pos < len(s); {
		r, size := utf8.DecodeRuneInString(s[pos:])
		pos += size
		if r == utf8.RuneError && size <= 1 {
			b.WriteByte(' ')
			continue
		}
		switch {
		case (r >= 0x20 && r <= 0x7E) || r == '\n' || r == '\t':
			b.WriteRune(r)
		case r >= 0x2500 && r <= 0x259F:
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

// asciiTranslit translitera acentos portugueses e símbolos tipográficos para ASCII compatível com TTY (RNF-02).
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
	'—': "-", '–': "-", '‘': "'", '’': "'", '“': "\"", '”': "\"",
	'•': "*", '…': "...", '▸': ">", '▶': ">", '✓': "x", '●': "*", '○': "o",
}

// maxInt retorna o maior valor entre a e b.
func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
