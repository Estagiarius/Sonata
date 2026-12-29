package teaching

import (
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"tui-workspace/internal/contracts"
	"tui-workspace/internal/ui/components"
)

// lessonStatuses define os estados válidos de um plano de aula na UI e persistência (RF-DOC-02).
var lessonStatuses = []string{"Planejada", "Ministrada", "Reagendada"}

// saveLessonPlanCmd persiste assincronamente um plano de aula no TeachingStore
// e atualiza o índice global SearchRegistry (RF-DOC-02, RNF-05).
func (m *Module) saveLessonPlanCmd(plan contracts.LessonPlan) tea.Cmd {
	store := m.teaching
	search := m.search
	return func() tea.Msg {
		saved := plan
		if store != nil {
			var err error
			saved, err = store.SaveLessonPlan(plan)
			if err != nil {
				return planSavedMsg{err: err}
			}
		} else if saved.ID == 0 {
			saved.ID = time.Now().UnixNano()
		}

		if search != nil {
			_ = search.Upsert(contracts.SearchItem{
				ID:         fmt.Sprintf("teaching:plan:%d", saved.ID),
				Module:     contracts.ModTeaching,
				EntityType: "lesson",
				Title:      saved.Topic,
				Snippet:    fmt.Sprintf("%s [%s] %s", saved.Date, saved.Status, saved.Objectives),
				Tags:       []string{"docencia", "plano", saved.Status},
			})
		}

		return planSavedMsg{plan: saved}
	}
}

// markLessonCompletedCmd marca uma aula como "Ministrada", atualiza o SearchRegistry
// e publica contracts.EvtLessonCompleted no EventBus para abertura do Diário (RF-DOC-02, RF-DOC-03, RF-CORE-04).
func (m *Module) markLessonCompletedCmd(plan contracts.LessonPlan) tea.Cmd {
	store := m.teaching
	bus := m.bus
	search := m.search
	return func() tea.Msg {
		plan.Status = "Ministrada"
		saved := plan
		if store != nil {
			var err error
			saved, err = store.SaveLessonPlan(plan)
			if err != nil {
				return lessonMarkedCompletedMsg{err: err}
			}
		} else if saved.ID == 0 {
			saved.ID = time.Now().UnixNano()
		}

		if search != nil {
			_ = search.Upsert(contracts.SearchItem{
				ID:         fmt.Sprintf("teaching:plan:%d", saved.ID),
				Module:     contracts.ModTeaching,
				EntityType: "lesson",
				Title:      saved.Topic,
				Snippet:    fmt.Sprintf("%s [%s] %s", saved.Date, saved.Status, saved.DeliveredNotes),
				Tags:       []string{"docencia", "plano", saved.Status},
			})
		}

		evDate := time.Now()
		if parsed, err := time.Parse("2006-01-02", strings.TrimSpace(saved.Date)); err == nil {
			evDate = parsed
		}

		if bus != nil {
			bus.Publish(contracts.DomainEvent{
				Topic:     contracts.EvtLessonCompleted,
				Source:    contracts.ModTeaching,
				Timestamp: time.Now(),
				Payload: contracts.LessonCompletedPayload{
					PlanID:  saved.ID,
					ClassID: saved.ClassID,
					Date:    evDate,
					Topic:   saved.Topic,
				},
			})
		}

		return lessonMarkedCompletedMsg{plan: saved}
	}
}

// upsertPlanInMemory insere ou atualiza um plano na lista em cache e posiciona o cursor nele.
func (m *Module) upsertPlanInMemory(saved contracts.LessonPlan) {
	for i := range m.plans {
		if m.plans[i].ID == saved.ID && saved.ID != 0 {
			m.plans[i] = saved
			m.planCursor = i
			return
		}
	}
	m.plans = append(m.plans, saved)
	m.planCursor = len(m.plans) - 1
}

// selectedPlan retorna o plano atualmente focado na sub-aba [1] Planos.
func (m *Module) selectedPlan() (contracts.LessonPlan, bool) {
	if m.planCursor < 0 || m.planCursor >= len(m.plans) {
		return contracts.LessonPlan{}, false
	}
	return m.plans[m.planCursor], true
}

