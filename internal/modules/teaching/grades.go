package teaching

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"tui-workspace/internal/contracts"
	"tui-workspace/internal/ui/components"
)

// gradeEvalCol descreve uma coluna de avaliação da planilha de notas e seu peso (RF-DOC-04).
type gradeEvalCol struct {
	name   string
	weight float64
}

// gradeRowData representa a linha consolidada de um estudante com notas por avaliação,
// total de faltas e média ponderada calculada (RF-DOC-04).
type gradeRowData struct {
	student  string
	scores   map[string]contracts.StudentGrade
	absences int
	avg      float64
}

// SelectedGradeCell retorna as coordenadas (linha, coluna) da célula atualmente
// selecionada na planilha de notas, preservadas entre OnBlur e OnFocus (RF-CORE-01, RF-DOC-04).
func (m *Module) SelectedGradeCell() (row, col int) {
	return m.gradeRow, m.gradeCol
}

// editableGradeColsCount informa quantas colunas editáveis existem por linha (avaliações + Faltas).
func (m *Module) editableGradeColsCount() int {
	if len(m.gradeRows) == 0 {
		return 0
	}
	return len(m.gradeCols) + 1 // avaliações + Faltas
}

// clampGradeCursor garante que os índices gradeRow e gradeCol permaneçam dentro dos limites da grade.
func (m *Module) clampGradeCursor() {
	if len(m.gradeRows) == 0 {
		m.gradeRow = 0
		m.gradeCol = 0
		return
	}
	m.gradeRow = clampInt(m.gradeRow, 0, len(m.gradeRows)-1)
	maxCols := m.editableGradeColsCount()
	if maxCols <= 0 {
		m.gradeCol = 0
		return
	}
	m.gradeCol = clampInt(m.gradeCol, 0, maxCols-1)
}

// rebuildGradeGrid consolida os lançamentos brutos de StudentGrade em linhas de
// alunos e colunas de avaliação, recalculando médias ponderadas e preservando a
// ordem visual quando preserveOrder == true para não deslocar o cursor (RF-DOC-04).
func (m *Module) rebuildGradeGrid(preserveOrder bool) {
	prevStudents := make([]string, 0, len(m.gradeRows))
	prevEvals := make([]string, 0, len(m.gradeCols))
	if preserveOrder {
		for _, r := range m.gradeRows {
			prevStudents = append(prevStudents, r.student)
		}
		for _, c := range m.gradeCols {
			prevEvals = append(prevEvals, c.name)
		}
	}

	studentSeen := make(map[string]bool)
	studentOrder := make([]string, 0)
	if preserveOrder {
		for _, st := range prevStudents {
			for _, g := range m.grades {
				if g.StudentIdentifier == st && !studentSeen[st] {
					studentSeen[st] = true
					studentOrder = append(studentOrder, st)
					break
				}
			}
		}
	}
	for _, g := range m.grades {
		st := g.StudentIdentifier
		if strings.TrimSpace(st) == "" {
			continue
		}
		if !studentSeen[st] {
			studentSeen[st] = true
			studentOrder = append(studentOrder, st)
		}
	}

	evalWeights := make(map[string]float64)
	evalSeen := make(map[string]bool)
	evalOrder := make([]string, 0)
	if preserveOrder {
		for _, ev := range prevEvals {
			for _, g := range m.grades {
				if g.EvaluationName == ev && !evalSeen[ev] {
					evalSeen[ev] = true
					evalOrder = append(evalOrder, ev)
					evalWeights[ev] = g.Weight
					break
				}
			}
		}
	}
	for _, g := range m.grades {
		ev := g.EvaluationName
		if strings.TrimSpace(ev) == "" {
			continue
		}
		if !evalSeen[ev] {
			evalSeen[ev] = true
			evalOrder = append(evalOrder, ev)
			evalWeights[ev] = g.Weight
		} else if evalWeights[ev] <= 0 && g.Weight > 0 {
			evalWeights[ev] = g.Weight
		}
	}

	cols := make([]gradeEvalCol, 0, len(evalOrder))
	for _, ev := range evalOrder {
		w := evalWeights[ev]
		if w <= 0 {
			w = 1
		}
		cols = append(cols, gradeEvalCol{name: ev, weight: w})
	}
	m.gradeCols = cols

	byStudent := make(map[string][]contracts.StudentGrade, len(studentOrder))
	for _, g := range m.grades {
		if strings.TrimSpace(g.StudentIdentifier) == "" {
			continue
		}
		byStudent[g.StudentIdentifier] = append(byStudent[g.StudentIdentifier], g)
	}

	rows := make([]gradeRowData, 0, len(studentOrder))
	for _, st := range studentOrder {
		sGrades := byStudent[st]
		scoreMap := make(map[string]contracts.StudentGrade, len(sGrades))
		maxAbsences := 0
		for _, g := range sGrades {
			if g.EvaluationName != "" {
				scoreMap[g.EvaluationName] = g
			}
			if g.Absences > maxAbsences {
				maxAbsences = g.Absences
			}
		}
		rows = append(rows, gradeRowData{
			student:  st,
			scores:   scoreMap,
			absences: maxAbsences,
			avg:      computeWeightedAverage(sGrades),
		})
	}
	m.gradeRows = rows
	m.clampGradeCursor()
}

