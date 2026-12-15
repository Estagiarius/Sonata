package healthpsi

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"tui-workspace/internal/contracts"
	"tui-workspace/internal/ui/components"
)

// View renderiza a aba Saúde & Psicologia estritamente nas dimensões width x height,
// alternando entre Minha Saúde Pessoal, Estado A (cofre desmontado/trancado em
// modo fail-closed) e Estado B (cofre clínico aberto), conforme RF-PSI-01 a RF-PSI-05,
// RNF-02 e RNF-04.
func (m *Module) View(width, height int) string {
	if width <= 0 || height <= 0 {
		return ""
	}

	status, open := m.syncVaultState()

	m.mu.Lock()
	inPersonal := m.personalView
	m.mu.Unlock()

	var out string
	switch {
	case inPersonal:
		out = m.renderPersonalHealthView(width, height, status, open)
	case !open:
		out = m.renderLockedView(width, height, status)
	default:
		out = m.renderUnlockedView(width, height)
	}

	return fitExactHeight(out, width, height)
}

// renderLockedView desenha o Estado A (acesso restrito), exibindo instruções para
// montar /mnt/cofre_clinico quando VaultDiskMissing ou o campo mascarado de
// senha mestre quando VaultLocked, além de atalho isolado para Minha Saúde Pessoal (RF-PSI-01, RF-PSI-02).
func (m *Module) renderLockedView(width, height int, status contracts.VaultStatus) string {
	m.mu.Lock()
	passMasked := m.passwordInput.Masked()
	passFocused := m.passwordFocused
	unlocking := m.unlocking
	unlockErr := m.unlockErr
	m.mu.Unlock()

	mountPoint := "/mnt/cofre_clinico"
	devStatus := "DESMONTADO"
	if m.vault != nil {
		if mp := strings.TrimSpace(m.vault.MountPoint()); mp != "" {
			mountPoint = sanitizeRNF02(mp)
		}
		if ds := strings.TrimSpace(m.vault.DeviceStatus()); ds != "" {
			devStatus = sanitizeRNF02(ds)
		}
	}

	var banner string
	var diskLine string
	if status == contracts.VaultDiskMissing {
		banner = m.styles.StateWarn.Bold(true).Render("[NO-DISK] VOLUME DE DADOS CLINICOS DESMONTADO")
		diskLine = m.styles.TextSecondary.Render(fmt.Sprintf("Status do Disco (%s): ", mountPoint)) +
			m.styles.StateWarn.Render("[NO-DISK] DESMONTADO")
	} else {
		banner = m.styles.StateErr.Bold(true).Render("[LOCK] VOLUME DE DADOS CLINICOS BLOQUEADO")
		diskLabel := "[OK] MONTADO"
		if devStatus != "" && !strings.EqualFold(devStatus, "DESMONTADO") {
			diskLabel = fmt.Sprintf("[OK] MONTADO (%s)", devStatus)
		}
		diskLine = m.styles.TextSecondary.Render(fmt.Sprintf("Status do Disco (%s): ", mountPoint)) +
			m.styles.StateOK.Render(diskLabel)
	}

	cryptoLine := m.styles.TextSecondary.Render("Criptografia (AES-256-GCM + Argon2id): ") +
		m.styles.StateErr.Render("[X] TRANCADO")
	barrierLine := m.styles.TextSecondary.Render("Barreira IA / Busca Global:            ") +
		m.styles.StateOK.Render("[OK] ISOLAMENTO ATIVO")

	lines := []string{
		"",
		"  " + banner,
		"",
		"  " + diskLine,
		"  " + cryptoLine,
		"  " + barrierLine,
		"",
	}

	if status == contracts.VaultDiskMissing {
		lines = append(lines,
			"  "+m.styles.TextPrimary.Render(fmt.Sprintf("Conecte e monte o dispositivo em %s para acesso clinico.", mountPoint)),
			"  "+m.styles.TextMuted.Render("[r] Verificar disco   [s] ou [h] Abrir Minha Saude Pessoal"),
		)
	} else {
		if unlocking {
			lines = append(lines,
				"  "+m.styles.StateAI.Render("Destrancando cofre clinico (Argon2id)..."),
				"",
			)
		} else {
			boxInner := 28
			if width < 88 {
				boxInner = 22
			}
			if width < 68 {
				boxInner = 14
			}
			var fieldText string
			var fieldStyle lipgloss.Style
			if passFocused {
				display := passMasked + "_"
				if len(display) > boxInner {
					display = display[len(display)-boxInner:]
				}
				fieldText = display + strings.Repeat(" ", boxInner-len(display))
				fieldStyle = m.styles.SelectedRow
			} else {
				hint := "(Enter/i digitar)"
				if len(hint) > boxInner {
					hint = hint[:boxInner]
				}
				fieldText = hint + strings.Repeat(" ", boxInner-len(hint))
				fieldStyle = m.styles.TextMuted
			}

			actionHint := "[s/h] Minha Saude"
			if passFocused {
				actionHint = "[Enter] Destrancar  [Esc] Sair"
			}
			passLine := m.styles.TextPrimary.Render("Senha Mestre: [ ") +
				fieldStyle.Render(fieldText) +
				m.styles.TextPrimary.Render(" ]  ") +
				m.styles.TextSecondary.Render(actionHint)
			lines = append(lines, "  "+passLine)

			if unlockErr != "" {
				lines = append(lines, "  "+m.styles.StateErr.Render("[X] "+sanitizeRNF02(unlockErr)))
			} else {
				lines = append(lines, "  "+m.styles.TextMuted.Render("Atalho [s] ou [h] abre APENAS Minha Saude Pessoal (cofre isolado)."))
			}
		}
	}

	lines = append(lines,
		"",
		"  "+m.styles.TextMuted.Render("Nota: O cofre tranca automaticamente apos 5 minutos de inatividade."),
	)

	content := strings.Join(lines, "\n")
	return components.RenderCard(
		m.styles,
		"COFRE CLINICO ISOLADO - ACESSO RESTRITO",
		content,
		width,
		height,
		true,
		"ctx_psi",
	)
}