// openPlanInDiary alterna para a sub-aba [2] Diário carregando o plano informado (RF-DOC-03).
func (m *Module) openPlanInDiary(plan contracts.LessonPlan) {
	m.activeSubTab = subTabDiario
	m.diaryEditing = false
	m.diaryField = 0
	m.diaryActivePlan = plan
	m.hasDiaryPlan = true
	m.syncDiaryInputsFromPlan(plan)
	m.statusMsg = fmt.Sprintf("Diario aberto: %s", sanitizeRNF02(plan.Topic))
}

// syncDiaryInputsFromPlan sincroniza os campos de edição do Diário com os valores do plano e remove o foco.
func (m *Module) syncDiaryInputsFromPlan(plan contracts.LessonPlan) {
	m.diaryDeliveredInput.SetValue(plan.DeliveredNotes)
	m.diaryStopInput.SetValue(plan.StopPoint)
	m.diaryPendingInput.SetValue(plan.NextPending)
	m.diaryDeliveredInput.Blur()
	m.diaryStopInput.Blur()
	m.diaryPendingInput.Blur()
}

// resetDiaryState limpa o plano e os buffers do Diário ao trocar de turma (RF-DOC-03).
func (m *Module) resetDiaryState() {
	m.diaryActivePlan = contracts.LessonPlan{}
	m.hasDiaryPlan = false
	m.diaryEditing = false
	m.diaryField = 0
	m.diaryDeliveredInput.Reset()
	m.diaryStopInput.Reset()
	m.diaryPendingInput.Reset()
	m.diaryDeliveredInput.Blur()
	m.diaryStopInput.Blur()
	m.diaryPendingInput.Blur()
}

// applyPendingDiaryTarget localiza e abre no Diário o plano referenciado por um
// evento EvtLessonCompleted pendente, criando rascunho em memória caso ainda não exista (RF-DOC-03, RF-CORE-04).
func (m *Module) applyPendingDiaryTarget() {
	if m.pendingDiaryTarget == nil {
		return
	}
	target := *m.pendingDiaryTarget
	if target.ClassID > 0 && m.activeClassID > 0 && target.ClassID != m.activeClassID {
		return
	}

	var matched *contracts.LessonPlan
	for i := range m.plans {
		if target.PlanID > 0 && m.plans[i].ID == target.PlanID {
			m.planCursor = i
			matched = &m.plans[i]
			break
		}
	}
	if matched == nil && target.Topic != "" {
		for i := range m.plans {
			if strings.EqualFold(strings.TrimSpace(m.plans[i].Topic), strings.TrimSpace(target.Topic)) {
				m.planCursor = i
				matched = &m.plans[i]
				break
			}
		}
	}

	m.pendingDiaryTarget = nil
	if matched != nil {
		m.openPlanInDiary(*matched)
		return
	}

	dateStr := time.Now().Format("2006-01-02")
	if !target.Date.IsZero() {
		dateStr = target.Date.Format("2006-01-02")
	}
	fallbackPlan := contracts.LessonPlan{
		ID:      target.PlanID,
		ClassID: target.ClassID,
		Date:    dateStr,
		Topic:   target.Topic,
		Status:  "Ministrada",
	}
	if fallbackPlan.Topic == "" {
		if target.PlanID > 0 {
			fallbackPlan.Topic = fmt.Sprintf("Aula #%d", target.PlanID)
		} else {
			fallbackPlan.Topic = "Aula ministrada"
		}
	}
	if fallbackPlan.ID > 0 {
		m.upsertPlanInMemory(fallbackPlan)
	}
	m.openPlanInDiary(fallbackPlan)
}