// computeWeightedAverage calcula a média ponderada pelas notas e pesos lançados,
// normalizando pesos <= 0 para 1.0 e ignorando valores não finitos (RF-DOC-04).
func computeWeightedAverage(grades []contracts.StudentGrade) float64 {
	var sumWeighted, sumWeights float64
	for _, g := range grades {
		if strings.TrimSpace(g.EvaluationName) == "" {
			continue
		}
		if math.IsNaN(g.Score) || math.IsInf(g.Score, 0) {
			continue
		}
		w := g.Weight
		if math.IsNaN(w) || math.IsInf(w, 0) || w <= 0 {
			w = 1.0
		}
		sumWeighted += g.Score * w
		sumWeights += w
	}
	if sumWeights > 0 {
		return sumWeighted / sumWeights
	}
	return 0
}

// saveGradeUpdatesCmd persiste assincronamente as notas/faltas editadas no TeachingStore
// e recarrega a lista consolidada da turma quando possível (RF-DOC-04, RNF-05).
func (m *Module) saveGradeUpdatesCmd(classID int64, updates []contracts.StudentGrade) tea.Cmd {
	store := m.teaching
	return func() tea.Msg {
		if store == nil {
			return gradeSavedMsg{classID: classID, grades: updates, fullRefresh: false}
		}
		var savedList []contracts.StudentGrade
		for _, g := range updates {
			saved, err := store.SaveStudentGrade(g)
			if err != nil {
				return gradeSavedMsg{classID: classID, err: err}
			}
			savedList = append(savedList, saved)
		}
		refreshed, err := store.ListStudentGrades(classID)
		if err == nil {
			return gradeSavedMsg{classID: classID, grades: refreshed, fullRefresh: true}
		}
		return gradeSavedMsg{classID: classID, grades: savedList, fullRefresh: false}
	}
}

// handleGradesKey processa navegação célula a célula (h/j/k/l e setas), edição da
// célula ativa (Enter) e lançamento de novo aluno/avaliação (n) na sub-aba [3] Notas (RF-DOC-04, RNF-03).
func (m *Module) handleGradesKey(msg tea.KeyMsg) tea.Cmd {
	switch msg.String() {
	case "h", "left":
		if m.gradeCol > 0 {
			m.gradeCol--
		}
	case "l", "right":
		maxCols := m.editableGradeColsCount()
		if maxCols > 0 && m.gradeCol < maxCols-1 {
			m.gradeCol++
		}
	case "k", "up":
		if m.gradeRow > 0 {
			m.gradeRow--
		}
	case "j", "down":
		if len(m.gradeRows) > 0 && m.gradeRow < len(m.gradeRows)-1 {
			m.gradeRow++
		}
	case "enter":
		if len(m.gradeRows) > 0 {
			m.openGradeCellModal()
		}
	case "n":
		m.openAddGradeModal()
	}
	return nil
}

