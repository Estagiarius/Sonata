package teaching

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"tui-workspace/internal/contracts"
	"tui-workspace/internal/ui/components"
)

// checkOllamaCmd sonda assincronamente a disponibilidade do Ollama local e sua lista inicial de modelos (RF-DOC-06, RNF-05, RNF-06).
func (m *Module) checkOllamaCmd() tea.Cmd {
	return m.fetchOllamaModelsCmd(false)
}

// fetchOllamaModelsCmd consulta IsAvailable e ListModels (/api/tags) com timeout
// de 2s em tea.Cmd assíncrono, degradando graciosamente quando offline ou nil (RF-DOC-06, RNF-05, RNF-06).
func (m *Module) fetchOllamaModelsCmd(cycle bool) tea.Cmd {
	ai := m.ai
	return func() tea.Msg {
		if ai == nil {
			return ollamaModelsMsg{
				online: false,
				cycle:  cycle,
				err:    errors.New("servico Ollama nao configurado (offline)"),
			}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()

		online := ai.IsAvailable(ctx)
		models, err := ai.ListModels(ctx)
		if err != nil {
			return ollamaModelsMsg{
				online: false,
				cycle:  cycle,
				err:    err,
			}
		}
		if len(models) > 0 {
			online = true
		}
		return ollamaModelsMsg{
			online: online,
			models: models,
			cycle:  cycle,
		}
	}
}

// generateWithOllamaCmd dispara assincronamente AIService.Generate (timeout 20s)
// identificando CallerModule == contracts.ModTeaching para gerar rascunhos de plano,
// rubrica ou questões sem travar a interface (RF-DOC-06, RNF-05, RNF-06).
func (m *Module) generateWithOllamaCmd(kind aiDraftKind, prompt, model, classLabel string) tea.Cmd {
	ai := m.ai
	return func() tea.Msg {
		if ai == nil {
			return aiGenerateResultMsg{
				draftKind: kind,
				prompt:    prompt,
				model:     model,
				err:       errors.New("Ollama offline ou nao configurado"),
			}
		}

		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()

		sysPrompt := fmt.Sprintf(
			"Voce e um assistente pedagogico para docencia universitaria (%s). "+
				"Gere um rascunho objetivo em texto puro ASCII sem emojis para: %s.",
			classLabel,
			kind.label(),
		)

		resp, err := ai.Generate(ctx, contracts.AIRequest{
			CallerModule: contracts.ModTeaching,
			Model:        model,
			SystemPrompt: sysPrompt,
			UserPrompt:   prompt,
		})
		return aiGenerateResultMsg{
			draftKind: kind,
			prompt:    prompt,
			model:     model,
			text:      resp,
			err:       err,
		}
	}
}

// ragCandidate representa um plano de aula ou material candidato ranqueado na busca RAG local (RF-DOC-06).
type ragCandidate struct {
	kind       string // "PLANO" | "MATERIAL"
	title      string
	where      string
	when       string
	snippet    string
	searchText string
	lexScore   float64
	semScore   float64
	totalScore float64
}

// runRAGSearchCmd executa em background a busca RAG sobre planos e materiais da
// árvore acadêmica: combina pontuação lexical com similaridade de cosseno via
// AIService.Embed (CallerModule == contracts.ModTeaching) quando o Ollama está online
// e degrada automaticamente para Fallback Lexical quando offline ou nil (RF-DOC-06, RNF-05, RNF-06).
func (m *Module) runRAGSearchCmd(query string) tea.Cmd {
	store := m.teaching
	ai := m.ai

	// Snapshot in-memory state safely before entering background tea.Cmd goroutine.
	nodesSnap := append([]contracts.AcademicNode(nil), m.academicNodes...)
	plansSnap := append([]contracts.LessonPlan(nil), m.plans...)
	matsSnap := append([]contracts.TeachingMaterial(nil), m.materials...)
	activeClassID := m.activeClassID
	activeSubjectID := m.activeSubjectID

	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		if store != nil {
			if fetchedNodes, err := store.ListAcademicNodes(); err == nil && len(fetchedNodes) > 0 {
				nodesSnap = fetchedNodes
			}
		}

		nodeByID := make(map[int64]contracts.AcademicNode, len(nodesSnap))
		for _, n := range nodesSnap {
			nodeByID[n.ID] = n
		}

		resolveWhereClass := func(classID int64) string {
			n, ok := nodeByID[classID]
			if !ok {
				if classID > 0 {
					return fmt.Sprintf("Turma #%d", classID)
				}
				return "Turma local"
			}
			var parts []string
			cur := n
			for i := 0; i < 4; i++ {
				lbl := sanitizeRNF02(cur.Name)
				if strings.EqualFold(cur.Level, "CLASS") && strings.TrimSpace(cur.Semester) != "" {
					lbl = fmt.Sprintf("%s (%s)", lbl, sanitizeRNF02(cur.Semester))
				}
				parts = append([]string{lbl}, parts...)
				if cur.ParentID == nil {
					break
				}
				p, exists := nodeByID[*cur.ParentID]
				if !exists {
					break
				}
				cur = p
			}
			return strings.Join(parts, " / ")
		}

		resolveWhereSubject := func(subjectID int64) string {
			n, ok := nodeByID[subjectID]
			if !ok {
				if subjectID > 0 {
					return fmt.Sprintf("Disciplina #%d", subjectID)
				}
				return "Disciplina local"
			}
			var parts []string
			cur := n
			for i := 0; i < 3; i++ {
				parts = append([]string{sanitizeRNF02(cur.Name)}, parts...)
				if cur.ParentID == nil {
					break
				}
				p, exists := nodeByID[*cur.ParentID]
				if !exists {
					break
				}
				cur = p
			}
			return strings.Join(parts, " / ")
		}

		allPlans := make([]contracts.LessonPlan, 0, len(plansSnap))
		seenPlanKey := make(map[string]bool)
		addPlan := func(p contracts.LessonPlan) {
			key := fmt.Sprintf("%d:%d:%s:%s", p.ID, p.ClassID, p.Date, p.Topic)
			if seenPlanKey[key] {
				return
			}
			seenPlanKey[key] = true
			allPlans = append(allPlans, p)
		}

		allMats := make([]contracts.TeachingMaterial, 0, len(matsSnap))
		seenMatKey := make(map[string]bool)
		addMat := func(mat contracts.TeachingMaterial) {
			key := fmt.Sprintf("%d:%d:%s:%s", mat.ID, mat.SubjectID, mat.Title, mat.FilePath)
			if seenMatKey[key] {
				return
			}
			seenMatKey[key] = true
			allMats = append(allMats, mat)
		}

		if store != nil {
			classIDs := make([]int64, 0)
			subjectIDs := make([]int64, 0)
			seenClass := make(map[int64]bool)
			seenSubj := make(map[int64]bool)
			for _, n := range nodesSnap {
				if strings.EqualFold(n.Level, "CLASS") && !seenClass[n.ID] {
					seenClass[n.ID] = true
					classIDs = append(classIDs, n.ID)
				}
				if strings.EqualFold(n.Level, "SUBJECT") && !seenSubj[n.ID] {
					seenSubj[n.ID] = true
					subjectIDs = append(subjectIDs, n.ID)
				}
			}
			if activeClassID > 0 && !seenClass[activeClassID] {
				classIDs = append(classIDs, activeClassID)
			}
			if activeSubjectID > 0 && !seenSubj[activeSubjectID] {
				subjectIDs = append(subjectIDs, activeSubjectID)
			}
			for _, cid := range classIDs {
				if list, err := store.ListLessonPlans(cid); err == nil {
					for _, p := range list {
						addPlan(p)
					}
				}
			}
			for _, sid := range subjectIDs {
				if list, err := store.ListMaterials(sid); err == nil {
					for _, mat := range list {
						addMat(mat)
					}
				}
			}
		}
		for _, p := range plansSnap {
			addPlan(p)
		}
		for _, mat := range matsSnap {
			addMat(mat)
		}

		var candidates []ragCandidate
		for _, p := range allPlans {
			snippet := firstNonEmpty(p.DeliveredNotes, p.Objectives, p.Methodology, p.StopPoint)
			fullText := strings.Join([]string{
				p.Topic,
				p.Objectives,
				p.Methodology,
				p.Resources,
				p.DeliveredNotes,
				p.StopPoint,
				p.NextPending,
				p.Date,
				p.Status,
			}, " ")
			status := sanitizeRNF02(p.Status)
			if status == "" {
				status = "Planejada"
			}
			when := fmt.Sprintf("%s [%s]", valueOrDash(p.Date), status)
			candidates = append(candidates, ragCandidate{
				kind:       "PLANO",
				title:      sanitizeRNF02(p.Topic),
				where:      resolveWhereClass(p.ClassID),
				when:       when,
				snippet:    sanitizeRNF02(snippet),
				searchText: fullText,
			})
		}

		for _, mat := range allMats {
			tagsStr := strings.Join(mat.Tags, ", ")
			fullText := strings.Join([]string{
				mat.Title,
				mat.FilePath,
				tagsStr,
			}, " ")
			when := "-"
			if !mat.CreatedAt.IsZero() {
				when = mat.CreatedAt.Format("2006-01-02")
			}
			candidates = append(candidates, ragCandidate{
				kind:       "MATERIAL",
				title:      sanitizeRNF02(mat.Title),
				where:      resolveWhereSubject(mat.SubjectID),
				when:       when,
				snippet:    sanitizeRNF02(fmt.Sprintf("%s (tags: %s)", valueOrDash(mat.FilePath), valueOrDash(tagsStr))),
				searchText: fullText,
			})
		}

		tokens := tokenizeQuery(query)
		foldedQuery := asciiFold(strings.TrimSpace(query))

		for i := range candidates {
			candidates[i].lexScore = lexicalMatchScore(foldedQuery, tokens, asciiFold(candidates[i].title), asciiFold(candidates[i].searchText))
		}

		mode := "Fallback Lexical (Ollama offline)"
		online := false

		if ai != nil && ai.IsAvailable(ctx) {
			qVec, embedErr := ai.Embed(ctx, contracts.ModTeaching, query)
			if embedErr == nil && len(qVec) > 0 {
				online = true
				mode = "Hibrido (Ollama Embed + Lexical)"

				// Ordena primeiro por pontuação lexical para aplicar embedding exatamente nos 12 melhores candidatos.
				sort.SliceStable(candidates, func(i, j int) bool {
					if math.Abs(candidates[i].lexScore-candidates[j].lexScore) > 1e-6 {
						return candidates[i].lexScore > candidates[j].lexScore
					}
					if candidates[i].when != candidates[j].when {
						return candidates[i].when > candidates[j].when
					}
					return candidates[i].title < candidates[j].title
				})

				limitEmbed := len(candidates)
				if limitEmbed > 12 {
					limitEmbed = 12
				}
				for i := 0; i < limitEmbed; i++ {
					if ctx.Err() != nil {
						break
					}
					docVec, err := ai.Embed(ctx, contracts.ModTeaching, candidates[i].title+" "+candidates[i].searchText)
					if err != nil || len(docVec) == 0 {
						continue
					}
					sim := cosineSimilarity(qVec, docVec)
					if sim > 0 {
						candidates[i].semScore = sim * 5.0
					}
				}
			}
		}

		var hits []ragCandidate
		for _, c := range candidates {
			c.totalScore = c.lexScore + c.semScore
			if c.lexScore > 0 || c.semScore >= 1.5 {
				hits = append(hits, c)
			}
		}

		sort.SliceStable(hits, func(i, j int) bool {
			if math.Abs(hits[i].totalScore-hits[j].totalScore) > 1e-6 {
				return hits[i].totalScore > hits[j].totalScore
			}
			return hits[i].when > hits[j].when
		})

		var b strings.Builder
		b.WriteString(fmt.Sprintf("Consulta RAG: %q\n", sanitizeRNF02(query)))
		b.WriteString(fmt.Sprintf("Modo: %s\n", mode))
		b.WriteString(fmt.Sprintf("Resultados encontrados: %d\n", len(hits)))
		b.WriteString(strings.Repeat("-", 48) + "\n")

		if len(hits) == 0 {
			b.WriteString("Nenhum plano de aula ou material correspondente encontrado.\n")
			b.WriteString("Dica: tente outro termo ou verifique os planos cadastrados.")
		} else {
			maxShow := minInt(len(hits), 8)
			for i := 0; i < maxShow; i++ {
				h := hits[i]
				b.WriteString(fmt.Sprintf("\n%d. [%s] %s\n", i+1, h.kind, h.title))
				b.WriteString(fmt.Sprintf("   Onde:   %s\n", h.where))
				b.WriteString(fmt.Sprintf("   Quando: %s\n", h.when))
				if strings.TrimSpace(h.snippet) != "" && h.snippet != "-" {
					b.WriteString(fmt.Sprintf("   Detalhe: %s\n", h.snippet))
				}
			}
		}

		return ragSearchResultMsg{
			query:      query,
			mode:       mode,
			online:     online,
			resultText: b.String(),
			matchCount: len(hits),
		}
	}
}

