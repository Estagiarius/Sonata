package coding

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"tui-workspace/internal/contracts"
	"tui-workspace/internal/ui/components"
)

// Identificadores canônicos das quatro colunas do quadro Kanban (RF-DEV-01).
const (
	// colBacklog armazena tarefas técnicas aguardando priorização.
	colBacklog = "BACKLOG"
	// colFocus destaca as tarefas técnicas em execução ativa.
	colFocus = "FOCUS"
	// colReview agrupa tarefas em revisão de código ou execução de testes.
	colReview = "REVIEW"
	// colDone registra tarefas técnicas concluídas.
	colDone = "DONE"
)

// kanbanColumnDef associa a chave persistida no banco ao rótulo ASCII exibido na coluna.
type kanbanColumnDef struct {
	Key   string
	Label string
}

// kanbanColumns define a ordem fixa da esquerda para a direita das 4 colunas do Kanban (RF-DEV-01).
var kanbanColumns = []kanbanColumnDef{
	{Key: colBacklog, Label: "BACKLOG"},
	{Key: colFocus, Label: "EM FOCO"},
	{Key: colReview, Label: "REVIEW / TESTES"},
	{Key: colDone, Label: "CONCLUIDO"},
}

// normalizeColumn mapeia apelidos variados de status para uma das 4 chaves canônicas do Kanban.
func normalizeColumn(col string) string {
	switch strings.ToUpper(strings.TrimSpace(col)) {
	case "BACKLOG", "TODO":
		return colBacklog
	case "FOCUS", "EM FOCO", "DOING":
		return colFocus
	case "REVIEW", "REVIEW / TESTES", "TESTES":
		return colReview
	case "DONE", "CONCLUIDO":
		return colDone
	default:
		return colBacklog
	}
}

// columnIndexByKey retorna o índice (0..3) correspondente à chave normalizada da coluna.
func columnIndexByKey(key string) int {
	norm := normalizeColumn(key)
	for i, c := range kanbanColumns {
		if c.Key == norm {
			return i
		}
	}
	return 0
}

// parseSnapshot desserializa o JSON ContextSnapshotJSON salvo no card para retomada rápida (RF-DEV-02).
func parseSnapshot(raw string) (contracts.ContextSnapshot, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return contracts.ContextSnapshot{}, false
	}
	var snap contracts.ContextSnapshot
	if err := json.Unmarshal([]byte(trimmed), &snap); err != nil {
		return contracts.ContextSnapshot{}, false
	}
	return snap, true
}

// cardsInColumn filtra os cards pertencentes ao índice de coluna colIdx.
func (m *Module) cardsInColumn(colIdx int) []contracts.DevCard {
	if colIdx < 0 || colIdx >= len(kanbanColumns) {
		return nil
	}
	target := kanbanColumns[colIdx].Key
	var out []contracts.DevCard
	for _, c := range m.cards {
		if normalizeColumn(c.Column) == target {
			out = append(out, c)
		}
	}
	return out
}

// clampBoardSelection mantém coluna e linha dentro dos limites e preserva o foco
// em m.selectedCardID quando o cartão continua na coluna após recarregamentos (RF-DEV-01).
func (m *Module) clampBoardSelection() {
	if m.activeCol < 0 {
		m.activeCol = 0
	}
	if m.activeCol >= len(kanbanColumns) {
		m.activeCol = len(kanbanColumns) - 1
	}

	colCards := m.cardsInColumn(m.activeCol)
	if len(colCards) == 0 {
		m.colRow[m.activeCol] = 0
		return
	}

	// Mantém a seleção em m.selectedCardID caso o card ainda exista nesta coluna.
	if m.selectedCardID != 0 {
		for idx, c := range colCards {
			if c.ID == m.selectedCardID {
				m.colRow[m.activeCol] = idx
				return
			}
		}
	}

	row := m.colRow[m.activeCol]
	if row < 0 {
		row = 0
	}
	if row >= len(colCards) {
		row = len(colCards) - 1
	}
	m.colRow[m.activeCol] = row
	m.selectedCardID = colCards[row].ID
}

// selectedCard devolve o DevCard atualmente selecionado na coluna ativa.
func (m *Module) selectedCard() (contracts.DevCard, bool) {
	colCards := m.cardsInColumn(m.activeCol)
	if len(colCards) == 0 {
		return contracts.DevCard{}, false
	}
	row := m.colRow[m.activeCol]
	if row < 0 {
		row = 0
	}
	if row >= len(colCards) {
		row = len(colCards) - 1
	}
	return colCards[row], true
}