// openGradeCellModal abre o modal de edição para a nota ou faltas da célula selecionada (RF-DOC-04).
func (m *Module) openGradeCellModal() {
	m.clampGradeCursor()
	if len(m.gradeRows) == 0 {
		return
	}
	m.modal = modalGradeCell
	m.gradeEditRow = m.gradeRow
	m.gradeEditCol = m.gradeCol

	row := m.gradeRows[m.gradeEditRow]
	if m.gradeEditCol < len(m.gradeCols) {
		col := m.gradeCols[m.gradeEditCol]
		if existing, ok := row.scores[col.name]; ok {
			m.gradeCellInput.SetValue(fmt.Sprintf("%.1f", existing.Score))
		} else {
			m.gradeCellInput.Reset()
		}
	} else {
		m.gradeCellInput.SetValue(strconv.Itoa(row.absences))
	}
	m.gradeCellInput.Focus()
}

// handleGradeCellModalKey gerencia a edição da célula ativa no modal (Enter/Ctrl+S confirma, Esc cancela).
func (m *Module) handleGradeCellModalKey(msg tea.KeyMsg) tea.Cmd {
	switch msg.Type {
	case tea.KeyEsc:
		m.closeModal()
		return nil
	case tea.KeyEnter, tea.KeyCtrlS:
		return m.submitGradeCellEdit()
	}
	m.gradeCellInput.Update(msg)
	return nil
}

// submitGradeCellEdit valida a nota ou faltas digitadas, aplica atualização
// imediata preservando a posição (gradeRow, gradeCol) e envia saveGradeUpdatesCmd (RF-DOC-04).
func (m *Module) submitGradeCellEdit() tea.Cmd {
	if m.gradeEditRow < 0 || m.gradeEditRow >= len(m.gradeRows) {
		m.closeModal()
		return nil
	}
	row := m.gradeRows[m.gradeEditRow]
	raw := strings.TrimSpace(strings.ReplaceAll(m.gradeCellInput.Value(), ",", "."))
	if raw == "" {
		m.statusMsg = "Informe um valor numerico."
		return nil
	}

	var updates []contracts.StudentGrade
	if m.gradeEditCol < len(m.gradeCols) {
		score, err := strconv.ParseFloat(raw, 64)
		if err != nil || math.IsNaN(score) || math.IsInf(score, 0) || score < 0 {
			m.statusMsg = "Nota invalida (use numero >= 0, ex: 8.5)."
			return nil
		}
		col := m.gradeCols[m.gradeEditCol]
		grade, ok := row.scores[col.name]
		if !ok {
			grade = contracts.StudentGrade{
				ClassID:           m.activeClassID,
				StudentIdentifier: row.student,
				EvaluationName:    col.name,
				Weight:            col.weight,
				Absences:          row.absences,
			}
		}
		if grade.Weight <= 0 {
			grade.Weight = col.weight
			if grade.Weight <= 0 {
				grade.Weight = 1
			}
		}
		grade.Score = score
		updates = append(updates, grade)
		m.applyGradeUpdatesInMemory(updates)
	} else {
		absences, err := strconv.Atoi(raw)
		if err != nil || absences < 0 {
			m.statusMsg = "Faltas invalidas (use inteiro >= 0)."
			return nil
		}
		if len(row.scores) == 0 {
			updates = append(updates, contracts.StudentGrade{
				ClassID:           m.activeClassID,
				StudentIdentifier: row.student,
				EvaluationName:    "P1",
				Score:             0,
				Weight:            1,
				Absences:          absences,
			})
		} else {
			for _, g := range row.scores {
				g.Absences = absences
				updates = append(updates, g)
			}
		}
		m.applyGradeUpdatesInMemory(updates)
	}

	savedRow, savedCol := m.gradeEditRow, m.gradeEditCol
	m.closeModal()
	m.gradeRow = savedRow
	m.gradeCol = savedCol
	m.clampGradeCursor()
	m.statusMsg = "Salvando nota/frequencia..."
	return m.saveGradeUpdatesCmd(m.activeClassID, updates)
}

