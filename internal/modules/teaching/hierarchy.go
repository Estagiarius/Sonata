package teaching

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"tui-workspace/internal/contracts"
	"tui-workspace/internal/ui/components"
)

// treeRow representa uma linha achatada e visível da árvore hierárquica acadêmica
// exibida na barra lateral esquerda (RF-DOC-01).
type treeRow struct {
	node        contracts.AcademicNode
	depth       int
	hasChildren bool
	expanded    bool
}

// loadAcademicNodesCmd carrega assincronamente todos os nós acadêmicos do TeachingStore (RF-DOC-01, RNF-05).
func (m *Module) loadAcademicNodesCmd() tea.Cmd {
	store := m.teaching
	return func() tea.Msg {
		if store == nil {
			return academicNodesLoadedMsg{}
		}
		nodes, err := store.ListAcademicNodes()
		return academicNodesLoadedMsg{nodes: nodes, err: err}
	}
}

// loadClassDataCmd busca em background planos de aula, notas e materiais da turma
// e disciplina selecionadas, carregando seq para descartar respostas obsoletas (RNF-05).
func (m *Module) loadClassDataCmd(seq int, classID, subjectID int64) tea.Cmd {
	store := m.teaching
	return func() tea.Msg {
		if store == nil {
			return classDataLoadedMsg{seq: seq, classID: classID, subjectID: subjectID}
		}
		var plans []contracts.LessonPlan
		var grades []contracts.StudentGrade
		var mats []contracts.TeachingMaterial
		var firstErr error

		if classID > 0 {
			p, err := store.ListLessonPlans(classID)
			if err != nil && firstErr == nil {
				firstErr = err
			}
			plans = p

			g, err := store.ListStudentGrades(classID)
			if err != nil && firstErr == nil {
				firstErr = err
			}
			grades = g
		}
		if subjectID > 0 {
			matsRes, err := store.ListMaterials(subjectID)
			if err != nil && firstErr == nil {
				firstErr = err
			}
			mats = matsRes
		}

		return classDataLoadedMsg{
			seq:       seq,
			classID:   classID,
			subjectID: subjectID,
			plans:     plans,
			grades:    grades,
			materials: mats,
			err:       firstErr,
		}
	}
}

// createAcademicNodeCmd persiste um novo nó acadêmico via TeachingStore ou gera ID local
// quando executado sem persistência acoplada (RF-DOC-01, RNF-05, RNF-06).
func (m *Module) createAcademicNodeCmd(node contracts.AcademicNode) tea.Cmd {
	store := m.teaching
	m.localSeq++
	fallbackID := m.localSeq
	return func() tea.Msg {
		if store == nil {
			node.ID = fallbackID
			return nodeCreatedMsg{node: node}
		}
		created, err := store.CreateAcademicNode(node)
		return nodeCreatedMsg{node: created, err: err}
	}
}

// rebuildTreeRows reconstrói a lista linearizada da árvore Instituição -> Curso ->
// Disciplina -> Turma respeitando nós recolhidos e evitando ciclos (RF-DOC-01).
func (m *Module) rebuildTreeRows() {
	m.treeRows = nil
	if len(m.academicNodes) == 0 {
		m.treeCursor = 0
		return
	}

	byID := make(map[int64]contracts.AcademicNode, len(m.academicNodes))
	children := make(map[int64][]contracts.AcademicNode)
	var roots []contracts.AcademicNode

	for _, n := range m.academicNodes {
		byID[n.ID] = n
	}
	for _, n := range m.academicNodes {
		if n.ParentID == nil {
			roots = append(roots, n)
			continue
		}
		if _, ok := byID[*n.ParentID]; ok {
			children[*n.ParentID] = append(children[*n.ParentID], n)
		} else {
			roots = append(roots, n)
		}
	}

	visited := make(map[int64]bool, len(m.academicNodes))
	var walk func(n contracts.AcademicNode, depth int)
	walk = func(n contracts.AcademicNode, depth int) {
		if visited[n.ID] {
			return
		}
		visited[n.ID] = true
		kids := children[n.ID]
		hasKids := len(kids) > 0
		expanded := !m.collapsedNodes[n.ID]
		m.treeRows = append(m.treeRows, treeRow{
			node:        n,
			depth:       depth,
			hasChildren: hasKids,
			expanded:    expanded,
		})
		if hasKids && expanded {
			for _, child := range kids {
				walk(child, depth+1)
			}
		}
	}

	for _, r := range roots {
		walk(r, 0)
	}

	if m.treeCursor >= len(m.treeRows) {
		m.treeCursor = maxInt(0, len(m.treeRows)-1)
	}
}