// updateBoardKey processa atalhos da sub-aba Board: navegação h/j/k/l, mover card
// entre colunas (H/L ou Shift+Setas), criar (n), remover (D), snapshot (s),
// abrir no $EDITOR (o), busca rápida inline (/) e salto para Manuais (Ctrl+O) (RF-DEV-01 a RF-DEV-03, RNF-03).
func (m *Module) updateBoardKey(msg tea.KeyMsg) tea.Cmd {
	if m.quickSearchActive {
		return m.updateQuickSearchKey(msg)
	}

	switch msg.String() {
	case "h", "left":
		if m.activeCol > 0 {
			m.activeCol--
			m.selectedCardID = 0
			m.clampBoardSelection()
			return m.refreshSelectedCardLinksCmd()
		}
		return nil

	case "l", "right":
		if m.activeCol < len(kanbanColumns)-1 {
			m.activeCol++
			m.selectedCardID = 0
			m.clampBoardSelection()
			return m.refreshSelectedCardLinksCmd()
		}
		return nil

	case "k", "up":
		colCards := m.cardsInColumn(m.activeCol)
		if len(colCards) > 0 && m.colRow[m.activeCol] > 0 {
			m.colRow[m.activeCol]--
			m.selectedCardID = colCards[m.colRow[m.activeCol]].ID
			return m.refreshSelectedCardLinksCmd()
		}
		return nil

	case "j", "down":
		colCards := m.cardsInColumn(m.activeCol)
		if len(colCards) > 0 && m.colRow[m.activeCol] < len(colCards)-1 {
			m.colRow[m.activeCol]++
			m.selectedCardID = colCards[m.colRow[m.activeCol]].ID
			return m.refreshSelectedCardLinksCmd()
		}
		return nil

	case "H", "shift+left":
		return m.moveSelectedCard(-1)

	case "L", "shift+right":
		return m.moveSelectedCard(1)

	case "n":
		var defaultRepo, defaultBranch string
		if card, ok := m.selectedCard(); ok {
			defaultRepo = card.RepoPath
			defaultBranch = card.Branch
		} else if len(m.repos) > 0 {
			defaultRepo = m.repos[0].Path
			defaultBranch = m.repos[0].Branch
		}
		m.openNewCardModal(defaultRepo, defaultBranch)
		return nil

	case "D":
		if _, ok := m.selectedCard(); ok {
			m.modal = modalConfirmDelete
		} else {
			m.setStatus("[!] Nenhum card selecionado para remover", true)
		}
		return nil

	case "s":
		card, ok := m.selectedCard()
		if !ok {
			m.setStatus("[!] Selecione ou crie um card antes de salvar snapshot", true)
			return nil
		}
		return m.openSnapshotModal(card)

	case "o":
		card, ok := m.selectedCard()
		if !ok {
			if len(m.repos) > 0 {
				return prepareEditorCmd(m.repos[0].Path, "", 0)
			}
			return prepareEditorCmd(".", "", 0)
		}
		snap, hasSnap := parseSnapshot(card.ContextSnapshotJSON)
		dir := card.RepoPath
		file := ""
		line := 0
		if hasSnap {
			if strings.TrimSpace(snap.ProjectDir) != "" {
				dir = snap.ProjectDir
			}
			file = snap.FilePath
			line = snap.Line
		}
		return prepareEditorCmd(dir, file, line)

	case "/":
		m.quickSearchActive = true
		m.quickSearchInput.Focus()
		m.setStatus("Busca rapida ativa: digite e pressione [Enter] para man/tldr ou [Esc] para voltar", false)
		return nil

	case "ctrl+o":
		q := strings.TrimSpace(m.quickSearchInput.Value())
		m.subTab = subTabManuals
		m.manualTabMode = manualsModeSheets
		if q != "" {
			m.manualFilterInput.SetValue(q)
			m.applyManualFilter()
			m.systemManualLoading = true
			return lookupSystemManualCmd(q, lookupTargetManuals)
		}
		return nil
	}
	return nil
}

// moveSelectedCard desloca o cartão selecionado delta colunas (-1/+1) e persiste
// a nova coluna via saveCardCmd sem duplicar cartões temporários em voo (RF-DEV-01, RNF-05).
func (m *Module) moveSelectedCard(delta int) tea.Cmd {
	card, ok := m.selectedCard()
	if !ok {
		m.setStatus("[!] Nenhum card selecionado nesta coluna", true)
		return nil
	}
	targetCol := m.activeCol + delta
	if targetCol < 0 || targetCol >= len(kanbanColumns) {
		return nil
	}
	newColKey := kanbanColumns[targetCol].Key
	card.Column = newColKey

	// Atualiza o card no slice em memória de modo determinístico.
	for i := range m.cards {
		if m.cards[i].ID == card.ID && card.ID != 0 {
			m.cards[i].Column = newColKey
			break
		}
		if card.ID == 0 && m.cards[i].Title == card.Title && normalizeColumn(m.cards[i].Column) == kanbanColumns[m.activeCol].Key {
			m.cards[i].Column = newColKey
			break
		}
	}

	m.activeCol = targetCol
	m.selectedCardID = card.ID
	m.clampBoardSelection()
	m.setStatus(fmt.Sprintf("Movendo card para %s...", kanbanColumns[targetCol].Label), false)
	if card.ID < 0 {
		if m.coding == nil {
			return saveCardCmd(m.coding, m.search, card, card.ID)
		}
		m.dirtyTempCols[card.ID] = newColKey
		return nil
	}
	return saveCardCmd(m.coding, m.search, card, 0)
}

// refreshSelectedCardLinksCmd dispara a consulta assíncrona de vínculos cruzados
// do card selecionado no LinkGraph (RF-CORE-03, RNF-05).
func (m *Module) refreshSelectedCardLinksCmd() tea.Cmd {
	if m.links == nil {
		return nil
	}
	card, ok := m.selectedCard()
	if !ok || card.ID <= 0 {
		return nil
	}
	return loadLinksCmd(m.links, card.ID)
}

