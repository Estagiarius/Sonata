package coding

import (
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"tui-workspace/internal/contracts"
	"tui-workspace/internal/ui/components"
)

// manualsTabMode alterna entre manuais/cheat sheets e o cofre de snippets.
type manualsTabMode int

// Modos da sub-aba [2] Manuais/TLDR alternáveis com Tab (RF-DEV-03, RF-DEV-04).
const (
	// manualsModeSheets exibe cheat sheets embutidos e resultados de man/tldr (RF-DEV-03).
	manualsModeSheets manualsTabMode = iota
	// manualsModeSnippets exibe o cofre pesquisável de snippets salvos na CodingStore (RF-DEV-04).
	manualsModeSnippets
)

// manualEntry unifica um cheat sheet embutido ou saída de man/tldr para listagem
// e renderização no leitor ZenView com realce de sintaxe (RF-DEV-03, RF-DEV-04).
type manualEntry struct {
	ID       string
	Badge    string
	Title    string
	Language string
	RawText  string
	Summary  string
}

// filterCheatSheets filtra embeddedCheatSheets em memória exigindo que todos os
// termos de query apareçam em categoria, título, resumo, tags ou corpo (RF-DEV-03).
func (m *Module) filterCheatSheets(query string) []cheatSheet {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		out := make([]cheatSheet, len(embeddedCheatSheets))
		copy(out, embeddedCheatSheets)
		return out
	}

	terms := strings.Fields(q)
	var out []cheatSheet
	for _, cs := range embeddedCheatSheets {
		haystack := strings.ToLower(cs.Category + " " + cs.Title + " " + cs.Summary + " " + strings.Join(cs.Tags, " ") + " " + cs.Body)
		matched := true
		for _, term := range terms {
			if !strings.Contains(haystack, term) {
				matched = false
				break
			}
		}
		if matched {
			out = append(out, cs)
		}
	}
	return out
}

// manualEntries consolida os cheat sheets filtrados e eventual resultado
// assíncrono de tldr/man (ou aviso de degradação graciosa) para exibição (RF-DEV-03, RNF-06).
func (m *Module) manualEntries() []manualEntry {
	q := strings.TrimSpace(m.manualFilterInput.Value())
	sheets := m.filterCheatSheets(q)
	entries := make([]manualEntry, 0, len(sheets)+1)

	for _, cs := range sheets {
		entries = append(entries, manualEntry{
			ID:       cs.ID,
			Badge:    "[" + strings.ToUpper(cs.Category) + "]",
			Title:    cs.Title,
			Language: cs.Language,
			RawText:  cs.Body,
			Summary:  cs.Summary,
		})
	}

	if m.systemManualResult.query != "" {
		res := m.systemManualResult
		switch {
		case res.tldrText != "" && res.manText != "":
			entries = append([]manualEntry{{
				ID:       "sys:" + res.query,
				Badge:    "[TLDR+MAN]",
				Title:    "Sistema: " + sanitizeRNF02(res.query),
				Language: "bash",
				RawText:  "# TLDR: " + sanitizeRNF02(res.query) + "\n\n" + res.tldrText + "\n\n# MAN: " + sanitizeRNF02(res.query) + "\n\n" + res.manText,
				Summary:  "Saida offline de tldr + man",
			}}, entries...)
		case res.tldrText != "":
			entries = append([]manualEntry{{
				ID:       "sys:" + res.query,
				Badge:    "[TLDR]",
				Title:    "tldr: " + sanitizeRNF02(res.query),
				Language: "bash",
				RawText:  "# TLDR: " + sanitizeRNF02(res.query) + "\n\n" + res.tldrText,
				Summary:  "Pagina tldr local",
			}}, entries...)
		case res.manText != "":
			entries = append([]manualEntry{{
				ID:       "sys:" + res.query,
				Badge:    "[MAN]",
				Title:    "man: " + sanitizeRNF02(res.query),
				Language: "",
				RawText:  "# MAN: " + sanitizeRNF02(res.query) + "\n\n" + res.manText,
				Summary:  "Pagina man do sistema",
			}}, entries...)
		case res.errMsg != "":
			entries = append(entries, manualEntry{
				ID:      "sys-err:" + res.query,
				Badge:   "[!]",
				Title:   "Consulta sistema: " + sanitizeRNF02(res.query),
				RawText: "# Consulta man / tldr\n\n" + sanitizeRNF02(res.errMsg) + "\n\nDica: use os cheat sheets embutidos ou crie um snippet com [a].",
				Summary: sanitizeRNF02(res.errMsg),
			})
		}
	}

	return entries
}