// selectedTreeNode retorna o nó acadêmico atualmente selecionado pelo cursor na barra lateral.
func (m *Module) selectedTreeNode() (contracts.AcademicNode, bool) {
	if m.treeCursor < 0 || m.treeCursor >= len(m.treeRows) {
		return contracts.AcademicNode{}, false
	}
	return m.treeRows[m.treeCursor].node, true
}

// selectNodeByID posiciona treeCursor no nó visível com o ID especificado.
func (m *Module) selectNodeByID(id int64) {
	for i, r := range m.treeRows {
		if r.node.ID == id {
			m.treeCursor = i
			return
		}
	}
}

// expandAncestors garante que o nó id e todos os seus ancestrais estejam expandidos em collapsedNodes (RF-DOC-01).
func (m *Module) expandAncestors(id int64) {
	if id == 0 {
		return
	}
	byID := make(map[int64]contracts.AcademicNode, len(m.academicNodes))
	for _, n := range m.academicNodes {
		byID[n.ID] = n
	}
	cur, ok := byID[id]
	for i := 0; ok && i < 16; i++ {
		delete(m.collapsedNodes, cur.ID)
		if cur.ParentID == nil {
			break
		}
		delete(m.collapsedNodes, *cur.ParentID)
		cur, ok = byID[*cur.ParentID]
	}
}

// subjectForClass percorre ancestrais de classID procurando o nó SUBJECT proprietário (RF-DOC-01).
func (m *Module) subjectForClass(classID int64) int64 {
	if classID == 0 {
		return 0
	}
	byID := make(map[int64]contracts.AcademicNode, len(m.academicNodes))
	for _, n := range m.academicNodes {
		byID[n.ID] = n
	}
	cur, ok := byID[classID]
	for i := 0; ok && cur.ParentID != nil && i < 16; i++ {
		parent, exists := byID[*cur.ParentID]
		if !exists {
			break
		}
		if strings.EqualFold(strings.TrimSpace(parent.Level), "SUBJECT") {
			return parent.ID
		}
		cur = parent
	}
	if ok && cur.ParentID != nil {
		return *cur.ParentID
	}
	return 0
}

// resolveEffectiveContext determina o par efetivo (classID, subjectID) a partir
// do nó selecionado na árvore, descendo até a primeira turma/disciplina descendente
// quando um nível superior (Instituição/Curso) estiver focado (RF-DOC-01).
func (m *Module) resolveEffectiveContext() (classID int64, subjectID int64) {
	node, ok := m.selectedTreeNode()
	if !ok {
		return 0, 0
	}

	byID := make(map[int64]contracts.AcademicNode, len(m.academicNodes))
	children := make(map[int64][]contracts.AcademicNode)
	for _, n := range m.academicNodes {
		byID[n.ID] = n
		if n.ParentID != nil {
			children[*n.ParentID] = append(children[*n.ParentID], n)
		}
	}

	var findFirstDescendant func(startID int64, level string) (int64, bool)
	findFirstDescendant = func(startID int64, level string) (int64, bool) {
		seen := map[int64]bool{startID: true}
		queue := append([]contracts.AcademicNode(nil), children[startID]...)
		for len(queue) > 0 {
			cur := queue[0]
			queue = queue[1:]
			if seen[cur.ID] {
				continue
			}
			seen[cur.ID] = true
			if strings.EqualFold(cur.Level, level) {
				return cur.ID, true
			}
			queue = append(queue, children[cur.ID]...)
		}
		return 0, false
	}

	findAncestor := func(n contracts.AcademicNode, level string) (int64, bool) {
		cur := n
		for i := 0; i < 16 && cur.ParentID != nil; i++ {
			parent, exists := byID[*cur.ParentID]
			if !exists {
				break
			}
			if strings.EqualFold(parent.Level, level) {
				return parent.ID, true
			}
			cur = parent
		}
		return 0, false
	}

	switch strings.ToUpper(strings.TrimSpace(node.Level)) {
	case "CLASS":
		classID = node.ID
		if sid, found := findAncestor(node, "SUBJECT"); found {
			subjectID = sid
		} else if node.ParentID != nil {
			subjectID = *node.ParentID
		}
	case "SUBJECT":
		subjectID = node.ID
		if cid, found := findFirstDescendant(node.ID, "CLASS"); found {
			classID = cid
		}
	default:
		if sid, found := findFirstDescendant(node.ID, "SUBJECT"); found {
			subjectID = sid
			if cid, foundClass := findFirstDescendant(sid, "CLASS"); foundClass {
				classID = cid
			}
		} else if cid, foundClass := findFirstDescendant(node.ID, "CLASS"); foundClass {
			classID = cid
		}
	}

	return classID, subjectID
}