// renderUnlockedView desenha o Estado B (cofre aberto) dividindo a tela entre a
// lista de pacientes por código + resumo diário de saúde pessoal à esquerda e o
// leitor/editor de evolução clínica em Modo Zen à direita, com suporte a modal
// de cadastro de paciente e fallback para terminais estreitos (RF-PSI-04, RNF-04).
func (m *Module) renderUnlockedView(width, height int) string {
	m.mu.Lock()
	patients := append([]contracts.Patient(nil), m.patients...)
	selectedPatIdx := m.selectedPatientIdx
	sessions := append([]contracts.ClinicalSession(nil), m.sessions...)
	selectedSessIdx := m.selectedSessionIdx
	zenScroll := m.zenScrollOffset
	paneFocus := m.paneFocus
	mode := m.mode
	statusMsg := m.clinicalStatusMsg
	errMsg := m.clinicalErrMsg
	patientCodePreview := m.patientCodeInput.RenderWithCursor(26, true, "PCT-025")
	patientStatus := patientStatuses[m.patientStatusIdx]
	editorText := m.evolutionEditor.RenderWithCursor()
	editorMarked := m.evolutionEditor.RenderWithSentinel()
	editingID := m.editingSessionID
	recentHealth := append([]contracts.HealthPersonalLog(nil), m.recentHealthLogs...)
	var todayHealth *contracts.HealthPersonalLog
	if m.todayHealthLog != nil {
		cp := *m.todayHealthLog
		todayHealth = &cp
	}
	m.mu.Unlock()

	if selectedPatIdx < 0 || selectedPatIdx >= len(patients) {
		selectedPatIdx = 0
	}
	if selectedSessIdx < 0 || selectedSessIdx >= len(sessions) {
		selectedSessIdx = 0
	}

	leftW, rightW := computeSplitWidths(width)

	var base string
	// Narrow terminal fallback (< 44 cols): render only focused pane, preserving modal overlay below.
	if leftW == 0 {
		if paneFocus == focusPatients && mode != clinicalModeEditEvolution {
			healthH := minInt(6, maxInt(4, height/2))
			patH := height - healthH
			base = lipgloss.JoinVertical(
				lipgloss.Left,
				m.renderPatientsCard(patients, selectedPatIdx, width, patH, true),
				m.renderTodayHealthCard(recentHealth, todayHealth, width, healthH),
			)
		} else {
			base = m.renderEvolutionCard(patients, selectedPatIdx, sessions, selectedSessIdx, zenScroll, mode, editorText, editorMarked, editingID, statusMsg, errMsg, width, height, true)
		}
	} else {
		healthCardH := 6
		if height >= 18 {
			healthCardH = 7
		} else if height < 12 {
			healthCardH = maxInt(3, height/2)
		}
		patientsCardH := height - healthCardH
		if patientsCardH < 3 {
			patientsCardH = 3
			healthCardH = maxInt(0, height-patientsCardH)
		}

		patientsCard := m.renderPatientsCard(patients, selectedPatIdx, leftW, patientsCardH, paneFocus == focusPatients && mode == clinicalModeBrowse)
		var leftCol string
		if healthCardH > 0 {
			healthCard := m.renderTodayHealthCard(recentHealth, todayHealth, leftW, healthCardH)
			leftCol = lipgloss.JoinVertical(lipgloss.Left, patientsCard, healthCard)
		} else {
			leftCol = patientsCard
		}

		rightCard := m.renderEvolutionCard(
			patients,
			selectedPatIdx,
			sessions,
			selectedSessIdx,
			zenScroll,
			mode,
			editorText,
			editorMarked,
			editingID,
			statusMsg,
			errMsg,
			rightW,
			height,
			paneFocus == focusEvolution || mode == clinicalModeEditEvolution,
		)

		base = lipgloss.JoinHorizontal(lipgloss.Top, leftCol, " ", rightCard)
	}

	if mode == clinicalModeNewPatient {
		modalW := minInt(54, maxInt(28, width-6))
		bodyLines := []string{
			"Codigo identificador (ex: PCT-025):",
			"> " + patientCodePreview,
			"",
			fmt.Sprintf("Status: [%s]  (Tab alternar: Ativo/Pausa/Alta)", patientStatus),
			m.styles.TextMuted.Render("Sigilo: use apenas codigo/iniciais."),
		}
		if errMsg != "" {
			bodyLines = append(bodyLines, m.styles.StateErr.Render("[!] "+sanitizeRNF02(errMsg)))
		}
		bodyLines = append(bodyLines, "", "[Enter] Salvar   [Esc] Cancelar")
		return components.OverlayModal(
			m.styles,
			base,
			"NOVO PACIENTE (CODIGO)",
			strings.Join(bodyLines, "\n"),
			width,
			height,
			modalW,
		)
	}

	return base
}