// tokenizeQuery extrai tokens únicos sem acentuação e pontuação para busca lexical RAG (RF-DOC-06).
func tokenizeQuery(q string) []string {
	fields := strings.Fields(asciiFold(q))
	out := make([]string, 0, len(fields))
	seen := make(map[string]bool, len(fields))
	for _, f := range fields {
		f = strings.Trim(f, ",.;:!?()[]{}\"'")
		if len(f) < 2 || seen[f] {
			continue
		}
		seen[f] = true
		out = append(out, f)
	}
	return out
}

// lexicalMatchScore pontua correspondências exatas e por tokens no título e corpo
// para ranqueamento híbrido ou fallback quando o Ollama está offline (RF-DOC-06, RNF-06).
func lexicalMatchScore(foldedQuery string, tokens []string, foldedTitle, foldedText string) float64 {
	var score float64
	if foldedQuery != "" {
		if strings.Contains(foldedTitle, foldedQuery) {
			score += 6.0
		} else if strings.Contains(foldedText, foldedQuery) {
			score += 3.0
		}
	}
	for _, tok := range tokens {
		if strings.Contains(foldedTitle, tok) {
			score += 2.5
		} else if strings.Contains(foldedText, tok) {
			score += 1.0
		}
	}
	return score
}

// cosineSimilarity calcula a similaridade do cosseno entre dois vetores de embedding (RF-DOC-06).
func cosineSimilarity(a, b []float32) float64 {
	n := len(a)
	if len(b) < n {
		n = len(b)
	}
	if n == 0 {
		return 0
	}
	var dot, normA, normB float64
	for i := 0; i < n; i++ {
		va := float64(a[i])
		vb := float64(b[i])
		dot += va * vb
		normA += va * va
		normB += vb * vb
	}
	if normA <= 0 || normB <= 0 {
		return 0
	}
	return dot / (math.Sqrt(normA) * math.Sqrt(normB))
}