// handlePlansKey gerencia navegação na lista de planos, rolagem no Modo Zen,
// criação (n), edição (e) e conclusão de aula (m) na sub-aba [1] Planos (RF-DOC-02).
func (m *Module) handlePlansKey(msg tea.KeyMsg) tea.Cmd {
	switch msg.String() {
	case "j", "down":
		if len(m.plans) > 0 && m.planCursor < len(m.plans)-1 {
			m.planCursor++
			m.planScroll = 0
		}
	case "k", "up":
		if len(m.plans) > 0 && m.planCursor > 0 {
			m.planCursor--
			m.planScroll = 0
		}
	case "J", "pgdown", "ctrl+d":
		m.planScroll += 3
	case "K", "pgup", "ctrl+u":
		m.planScroll = maxInt(0, m.planScroll-3)
	case "n":
		m.openLessonFormModal(nil)
	case "e":
		if p, ok := m.selectedPlan(); ok {
			m.openLessonFormModal(&p)
		}
	case "m":
		p, ok := m.selectedPlan()
		if !ok {
			m.statusMsg = "Nenhum plano selecionado para marcar."
			return nil
		}
		m.statusMsg = "Marcando aula como Ministrada..."
		return m.markLessonCompletedCmd(p)
	}
	return nil
}

// openLessonFormModal abre o modal de criação ou edição de plano de aula (RF-DOC-02).
func (m *Module) openLessonFormModal(existing *contracts.LessonPlan) {
	if existing == nil && m.activeClassID <= 0 {
		m.statusMsg = "[!] Selecione uma Turma"
		return
	}
	m.modal = modalLessonForm
	m.modalField = 0
	m.lessonStatusIdx = 0
	m.editingPlanID = 0

	if existing != nil {
		m.editingPlanID = existing.ID
		m.lessonTopicInput.SetValue(existing.Topic)
		m.lessonDateInput.SetValue(existing.Date)
		m.lessonObjectivesInput.SetValue(existing.Objectives)
		m.lessonMethodologyInput.SetValue(existing.Methodology)
		m.lessonResourcesInput.SetValue(existing.Resources)
		for i, st := range lessonStatuses {
			if strings.EqualFold(st, strings.TrimSpace(existing.Status)) {
				m.lessonStatusIdx = i
				break
			}
		}
	} else {
		m.lessonTopicInput.Reset()
		m.lessonDateInput.SetValue(time.Now().Format("2006-01-02"))
		m.lessonObjectivesInput.Reset()
		m.lessonMethodologyInput.Reset()
		m.lessonResourcesInput.Reset()
	}

	m.focusLessonFormField(0)
}

// focusLessonFormField alterna o foco circularmente entre os 5 campos textuais e o seletor de status do plano.
func (m *Module) focusLessonFormField(idx int) {
	m.modalField = ((idx % 6) + 6) % 6
	inputs := []*lineInput{
		&m.lessonTopicInput,
		&m.lessonDateInput,
		&m.lessonObjectivesInput,
		&m.lessonMethodologyInput,
		&m.lessonResourcesInput,
	}
	for i, in := range inputs {
		if i == m.modalField {
			in.Focus()
		} else {
			in.Blur()
		}
	}
}

// handleLessonFormModalKey controla a navegação e submissão do modal de plano de aula (RF-DOC-02, RNF-03).
func (m *Module) handleLessonFormModalKey(msg tea.KeyMsg) tea.Cmd {
	switch msg.Type {
	case tea.KeyEsc:
		m.closeModal()
		return nil
	case tea.KeyTab, tea.KeyDown:
		m.focusLessonFormField(m.modalField + 1)
		return nil
	case tea.KeyShiftTab, tea.KeyUp:
		m.focusLessonFormField(m.modalField - 1)
		return nil
	case tea.KeyCtrlS:
		return m.submitLessonForm()
	case tea.KeyEnter:
		if m.modalField < 5 && strings.TrimSpace(m.lessonTopicInput.Value()) == "" {
			m.statusMsg = "Informe o tema da aula."
			return nil
		}
		return m.submitLessonForm()
	}

	if m.modalField == 5 {
		switch msg.String() {
		case "left", "h":
			m.lessonStatusIdx = (m.lessonStatusIdx + len(lessonStatuses) - 1) % len(lessonStatuses)
		case "right", "l", " ":
			m.lessonStatusIdx = (m.lessonStatusIdx + 1) % len(lessonStatuses)
		}
		return nil
	}

	switch m.modalField {
	case 0:
		m.lessonTopicInput.Update(msg)
	case 1:
		m.lessonDateInput.Update(msg)
	case 2:
		m.lessonObjectivesInput.Update(msg)
	case 3:
		m.lessonMethodologyInput.Update(msg)
	case 4:
		m.lessonResourcesInput.Update(msg)
	}
	return nil
}