// renderPatientsCard renderiza o cartão esquerdo de pacientes identificados
// exclusivamente por código/iniciais e status clínico (RF-PSI-04).
func (m *Module) renderPatientsCard(patients []contracts.Patient, selectedIdx int, width, height int, focused bool) string {
	innerW := maxInt(1, width-4)
	innerH := maxInt(1, height-2)

	var rows []string
	if len(patients) == 0 {
		rows = append(rows, m.styles.TextMuted.Render("(Nenhum paciente)"))
		if innerH >= 2 {
			rows = append(rows, m.styles.TextSecondary.Render("[a] Criar codigo"))
		}
	} else {
		listH := innerH
		if innerH >= 4 {
			listH = innerH - 1 // Reserve bottom line for quick hint
		}
		start := 0
		if selectedIdx >= listH {
			start = selectedIdx - listH + 1
		}
		end := start + listH
		if end > len(patients) {
			end = len(patients)
		}
		for i := start; i < end; i++ {
			p := patients[i]
			code := sanitizeRNF02(p.CodeAlias)
			st := sanitizeRNF02(p.Status)
			if st == "" {
				st = "Ativo"
			}
			prefix := "  "
			if i == selectedIdx {
				prefix = "> "
			}
			line := components.Truncate(fmt.Sprintf("%s%s (%s)", prefix, code, st), innerW)
			if i == selectedIdx {
				if lw := lipgloss.Width(line); lw < innerW {
					line += strings.Repeat(" ", innerW-lw)
				}
				rows = append(rows, m.styles.SelectedRow.Render(line))
			} else {
				rows = append(rows, m.styles.TextPrimary.Render(line))
			}
		}
		if innerH >= 4 {
			for len(rows) < innerH-1 {
				rows = append(rows, "")
			}
			rows = append(rows, m.styles.TextMuted.Render(components.Truncate("[j/k] Sel  [a] Novo", innerW)))
		}
	}

	return components.RenderCard(
		m.styles,
		"PACIENTES (CODIGOS)",
		strings.Join(rows, "\n"),
		width,
		height,
		focused,
		"ctx_psi",
	)
}