// filteredSnippets filtra em memória os snippets carregados pelos termos de busca (RF-DEV-04).
func (m *Module) filteredSnippets() []contracts.CodeSnippet {
	q := strings.ToLower(strings.TrimSpace(m.manualFilterInput.Value()))
	if q == "" {
		return m.snippets
	}
	terms := strings.Fields(q)
	var out []contracts.CodeSnippet
	for _, s := range m.snippets {
		hay := strings.ToLower(s.Title + " " + s.Language + " " + strings.Join(s.Tags, " ") + " " + s.Summary + " " + s.Code)
		matched := true
		for _, t := range terms {
			if !strings.Contains(hay, t) {
				matched = false
				break
			}
		}
		if matched {
			out = append(out, s)
		}
	}
	return out
}

// applyManualFilter ajusta os cursores da lista ativa e reinicia a rolagem do ZenView.
func (m *Module) applyManualFilter() {
	if m.manualTabMode == manualsModeSheets {
		entries := m.manualEntries()
		if len(entries) == 0 {
			m.manualIdx = 0
		} else if m.manualIdx >= len(entries) {
			m.manualIdx = len(entries) - 1
		}
	} else {
		snips := m.filteredSnippets()
		if len(snips) == 0 {
			m.snippetIdx = 0
		} else if m.snippetIdx >= len(snips) {
			m.snippetIdx = len(snips) - 1
		}
	}
	m.zenScroll = 0
}

// updateManualsKey trata atalhos da sub-aba Manuais/Snippets: alternância Tab,
// filtro (/), navegação j/k, rolagem J/K no ZenView, leitura expandida (z),
// consulta tldr/man (Enter), criação de snippet (a) e cópia (y) (RF-DEV-03, RF-DEV-04, RNF-03).
func (m *Module) updateManualsKey(msg tea.KeyMsg) tea.Cmd {
	if m.manualFilterActive {
		return m.updateManualFilterKey(msg)
	}

	switch msg.String() {
	case "tab":
		if m.manualTabMode == manualsModeSheets {
			m.manualTabMode = manualsModeSnippets
			m.zenScroll = 0
			return loadSnippetsCmd(m.coding, m.search, m.manualFilterInput.Value())
		}
		m.manualTabMode = manualsModeSheets
		m.zenScroll = 0
		return nil

	case "/":
		m.manualFilterActive = true
		m.manualFilterInput.Focus()
		return nil

	case "j", "down":
		if m.manualTabMode == manualsModeSheets {
			entries := m.manualEntries()
			if len(entries) > 0 && m.manualIdx < len(entries)-1 {
				m.manualIdx++
				m.zenScroll = 0
			}
		} else {
			snips := m.filteredSnippets()
			if len(snips) > 0 && m.snippetIdx < len(snips)-1 {
				m.snippetIdx++
				m.zenScroll = 0
			}
		}
		return nil

	case "k", "up":
		if m.manualTabMode == manualsModeSheets {
			if m.manualIdx > 0 {
				m.manualIdx--
				m.zenScroll = 0
			}
		} else {
			if m.snippetIdx > 0 {
				m.snippetIdx--
				m.zenScroll = 0
			}
		}
		return nil

	case "J", "pgdown", "ctrl+d":
		m.zenScroll += 5
		return nil

	case "K", "pgup", "ctrl+u":
		m.zenScroll -= 5
		if m.zenScroll < 0 {
			m.zenScroll = 0
		}
		return nil

	case "z":
		m.zenFullWidth = !m.zenFullWidth
		return nil

	case "enter":
		if m.manualTabMode == manualsModeSheets {
			q := strings.TrimSpace(m.manualFilterInput.Value())
			if q == "" {
				entries := m.manualEntries()
				if len(entries) > 0 {
					idx := clampInt(m.manualIdx, 0, len(entries)-1)
					// Deriva o tópico padrão pelo ID do cheat sheet selecionado (ex.: git, bash, sqlite3, go, python3).
					q = defaultTopicForEntry(entries[idx])
				}
			}
			if q != "" {
				m.systemManualLoading = true
				m.setStatus(fmt.Sprintf("Consultando tldr/man para %q...", sanitizeRNF02(q)), false)
				return lookupSystemManualCmd(q, lookupTargetManuals)
			}
		}
		return nil

	case "a":
		m.openNewSnippetModal()
		return nil

	case "y":
		var payload string
		if m.manualTabMode == manualsModeSnippets {
			snips := m.filteredSnippets()
			if len(snips) == 0 {
				m.setStatus("[!] Nenhum snippet selecionado para copiar", true)
				return nil
			}
			idx := clampInt(m.snippetIdx, 0, len(snips)-1)
			payload = snips[idx].Code
		} else {
			entries := m.manualEntries()
			if len(entries) == 0 {
				m.setStatus("[!] Nenhum manual selecionado para copiar", true)
				return nil
			}
			idx := clampInt(m.manualIdx, 0, len(entries)-1)
			payload = entries[idx].RawText
		}
		return copyClipboardCmd(payload, m.clipboardOut)

	case "esc":
		if m.manualFilterInput.Value() != "" {
			m.manualFilterInput.Reset()
			m.applyManualFilter()
			if m.manualTabMode == manualsModeSnippets {
				return loadSnippetsCmd(m.coding, m.search, "")
			}
		}
		return nil
	}
	return nil
}