// updateQuickSearchKey trata a entrada do campo de busca rápida no Board,
// disparando consulta a man/tldr com Enter ou retornando ao Kanban com Esc (RF-DEV-03).
func (m *Module) updateQuickSearchKey(msg tea.KeyMsg) tea.Cmd {
	switch msg.Type {
	case tea.KeyEsc:
		m.quickSearchActive = false
		m.quickSearchInput.Blur()
		m.clearStatus()
		return nil
	case tea.KeyEnter:
		q := strings.TrimSpace(m.quickSearchInput.Value())
		m.quickSearchActive = false
		m.quickSearchInput.Blur()
		if q == "" {
			m.quickLookupResult = manualLookupMsg{}
			return nil
		}
		m.quickLookupLoading = true
		m.setStatus(fmt.Sprintf("Consultando man/tldr para %q...", sanitizeRNF02(q)), false)
		return lookupSystemManualCmd(q, lookupTargetQuick)
	default:
		prev := m.quickSearchInput.Value()
		m.quickSearchInput.Update(msg)
		if m.quickSearchInput.Value() != prev {
			m.quickLookupResult = manualLookupMsg{}
		}
		return nil
	}
}

// openNewCardModal abre o modal de criação de card na coluna ativa com repositório
// e branch sugeridos (RF-DEV-01).
func (m *Module) openNewCardModal(repoPath, branch string) {
	m.modal = modalNewCard
	m.newCardField = 0
	m.newCardTargetCol = kanbanColumns[m.activeCol].Key
	m.newCardTitle.Reset()
	m.newCardRepo.SetValue(repoPath)
	m.newCardBranch.SetValue(sanitizeRNF02(branch))
	m.newCardPriority.SetValue("1")
	m.focusNewCardField(0)
}

// focusNewCardField move o foco entre os 4 campos do modal de novo card Kanban.
func (m *Module) focusNewCardField(idx int) {
	fields := []*textInput{&m.newCardTitle, &m.newCardRepo, &m.newCardBranch, &m.newCardPriority}
	for i, f := range fields {
		if i == idx {
			f.Focus()
		} else {
			f.Blur()
		}
	}
	m.newCardField = idx
}

// updateNewCardModalKey processa navegação por Tab/Setas e submissão (Enter/Ctrl+S)
// do modal de criação de cartão Kanban (RF-DEV-01, RNF-03).
func (m *Module) updateNewCardModalKey(msg tea.KeyMsg) tea.Cmd {
	switch msg.Type {
	case tea.KeyEsc:
		m.modal = modalNone
		m.blurAllModalInputs()
		return nil
	case tea.KeyTab, tea.KeyDown:
		m.focusNewCardField((m.newCardField + 1) % 4)
		return nil
	case tea.KeyShiftTab, tea.KeyUp:
		m.focusNewCardField((m.newCardField + 3) % 4)
		return nil
	case tea.KeyCtrlS:
		return m.submitNewCardModal()
	case tea.KeyEnter:
		if m.newCardField < 3 {
			m.focusNewCardField(m.newCardField + 1)
			return nil
		}
		return m.submitNewCardModal()
	}

	fields := []*textInput{&m.newCardTitle, &m.newCardRepo, &m.newCardBranch, &m.newCardPriority}
	fields[m.newCardField].Update(msg)
	return nil
}

// submitNewCardModal valida o novo card, atribui ID temporário negativo de forma
// otimista e agenda persistência assíncrona via saveCardCmd (RF-DEV-01, RNF-05).
func (m *Module) submitNewCardModal() tea.Cmd {
	title := strings.TrimSpace(sanitizeRNF02(m.newCardTitle.Value()))
	if title == "" {
		m.setStatus("[!] Titulo do card nao pode ser vazio", true)
		return nil
	}
	prio, err := strconv.Atoi(strings.TrimSpace(m.newCardPriority.Value()))
	if err != nil || prio < 1 {
		prio = 1
	}
	if prio > 3 {
		prio = 3
	}

	targetCol := m.newCardTargetCol
	if targetCol == "" {
		targetCol = colBacklog
	}
	card := contracts.DevCard{
		Title:     title,
		RepoPath:  strings.TrimSpace(m.newCardRepo.Value()),
		Branch:    strings.TrimSpace(sanitizeRNF02(m.newCardBranch.Value())),
		Column:    targetCol,
		Priority:  prio,
		CreatedAt: time.Now(),
	}

	// Atribuição otimista de ID local até reconciliação em cardSavedMsg.
	m.tempSeq--
	tempID := m.tempSeq
	card.ID = tempID

	m.cards = append(m.cards, card)
	m.activeCol = columnIndexByKey(targetCol)
	m.selectedCardID = card.ID
	m.clampBoardSelection()
	m.modal = modalNone
	m.blurAllModalInputs()
	m.setStatus(fmt.Sprintf("Salvando card %q...", title), false)
	return saveCardCmd(m.coding, m.search, card, tempID)
}