// firstNonEmpty devolve o primeiro argumento não vazio após aparar espaços em branco.
func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// openAIGenerateModal abre o modal de geração de rascunhos pedagógicos via Ollama (tecla g, RF-DOC-06).
func (m *Module) openAIGenerateModal() {
	m.modal = modalAIGenerate
	m.aiPromptInput.Reset()
	m.aiPromptInput.Focus()
}

// handleAIGenerateModalKey alterna tipo de rascunho (Tab) e dispara generateWithOllamaCmd (Enter, RF-DOC-06).
func (m *Module) handleAIGenerateModalKey(msg tea.KeyMsg) tea.Cmd {
	switch msg.Type {
	case tea.KeyEsc:
		m.closeModal()
		return nil
	case tea.KeyTab:
		m.aiDraftKind = m.aiDraftKind.next()
		return nil
	case tea.KeyEnter:
		prompt := strings.TrimSpace(m.aiPromptInput.Value())
		if prompt == "" {
			m.statusMsg = "Informe o tema/prompt para gerar com Ollama."
			return nil
		}
		m.closeModal()
		m.aiBusy = true
		m.lastAIPrompt = prompt
		m.lastAIDraftKind = m.aiDraftKind
		m.statusMsg = "Consultando Ollama..."
		return m.generateWithOllamaCmd(m.aiDraftKind, prompt, m.currentModel, m.selectedClassLabel())
	}
	m.aiPromptInput.Update(msg)
	return nil
}