// renderTodayHealthCard exibe o resumo compacto de sono (sparkline 7d), energia
// e medicação pessoal do usuário no canto inferior esquerdo do Estado B (RF-PSI-05).
func (m *Module) renderTodayHealthCard(logs []contracts.HealthPersonalLog, today *contracts.HealthPersonalLog, width, height int) string {
	innerW := maxInt(1, width-4)
	hoursText, spark, energy, medTaken := m.renderSleepSparklineAndStats(logs, today)

	sleepLine := fmt.Sprintf("Sono: %s", hoursText)
	if spark != "" {
		sleepLine = fmt.Sprintf("Sono: %s %s", hoursText, spark)
	}

	energyBar := components.RenderProgress(m.styles, float64(energy)*20, 5, fmt.Sprintf("%d/5", energy))
	energyLine := "Energia: " + energyBar

	medLine := "Medicacao: [ ] Pendente"
	if medTaken {
		medLine = "Medicacao: [x] Tomada"
	}

	lines := []string{
		components.Truncate(m.styles.TextPrimary.Render(sleepLine), innerW),
		components.Truncate(energyLine, innerW),
		components.Truncate(m.styles.TextSecondary.Render(medLine), innerW),
		components.Truncate(m.styles.TextMuted.Render("[h] Registrar hoje"), innerW),
	}

	return components.RenderCard(
		m.styles,
		"MINHA SAUDE (HOJE)",
		strings.Join(lines, "\n"),
		width,
		height,
		false,
		"",
	)
}