// openSnapshotModal preenche o modal de Context Snapshot com os dados existentes
// do card e dispara detecção assíncrona do branch Git quando disponível (RF-DEV-02, RNF-05).
func (m *Module) openSnapshotModal(card contracts.DevCard) tea.Cmd {
	m.modal = modalSnapshot
	m.snapCardID = card.ID
	m.snapField = 0
	m.snapBranchEdited = false

	snap, _ := parseSnapshot(card.ContextSnapshotJSON)
	projectDir := snap.ProjectDir
	if strings.TrimSpace(projectDir) == "" {
		projectDir = card.RepoPath
	}
	if strings.TrimSpace(projectDir) == "" && len(m.repoRoots) > 0 {
		projectDir = m.repoRoots[0]
	}

	branch := snap.Branch
	if strings.TrimSpace(branch) == "" {
		branch = card.Branch
	}

	lineStr := ""
	if snap.Line > 0 {
		lineStr = strconv.Itoa(snap.Line)
	}

	m.snapDir.SetValue(projectDir)
	m.snapBranch.SetValue(sanitizeRNF02(branch))
	m.snapFile.SetValue(snap.FilePath)
	m.snapLine.SetValue(lineStr)
	m.snapNextStep.SetValue(sanitizeRNF02(snap.NextStep))
	m.focusSnapshotField(0)

	if strings.TrimSpace(projectDir) != "" {
		return detectBranchCmd(projectDir)
	}
	return nil
}

// focusSnapshotField alterna o foco textual entre os 5 campos do Context Snapshot.
func (m *Module) focusSnapshotField(idx int) {
	fields := []*textInput{&m.snapDir, &m.snapBranch, &m.snapFile, &m.snapLine, &m.snapNextStep}
	for i, f := range fields {
		if i == idx {
			f.Focus()
		} else {
			f.Blur()
		}
	}
	m.snapField = idx
}

// updateSnapshotModalKey trata edição, navegação entre campos e sinaliza edição
// manual do branch para não sobrescrevê-lo após detectBranchCmd (RF-DEV-02, RNF-03).
func (m *Module) updateSnapshotModalKey(msg tea.KeyMsg) tea.Cmd {
	switch msg.Type {
	case tea.KeyEsc:
		m.modal = modalNone
		m.blurAllModalInputs()
		return nil
	case tea.KeyTab, tea.KeyDown:
		m.focusSnapshotField((m.snapField + 1) % 5)
		return nil
	case tea.KeyShiftTab, tea.KeyUp:
		m.focusSnapshotField((m.snapField + 4) % 5)
		return nil
	case tea.KeyCtrlS:
		return m.submitSnapshotModal()
	case tea.KeyEnter:
		if m.snapField < 4 {
			m.focusSnapshotField(m.snapField + 1)
			return nil
		}
		return m.submitSnapshotModal()
	}

	fields := []*textInput{&m.snapDir, &m.snapBranch, &m.snapFile, &m.snapLine, &m.snapNextStep}
	prevBranch := m.snapBranch.Value()
	fields[m.snapField].Update(msg)
	if m.snapField == 1 && m.snapBranch.Value() != prevBranch {
		m.snapBranchEdited = true
	}
	return nil
}

// submitSnapshotModal serializa o ContextSnapshot em JSON, atualiza o cartão
// selecionado e persiste via saveCardCmd (RF-DEV-02, RNF-05).
func (m *Module) submitSnapshotModal() tea.Cmd {
	lineNum, err := strconv.Atoi(strings.TrimSpace(m.snapLine.Value()))
	if err != nil || lineNum < 0 {
		lineNum = 0
	}

	snap := contracts.ContextSnapshot{
		ProjectDir: strings.TrimSpace(m.snapDir.Value()),
		Branch:     strings.TrimSpace(sanitizeRNF02(m.snapBranch.Value())),
		FilePath:   strings.TrimSpace(m.snapFile.Value()),
		Line:       lineNum,
		NextStep:   strings.TrimSpace(sanitizeRNF02(m.snapNextStep.Value())),
		SavedAt:    time.Now(),
	}

	rawJSON, err := json.Marshal(snap)
	if err != nil {
		m.setStatus("[!] Erro ao serializar ContextSnapshot", true)
		return nil
	}

	var target contracts.DevCard
	found := false
	for i := range m.cards {
		if m.cards[i].ID == m.snapCardID {
			m.cards[i].ContextSnapshotJSON = string(rawJSON)
			if snap.ProjectDir != "" && m.cards[i].RepoPath == "" {
				m.cards[i].RepoPath = snap.ProjectDir
			}
			if snap.Branch != "" {
				m.cards[i].Branch = snap.Branch
			}
			target = m.cards[i]
			found = true
			break
		}
	}

	m.modal = modalNone
	m.blurAllModalInputs()
	if !found {
		m.setStatus("[!] Card do snapshot nao encontrado", true)
		return nil
	}

	m.setStatus("[OK] Context Snapshot salvo no card", false)
	var tempID int64
	if target.ID < 0 {
		tempID = target.ID
	}
	return saveCardCmd(m.coding, m.search, target, tempID)
}

// updateConfirmDeleteModalKey confirma (y/Enter) ou cancela (n/Esc) a remoção do
// card Kanban selecionado, disparando deleteCardCmd quando persistido (RF-DEV-01).
func (m *Module) updateConfirmDeleteModalKey(msg tea.KeyMsg) tea.Cmd {
	switch msg.String() {
	case "y", "Y", "enter":
		card, ok := m.selectedCard()
		m.modal = modalNone
		if !ok {
			return nil
		}
		for i := range m.cards {
			if m.cards[i].ID == card.ID {
				m.cards = append(m.cards[:i], m.cards[i+1:]...)
				break
			}
		}
		m.selectedCardID = 0
		m.clampBoardSelection()
		if card.ID > 0 {
			return deleteCardCmd(m.coding, m.search, card.ID)
		}
		if card.ID < 0 {
			m.deletedTempIDs[card.ID] = true
			delete(m.dirtyTempCols, card.ID)
		}
		m.setStatus("[OK] Card removido", false)
		return nil
	case "n", "N", "esc":
		m.modal = modalNone
		return nil
	}
	return nil
}