// triggerClassDataLoad atualiza o contexto efetivo de turma/disciplina e dispara
// loadClassDataCmd com incremento de dataLoadSeq quando há mudança ou force == true (RNF-05).
func (m *Module) triggerClassDataLoad(force bool) tea.Cmd {
	cid, sid := m.resolveEffectiveContext()
	if !force && cid == m.activeClassID && sid == m.activeSubjectID && m.dataLoadedOnce {
		return nil
	}
	if cid != m.activeClassID {
		m.gradeRow = 0
		m.gradeCol = 0
		m.planCursor = 0
		m.planScroll = 0
		m.resetDiaryState()
	}
	if sid != m.activeSubjectID {
		m.materialCursor = 0
	}
	m.activeClassID = cid
	m.activeSubjectID = sid
	m.dataLoadSeq++
	return m.loadClassDataCmd(m.dataLoadSeq, cid, sid)
}

// selectedClassLabel devolve o rótulo amigável e sanitizado (RNF-02) da turma e semestre ativos.
func (m *Module) selectedClassLabel() string {
	byID := make(map[int64]contracts.AcademicNode, len(m.academicNodes))
	for _, n := range m.academicNodes {
		byID[n.ID] = n
	}
	if c, ok := byID[m.activeClassID]; ok {
		name := sanitizeRNF02(c.Name)
		if strings.TrimSpace(c.Semester) != "" {
			return fmt.Sprintf("%s (%s)", name, sanitizeRNF02(c.Semester))
		}
		return name
	}
	if s, ok := byID[m.activeSubjectID]; ok {
		return sanitizeRNF02(s.Name)
	}
	if n, ok := m.selectedTreeNode(); ok {
		return sanitizeRNF02(n.Name)
	}
	return "Sem turma selecionada"
}

// selectedSubjectLabel devolve o nome sanitizado (RNF-02) da disciplina ativa.
func (m *Module) selectedSubjectLabel() string {
	for _, n := range m.academicNodes {
		if n.ID == m.activeSubjectID {
			return sanitizeRNF02(n.Name)
		}
	}
	return "Disciplina"
}

// classLocationLabel formata o caminho hierárquico completo (Instituição / Curso /
// Disciplina / Turma) usado nos resultados de busca RAG (RF-DOC-01, RF-DOC-06).
func (m *Module) classLocationLabel(classID int64) string {
	byID := make(map[int64]contracts.AcademicNode, len(m.academicNodes))
	for _, n := range m.academicNodes {
		byID[n.ID] = n
	}
	c, ok := byID[classID]
	if !ok {
		if classID > 0 {
			return fmt.Sprintf("Turma #%d", classID)
		}
		return "Turma local"
	}
	var parts []string
	cur := c
	for i := 0; i < 4; i++ {
		lbl := sanitizeRNF02(cur.Name)
		if strings.EqualFold(cur.Level, "CLASS") && strings.TrimSpace(cur.Semester) != "" {
			lbl = fmt.Sprintf("%s (%s)", lbl, sanitizeRNF02(cur.Semester))
		}
		parts = append([]string{lbl}, parts...)
		if cur.ParentID == nil {
			break
		}
		parent, exists := byID[*cur.ParentID]
		if !exists {
			break
		}
		cur = parent
	}
	return strings.Join(parts, " / ")
}