// renderEvolutionCard renderiza o painel direito em Modo Zen (máximo 78 colunas)
// para leitura e edição Markdown das evoluções clínicas da sessão selecionada (RF-PSI-04).
func (m *Module) renderEvolutionCard(
	patients []contracts.Patient,
	selectedPatIdx int,
	sessions []contracts.ClinicalSession,
	selectedSessIdx int,
	zenScroll int,
	mode clinicalMode,
	editorText string,
	editorMarked string,
	editingID int64,
	statusMsg string,
	errMsg string,
	width, height int,
	focused bool,
) string {
	title := "EVOLUCAO CLINICA (MODO ZEN)"
	var activePatient *contracts.Patient
	if len(patients) > 0 && selectedPatIdx >= 0 && selectedPatIdx < len(patients) {
		p := patients[selectedPatIdx]
		activePatient = &p
		title = fmt.Sprintf("EVOLUCAO CLINICA - %s (MODO ZEN)", sanitizeRNF02(p.CodeAlias))
	}

	innerW := maxInt(1, width-4)
	innerH := maxInt(1, height-2)

	colWidth := minInt(78, innerW)
	divider := strings.Repeat("─", minInt(colWidth, 62))

	var zenContent string
	effectiveScroll := zenScroll

	if mode == clinicalModeEditEvolution {
		var sessLabel string
		for i, s := range sessions {
			if s.ID == editingID || (editingID == 0 && i == selectedSessIdx) {
				sessLabel = fmt.Sprintf("Editando Sessao #%d - %s", i+1, sanitizeRNF02(s.SessionDate))
				break
			}
		}
		if sessLabel == "" {
			sessLabel = "Editando Evolucao Clinica"
		}
		var bodyParts []string
		bodyParts = append(bodyParts, sessLabel, divider, editorText)
		if errMsg != "" {
			bodyParts = append(bodyParts, "", "[!] "+sanitizeRNF02(errMsg))
		}
		bodyParts = append(bodyParts, "", divider, "[Ctrl+S] Salvar Evolucao   [Esc] Cancelar")
		zenContent = strings.Join(bodyParts, "\n")

		markedDoc := strings.Join([]string{sessLabel, divider, editorMarked}, "\n")
		wrappedLines := strings.Split(ansi.Wrap(markedDoc, colWidth, ""), "\n")
		cursorRow := 2
		for idx, wl := range wrappedLines {
			if strings.Contains(wl, "\x1b[7m_\x1b[0m") {
				cursorRow = idx
				break
			}
		}
		effectiveScroll = 0
		if innerH > 5 && cursorRow >= innerH-3 {
			effectiveScroll = cursorRow - (innerH - 4)
		}
	} else if activePatient == nil {
		zenContent = strings.Join([]string{
			"Cofre clinico aberto e isolado.",
			"",
			"Nenhum paciente cadastrado.",
			"Pressione [a] para criar um novo codigo identificador (ex: PCT-025).",
			"",
			"Nota: Nao armazene nomes civis completos; utilize codigos ou iniciais.",
		}, "\n")
	} else if len(sessions) == 0 {
		zenContent = strings.Join([]string{
			fmt.Sprintf("Paciente: %s (%s)", sanitizeRNF02(activePatient.CodeAlias), sanitizeRNF02(activePatient.Status)),
			divider,
			"Nenhuma sessao registrada ainda.",
			"",
			"Pressione [n] para registrar nova sessao clinica.",
		}, "\n")
	} else {
		sess := sessions[selectedSessIdx]
		sessNum := selectedSessIdx + 1
		attend := "[ ]"
		if sess.Attendance {
			attend = "[x]"
		}

		var bodyParts []string
		if len(sessions) > 1 {
			var navTokens []string
			for i, s := range sessions {
				mark := " "
				if i == selectedSessIdx {
					mark = ">"
				}
				att := "[ ]"
				if s.Attendance {
					att = "[x]"
				}
				navTokens = append(navTokens, fmt.Sprintf("%s#%d(%s%s)", mark, i+1, sanitizeRNF02(s.SessionDate), att))
			}
			bodyParts = append(bodyParts, "Sessoes: "+strings.Join(navTokens, "  ")+"  ([/] trocar)")
		}

		bodyParts = append(bodyParts,
			fmt.Sprintf("Sessao #%d - %s | Comparecimento: %s", sessNum, sanitizeRNF02(sess.SessionDate), attend),
			divider,
		)

		mdText := strings.TrimSpace(sanitizeRNF02(sess.EncryptedEvolutionMD))
		if mdText == "" {
			bodyParts = append(bodyParts, "(Sem evolucao registrada - pressione [e] para escrever em Markdown)")
		} else {
			bodyParts = append(bodyParts, mdText)
		}

		bodyParts = append(bodyParts, "", divider)
		if errMsg != "" {
			bodyParts = append(bodyParts, "[!] "+sanitizeRNF02(errMsg))
		} else if statusMsg != "" {
			bodyParts = append(bodyParts, "[OK] "+sanitizeRNF02(statusMsg))
		}
		bodyParts = append(bodyParts, "[n] Nova Evolucao   [e] Editar Markdown   [v] Comparecimento")

		zenContent = strings.Join(bodyParts, "\n")
	}

	zenBody := components.RenderZen(m.styles, zenContent, innerW, innerH, 78, effectiveScroll)
	return components.RenderCard(
		m.styles,
		title,
		zenBody,
		width,
		height,
		focused,
		"ctx_psi",
	)
}