// renderAIGenerateModalBody renderiza o tipo de artefato, modelo selecionado e campo de prompt (RNF-02).
func (m *Module) renderAIGenerateModalBody(contentWidth int) string {
	model := m.currentModel
	if strings.TrimSpace(model) == "" {
		model = "(padrao/offline)"
	}
	lines := []string{
		m.styles.StateAI.Render(components.Truncate(fmt.Sprintf("Tipo: [%s]   Modelo: %s", m.aiDraftKind.label(), sanitizeRNF02(model)), contentWidth)),
		m.styles.TextSecondary.Render(components.Truncate("Turma: "+m.selectedClassLabel(), contentWidth)),
		"",
		m.aiPromptInput.View(m.styles, contentWidth, "Tema/instrucao (ex: Arvores Binarias)..."),
		"",
		m.styles.TextMuted.Render(components.Truncate("[Tab] Trocar Tipo (Plano/Rubrica/Questoes)  [Enter] Gerar  [Esc] Cancelar", contentWidth)),
	}
	return strings.Join(lines, "\n")
}

// openRAGQueryModal abre o modal de consulta RAG sobre planos e materiais anteriores (tecla r, RF-DOC-06).
func (m *Module) openRAGQueryModal() {
	m.modal = modalRAGQuery
	m.ragQueryInput.Reset()
	m.ragQueryInput.Focus()
}