// defaultTopicForEntry mapeia um manualEntry embutido para o comando correspondente
// ao disparar uma consulta direta a `tldr`/`man` sem filtro digitado (RF-DEV-03).
func defaultTopicForEntry(e manualEntry) string {
	switch e.ID {
	case "cs:git-workflow":
		return "git"
	case "cs:linux-bash":
		return "bash"
	case "cs:sql-sqlite":
		return "sqlite3"
	case "cs:go-patterns":
		return "go"
	case "cs:python-core":
		return "python3"
	default:
		title := strings.TrimSpace(e.Title)
		if strings.HasPrefix(title, "[") {
			if closeIdx := strings.Index(title, "]"); closeIdx >= 0 {
				title = strings.TrimSpace(title[closeIdx+1:])
			}
		}
		for _, pfx := range []string{"Cheat:", "Manual:", "Docs:", "Guia:"} {
			if len(title) >= len(pfx) && strings.EqualFold(title[:len(pfx)], pfx) {
				title = strings.TrimSpace(title[len(pfx):])
			}
		}
		for _, tok := range strings.Fields(title) {
			tok = strings.Trim(tok, ":;,()[]{}\"'")
			if topic := sanitizeManualTopic(tok); topic != "" {
				return topic
			}
		}
		return ""
	}
}

// updateManualFilterKey processa entrada incremental no campo de filtro de Manuais/Snippets
// disparando consulta ao sistema (tldr/man) ou recarga de snippets ao pressionar Enter (RF-DEV-03, RF-DEV-04).
func (m *Module) updateManualFilterKey(msg tea.KeyMsg) tea.Cmd {
	switch msg.Type {
	case tea.KeyEsc:
		m.manualFilterActive = false
		m.manualFilterInput.Blur()
		return nil

	case tea.KeyEnter:
		m.manualFilterActive = false
		m.manualFilterInput.Blur()
		q := strings.TrimSpace(m.manualFilterInput.Value())
		if m.manualTabMode == manualsModeSheets && q != "" {
			m.systemManualLoading = true
			m.setStatus(fmt.Sprintf("Consultando tldr/man para %q...", sanitizeRNF02(q)), false)
			return lookupSystemManualCmd(q, lookupTargetManuals)
		}
		if m.manualTabMode == manualsModeSnippets {
			return loadSnippetsCmd(m.coding, m.search, q)
		}
		return nil

	case tea.KeyTab:
		m.manualFilterActive = false
		m.manualFilterInput.Blur()
		if m.manualTabMode == manualsModeSheets {
			m.manualTabMode = manualsModeSnippets
		} else {
			m.manualTabMode = manualsModeSheets
		}
		m.applyManualFilter()
		if m.manualTabMode == manualsModeSnippets {
			return loadSnippetsCmd(m.coding, m.search, m.manualFilterInput.Value())
		}
		return nil
	}

	prev := m.manualFilterInput.Value()
	m.manualFilterInput.Update(msg)
	curr := m.manualFilterInput.Value()
	if curr != prev {
		m.applyManualFilter()
		if m.manualTabMode == manualsModeSnippets {
			return loadSnippetsCmd(m.coding, m.search, curr)
		}
	}
	return nil
}