// applyGradeUpdatesInMemory reflete imediatamente notas/faltas editadas na grade em RAM recalculando médias.
func (m *Module) applyGradeUpdatesInMemory(updates []contracts.StudentGrade) {
	for _, u := range updates {
		found := false
		uStud := strings.TrimSpace(u.StudentIdentifier)
		uEval := strings.TrimSpace(u.EvaluationName)
		for i := range m.grades {
			g := m.grades[i]
			if (u.ID != 0 && g.ID == u.ID) ||
				(strings.EqualFold(strings.TrimSpace(g.StudentIdentifier), uStud) &&
					strings.EqualFold(strings.TrimSpace(g.EvaluationName), uEval)) {
				m.grades[i] = u
				found = true
				break
			}
		}
		if !found {
			m.grades = append(m.grades, u)
		}
	}
	m.rebuildGradeGrid(true)
}

// renderGradeCellModalBody renderiza o contexto do aluno, avaliação/peso, coordenadas e input da célula.
func (m *Module) renderGradeCellModalBody(contentWidth int) string {
	if m.gradeEditRow < 0 || m.gradeEditRow >= len(m.gradeRows) {
		return "Celula invalida."
	}
	row := m.gradeRows[m.gradeEditRow]
	targetLabel := "Faltas (inteiro)"
	placeholder := "Ex: 2"
	if m.gradeEditCol < len(m.gradeCols) {
		col := m.gradeCols[m.gradeEditCol]
		targetLabel = fmt.Sprintf("Avaliacao: %s (Peso %.1f)", sanitizeRNF02(col.name), col.weight)
		placeholder = "Ex: 8.5"
	}

	lines := []string{
		m.styles.CtxDoc.Render(components.Truncate("Aluno: "+sanitizeRNF02(row.student), contentWidth)),
		m.styles.TextSecondary.Render(components.Truncate(fmt.Sprintf("%s  |  Celula (%d,%d)", targetLabel, m.gradeEditRow, m.gradeEditCol), contentWidth)),
		"",
		m.gradeCellInput.View(m.styles, contentWidth, placeholder),
		"",
		m.styles.TextMuted.Render(components.Truncate("[Enter] Confirmar  [Esc] Cancelar", contentWidth)),
	}
	return strings.Join(lines, "\n")
}

// openAddGradeModal prepara o modal de criação de novo lançamento (aluno, avaliação, peso, nota e faltas, RF-DOC-04).
func (m *Module) openAddGradeModal() {
	if m.activeClassID <= 0 {
		m.statusMsg = "[!] Selecione uma Turma"
		return
	}
	m.modal = modalAddGrade
	m.modalField = 0
	m.addGradeStudentInput.Reset()
	m.addGradeEvalInput.Reset()
	m.addGradeWeightInput.SetValue("1.0")
	m.addGradeScoreInput.SetValue("0.0")
	m.addGradeAbsencesInput.SetValue("0")
	m.focusAddGradeField(0)
}

// focusAddGradeField alterna o foco circularmente entre os 5 campos do modal de lançamento de nota.
func (m *Module) focusAddGradeField(idx int) {
	m.modalField = ((idx % 5) + 5) % 5
	inputs := []*lineInput{
		&m.addGradeStudentInput,
		&m.addGradeEvalInput,
		&m.addGradeWeightInput,
		&m.addGradeScoreInput,
		&m.addGradeAbsencesInput,
	}
	for i, in := range inputs {
		if i == m.modalField {
			in.Focus()
		} else {
			in.Blur()
		}
	}
}