// submitLessonForm valida o tema obrigatório, preserva notas de Diário já existentes
// em edições e agenda o salvamento assíncrono via saveLessonPlanCmd (RF-DOC-02).
func (m *Module) submitLessonForm() tea.Cmd {
	topic := strings.TrimSpace(m.lessonTopicInput.Value())
	if topic == "" {
		m.statusMsg = "Tema da aula obrigatorio."
		return nil
	}
	dateStr := strings.TrimSpace(m.lessonDateInput.Value())
	if dateStr == "" {
		dateStr = time.Now().Format("2006-01-02")
	}

	plan := contracts.LessonPlan{
		ID:          m.editingPlanID,
		ClassID:     m.activeClassID,
		Date:        sanitizeRNF02(dateStr),
		Topic:       sanitizeRNF02(topic),
		Objectives:  sanitizeRNF02(strings.TrimSpace(m.lessonObjectivesInput.Value())),
		Methodology: sanitizeRNF02(strings.TrimSpace(m.lessonMethodologyInput.Value())),
		Resources:   sanitizeRNF02(strings.TrimSpace(m.lessonResourcesInput.Value())),
		Status:      lessonStatuses[m.lessonStatusIdx],
	}
	if m.editingPlanID > 0 {
		for _, p := range m.plans {
			if p.ID == m.editingPlanID {
				plan.DeliveredNotes = p.DeliveredNotes
				plan.StopPoint = p.StopPoint
				plan.NextPending = p.NextPending
				break
			}
		}
	}

	m.closeModal()
	m.statusMsg = "Salvando plano de aula..."
	return m.saveLessonPlanCmd(plan)
}

// renderLessonFormModalBody renderiza os campos do formulário de plano de aula conforme RNF-02.
func (m *Module) renderLessonFormModalBody(contentWidth int) string {
	statusVal := lessonStatuses[m.lessonStatusIdx]
	statusMarker := "  "
	if m.modalField == 5 {
		statusMarker = "> "
	}
	statusLine := fmt.Sprintf("%sStatus: < %s >", statusMarker, statusVal)
	if m.modalField == 5 {
		statusLine = m.styles.SelectedRow.Render(components.Truncate(statusLine, contentWidth))
	} else {
		statusLine = m.styles.TextSecondary.Render(components.Truncate(statusLine, contentWidth))
	}

	lines := []string{
		m.styles.TextSecondary.Render(components.Truncate("Turma: "+m.selectedClassLabel(), contentWidth)),
		"",
		m.lessonTopicInput.View(m.styles, contentWidth, "Tema da aula..."),
		m.lessonDateInput.View(m.styles, contentWidth, "YYYY-MM-DD"),
		m.lessonObjectivesInput.View(m.styles, contentWidth, "Objetivos de aprendizagem..."),
		m.lessonMethodologyInput.View(m.styles, contentWidth, "Metodologia..."),
		m.lessonResourcesInput.View(m.styles, contentWidth, "Recursos (slides, quadro, lab)..."),
		statusLine,
		"",
		m.styles.TextMuted.Render(components.Truncate("[Tab] Campo  [Enter/Ctrl+S] Salvar  [Esc] Cancelar", contentWidth)),
	}
	return strings.Join(lines, "\n")
}