// handleSidebarKey controla navegação vertical, expansão/recolhimento de ramos,
// transferência de foco para o painel principal e abertura do modal de novo nó (RF-DOC-01, RNF-03).
func (m *Module) handleSidebarKey(msg tea.KeyMsg) tea.Cmd {
	switch msg.String() {
	case "j", "down":
		if len(m.treeRows) > 0 && m.treeCursor < len(m.treeRows)-1 {
			m.treeCursor++
			return m.triggerClassDataLoad(false)
		}
	case "k", "up":
		if len(m.treeRows) > 0 && m.treeCursor > 0 {
			m.treeCursor--
			return m.triggerClassDataLoad(false)
		}
	case " ":
		if node, ok := m.selectedTreeNode(); ok {
			if m.treeRows[m.treeCursor].hasChildren {
				m.collapsedNodes[node.ID] = !m.collapsedNodes[node.ID]
				m.rebuildTreeRows()
				m.selectNodeByID(node.ID)
			}
		}
	case "h", "left":
		if node, ok := m.selectedTreeNode(); ok {
			if m.treeRows[m.treeCursor].hasChildren && m.treeRows[m.treeCursor].expanded {
				m.collapsedNodes[node.ID] = true
				m.rebuildTreeRows()
				m.selectNodeByID(node.ID)
			} else if node.ParentID != nil {
				m.selectNodeByID(*node.ParentID)
				return m.triggerClassDataLoad(false)
			}
		}
	case "l", "right", "enter":
		if node, ok := m.selectedTreeNode(); ok {
			if m.treeRows[m.treeCursor].hasChildren && !m.treeRows[m.treeCursor].expanded {
				m.collapsedNodes[node.ID] = false
				m.rebuildTreeRows()
				m.selectNodeByID(node.ID)
			} else {
				m.focusPane = paneMain
			}
		}
	case "a":
		m.openAddNodeModal()
	case "I":
		m.openAddInstModal()
	}
	return nil
}

// inferredNodeTarget calcula o nível alvo e o pai padrão (INST -> COURSE -> SUBJECT -> CLASS)
// a partir do nó atualmente selecionado na árvore acadêmica (RF-DOC-01).
func (m *Module) inferredNodeTarget() (string, *int64) {
	cur, ok := m.selectedTreeNode()
	if !ok {
		return "INST", nil
	}
	switch strings.ToUpper(strings.TrimSpace(cur.Level)) {
	case "INST":
		pid := cur.ID
		return "COURSE", &pid
	case "COURSE":
		pid := cur.ID
		return "SUBJECT", &pid
	case "SUBJECT":
		pid := cur.ID
		return "CLASS", &pid
	case "CLASS":
		if cur.ParentID != nil {
			pid := *cur.ParentID
			return "CLASS", &pid
		}
		return "CLASS", nil
	default:
		pid := cur.ID
		return "CLASS", &pid
	}
}

// openAddNodeModal infere o próximo nível hierárquico (INST -> COURSE -> SUBJECT -> CLASS)
// a partir do nó selecionado e abre o modal de criação correspondente (RF-DOC-01).
func (m *Module) openAddNodeModal() {
	m.modal = modalAddNode
	m.modalField = 0
	m.nodeNameInput.Reset()
	m.nodeSemesterInput.Reset()
	m.nodeNameInput.Focus()
	m.nodeSemesterInput.Blur()
	m.nodeTargetLevel, m.nodeParentID = m.inferredNodeTarget()
}

// openAddInstModal abre o modal de criação diretamente configurado para um novo nó raiz INST (RF-DOC-01).
func (m *Module) openAddInstModal() {
	m.modal = modalAddNode
	m.modalField = 0
	m.nodeNameInput.Reset()
	m.nodeSemesterInput.Reset()
	m.nodeNameInput.Focus()
	m.nodeSemesterInput.Blur()
	m.nodeParentID = nil
	m.nodeTargetLevel = "INST"
}

