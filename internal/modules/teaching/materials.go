package teaching

import (
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"tui-workspace/internal/contracts"
	"tui-workspace/internal/ui/components"
)

// saveMaterialCmd persiste um material didático no TeachingStore de forma assíncrona
// e o indexa no SearchRegistry global para reuso entre semestres (RF-DOC-05, RNF-05).
func (m *Module) saveMaterialCmd(mat contracts.TeachingMaterial) tea.Cmd {
	store := m.teaching
	search := m.search
	return func() tea.Msg {
		saved := mat
		if saved.CreatedAt.IsZero() {
			saved.CreatedAt = time.Now()
		}
		if store != nil {
			var err error
			saved, err = store.SaveMaterial(saved)
			if err != nil {
				return materialSavedMsg{err: err}
			}
		} else if saved.ID == 0 {
			saved.ID = time.Now().UnixNano()
		}

		if search != nil {
			snippet := saved.FilePath
			if len(saved.Tags) > 0 {
				snippet = fmt.Sprintf("%s [%s]", saved.FilePath, strings.Join(saved.Tags, ", "))
			}
			_ = search.Upsert(contracts.SearchItem{
				ID:         fmt.Sprintf("teaching:material:%d", saved.ID),
				Module:     contracts.ModTeaching,
				EntityType: "material",
				Title:      saved.Title,
				Snippet:    snippet,
				Tags:       saved.Tags,
			})
		}

		return materialSavedMsg{material: saved}
	}
}

// handleMaterialsKey processa navegação vertical e abertura do modal de cadastro na sub-aba [4] Materiais (RF-DOC-05).
func (m *Module) handleMaterialsKey(msg tea.KeyMsg) tea.Cmd {
	switch msg.String() {
	case "j", "down":
		if len(m.materials) > 0 && m.materialCursor < len(m.materials)-1 {
			m.materialCursor++
		}
	case "k", "up":
		if len(m.materials) > 0 && m.materialCursor > 0 {
			m.materialCursor--
		}
	case "n":
		m.openAddMaterialModal()
	}
	return nil
}

// openAddMaterialModal prepara e abre o modal de catalogação de novo material didático (RF-DOC-05).
func (m *Module) openAddMaterialModal() {
	if m.activeSubjectID <= 0 {
		m.statusMsg = "[!] Selecione Disciplina"
		return
	}
	m.modal = modalAddMaterial
	m.modalField = 0
	m.matTitleInput.Reset()
	m.matPathInput.Reset()
	m.matTagsInput.Reset()
	m.focusAddMaterialField(0)
}

// focusAddMaterialField alterna o foco entre título, caminho e tags no modal de material.
func (m *Module) focusAddMaterialField(idx int) {
	m.modalField = ((idx % 3) + 3) % 3
	inputs := []*lineInput{
		&m.matTitleInput,
		&m.matPathInput,
		&m.matTagsInput,
	}
	for i, in := range inputs {
		if i == m.modalField {
			in.Focus()
		} else {
			in.Blur()
		}
	}
}

// handleAddMaterialModalKey gerencia a entrada por teclado no modal de novo material didático (RNF-03).
func (m *Module) handleAddMaterialModalKey(msg tea.KeyMsg) tea.Cmd {
	switch msg.Type {
	case tea.KeyEsc:
		m.closeModal()
		return nil
	case tea.KeyTab, tea.KeyDown:
		m.focusAddMaterialField(m.modalField + 1)
		return nil
	case tea.KeyShiftTab, tea.KeyUp:
		m.focusAddMaterialField(m.modalField - 1)
		return nil
	case tea.KeyCtrlS, tea.KeyEnter:
		return m.submitAddMaterial()
	}

	switch m.modalField {
	case 0:
		m.matTitleInput.Update(msg)
	case 1:
		m.matPathInput.Update(msg)
	case 2:
		m.matTagsInput.Update(msg)
	}
	return nil
}