// renderPlanosView renderiza a sub-aba [1] Planos com lista de planos por status e
// pré-visualização editorial em Modo Zen de até 78 colunas (RF-DOC-02, RNF-02).
func (m *Module) renderPlanosView(width, height int) string {
	if width <= 0 || height <= 0 {
		return ""
	}
	if len(m.plans) == 0 {
		empty := []string{
			m.styles.TextSecondary.Render(components.Truncate("Turma: "+m.selectedClassLabel(), width)),
			"",
			m.styles.TextMuted.Render(components.Truncate("Nenhum plano de aula cadastrado para esta turma.", width)),
			m.styles.TextPrimary.Render(components.Truncate("[n] Criar plano de aula   [g] Gerar rascunho com Ollama", width)),
		}
		return strings.Join(empty, "\n")
	}

	listH := minInt(maxInt(3, len(m.plans)), maxInt(3, height/3))
	if listH >= height-3 {
		listH = maxInt(2, height/3)
	}
	start := 0
	if m.planCursor >= listH {
		start = m.planCursor - listH + 1
	}
	end := minInt(len(m.plans), start+listH)

	var listLines []string
	for i := start; i < end; i++ {
		p := m.plans[i]
		prefix := "  "
		if i == m.planCursor {
			prefix = "> "
		}
		st := sanitizeRNF02(p.Status)
		if st == "" {
			st = "Planejada"
		}
		rowTxt := fmt.Sprintf("%s[%s] %s - %s", prefix, st, sanitizeRNF02(p.Date), sanitizeRNF02(p.Topic))
		rowTxt = components.Truncate(rowTxt, width)
		if i == m.planCursor {
			listLines = append(listLines, m.styles.SelectedRow.Render(rowTxt))
		} else if strings.EqualFold(st, "Ministrada") {
			listLines = append(listLines, m.styles.StateOK.Render(rowTxt))
		} else if strings.EqualFold(st, "Reagendada") {
			listLines = append(listLines, m.styles.StateWarn.Render(rowTxt))
		} else {
			listLines = append(listLines, m.styles.TextPrimary.Render(rowTxt))
		}
	}

	sep := m.styles.BorderMuted.Render(strings.Repeat("┄", width))
	zenH := height - len(listLines) - 1
	if zenH < 1 {
		return strings.Join(listLines[:minInt(len(listLines), height)], "\n")
	}

	sel := m.plans[m.planCursor]
	zenDoc := formatPlanForZen(sel)
	zenRendered := components.RenderZen(m.styles, zenDoc, width, zenH, 78, m.planScroll)

	return strings.Join(listLines, "\n") + "\n" + sep + "\n" + zenRendered
}

// formatPlanForZen formata os detalhes do plano de aula e eventual registro de Diário
// para leitura em Modo Zen dentro do padrão RNF-02 (RF-DOC-02, RF-DOC-03).
func formatPlanForZen(p contracts.LessonPlan) string {
	status := sanitizeRNF02(p.Status)
	if status == "" {
		status = "Planejada"
	}
	lines := []string{
		fmt.Sprintf("TEMA: %s", sanitizeRNF02(p.Topic)),
		fmt.Sprintf("Data: %s  |  Status: [%s]", sanitizeRNF02(p.Date), status),
		"",
		"OBJETIVOS:",
		valueOrDash(p.Objectives),
		"",
		"METODOLOGIA:",
		valueOrDash(p.Methodology),
		"",
		"RECURSOS:",
		valueOrDash(p.Resources),
	}
	if strings.TrimSpace(p.DeliveredNotes) != "" || strings.TrimSpace(p.StopPoint) != "" || strings.TrimSpace(p.NextPending) != "" {
		lines = append(lines,
			"",
			"--- DIARIO POS-AULA ---",
			"Ministrado: "+valueOrDash(p.DeliveredNotes),
			"Ponto de parada: "+valueOrDash(p.StopPoint),
			"Pendencias: "+valueOrDash(p.NextPending),
		)
	}
	return strings.Join(lines, "\n")
}

// valueOrDash sanitiza s para RNF-02 e devolve "-" quando vazio após aparar espaços.
func valueOrDash(s string) string {
	clean := strings.TrimSpace(sanitizeRNF02(s))
	if clean == "" {
		return "-"
	}
	return clean
}

// --- [2] Diário de Conteúdos Ministrados (RF-DOC-03) ---