// handleRAGQueryModalKey valida a consulta e dispara runRAGSearchCmd em background (RF-DOC-06, RNF-05).
func (m *Module) handleRAGQueryModalKey(msg tea.KeyMsg) tea.Cmd {
	switch msg.Type {
	case tea.KeyEsc:
		m.closeModal()
		return nil
	case tea.KeyEnter:
		q := strings.TrimSpace(m.ragQueryInput.Value())
		if q == "" {
			m.statusMsg = "Informe o topico para busca RAG."
			return nil
		}
		m.closeModal()
		m.aiBusy = true
		m.statusMsg = "Executando busca RAG local..."
		return m.runRAGSearchCmd(q)
	}
	m.ragQueryInput.Update(msg)
	return nil
}

// renderRAGQueryModalBody renderiza o modo RAG ativo (híbrido ou fallback lexical) e o campo de busca (RNF-02, RNF-06).
func (m *Module) renderRAGQueryModalBody(contentWidth int) string {
	modeHint := "Ollama Embed + Lexical"
	if !m.ollamaOnline {
		modeHint = "Fallback Lexical (Ollama offline)"
	}
	lines := []string{
		m.styles.StateAI.Render(components.Truncate("Busca RAG em Planos & Materiais ("+modeHint+")", contentWidth)),
		"",
		m.ragQueryInput.View(m.styles, contentWidth, "Topico buscado (ex: Fila Circular)..."),
		"",
		m.styles.TextMuted.Render(components.Truncate("[Enter] Buscar  [Esc] Cancelar", contentWidth)),
	}
	return strings.Join(lines, "\n")
}