// openNewSnippetModal reinicia os campos e abre o modal de criação de snippet (RF-DEV-04).
func (m *Module) openNewSnippetModal() {
	m.modal = modalNewSnippet
	m.snippetField = 0
	m.snipTitle.Reset()
	m.snipLang.SetValue("go")
	m.snipTags.Reset()
	m.snipSummary.Reset()
	m.snipCode = ""
	m.focusSnippetField(0)
}

// focusSnippetField alterna o foco textual entre os campos do formulário de snippet.
func (m *Module) focusSnippetField(idx int) {
	fields := []*textInput{&m.snipTitle, &m.snipLang, &m.snipTags, &m.snipSummary}
	for i, f := range fields {
		if i == idx {
			f.Focus()
		} else {
			f.Blur()
		}
	}
	m.snippetField = idx
}

// updateNewSnippetModalKey trata navegação entre os 6 campos/botão, edição do
// bloco de código multilinha e submissão do novo snippet (RF-DEV-04, RNF-03).
func (m *Module) updateNewSnippetModalKey(msg tea.KeyMsg) tea.Cmd {
	switch msg.Type {
	case tea.KeyEsc:
		m.modal = modalNone
		m.blurAllModalInputs()
		return nil
	case tea.KeyCtrlS:
		return m.submitNewSnippetModal()
	case tea.KeyTab, tea.KeyDown:
		m.focusSnippetField((m.snippetField + 1) % 6)
		return nil
	case tea.KeyShiftTab, tea.KeyUp:
		m.focusSnippetField((m.snippetField + 5) % 6)
		return nil
	case tea.KeyEnter:
		switch m.snippetField {
		case 0, 1, 2, 3:
			m.focusSnippetField(m.snippetField + 1)
			return nil
		case 4:
			m.snipCode += "\n"
			return nil
		case 5:
			return m.submitNewSnippetModal()
		}
	}

	if m.snippetField == 4 {
		switch msg.Type {
		case tea.KeyBackspace, tea.KeyCtrlH:
			runes := []rune(m.snipCode)
			if len(runes) > 0 {
				m.snipCode = string(runes[:len(runes)-1])
			}
		case tea.KeyCtrlU:
			m.snipCode = ""
		case tea.KeySpace:
			m.snipCode += " "
		case tea.KeyRunes:
			for _, r := range msg.Runes {
				if r == '\r' {
					continue
				}
				if r == '\n' || r == '\t' || (r >= 0x20 && r <= 0x7E) {
					m.snipCode += string(r)
				}
			}
		}
		return nil
	}

	if m.snippetField >= 0 && m.snippetField < 4 {
		fields := []*textInput{&m.snipTitle, &m.snipLang, &m.snipTags, &m.snipSummary}
		fields[m.snippetField].Update(msg)
	}
	return nil
}