// renderPersonalHealthView desenha o submódulo Minha Saúde Pessoal (RF-PSI-05),
// exibindo à esquerda os sparklines de 7 dias e o estado isolado do cofre e à
// direita o formulário de registro diário (sono, energia, humor, medicação e notas),
// acessível mesmo com o cofre desmontado ou trancado.
func (m *Module) renderPersonalHealthView(width, height int, vaultStatus contracts.VaultStatus, vaultOpen bool) string {
	leftHistW := 30
	if width >= 96 {
		leftHistW = 32
	}
	rightFormInnerW := maxInt(16, width-1-leftHistW-4)
	notesMaxW := maxInt(10, rightFormInnerW-27)

	m.mu.Lock()
	recentLogs := append([]contracts.HealthPersonalLog(nil), m.recentHealthLogs...)
	focusField := m.healthFocusField
	sleepStr := m.sleepHoursInput.RenderWithCursor(8, focusField == healthFieldSleepHours, "7.0")
	sleepQ := m.sleepQuality
	energy := m.energyLevel
	mood := m.moodScore
	medTaken := m.medicationTaken
	notesStr := m.healthNotesInput.RenderWithCursor(notesMaxW, focusField == healthFieldNotes, "Observacoes...")
	statusMsg := m.healthStatusMsg
	errMsg := m.healthErrMsg
	todayStr := m.nowFn().Format("2006-01-02")
	m.mu.Unlock()

	ordered := sortedHealthLogsAsc(recentLogs)
	var sleepVals, energyVals, moodVals []float64
	maxSleep := 10.0
	for _, l := range ordered {
		sleepVals = append(sleepVals, l.SleepHours)
		energyVals = append(energyVals, float64(l.EnergyLevel))
		moodVals = append(moodVals, float64(l.MoodScore))
		if l.SleepHours > maxSleep {
			maxSleep = l.SleepHours
		}
	}

	sleepSpark := "(sem dados)"
	energySpark := "(sem dados)"
	moodSpark := "(sem dados)"
	if len(ordered) > 0 {
		sleepSpark = components.RenderSparkline(sleepVals, 0, maxSleep)
		energySpark = components.RenderSparkline(energyVals, 1, 5)
		moodSpark = components.RenderSparkline(moodVals, 1, 5)
	}

	vaultBadge := "[NO-DISK] COFRE BLOQUEADO"
	vaultStyle := m.styles.StateWarn
	if vaultOpen {
		vaultBadge = "[OPEN] COFRE ABERTO"
		vaultStyle = m.styles.StateOK
	} else if vaultStatus == contracts.VaultLocked {
		vaultBadge = "[LOCK] COFRE TRANCADO"
		vaultStyle = m.styles.StateErr
	}

	histLines := []string{
		vaultStyle.Render(vaultBadge),
		m.styles.TextMuted.Render("Dados clinicos isolados"),
		"",
		fmt.Sprintf("Sono (7d):    %s", sleepSpark),
		fmt.Sprintf("Energia (7d): %s", energySpark),
		fmt.Sprintf("Humor (7d):   %s", moodSpark),
		"",
		"Hoje Energia: " + components.RenderProgress(m.styles, float64(energy)*20, 5, fmt.Sprintf("%d/5", energy)),
	}
	if len(ordered) > 0 {
		histLines = append(histLines, "", m.styles.TextSecondary.Render("Ultimos registros:"))
		start := 0
		if len(ordered) > 4 {
			start = len(ordered) - 4
		}
		for i := len(ordered) - 1; i >= start; i-- {
			l := ordered[i]
			med := "[ ]"
			if l.MedicationTaken {
				med = "[x]"
			}
			shortDate := sanitizeRNF02(l.Date)
			if len(shortDate) == 10 && shortDate[4] == '-' {
				shortDate = shortDate[5:]
			}
			histLines = append(histLines, fmt.Sprintf("%s %.1fh E:%d H:%d %s", shortDate, l.SleepHours, l.EnergyLevel, l.MoodScore, med))
		}
	}

	medDisplay := "[ ] Nao (s/n)"
	if medTaken {
		medDisplay = "[x] Sim (s/n)"
	}

	formRow := func(idx healthField, label, value string) string {
		prefix := "  "
		if focusField == idx {
			prefix = "> "
		}
		line := fmt.Sprintf("%s%-20s %s", prefix, label, value)
		if focusField == idx {
			return m.styles.SelectedRow.Render(line)
		}
		return m.styles.TextPrimary.Render(line)
	}

	saveBtn := "[ Salvar Registro (Ctrl+S) ]"
	if focusField == healthFieldSave {
		saveBtn = m.styles.SelectedRow.Render("> [ Salvar Registro (Enter / Ctrl+S) ]")
	} else {
		saveBtn = "  " + m.styles.StateOK.Render(saveBtn)
	}

	formLines := []string{
		m.styles.TextSecondary.Render(fmt.Sprintf("Hoje (%s) - separado do cofre clinico", todayStr)),
		"",
		formRow(healthFieldSleepHours, "Horas de sono:", fmt.Sprintf("[ %s ] (+/-)", sleepStr)),
		formRow(healthFieldSleepQuality, "Qualidade sono (1-5):", renderScale15(sleepQ)),
		formRow(healthFieldEnergyLevel, "Energia (1-5):", renderScale15(energy)),
		formRow(healthFieldMoodScore, "Humor (1-5):", renderScale15(mood)),
		formRow(healthFieldMedication, "Medicacao tomada:", medDisplay),
		formRow(healthFieldNotes, "Notas:", "[ "+notesStr+" ]"),
		"",
		saveBtn,
		"",
	}

	if errMsg != "" {
		formLines = append(formLines, m.styles.StateErr.Render("[!] "+sanitizeRNF02(errMsg)))
	} else if statusMsg != "" {
		formLines = append(formLines, m.styles.StateOK.Render("[OK] "+sanitizeRNF02(statusMsg)))
	} else {
		formLines = append(formLines, m.styles.TextMuted.Render("Energia/sono atualizam carga no TDAH."))
	}
	formLines = append(formLines, m.styles.TextMuted.Render("Tab/Up/Down: Campo | Left/Right/1-5: Valor | Esc: Voltar"))

	if width >= 76 {
		rightW := width - 1 - leftHistW
		histCard := components.RenderCard(m.styles, "HISTORICO 7 DIAS", strings.Join(histLines, "\n"), leftHistW, height, false, "")
		formCard := components.RenderCard(m.styles, "MINHA SAUDE PESSOAL", strings.Join(formLines, "\n"), rightW, height, true, "ctx_psi")
		return lipgloss.JoinHorizontal(lipgloss.Top, histCard, " ", formCard)
	}

	// Compact terminal fallback
	return components.RenderCard(
		m.styles,
		"MINHA SAUDE PESSOAL",
		strings.Join(append(histLines[:minInt(6, len(histLines))], append([]string{""}, formLines...)...), "\n"),
		width,
		height,
		true,
		"ctx_psi",
	)
}