// viewBoard renderiza a sub-aba principal combinando o quadro Kanban no topo
// e os painéis inferiores de Context Snapshot e Consulta Rápida TLDR/MAN (RF-DEV-01 a RF-DEV-03, RNF-04).
func (m *Module) viewBoard(width, height int) string {
	bodyH := height
	statusLine := ""
	if m.statusMsg != "" && height >= 12 {
		bodyH = height - 1
		statusLine = m.renderStatusLine(width)
	}

	kanbanH := bodyH * 55 / 100
	if kanbanH < 6 && bodyH >= 12 {
		kanbanH = 6
	}
	if kanbanH > bodyH-5 && bodyH >= 10 {
		kanbanH = bodyH - 5
	}
	if kanbanH < 3 {
		kanbanH = bodyH
	}
	bottomH := bodyH - kanbanH

	kanbanBody := m.renderKanbanGrid(width-4, kanbanH-2)
	kanbanTitle := "KANBAN TECNICO"
	if width < 100 {
		startCol := m.visibleKanbanStart(3)
		kanbanTitle = fmt.Sprintf("KANBAN TECNICO [%d-%d/4]", startCol+1, startCol+3)
	}
	topCard := components.RenderCard(m.styles, kanbanTitle, kanbanBody, width, kanbanH, !m.quickSearchActive, "ctx_dev")

	if bottomH < 3 {
		if statusLine != "" {
			return topCard + "\n" + statusLine
		}
		return topCard
	}

	leftW := (width - 1) / 2
	rightW := width - 1 - leftW

	snapTitle := "CONTEXT SNAPSHOT"
	if leftW >= 44 {
		snapTitle = "CONTEXT SNAPSHOT (RETOMADA RAPIDA)"
	}
	snapBody := m.renderSnapshotCardBody(leftW-4, bottomH-2)
	leftCard := components.RenderCard(m.styles, snapTitle, snapBody, leftW, bottomH, false, "")

	lookupTitle := "CONSULTA RAPIDA: TLDR / MAN"
	if rightW < 36 {
		lookupTitle = "TLDR / MAN"
	}
	lookupBody := m.renderQuickLookupBody(rightW-4, bottomH-2)
	rightCard := components.RenderCard(m.styles, lookupTitle, lookupBody, rightW, bottomH, m.quickSearchActive, "ctx_dev")

	bottomRow := lipgloss.JoinHorizontal(lipgloss.Top, leftCard, " ", rightCard)
	combined := topCard + "\n" + bottomRow
	if statusLine != "" {
		return combined + "\n" + statusLine
	}
	return combined
}

// visibleKanbanStart calcula a coluna inicial da janela deslizante para manter
// m.activeCol sempre visível quando o terminal exibe menos de 4 colunas (RNF-04).
func (m *Module) visibleKanbanStart(visibleCount int) int {
	if visibleCount >= len(kanbanColumns) {
		return 0
	}
	start := 0
	if m.activeCol >= visibleCount {
		start = m.activeCol - visibleCount + 1
	}
	if start+visibleCount > len(kanbanColumns) {
		start = len(kanbanColumns) - visibleCount
	}
	if start < 0 {
		start = 0
	}
	return start
}

// renderKanbanGrid distribui as colunas visíveis do Kanban lado a lado dentro
// de innerW x innerH separadas por divisor vertical Box-Drawing (RF-DEV-01, RNF-02, RNF-04).
func (m *Module) renderKanbanGrid(innerW, innerH int) string {
	if innerW < 10 || innerH < 2 {
		return ""
	}

	visibleCount := 4
	if innerW < 92 { // Largura total < 96..100 -> exibe 3 colunas conforme Wireframe 5 em 80x24.
		visibleCount = 3
	}
	if innerW < 45 {
		visibleCount = 2
	}
	if innerW < 24 {
		visibleCount = 1
	}

	startCol := m.visibleKanbanStart(visibleCount)
	sepPlain := " │ "
	sepW := 3
	if visibleCount == 1 {
		sepW = 0
	}

	avail := innerW - (visibleCount-1)*sepW
	if avail < visibleCount {
		avail = visibleCount
	}
	baseW := avail / visibleCount
	extra := avail % visibleCount

	colWidths := make([]int, visibleCount)
	colSlices := make([][]string, visibleCount)

	for slot := 0; slot < visibleCount; slot++ {
		cw := baseW
		if slot < extra {
			cw++
		}
		colWidths[slot] = cw
		colIdx := startCol + slot
		colSlices[slot] = m.renderKanbanColumnLines(colIdx, cw, innerH)
	}

	sepStyled := m.styles.BorderMuted.Render(sepPlain)
	rows := make([]string, innerH)
	for r := 0; r < innerH; r++ {
		var rowParts []string
		for slot := 0; slot < visibleCount; slot++ {
			cell := colSlices[slot][r]
			rowParts = append(rowParts, cell)
		}
		rows[r] = strings.Join(rowParts, sepStyled)
	}

	return strings.Join(rows, "\n")
}