// submitNewSnippetModal valida título e código do snippet, insere otimisticamente na
// lista local e dispara saveSnippetCmd para persistir e indexar em background (RF-DEV-04, RNF-05).
func (m *Module) submitNewSnippetModal() tea.Cmd {
	title := strings.TrimSpace(sanitizeRNF02(m.snipTitle.Value()))
	if title == "" {
		m.setStatus("[!] Titulo do snippet nao pode ser vazio", true)
		return nil
	}
	code := strings.TrimRight(sanitizeRNF02(m.snipCode), "\n")
	if strings.TrimSpace(code) == "" {
		m.setStatus("[!] Codigo do snippet nao pode ser vazio", true)
		return nil
	}
	lang := strings.TrimSpace(sanitizeRNF02(m.snipLang.Value()))
	if lang == "" {
		lang = "text"
	}

	snip := contracts.CodeSnippet{
		Title:     title,
		Language:  lang,
		Tags:      parseCommaTags(sanitizeRNF02(m.snipTags.Value())),
		Summary:   strings.TrimSpace(sanitizeRNF02(m.snipSummary.Value())),
		Code:      code,
		CreatedAt: time.Now(),
	}

	// Atualização otimista local antes do retorno assíncrono da CodingStore.
	m.tempSeq--
	tempID := m.tempSeq
	localSnip := snip
	localSnip.ID = tempID
	m.snippets = append([]contracts.CodeSnippet{localSnip}, m.snippets...)
	m.manualTabMode = manualsModeSnippets
	m.snippetIdx = 0
	m.zenScroll = 0
	m.modal = modalNone
	m.blurAllModalInputs()
	m.setStatus(fmt.Sprintf("Salvando snippet %q...", title), false)
	return saveSnippetCmd(m.coding, m.search, snip, tempID)
}

// renderNewSnippetModalBody compõe o formulário de cadastro de snippet dentro do modal.
func (m *Module) renderNewSnippetModalBody(contentW int) string {
	if contentW < 16 {
		contentW = 16
	}
	lines := []string{
		m.renderFormLine("Titulo", m.snippetField == 0, &m.snipTitle, "Ex: SQLite WAL", contentW),
		m.renderFormLine("Ling", m.snippetField == 1, &m.snipLang, "go | sql | bash | python", contentW),
		m.renderFormLine("Tags", m.snippetField == 2, &m.snipTags, "sqlite, wal", contentW),
		m.renderFormLine("Resumo", m.snippetField == 3, &m.snipSummary, "Descricao curta...", contentW),
	}

	codePrefix := "  "
	codeLblStyle := m.styles.TextSecondary
	if m.snippetField == 4 {
		codePrefix = "> "
		codeLblStyle = m.styles.CtxDev.Bold(true)
	}
	lines = append(lines, codeLblStyle.Render(codePrefix+"Codigo:"))

	codeLines := strings.Split(sanitizeRNF02(m.snipCode), "\n")
	if len(codeLines) == 0 {
		codeLines = []string{""}
	}
	const maxCodePreview = 3
	start := 0
	if len(codeLines) > maxCodePreview {
		start = len(codeLines) - maxCodePreview
	}
	for i := start; i < start+maxCodePreview; i++ {
		if i < len(codeLines) {
			txt := codeLines[i]
			if m.snippetField == 4 && i == len(codeLines)-1 {
				txt += "_"
			}
			lines = append(lines, "    "+m.styles.TextPrimary.Render(components.Truncate(txt, contentW-4)))
		} else {
			lines = append(lines, "    "+m.styles.TextMuted.Render("..."))
		}
	}

	saveBtn := "[ Salvar Snippet ]"
	if m.snippetField == 5 {
		saveBtn = m.styles.SelectedRow.Render("> [ Salvar Snippet ]")
	} else {
		saveBtn = m.styles.CtxDev.Render(saveBtn)
	}
	lines = append(lines, saveBtn)
	lines = append(lines, m.styles.TextMuted.Render(components.Truncate("[Tab] Campo  [Ctrl+S] Salvar  [Esc] Cancelar", contentW)))
	return strings.Join(lines, "\n")
}