// renderScale15 formata uma escala discreta de 1 a 5 destacando o valor atual entre colchetes.
func renderScale15(val int) string {
	val = clampInt(val, 1, 5)
	parts := make([]string, 5)
	for i := 1; i <= 5; i++ {
		if i == val {
			parts[i-1] = fmt.Sprintf("[%d]", i)
		} else {
			parts[i-1] = fmt.Sprintf(" %d ", i)
		}
	}
	return strings.Join(parts, "")
}

// computeSplitWidths calcula as larguras responsivas dos painéis esquerdo e direito
// no Estado B, retornando leftW=0 em terminais estreitos para fallback em coluna única (RNF-04).
func computeSplitWidths(totalWidth int) (leftW, rightW int) {
	if totalWidth < 44 {
		return 0, totalWidth
	}
	if totalWidth >= 96 {
		leftW = 30
	} else if totalWidth >= 70 {
		leftW = 28
	} else {
		leftW = totalWidth * 36 / 100
		if leftW < 18 {
			leftW = 18
		}
	}
	rightW = totalWidth - 1 - leftW
	if rightW < 20 {
		return 0, totalWidth
	}
	return leftW, rightW
}

// minInt retorna o menor inteiro entre a e b.
func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// maxInt retorna o maior inteiro entre a e b.
func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