// handleAddNodeModalKey gerencia preenchimento e submissão do modal de criação de nó acadêmico (RF-DOC-01, RNF-03).
func (m *Module) handleAddNodeModalKey(msg tea.KeyMsg) tea.Cmd {
	switch msg.Type {
	case tea.KeyEsc:
		m.closeModal()
		return nil
	case tea.KeyTab, tea.KeyShiftTab:
		if m.nodeTargetLevel == "CLASS" {
			m.modalField = (m.modalField + 1) % 2
			if m.modalField == 0 {
				m.nodeNameInput.Focus()
				m.nodeSemesterInput.Blur()
			} else {
				m.nodeNameInput.Blur()
				m.nodeSemesterInput.Focus()
			}
		} else if m.nodeTargetLevel == "INST" {
			lvl, pid := m.inferredNodeTarget()
			if lvl != "INST" {
				m.nodeTargetLevel = lvl
				m.nodeParentID = pid
				m.modalField = 0
				m.nodeNameInput.Focus()
				m.nodeSemesterInput.Blur()
			}
		} else {
			m.nodeTargetLevel = "INST"
			m.nodeParentID = nil
			m.modalField = 0
			m.nodeNameInput.Focus()
			m.nodeSemesterInput.Blur()
		}
		return nil
	case tea.KeyCtrlS, tea.KeyEnter:
		name := strings.TrimSpace(m.nodeNameInput.Value())
		if name == "" {
			m.statusMsg = "Informe o nome do no academico."
			return nil
		}
		sem := strings.TrimSpace(m.nodeSemesterInput.Value())
		node := contracts.AcademicNode{
			ParentID: m.nodeParentID,
			Level:    m.nodeTargetLevel,
			Name:     sanitizeRNF02(name),
			Semester: sanitizeRNF02(sem),
		}
		m.closeModal()
		m.statusMsg = "Criando no academico..."
		return m.createAcademicNodeCmd(node)
	}

	if m.modalField == 1 && m.nodeTargetLevel == "CLASS" {
		m.nodeSemesterInput.Update(msg)
	} else {
		m.nodeNameInput.Update(msg)
	}
	return nil
}

// renderAddNodeModalBody renderiza o nível alvo, o nó pai e os campos de nome e semestre (RNF-02).
func (m *Module) renderAddNodeModalBody(contentWidth int) string {
	levelDesc := map[string]string{
		"INST":    "Instituicao (INST)",
		"COURSE":  "Curso (COURSE)",
		"SUBJECT": "Disciplina (SUBJECT)",
		"CLASS":   "Turma (CLASS)",
	}[m.nodeTargetLevel]
	if levelDesc == "" {
		levelDesc = m.nodeTargetLevel
	}

	parentLabel := "(raiz)"
	if m.nodeParentID != nil {
		for _, n := range m.academicNodes {
			if n.ID == *m.nodeParentID {
				parentLabel = sanitizeRNF02(n.Name)
				break
			}
		}
	}

	lines := []string{
		m.styles.TextSecondary.Render(components.Truncate(fmt.Sprintf("Nivel: %s | Pai: %s", levelDesc, parentLabel), contentWidth)),
		"",
		m.nodeNameInput.View(m.styles, contentWidth, "Nome..."),
	}
	if m.nodeTargetLevel == "CLASS" {
		lines = append(lines, m.nodeSemesterInput.View(m.styles, contentWidth, "Semestre (ex: 2026/2)..."))
		lines = append(lines, "", m.styles.TextMuted.Render(components.Truncate("[Tab] Campo  [Enter] Salvar  [Esc] Cancelar", contentWidth)))
	} else {
		lines = append(lines, "", m.styles.TextMuted.Render(components.Truncate("[Tab] INST/Filho  [Enter] Salvar  [Esc] Cancelar", contentWidth)))
	}
	return strings.Join(lines, "\n")
}