// handleAddGradeModalKey controla navegação entre campos e confirmação no modal de lançamento de nota (RNF-03).
func (m *Module) handleAddGradeModalKey(msg tea.KeyMsg) tea.Cmd {
	switch msg.Type {
	case tea.KeyEsc:
		m.closeModal()
		return nil
	case tea.KeyTab, tea.KeyDown:
		m.focusAddGradeField(m.modalField + 1)
		return nil
	case tea.KeyShiftTab, tea.KeyUp:
		m.focusAddGradeField(m.modalField - 1)
		return nil
	case tea.KeyCtrlS, tea.KeyEnter:
		return m.submitAddGrade()
	}

	switch m.modalField {
	case 0:
		m.addGradeStudentInput.Update(msg)
	case 1:
		m.addGradeEvalInput.Update(msg)
	case 2:
		m.addGradeWeightInput.Update(msg)
	case 3:
		m.addGradeScoreInput.Update(msg)
	case 4:
		m.addGradeAbsencesInput.Update(msg)
	}
	return nil
}

// submitAddGrade valida o novo lançamento, atualiza a grade local e persiste via saveGradeUpdatesCmd (RF-DOC-04).
func (m *Module) submitAddGrade() tea.Cmd {
	student := sanitizeRNF02(strings.TrimSpace(m.addGradeStudentInput.Value()))
	evalName := sanitizeRNF02(strings.TrimSpace(m.addGradeEvalInput.Value()))
	if student == "" || evalName == "" {
		m.statusMsg = "Informe aluno e avaliacao."
		return nil
	}
	weightStr := strings.TrimSpace(strings.ReplaceAll(m.addGradeWeightInput.Value(), ",", "."))
	var weight float64
	if weightStr == "" {
		weight = 1.0
	} else {
		parsedW, err := strconv.ParseFloat(weightStr, 64)
		if err != nil || math.IsNaN(parsedW) || math.IsInf(parsedW, 0) {
			m.statusMsg = "Peso invalido (use numero finito > 0)."
			return nil
		}
		if parsedW <= 0 {
			weight = 1.0
		} else {
			weight = parsedW
		}
	}
	scoreStr := strings.TrimSpace(strings.ReplaceAll(m.addGradeScoreInput.Value(), ",", "."))
	score, err := strconv.ParseFloat(scoreStr, 64)
	if err != nil || math.IsNaN(score) || math.IsInf(score, 0) || score < 0 {
		m.statusMsg = "Nota invalida."
		return nil
	}
	abs, err := strconv.Atoi(strings.TrimSpace(m.addGradeAbsencesInput.Value()))
	if err != nil || abs < 0 {
		abs = 0
	}

	var existingID int64
	for _, eg := range m.grades {
		if eg.ClassID == m.activeClassID &&
			strings.EqualFold(strings.TrimSpace(eg.StudentIdentifier), student) &&
			strings.EqualFold(strings.TrimSpace(eg.EvaluationName), evalName) {
			existingID = eg.ID
			break
		}
	}

	g := contracts.StudentGrade{
		ID:                existingID,
		ClassID:           m.activeClassID,
		StudentIdentifier: student,
		EvaluationName:    evalName,
		Score:             score,
		Weight:            weight,
		Absences:          abs,
	}
	m.applyGradeUpdatesInMemory([]contracts.StudentGrade{g})
	m.closeModal()
	m.statusMsg = "Salvando lancamento..."
	return m.saveGradeUpdatesCmd(m.activeClassID, []contracts.StudentGrade{g})
}