// ensureDiaryPlan resolve o plano ativo para edição no Diário a partir do último
// plano aberto ou do item selecionado em Planos, sincronizando os campos (RF-DOC-03).
func (m *Module) ensureDiaryPlan() (contracts.LessonPlan, bool) {
	if m.hasDiaryPlan {
		for _, p := range m.plans {
			if m.diaryActivePlan.ID != 0 && p.ID == m.diaryActivePlan.ID {
				return p, true
			}
		}
		return m.diaryActivePlan, true
	}
	if p, ok := m.selectedPlan(); ok {
		m.diaryActivePlan = p
		m.hasDiaryPlan = true
		m.syncDiaryInputsFromPlan(p)
		return p, true
	}
	return contracts.LessonPlan{}, false
}

// handleDiarioKey controla navegação de campos, troca de aula ([/]), ativação de
// edição (Enter/e) e salvamento pós-aula (DeliveredNotes, StopPoint, NextPending) na sub-aba [2] Diário (RF-DOC-03).
func (m *Module) handleDiarioKey(msg tea.KeyMsg) tea.Cmd {
	plan, ok := m.ensureDiaryPlan()
	if !ok {
		if msg.String() == "n" {
			m.openLessonFormModal(nil)
		}
		return nil
	}

	if m.diaryEditing {
		switch msg.Type {
		case tea.KeyEsc:
			m.diaryEditing = false
			m.syncDiaryInputsFromPlan(plan)
			m.statusMsg = "Edicao do diario cancelada."
			return nil
		case tea.KeyTab, tea.KeyDown:
			m.focusDiaryField(m.diaryField + 1)
			return nil
		case tea.KeyShiftTab, tea.KeyUp:
			m.focusDiaryField(m.diaryField - 1)
			return nil
		case tea.KeyEnter, tea.KeyCtrlS:
			return m.saveCurrentDiary(plan)
		}
		switch m.diaryField {
		case 0:
			m.diaryDeliveredInput.Update(msg)
		case 1:
			m.diaryStopInput.Update(msg)
		case 2:
			m.diaryPendingInput.Update(msg)
		}
		return nil
	}

	switch msg.String() {
	case "j", "down":
		m.diaryField = (m.diaryField + 1) % 3
	case "k", "up":
		m.diaryField = (m.diaryField + 2) % 3
	case "[", "h", "left":
		if len(m.plans) > 0 && m.planCursor > 0 {
			m.planCursor--
			p := m.plans[m.planCursor]
			m.diaryActivePlan = p
			m.hasDiaryPlan = true
			m.syncDiaryInputsFromPlan(p)
		}
	case "]", "l", "right":
		if len(m.plans) > 0 && m.planCursor < len(m.plans)-1 {
			m.planCursor++
			p := m.plans[m.planCursor]
			m.diaryActivePlan = p
			m.hasDiaryPlan = true
			m.syncDiaryInputsFromPlan(p)
		}
	case "enter", "e":
		m.diaryEditing = true
		m.syncDiaryInputsFromPlan(plan)
		m.focusDiaryField(m.diaryField)
	case "s":
		return m.saveCurrentDiary(plan)
	}
	return nil
}

// focusDiaryField alterna o foco entre os três campos do Diário (conteúdo ministrado, ponto de parada e pendências).
func (m *Module) focusDiaryField(idx int) {
	m.diaryField = ((idx % 3) + 3) % 3
	inputs := []*lineInput{
		&m.diaryDeliveredInput,
		&m.diaryStopInput,
		&m.diaryPendingInput,
	}
	for i, in := range inputs {
		if i == m.diaryField {
			in.Focus()
		} else {
			in.Blur()
		}
	}
}