// renderSidebar renderiza os dois cartões da barra lateral esquerda: a árvore
// HIERARQUIA ACADEMICA (RF-DOC-01) e o cartão de status e atalhos ASSISTENTE OLLAMA (RF-DOC-06, RNF-06).
func (m *Module) renderSidebar(width, height int) string {
	if width <= 0 || height <= 0 {
		return ""
	}

	aiHeight := 7
	if height < 14 {
		aiHeight = maxInt(4, height/3)
	}
	if aiHeight >= height {
		aiHeight = maxInt(1, height-1)
	}
	treeHeight := height - aiHeight

	innerW := maxInt(1, width-4)
	treeInnerH := maxInt(1, treeHeight-2)

	var treeLines []string
	if len(m.treeRows) == 0 {
		treeLines = []string{
			m.styles.TextMuted.Render(components.Truncate("Sem nos academicos.", innerW)),
			m.styles.TextSecondary.Render(components.Truncate("[a] Add Instituicao", innerW)),
		}
	} else {
		start := 0
		if m.treeCursor >= treeInnerH {
			start = m.treeCursor - treeInnerH + 1
		}
		end := minInt(len(m.treeRows), start+treeInnerH)
		for i := start; i < end; i++ {
			row := m.treeRows[i]
			cursor := "  "
			if i == m.treeCursor {
				cursor = "> "
			}
			indent := strings.Repeat(" ", row.depth*2)
			marker := "- "
			if row.hasChildren {
				if row.expanded {
					marker = "v "
				} else {
					marker = "> "
				}
			}
			label := sanitizeRNF02(row.node.Name)
			if strings.EqualFold(row.node.Level, "CLASS") && strings.TrimSpace(row.node.Semester) != "" {
				label = fmt.Sprintf("%s (%s)", label, sanitizeRNF02(row.node.Semester))
			}
			line := components.Truncate(cursor+indent+marker+label, innerW)
			switch {
			case i == m.treeCursor && m.focusPane == paneSidebar:
				line = m.styles.SelectedRow.Render(line)
			case i == m.treeCursor:
				line = m.styles.CtxDoc.Render(line)
			case strings.EqualFold(row.node.Level, "CLASS"):
				line = m.styles.TextPrimary.Render(line)
			default:
				line = m.styles.TextSecondary.Render(line)
			}
			treeLines = append(treeLines, line)
		}
	}

	treeCard := components.RenderCard(
		m.styles,
		"HIERARQUIA ACADEMICA",
		strings.Join(treeLines, "\n"),
		width,
		treeHeight,
		m.focusPane == paneSidebar && m.modal == modalNone,
		"ctx_doc",
	)

	modelLabel := m.currentModel
	if strings.TrimSpace(modelLabel) == "" {
		if m.ollamaOnline {
			modelLabel = "(padrao)"
		} else {
			modelLabel = "(offline)"
		}
	}

	statusBadge := m.styles.TextMuted.Render("[OFF]")
	if m.ollamaOnline {
		statusBadge = m.styles.StateOK.Render("[ON]")
	}
	modelLine := fmt.Sprintf("Mod: %s %s", components.Truncate(sanitizeRNF02(modelLabel), maxInt(6, innerW-12)), statusBadge)

	aiActionLine := m.styles.StateAI.Render(components.Truncate("* [g] Gerar Plano/Quest", innerW))
	if m.aiBusy {
		aiActionLine = m.styles.StateAI.Render(components.Truncate(components.SpinnerFrame(m.spinnerTick)+" Ollama processando...", innerW))
	}
	aiLines := []string{
		modelLine,
		aiActionLine,
		m.styles.StateAI.Render(components.Truncate("* [r] Busca RAG em Aulas", innerW)),
		m.styles.TextSecondary.Render(components.Truncate("* [M] Trocar Modelo", innerW)),
	}
	if m.statusMsg != "" {
		aiLines = append(aiLines, m.styles.TextMuted.Render(components.Truncate(sanitizeRNF02(m.statusMsg), innerW)))
	}

	aiCard := components.RenderCard(
		m.styles,
		"ASSISTENTE OLLAMA",
		strings.Join(aiLines, "\n"),
		width,
		aiHeight,
		false,
		"state_ai",
	)

	if aiHeight <= 0 {
		return treeCard
	}
	return treeCard + "\n" + aiCard
}