// renderKanbanColumnLines gera exatamente height linhas formatadas para uma coluna
// do Kanban, com cabeçalho, divisor tracejado, cards e sublinha de branch/repositório (RF-DEV-01).
func (m *Module) renderKanbanColumnLines(colIdx, colW, height int) []string {
	lines := make([]string, height)
	if colW <= 0 || height <= 0 {
		return lines
	}

	col := kanbanColumns[colIdx]
	cards := m.cardsInColumn(colIdx)
	isFocusedCol := colIdx == m.activeCol

	headerText := fmt.Sprintf("%s (%d)", col.Label, len(cards))
	headerTrunc := components.Truncate(headerText, colW)
	headerPadded := padRightCells(headerTrunc, colW)
	if isFocusedCol {
		lines[0] = m.styles.CtxDev.Bold(true).Render(headerPadded)
	} else {
		lines[0] = m.styles.TextSecondary.Render(headerPadded)
	}

	if height == 1 {
		return lines
	}

	lines[1] = m.styles.BorderMuted.Render(strings.Repeat("┄", colW))
	if height == 2 {
		return lines
	}

	cardAreaH := height - 2
	if len(cards) == 0 {
		lines[2] = m.styles.TextMuted.Render(padRightCells(components.Truncate("(vazio)", colW), colW))
		for r := 3; r < height; r++ {
			lines[r] = strings.Repeat(" ", colW)
		}
		return lines
	}

	selRow := m.colRow[colIdx]
	if selRow < 0 {
		selRow = 0
	}
	if selRow >= len(cards) {
		selRow = len(cards) - 1
	}

	// Constrói blocos de 1 ou 2 linhas por card garantindo que o item selecionado permaneça visível.
	type cardBlock struct {
		idx   int
		lines []string
	}
	blocks := make([]cardBlock, len(cards))
	for i, c := range cards {
		selected := isFocusedCol && i == selRow
		prefix := "  "
		if selected {
			prefix = "> "
		}
		badge := columnCardBadge(col.Key)
		titleLine := fmt.Sprintf("%s%s %s", prefix, badge, sanitizeRNF02(c.Title))
		titleLine = padRightCells(components.Truncate(titleLine, colW), colW)

		var styledTitle string
		switch {
		case selected:
			styledTitle = m.styles.SelectedRow.Render(titleLine)
		case col.Key == colDone:
			styledTitle = m.styles.TextMuted.Render(titleLine)
		case col.Key == colFocus:
			styledTitle = m.styles.TextPrimary.Bold(true).Render(titleLine)
		default:
			styledTitle = m.styles.TextPrimary.Render(titleLine)
		}

		blk := []string{styledTitle}
		// Inclui linha compacta de metadados (branch ou repositório) quando há espaço vertical.
		if cardAreaH >= 4 && (selected || len(cards) <= 2) {
			meta := ""
			if c.Branch != "" {
				meta = "    Branch: " + sanitizeRNF02(c.Branch)
			} else if c.RepoPath != "" {
				meta = "    Repo: " + sanitizeRNF02(filepath.Base(c.RepoPath))
			}
			if meta != "" {
				metaPadded := padRightCells(components.Truncate(meta, colW), colW)
				blk = append(blk, m.styles.TextMuted.Render(metaPadded))
			}
		}
		blocks[i] = cardBlock{idx: i, lines: blk}
	}

	startBlock := 0
	if isFocusedCol {
		// Ajusta o deslocamento inicial para que o card selecionado caiba em cardAreaH.
		for startBlock < selRow {
			used := 0
			for i := startBlock; i <= selRow; i++ {
				used += len(blocks[i].lines)
			}
			if used <= cardAreaH {
				break
			}
			startBlock++
		}
	}

	outRow := 2
	for i := startBlock; i < len(blocks) && outRow < height; i++ {
		for _, ln := range blocks[i].lines {
			if outRow >= height {
				break
			}
			lines[outRow] = ln
			outRow++
		}
	}
	for outRow < height {
		lines[outRow] = strings.Repeat(" ", colW)
		outRow++
	}
	return lines
}

// columnCardBadge devolve o marcador ASCII de status do cartão conforme RNF-02.
func columnCardBadge(colKey string) string {
	switch colKey {
	case colFocus:
		return "[>]"
	case colReview:
		return "[!]"
	case colDone:
		return "[x]"
	default:
		return "[ ]"
	}
}