// viewManuals renderiza a barra de sub-modo/filtro, a lista lateral e o leitor
// ZenView de até 78 colunas (ou tela cheia quando zenFullWidth está ativo) (RF-DEV-03, RF-DEV-04, RNF-04).
func (m *Module) viewManuals(width, height int) string {
	if height <= 0 || width <= 0 {
		return ""
	}

	modeBar := m.renderManualsTopBar(width)
	if height == 1 {
		return modeBar
	}

	bodyH := height - 1
	statusLine := ""
	if m.statusMsg != "" && bodyH >= 8 {
		bodyH--
		statusLine = m.renderStatusLine(width)
	}

	readerTitle, readerBody := m.currentManualReaderContent()

	var contentRow string
	if m.zenFullWidth || width < 44 {
		zenContent := components.RenderZen(m.styles, readerBody, width-4, bodyH-2, 78, m.zenScroll)
		contentRow = components.RenderCard(m.styles, readerTitle, zenContent, width, bodyH, true, "ctx_dev")
	} else {
		listW := clampInt(width*32/100, 24, 34)
		readW := width - 1 - listW

		listTitle := "MANUAIS / CHEAT SHEETS"
		if m.manualTabMode == manualsModeSnippets {
			listTitle = fmt.Sprintf("COFRE DE SNIPPETS (%d)", len(m.filteredSnippets()))
		}
		listBody := m.renderManualsListBody(listW-4, bodyH-2)
		leftCard := components.RenderCard(m.styles, listTitle, listBody, listW, bodyH, !m.zenFullWidth, "ctx_dev")

		zenContent := components.RenderZen(m.styles, readerBody, readW-4, bodyH-2, 78, m.zenScroll)
		rightCard := components.RenderCard(m.styles, readerTitle, zenContent, readW, bodyH, false, "")

		contentRow = lipgloss.JoinHorizontal(lipgloss.Top, leftCard, " ", rightCard)
	}

	if statusLine != "" {
		return modeBar + "\n" + contentRow + "\n" + statusLine
	}
	return modeBar + "\n" + contentRow
}

// renderManualsTopBar exibe os seletores Manuais/TLDR vs Snippets e o campo de filtro (RF-DEV-03).
func (m *Module) renderManualsTopBar(width int) string {
	sheetsTag := "[ ] Manuais/TLDR"
	snipsTag := "[ ] Snippets"
	if m.manualTabMode == manualsModeSheets {
		sheetsTag = m.styles.CtxDev.Bold(true).Render("[>] Manuais/TLDR")
		snipsTag = m.styles.TextSecondary.Render("[ ] Snippets")
	} else {
		sheetsTag = m.styles.TextSecondary.Render("[ ] Manuais/TLDR")
		snipsTag = m.styles.CtxDev.Bold(true).Render("[>] Snippets")
	}

	left := sheetsTag + "  " + snipsTag + m.styles.TextMuted.Render("  [Tab]")
	var filterPart string
	if m.manualFilterActive {
		filterPart = "  Filtro: " + m.manualFilterInput.View(m.styles, maxInt(12, width-lipgloss.Width(left)-12), "filtrar...")
	} else {
		fq := strings.TrimSpace(m.manualFilterInput.Value())
		if fq == "" {
			fq = "/ filtrar"
		}
		filterPart = m.styles.TextSecondary.Render("  Filtro: [" + sanitizeRNF02(fq) + "]")
	}

	bar := left + filterPart
	if lipgloss.Width(bar) > width {
		bar = components.Truncate(bar, width)
	}
	return padRightCells(bar, width)
}