// renderAddGradeModalBody renderiza os cinco campos do modal de lançamento de nota conforme RNF-02.
func (m *Module) renderAddGradeModalBody(contentWidth int) string {
	lines := []string{
		m.styles.TextSecondary.Render(components.Truncate("Turma: "+m.selectedClassLabel(), contentWidth)),
		"",
		m.addGradeStudentInput.View(m.styles, contentWidth, "Nome do aluno..."),
		m.addGradeEvalInput.View(m.styles, contentWidth, "Avaliacao (ex: P1, P2, Trab)..."),
		m.addGradeWeightInput.View(m.styles, contentWidth, "Peso (ex: 3.0)..."),
		m.addGradeScoreInput.View(m.styles, contentWidth, "Nota (ex: 8.5)..."),
		m.addGradeAbsencesInput.View(m.styles, contentWidth, "Faltas (ex: 0)..."),
		"",
		m.styles.TextMuted.Render(components.Truncate("[Tab] Campo  [Enter/Ctrl+S] Salvar  [Esc] Cancelar", contentWidth)),
	}
	return strings.Join(lines, "\n")
}

// renderNotasView renderiza a planilha TUI responsiva da sub-aba [3] Notas usando
// Box-Drawing (│, ┼, ┄), rolando janelas de colunas e linhas conforme a célula
// ativa e destacando médias < 6.0 com StateWarn e prefixo '!' (RF-DOC-04, RNF-02, RNF-04).
func (m *Module) renderNotasView(width, height int) string {
	if width <= 0 || height <= 0 {
		return ""
	}
	if len(m.gradeRows) == 0 {
		lines := []string{
			m.styles.TextSecondary.Render(components.Truncate("Turma: "+m.selectedClassLabel(), width)),
			"",
			m.styles.TextMuted.Render(components.Truncate("Nenhuma nota lancada para esta turma.", width)),
			m.styles.TextPrimary.Render(components.Truncate("[n] Lancar aluno/nota", width)),
		}
		return strings.Join(lines, "\n")
	}

	m.clampGradeCursor()

	// Larguras responsivas de coluna para terminais de 80 e 100+ colunas.
	studentW := 12
	evalW := 7
	fltW := 5
	mediaW := 6
	if width >= 62 {
		studentW = 15
		evalW = 8
		fltW = 5
		mediaW = 7
	}

	// Sobrecarga fixa das colunas obrigatórias: studentW + "|"(1) + fltW + "|"(1) + mediaW.
	fixedW := studentW + 1 + fltW + 1 + mediaW
	availEvalW := maxInt(0, width-fixedW)
	maxVisibleEvals := 0
	if len(m.gradeCols) > 0 && availEvalW >= evalW+1 {
		maxVisibleEvals = availEvalW / (evalW + 1)
	}

	evalStart := 0
	evalEnd := len(m.gradeCols)
	if maxVisibleEvals > 0 && len(m.gradeCols) > maxVisibleEvals {
		focusEval := m.gradeCol
		if focusEval >= len(m.gradeCols) {
			focusEval = len(m.gradeCols) - 1
		}
		if focusEval >= maxVisibleEvals {
			evalStart = focusEval - maxVisibleEvals + 1
		}
		evalEnd = minInt(len(m.gradeCols), evalStart+maxVisibleEvals)
	} else if maxVisibleEvals == 0 && len(m.gradeCols) > 0 {
		evalEnd = 0
	}

	// Monta cabeçalho e linha divisória em Box-Drawing.
	var hdrParts []string
	var sepParts []string

	hdrParts = append(hdrParts, padCell("Aluno", studentW))
	sepParts = append(sepParts, strings.Repeat("┄", studentW))

	for c := evalStart; c < evalEnd; c++ {
		col := m.gradeCols[c]
		label := fmt.Sprintf("%s(%.0f)", sanitizeRNF02(col.name), col.weight)
		if len(label) > evalW {
			label = sanitizeRNF02(col.name)
		}
		hdrParts = append(hdrParts, centerCell(label, evalW))
		sepParts = append(sepParts, strings.Repeat("┄", evalW))
	}

	hdrParts = append(hdrParts, centerCell("Falt", fltW))
	sepParts = append(sepParts, strings.Repeat("┄", fltW))

	hdrParts = append(hdrParts, centerCell("Media", mediaW))
	sepParts = append(sepParts, strings.Repeat("┄", mediaW))

	hdrLine := m.styles.TextSecondary.Render(components.Truncate(strings.Join(hdrParts, "│"), width))
	sepLine := m.styles.BorderMuted.Render(components.Truncate(strings.Join(sepParts, "┼"), width))

	bodyH := maxInt(1, height-3)
	rowStart := 0
	if m.gradeRow >= bodyH {
		rowStart = m.gradeRow - bodyH + 1
	}
	rowEnd := minInt(len(m.gradeRows), rowStart+bodyH)

	lines := []string{hdrLine, sepLine}
	for r := rowStart; r < rowEnd; r++ {
		row := m.gradeRows[r]
		prefix := "  "
		if r == m.gradeRow {
			prefix = "> "
		}
		nameCell := padCell(prefix+sanitizeRNF02(row.student), studentW)
		if r == m.gradeRow {
			nameCell = m.styles.TitleFocused.Render(nameCell)
		} else {
			nameCell = m.styles.TextPrimary.Render(nameCell)
		}

		cells := []string{nameCell}
		for c := evalStart; c < evalEnd; c++ {
			col := m.gradeCols[c]
			rawVal := "  -  "
			if g, ok := row.scores[col.name]; ok {
				rawVal = fmt.Sprintf("%5.1f", g.Score)
			}
			isSel := r == m.gradeRow && c == m.gradeCol
			cells = append(cells, m.renderGradeCellValue(rawVal, evalW, isSel))
		}

		fltRaw := fmt.Sprintf("%3d", row.absences)
		isFltSel := r == m.gradeRow && m.gradeCol == len(m.gradeCols)
		cells = append(cells, m.renderGradeCellValue(fltRaw, fltW, isFltSel))

		var avgCell string
		dispAvg := math.Round(row.avg*10) / 10
		if row.avg < 6.0 {
			avgTxt := fmt.Sprintf("!%.1f", dispAvg)
			avgCell = m.styles.StateWarn.Render(centerCell(avgTxt, mediaW))
		} else {
			avgTxt := fmt.Sprintf(" %.1f", dispAvg)
			avgCell = m.styles.StateOK.Render(centerCell(avgTxt, mediaW))
		}
		cells = append(cells, avgCell)

		rowStr := strings.Join(cells, m.styles.BorderMuted.Render("│"))
		lines = append(lines, components.Truncate(rowStr, width))
	}

	footer := m.styles.TextMuted.Render(components.Truncate(
		fmt.Sprintf("Celula (%d,%d) | [h/j/k/l] Mover  [Enter] Editar  [n] Novo", m.gradeRow, m.gradeCol),
		width,
	))
	lines = append(lines, footer)
	if len(lines) > height {
		lines = lines[:height]
	}
	return strings.Join(lines, "\n")
}

// renderGradeCellValue formata uma célula numérica da planilha destacando a célula selecionada com colchetes e estilo reverso.
func (m *Module) renderGradeCellValue(raw string, cellW int, selected bool) string {
	txt := strings.TrimSpace(raw)
	if selected {
		marker := "[" + txt + "]"
		padded := centerCell(marker, cellW)
		if m.focusPane == paneMain {
			return m.styles.SelectedRow.Reverse(true).Render(padded)
		}
		return m.styles.CtxDoc.Render(padded)
	}
	return m.styles.TextPrimary.Render(centerCell(txt, cellW))
}

// padCell alinha s à esquerda dentro da largura fixa w com truncamento seguro.
func padCell(s string, w int) string {
	s = components.Truncate(s, w)
	if len(s) < w {
		return s + strings.Repeat(" ", w-len(s))
	}
	return s
}

// centerCell centraliza s dentro da largura fixa w com truncamento seguro.
func centerCell(s string, w int) string {
	s = components.Truncate(s, w)
	if len(s) >= w {
		return s
	}
	pad := w - len(s)
	left := pad / 2
	right := pad - left
	return strings.Repeat(" ", left) + s + strings.Repeat(" ", right)
}