// renderSnapshotCardBody exibe projeto, branch, arquivo:linha, próximo passo lógico
// e vínculos cruzados do Context Snapshot do card selecionado (RF-DEV-02, RF-CORE-03).
func (m *Module) renderSnapshotCardBody(innerW, innerH int) string {
	if innerW < 6 || innerH < 1 {
		return ""
	}
	card, ok := m.selectedCard()
	if !ok {
		return strings.Join([]string{
			m.styles.TextMuted.Render(components.Truncate("Nenhum card selecionado.", innerW)),
			m.styles.TextSecondary.Render(components.Truncate("[n] Criar novo card no Kanban", innerW)),
		}, "\n")
	}

	snap, hasSnap := parseSnapshot(card.ContextSnapshotJSON)
	project := strings.TrimSpace(snap.ProjectDir)
	if project == "" {
		project = strings.TrimSpace(card.RepoPath)
	}
	if project == "" {
		project = "(nao definido)"
	}

	branch := strings.TrimSpace(snap.Branch)
	if branch == "" {
		branch = strings.TrimSpace(card.Branch)
	}
	prefix := "Projeto: "
	branchSuffix := ""
	if branch != "" {
		branchSuffix = " (" + sanitizeRNF02(branch) + ")"
	}
	availProj := innerW - len(prefix) - len(branchSuffix)
	if availProj < 8 {
		availProj = 8
	}
	projDisplay := compactProjectPath(sanitizeRNF02(project), availProj)
	projectLine := prefix + projDisplay + branchSuffix

	fileLine := "Arquivo: (nao definido)"
	if strings.TrimSpace(snap.FilePath) != "" {
		if snap.Line > 0 {
			fileLine = fmt.Sprintf("Arquivo: %s:%d", sanitizeRNF02(snap.FilePath), snap.Line)
		} else {
			fileLine = "Arquivo: " + sanitizeRNF02(snap.FilePath)
		}
	}

	nextLine := "Proximo passo: (pressione [s] para registrar)"
	if strings.TrimSpace(snap.NextStep) != "" {
		nextLine = "Proximo passo: " + sanitizeRNF02(snap.NextStep)
	} else if !hasSnap {
		nextLine = "Proximo passo: (definir com [s])"
	}

	lines := []string{
		m.styles.TextPrimary.Render(components.Truncate(projectLine, innerW)),
		m.styles.TextSecondary.Render(components.Truncate(fileLine, innerW)),
		m.styles.CtxDev.Render(components.Truncate(nextLine, innerW)),
	}

	if links := m.cardLinks[card.ID]; len(links) > 0 && innerH >= 5 {
		firstLink := sanitizeRNF02(links[0].Title)
		lines = append(lines, m.styles.TextMuted.Render(components.Truncate(
			fmt.Sprintf("Vinculos (%d): -> %s", len(links), firstLink), innerW)))
	} else if hasSnap && !snap.SavedAt.IsZero() && innerH >= 5 {
		lines = append(lines, m.styles.TextMuted.Render(components.Truncate(
			"Salvo em: "+snap.SavedAt.Format("02/01 15:04"), innerW)))
	}

	for len(lines) < innerH-1 {
		lines = append(lines, "")
	}
	if len(lines) >= innerH {
		lines = lines[:innerH-1]
	}
	lines = append(lines, m.styles.TextMuted.Render(components.Truncate("[s] Salvar Estado  [o] Abrir no $EDITOR", innerW)))
	return strings.Join(lines, "\n")
}

// compactProjectPath abrevia caminhos longos de diretório para `.../<base>` quando
// necessário para caber em maxLen sem truncar o nome do projeto.
func compactProjectPath(p string, maxLen int) string {
	if maxLen <= 0 || len(p) <= maxLen {
		return p
	}
	base := filepath.Base(p)
	if base != "" && base != "." && base != string(filepath.Separator) {
		short := ".../" + base
		if len(short) <= maxLen {
			return short
		}
	}
	return components.Truncate(p, maxLen)
}

// renderQuickLookupBody renderiza o painel de consulta rápida no Board exibindo
// filtro instantâneo sobre cheat sheets locais ou saída assíncrona de tldr/man (RF-DEV-03, RNF-06).
func (m *Module) renderQuickLookupBody(innerW, innerH int) string {
	if innerW < 6 || innerH < 1 {
		return ""
	}

	var searchLine string
	if m.quickSearchActive {
		searchLine = m.quickSearchInput.View(m.styles, innerW, "comando ou topico...")
	} else {
		q := strings.TrimSpace(m.quickSearchInput.Value())
		if q == "" {
			q = "/ para buscar..."
		}
		searchLine = m.styles.TextSecondary.Render(components.Truncate("Busca: [ "+sanitizeRNF02(q)+" ]", innerW))
	}

	lines := []string{
		searchLine,
		m.styles.BorderMuted.Render(strings.Repeat("┄", innerW)),
	}
	if innerH <= 2 {
		return strings.Join(lines[:innerH], "\n")
	}

	previewAvail := innerH - 2
	q := strings.TrimSpace(m.quickSearchInput.Value())

	var preview []string
	if m.quickLookupLoading {
		preview = []string{
			m.styles.CtxDev.Render(components.SpinnerFrame(m.spinnerTick) + " Consultando man/tldr..."),
		}
	} else if m.quickLookupResult.query != "" && q == m.quickLookupResult.query && (m.quickLookupResult.tldrText != "" || m.quickLookupResult.manText != "") {
		src := m.quickLookupResult.tldrText
		tag := "[TLDR]"
		if src == "" {
			src = m.quickLookupResult.manText
			tag = "[MAN]"
		}
		preview = append(preview, m.styles.StateOK.Render(components.Truncate(tag+" "+sanitizeRNF02(q), innerW)))
		for _, pl := range strings.Split(src, "\n") {
			if strings.TrimSpace(pl) == "" {
				continue
			}
			preview = append(preview, m.styles.TextPrimary.Render(components.Truncate(pl, innerW)))
			if len(preview) >= previewAvail {
				break
			}
		}
	} else {
		// Filtro instantâneo offline sobre cheat sheets embutidos.
		matches := m.filterCheatSheets(q)
		if len(matches) > 0 {
			cs := matches[0]
			preview = append(preview, m.styles.CtxDev.Bold(true).Render(components.Truncate("["+cs.Category+"] "+cs.Title, innerW)))
			for _, bl := range strings.Split(cs.Body, "\n") {
				t := strings.TrimSpace(bl)
				if t == "" || strings.HasPrefix(t, "# ") {
					continue
				}
				preview = append(preview, m.styles.TextPrimary.Render(components.Truncate(bl, innerW)))
				if len(preview) >= previewAvail {
					break
				}
			}
		} else if m.quickLookupResult.errMsg != "" && q == m.quickLookupResult.query {
			preview = append(preview, m.styles.StateWarn.Render(components.Truncate(m.quickLookupResult.errMsg, innerW)))
		} else {
			preview = append(preview, m.styles.TextMuted.Render(components.Truncate("Sem cheat sheet local; [Enter] consulta man/tldr.", innerW)))
		}
	}

	lines = append(lines, preview...)
	if len(lines) > innerH {
		lines = lines[:innerH]
	}
	return strings.Join(lines, "\n")
}