// handleAIResultModalKey permite rolar o resultado gerado/RAG, fechar ou converter
// um rascunho de plano gerado em novo plano de aula com a tecla 'a' (RF-DOC-02, RF-DOC-06).
func (m *Module) handleAIResultModalKey(msg tea.KeyMsg) tea.Cmd {
	switch msg.String() {
	case "esc", "enter", "q":
		m.closeModal()
	case "j", "down":
		m.aiResultScroll++
	case "k", "up":
		if m.aiResultScroll > 0 {
			m.aiResultScroll--
		}
	case "a":
		if m.aiResultCanCreatePlan && strings.TrimSpace(m.aiResultBody) != "" {
			topic := sanitizeRNF02(m.lastAIPrompt)
			body := sanitizeRNF02(m.aiResultBody)
			m.closeModal()
			m.openLessonFormModal(&contracts.LessonPlan{
				ClassID:     m.activeClassID,
				Date:        time.Now().Format("2006-01-02"),
				Topic:       topic,
				Objectives:  body,
				Methodology: "Gerado com Ollama",
				Status:      "Planejada",
			})
		}
	}
	return nil
}

// renderAIResultModalBody aplica quebra de linha para contentWidth e pagina o conteúdo no modal de resultado (RNF-02).
func (m *Module) renderAIResultModalBody(contentWidth, maxLines int) string {
	raw := sanitizeRNF02(m.aiResultBody)
	lines := wrapTextLines(raw, contentWidth)
	if len(lines) == 0 {
		lines = []string{"(sem conteudo)"}
	}

	viewRows := maxInt(4, maxLines-2)
	if m.aiResultScroll >= len(lines) {
		m.aiResultScroll = maxInt(0, len(lines)-1)
	}
	end := minInt(len(lines), m.aiResultScroll+viewRows)
	visible := append([]string(nil), lines[m.aiResultScroll:end]...)

	footer := "[j/k] Rolar  [Esc/Enter] Fechar"
	if m.aiResultCanCreatePlan {
		footer = "[a] Usar como Plano  [j/k] Rolar  [Esc] Fechar"
	}
	visible = append(visible, "", m.styles.TextMuted.Render(components.Truncate(footer, contentWidth)))
	return strings.Join(visible, "\n")
}

// wrapTextLines quebra text em linhas de no máximo maxW colunas (por runa) preservando palavras quando possível.
func wrapTextLines(text string, maxW int) []string {
	if maxW <= 1 {
		maxW = 20
	}
	text = strings.ReplaceAll(text, "\r\n", "\n")
	rawLines := strings.Split(text, "\n")
	var out []string
	for _, line := range rawLines {
		if len([]rune(line)) <= maxW {
			out = append(out, line)
			continue
		}
		words := strings.Fields(line)
		if len(words) == 0 {
			out = append(out, "")
			continue
		}
		cur := ""
		curLen := 0
		for _, w := range words {
			rw := []rune(w)
			for len(rw) > maxW {
				if cur != "" {
					out = append(out, cur)
					cur = ""
					curLen = 0
				}
				out = append(out, string(rw[:maxW]))
				rw = rw[maxW:]
			}
			wStr := string(rw)
			wLen := len(rw)
			if cur == "" {
				cur = wStr
				curLen = wLen
			} else if curLen+1+wLen <= maxW {
				cur += " " + wStr
				curLen += 1 + wLen
			} else {
				out = append(out, cur)
				cur = wStr
				curLen = wLen
			}
		}
		if cur != "" {
			out = append(out, cur)
		}
	}
	return out
}