// renderManualsListBody desenha a lista rolável de cheat sheets/manuais ou snippets (RF-DEV-03, RF-DEV-04).
func (m *Module) renderManualsListBody(innerW, innerH int) string {
	if innerW < 4 || innerH < 1 {
		return ""
	}

	var lines []string
	if m.manualTabMode == manualsModeSheets {
		entries := m.manualEntries()
		if len(entries) == 0 {
			lines = append(lines,
				m.styles.TextMuted.Render(components.Truncate("Nenhum cheat sheet local.", innerW)),
				m.styles.TextSecondary.Render(components.Truncate("[Enter] Buscar man/tldr", innerW)),
			)
			return strings.Join(lines, "\n")
		}
		idx := clampInt(m.manualIdx, 0, len(entries)-1)
		start := 0
		if idx >= innerH {
			start = idx - innerH + 1
		}
		end := start + innerH
		if end > len(entries) {
			end = len(entries)
		}
		for i := start; i < end; i++ {
			e := entries[i]
			prefix := "  "
			if i == idx {
				prefix = "> "
			}
			lbl := padRightCells(components.Truncate(fmt.Sprintf("%s%s %s", prefix, e.Badge, e.Title), innerW), innerW)
			if i == idx {
				lines = append(lines, m.styles.SelectedRow.Render(lbl))
			} else {
				lines = append(lines, m.styles.TextPrimary.Render(lbl))
			}
		}
		return strings.Join(lines, "\n")
	}

	snips := m.filteredSnippets()
	if len(snips) == 0 {
		lines = append(lines,
			m.styles.TextMuted.Render(components.Truncate("Nenhum snippet encontrado.", innerW)),
			m.styles.TextSecondary.Render(components.Truncate("[a] Criar novo snippet", innerW)),
		)
		return strings.Join(lines, "\n")
	}

	idx := clampInt(m.snippetIdx, 0, len(snips)-1)
	start := 0
	if idx >= innerH {
		start = idx - innerH + 1
	}
	end := start + innerH
	if end > len(snips) {
		end = len(snips)
	}
	for i := start; i < end; i++ {
		s := snips[i]
		prefix := "  "
		if i == idx {
			prefix = "> "
		}
		langBadge := "[" + strings.ToUpper(sanitizeRNF02(s.Language)) + "]"
		if langBadge == "[]" {
			langBadge = "[TXT]"
		}
		lbl := padRightCells(components.Truncate(fmt.Sprintf("%s%s %s", prefix, langBadge, sanitizeRNF02(s.Title)), innerW), innerW)
		if i == idx {
			lines = append(lines, m.styles.SelectedRow.Render(lbl))
		} else {
			lines = append(lines, m.styles.TextPrimary.Render(lbl))
		}
	}
	return strings.Join(lines, "\n")
}

// currentManualReaderContent prepara título e conteúdo com realce de sintaxe
// (highlightCode) para o leitor ZenView de 78 colunas (RF-DEV-03, RF-DEV-04).
func (m *Module) currentManualReaderContent() (string, string) {
	if m.systemManualLoading {
		return "CONSULTANDO SISTEMA (TLDR / MAN)", components.SpinnerFrame(m.spinnerTick) + " Executando consulta assincrona..."
	}

	if m.manualTabMode == manualsModeSheets {
		entries := m.manualEntries()
		if len(entries) == 0 {
			return "ZEN READER (78 COLS)", "Nenhum item encontrado para o filtro.\n\nPressione [Enter] para consultar 'tldr' ou 'man' do sistema, ou [Esc] para limpar."
		}
		idx := clampInt(m.manualIdx, 0, len(entries)-1)
		e := entries[idx]
		highlighted := highlightCode(m.styles, e.Language, e.RawText)
		return "ZEN (78 COLS): " + sanitizeRNF02(e.Title), highlighted
	}

	snips := m.filteredSnippets()
	if len(snips) == 0 {
		return "COFRE DE SNIPPETS (ZEN 78)", "Nenhum snippet salvo.\n\nPressione [a] para adicionar um novo snippet com tags e linguagem."
	}
	idx := clampInt(m.snippetIdx, 0, len(snips)-1)
	s := snips[idx]

	var headerLines []string
	headerLines = append(headerLines, "# "+sanitizeRNF02(s.Title)+" ["+sanitizeRNF02(s.Language)+"]")
	if s.Summary != "" {
		headerLines = append(headerLines, sanitizeRNF02(s.Summary))
	}
	if len(s.Tags) > 0 {
		headerLines = append(headerLines, "Tags: "+sanitizeRNF02(strings.Join(s.Tags, ", ")))
	}
	headerLines = append(headerLines, strings.Repeat("-", 40), "")

	body := strings.Join(headerLines, "\n") + highlightCode(m.styles, s.Language, s.Code)
	return "SNIPPET (ZEN 78): " + sanitizeRNF02(s.Title), body
}