// renderModalOverlay sobrepõe o modal ativo centralizado sobre base com borda dupla (Seção 4.3).
func (m *Module) renderModalOverlay(base string, width, height int) string {
	switch m.modal {
	case modalNewCard:
		modalW := clampInt(64, 30, maxInt(30, width-4))
		if modalW > width {
			modalW = width
		}
		body := m.renderNewCardModalBody(modalW - 4)
		return components.OverlayModal(m.styles, base, "NOVO CARD KANBAN ("+m.newCardTargetCol+")", body, width, height, modalW)

	case modalSnapshot:
		modalW := clampInt(68, 32, maxInt(32, width-4))
		if modalW > width {
			modalW = width
		}
		body := m.renderSnapshotModalBody(modalW - 4)
		return components.OverlayModal(m.styles, base, "CONTEXT SNAPSHOT (RETOMADA)", body, width, height, modalW)

	case modalConfirmDelete:
		modalW := clampInt(54, 28, maxInt(28, width-4))
		if modalW > width {
			modalW = width
		}
		card, _ := m.selectedCard()
		body := strings.Join([]string{
			m.styles.StateWarn.Render(components.Truncate("Remover card: "+sanitizeRNF02(card.Title), modalW-4)),
			"",
			m.styles.TextSecondary.Render("[y / Enter] Confirmar   [n / Esc] Cancelar"),
		}, "\n")
		return components.OverlayModal(m.styles, base, "CONFIRMAR REMOCAO", body, width, height, modalW)

	case modalNewSnippet:
		modalW := clampInt(72, 34, maxInt(34, width-4))
		if modalW > width {
			modalW = width
		}
		body := m.renderNewSnippetModalBody(modalW - 4)
		return components.OverlayModal(m.styles, base, "NOVO SNIPPET DE CODIGO", body, width, height, modalW)
	}
	return base
}

// renderFormLine formata uma linha de formulário modal com rótulo, destaque de foco e valor/placeholder.
func (m *Module) renderFormLine(label string, active bool, ti *textInput, placeholder string, maxW int) string {
	prefix := "  "
	lblStyle := m.styles.TextSecondary
	if active {
		prefix = "> "
		lblStyle = m.styles.CtxDev.Bold(true)
	}
	lbl := lblStyle.Render(prefix + label + ": ")
	rem := maxW - lipgloss.Width(lbl)
	if rem < 8 {
		rem = 8
	}
	var val string
	if active {
		val = ti.View(m.styles, rem, placeholder)
	} else {
		raw := strings.TrimSpace(ti.Value())
		if raw == "" {
			val = m.styles.TextMuted.Render(components.Truncate(placeholder, rem))
		} else {
			val = m.styles.TextPrimary.Render(components.Truncate(sanitizeRNF02(raw), rem))
		}
	}
	return lbl + val
}

// renderNewCardModalBody monta os campos do modal de criação de cartão Kanban (RF-DEV-01).
func (m *Module) renderNewCardModalBody(contentW int) string {
	if contentW < 12 {
		contentW = 12
	}
	lines := []string{
		m.renderFormLine("Titulo", m.newCardField == 0, &m.newCardTitle, "Ex: Refatorar parser", contentW),
		m.renderFormLine("Repo", m.newCardField == 1, &m.newCardRepo, "~/code/projeto", contentW),
		m.renderFormLine("Branch", m.newCardField == 2, &m.newCardBranch, "main", contentW),
		m.renderFormLine("Prioridade", m.newCardField == 3, &m.newCardPriority, "1..3", contentW),
		"",
		m.styles.TextMuted.Render(components.Truncate("[Tab] Campo  [Enter/Ctrl+S] Salvar  [Esc] Cancelar", contentW)),
	}
	return strings.Join(lines, "\n")
}

// renderSnapshotModalBody monta os campos do modal de captura do Context Snapshot (RF-DEV-02).
func (m *Module) renderSnapshotModalBody(contentW int) string {
	if contentW < 12 {
		contentW = 12
	}
	lines := []string{
		m.renderFormLine("Projeto", m.snapField == 0, &m.snapDir, "~/code/projeto", contentW),
		m.renderFormLine("Branch", m.snapField == 1, &m.snapBranch, "main", contentW),
		m.renderFormLine("Arquivo", m.snapField == 2, &m.snapFile, "internal/app.go", contentW),
		m.renderFormLine("Linha", m.snapField == 3, &m.snapLine, "84", contentW),
		m.renderFormLine("Proximo", m.snapField == 4, &m.snapNextStep, "Proximo passo logico...", contentW),
		"",
		m.styles.TextMuted.Render(components.Truncate("[Tab] Campo  [Enter/Ctrl+S] Salvar  [Esc] Cancelar", contentW)),
	}
	return strings.Join(lines, "\n")
}