// saveCurrentDiary coleta os valores editados no Diário, promove aulas "Planejada"
// para "Ministrada" e dispara saveLessonPlanCmd assincronamente (RF-DOC-03, RNF-05).
func (m *Module) saveCurrentDiary(plan contracts.LessonPlan) tea.Cmd {
	plan.DeliveredNotes = sanitizeRNF02(strings.TrimSpace(m.diaryDeliveredInput.Value()))
	plan.StopPoint = sanitizeRNF02(strings.TrimSpace(m.diaryStopInput.Value()))
	plan.NextPending = sanitizeRNF02(strings.TrimSpace(m.diaryPendingInput.Value()))
	if strings.TrimSpace(plan.Status) == "" || strings.EqualFold(plan.Status, "Planejada") {
		plan.Status = "Ministrada"
	}
	m.diaryEditing = false
	m.diaryDeliveredInput.Blur()
	m.diaryStopInput.Blur()
	m.diaryPendingInput.Blur()
	m.diaryActivePlan = plan
	m.hasDiaryPlan = true
	m.upsertPlanInMemory(plan)
	m.statusMsg = "Salvando diario de aula..."
	return m.saveLessonPlanCmd(plan)
}

// renderDiarioView renderiza a sub-aba [2] Diário com cabeçalho da aula, campos
// de registro pós-aula e dicas de teclado conforme RNF-02 (RF-DOC-03).
func (m *Module) renderDiarioView(width, height int) string {
	if width <= 0 || height <= 0 {
		return ""
	}
	plan, ok := m.ensureDiaryPlan()
	if !ok {
		lines := []string{
			m.styles.TextSecondary.Render(components.Truncate("Turma: "+m.selectedClassLabel(), width)),
			"",
			m.styles.TextMuted.Render(components.Truncate("Nenhuma aula disponivel para registrar no diario.", width)),
			m.styles.TextPrimary.Render(components.Truncate("Pressione [1] para Planos ou [n] para criar um plano.", width)),
		}
		return strings.Join(lines, "\n")
	}

	status := sanitizeRNF02(plan.Status)
	if status == "" {
		status = "Planejada"
	}

	header := m.styles.CtxDoc.Render(components.Truncate(
		fmt.Sprintf("Aula: %s (%s)  [%s]", sanitizeRNF02(plan.Topic), sanitizeRNF02(plan.Date), status),
		width,
	))
	subHdr := m.styles.TextMuted.Render(components.Truncate(
		fmt.Sprintf("Turma: %s  |  [</>] Trocar aula", m.selectedClassLabel()),
		width,
	))
	sep := m.styles.BorderMuted.Render(strings.Repeat("┄", width))

	fields := []struct {
		label string
		val   string
		input *lineInput
		ph    string
	}{
		{"Conteudo Ministrado (DeliveredNotes):", plan.DeliveredNotes, &m.diaryDeliveredInput, "O que foi coberto em sala..."},
		{"Ponto de Parada (StopPoint):", plan.StopPoint, &m.diaryStopInput, "Ex: Exercicio 3 da lista..."},
		{"Pendencias Proxima Aula (NextPending):", plan.NextPending, &m.diaryPendingInput, "Ex: Retomar exemplos de recursao..."},
	}

	lines := []string{header, subHdr, sep}
	for i, f := range fields {
		prefix := "  "
		if i == m.diaryField {
			prefix = "> "
		}
		lbl := components.Truncate(prefix+f.label, width)
		if i == m.diaryField {
			lines = append(lines, m.styles.SelectedRow.Render(lbl))
		} else {
			lines = append(lines, m.styles.TextSecondary.Render(lbl))
		}

		if m.diaryEditing {
			lines = append(lines, "  "+f.input.View(m.styles, maxInt(8, width-2), f.ph))
		} else {
			val := valueOrDash(f.val)
			lines = append(lines, "  "+m.styles.TextPrimary.Render(components.Truncate(val, maxInt(8, width-2))))
		}
		lines = append(lines, "")
	}

	hint := "[j/k] Campo  [Enter] Editar  [[/]] Aula  [s] Salvar"
	if m.diaryEditing {
		hint = "[Tab] Prox Campo  [Enter/Ctrl+S] Salvar  [Esc] Cancelar"
	}
	lines = append(lines, m.styles.TextMuted.Render(components.Truncate(hint, width)))
	if len(lines) > height {
		lines = lines[:height]
	}
	return strings.Join(lines, "\n")
}