// submitAddMaterial valida o título, normaliza tags separadas por vírgula e agenda saveMaterialCmd (RF-DOC-05).
func (m *Module) submitAddMaterial() tea.Cmd {
	title := sanitizeRNF02(strings.TrimSpace(m.matTitleInput.Value()))
	if title == "" {
		m.statusMsg = "Informe o titulo do material."
		return nil
	}
	filePath := strings.TrimSpace(m.matPathInput.Value())
	rawTags := strings.Split(sanitizeRNF02(m.matTagsInput.Value()), ",")
	var tags []string
	for _, t := range rawTags {
		clean := strings.TrimSpace(t)
		if clean != "" {
			tags = append(tags, clean)
		}
	}

	mat := contracts.TeachingMaterial{
		SubjectID: m.activeSubjectID,
		Title:     title,
		FilePath:  filePath,
		Tags:      tags,
		CreatedAt: time.Now(),
	}
	m.closeModal()
	m.statusMsg = "Salvando e indexando material..."
	return m.saveMaterialCmd(mat)
}

// renderAddMaterialModalBody renderiza os campos do modal de cadastro de material didático conforme RNF-02.
func (m *Module) renderAddMaterialModalBody(contentWidth int) string {
	lines := []string{
		m.styles.TextSecondary.Render(components.Truncate("Disciplina: "+m.selectedSubjectLabel(), contentWidth)),
		"",
		m.matTitleInput.View(m.styles, contentWidth, "Titulo do material..."),
		m.matPathInput.View(m.styles, contentWidth, "Caminho (ex: ~/aulas/slides.pdf)..."),
		m.matTagsInput.View(m.styles, contentWidth, "Tags (ex: arvores, slides, lista)..."),
		"",
		m.styles.TextMuted.Render(components.Truncate("[Tab] Campo  [Enter/Ctrl+S] Salvar  [Esc] Cancelar", contentWidth)),
	}
	return strings.Join(lines, "\n")
}

// renderMateriaisView renderiza a sub-aba [4] Materiais com lista paginada da disciplina ativa,
// caminho do arquivo e tags do item selecionado (RF-DOC-05, RNF-02).
func (m *Module) renderMateriaisView(width, height int) string {
	if width <= 0 || height <= 0 {
		return ""
	}
	if len(m.materials) == 0 {
		lines := []string{
			m.styles.TextSecondary.Render(components.Truncate("Disciplina: "+m.selectedSubjectLabel(), width)),
			"",
			m.styles.TextMuted.Render(components.Truncate("Nenhum material indexado para esta disciplina.", width)),
			m.styles.TextPrimary.Render(components.Truncate("[n] Cadastrar material   [r] Busca RAG", width)),
		}
		return strings.Join(lines, "\n")
	}

	if m.materialCursor >= len(m.materials) {
		m.materialCursor = len(m.materials) - 1
	}
	if m.materialCursor < 0 {
		m.materialCursor = 0
	}

	listH := maxInt(3, height-5)
	start := 0
	if m.materialCursor >= listH {
		start = m.materialCursor - listH + 1
	}
	end := minInt(len(m.materials), start+listH)

	lines := []string{
		m.styles.TextSecondary.Render(components.Truncate("Disciplina: "+m.selectedSubjectLabel(), width)),
	}
	for i := start; i < end; i++ {
		mat := m.materials[i]
		prefix := "  "
		if i == m.materialCursor {
			prefix = "> "
		}
		tagsStr := ""
		if len(mat.Tags) > 0 {
			tagsStr = " [" + sanitizeRNF02(strings.Join(mat.Tags, ", ")) + "]"
		}
		rowTxt := components.Truncate(prefix+sanitizeRNF02(mat.Title)+tagsStr, width)
		if i == m.materialCursor {
			lines = append(lines, m.styles.SelectedRow.Render(rowTxt))
		} else {
			lines = append(lines, m.styles.TextPrimary.Render(rowTxt))
		}
	}

	sel := m.materials[m.materialCursor]
	lines = append(lines,
		m.styles.BorderMuted.Render(strings.Repeat("┄", width)),
		m.styles.TextSecondary.Render(components.Truncate("Arquivo: "+valueOrDash(sel.FilePath), width)),
		m.styles.TextMuted.Render(components.Truncate("Tags: "+valueOrDash(strings.Join(sel.Tags, ", "))+"  |  [n] Novo  [r] RAG", width)),
	)
	if len(lines) > height {
		lines = lines[:height]
	}
	return strings.Join(lines, "\n")
}
