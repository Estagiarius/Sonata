package teaching

import (
	"strings"
	"unicode"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"tui-workspace/internal/contracts"
	"tui-workspace/internal/ui"
	"tui-workspace/internal/ui/components"
)

// focusPane identifica qual painel principal recebe o foco de teclado na tela (Tab).
type focusPane int

// Painéis navegáveis do módulo de Docência.
const (
	// paneSidebar foca a árvore de hierarquia acadêmica e o cartão do assistente Ollama à esquerda.
	paneSidebar focusPane = iota
	// paneMain foca o painel principal com as sub-abas à direita.
	paneMain
)

// subTab identifica a sub-aba ativa no painel principal da Docência (teclas 1..4).
type subTab int

// Sub-abas disponíveis no módulo de Docência.
const (
	// subTabPlanos exibe e edita planos de aula da turma selecionada (RF-DOC-02).
	subTabPlanos subTab = iota
	// subTabDiario exibe e registra o diário pós-aula da turma (RF-DOC-03).
	subTabDiario
	// subTabNotas exibe a planilha interativa de notas ponderadas e faltas (RF-DOC-04).
	subTabNotas
	// subTabMateriais exibe o repositório de materiais didáticos da disciplina (RF-DOC-05).
	subTabMateriais
)

// modalKind identifica qual modal flutuante está ativo sobre o módulo.
type modalKind int

// Modais suportados pelo fluxo 100% teclado do módulo de Docência (RNF-03).
const (
	// modalNone indica ausência de modal aberto.
	modalNone modalKind = iota
	// modalAddNode cria um novo nó na árvore acadêmica (Instituição, Curso, Disciplina ou Turma, RF-DOC-01).
	modalAddNode
	// modalLessonForm cria ou edita um plano de aula da turma atual (RF-DOC-02).
	modalLessonForm
	// modalGradeCell edita inline a nota ou quantidade de faltas da célula selecionada (RF-DOC-04).
	modalGradeCell
	// modalAddGrade lança um novo aluno ou avaliação na planilha da turma (RF-DOC-04).
	modalAddGrade
	// modalAddMaterial cadastra um novo material didático vinculado à disciplina (RF-DOC-05).
	modalAddMaterial
	// modalAIGenerate coleta o tipo de artefato e o prompt para geração via Ollama (RF-DOC-06).
	modalAIGenerate
	// modalRAGQuery coleta o tópico de consulta para busca RAG híbrida em aulas e materiais (RF-DOC-06).
	modalRAGQuery
	// modalAIResult exibe o texto gerado pelo Ollama, aviso de degradação offline ou resultados RAG (RF-DOC-06, RNF-06).
	modalAIResult
)

// aiDraftKind classifica o tipo de rascunho pedagógico solicitado ao Ollama local (RF-DOC-06).
type aiDraftKind int

// Tipos de rascunho gerados via AIService.Generate.
const (
	// draftLessonPlan gera um rascunho estruturado de plano de aula.
	draftLessonPlan aiDraftKind = iota
	// draftRubric gera critérios e níveis de uma rubrica de correção.
	draftRubric
	// draftQuestions gera questões de avaliação alinhadas ao tema informado.
	draftQuestions
)

// label retorna o rótulo legível em ASCII do tipo de rascunho selecionado.
func (k aiDraftKind) label() string {
	switch k {
	case draftLessonPlan:
		return "Plano de Aula"
	case draftRubric:
		return "Rubrica"
	case draftQuestions:
		return "Questoes"
	default:
		return "Plano de Aula"
	}
}

// next alterna ciclicamente entre Plano de Aula, Rubrica e Questões ao pressionar Tab.
func (k aiDraftKind) next() aiDraftKind {
	return (k + 1) % 3
}

// Definições de tea.Msg assíncronas para TeachingStore, AIService, SearchRegistry e EventBus (RNF-05).

// academicNodesLoadedMsg entrega a lista completa de nós acadêmicos carregada em background (RF-DOC-01).
type academicNodesLoadedMsg struct {
	nodes []contracts.AcademicNode
	err   error
}

// classDataLoadedMsg entrega planos, notas e materiais da turma/disciplina ativa,
// usando seq para descartar respostas obsoletas de seleções anteriores (RNF-05).
type classDataLoadedMsg struct {
	seq       int
	classID   int64
	subjectID int64
	plans     []contracts.LessonPlan
	grades    []contracts.StudentGrade
	materials []contracts.TeachingMaterial
	err       error
}

// nodeCreatedMsg confirma a criação assíncrona de um nó acadêmico no TeachingStore (RF-DOC-01).
type nodeCreatedMsg struct {
	node contracts.AcademicNode
	err  error
}

// planSavedMsg confirma o salvamento de um plano de aula ou registro de diário (RF-DOC-02, RF-DOC-03).
type planSavedMsg struct {
	plan contracts.LessonPlan
	err  error
}

// lessonMarkedCompletedMsg confirma a transição do plano para "Ministrada" após emissão de EvtLessonCompleted (RF-DOC-03).
type lessonMarkedCompletedMsg struct {
	plan contracts.LessonPlan
	err  error
}

// gradeSavedMsg entrega as notas atualizadas da turma após persistência assíncrona (RF-DOC-04).
type gradeSavedMsg struct {
	classID     int64
	grades      []contracts.StudentGrade
	fullRefresh bool
	err         error
}

// lessonResolvedMsg transporta a resolução assíncrona de um evento EvtLessonCompleted
// recebido sem ClassID explícito (RF-CORE-04, RF-DOC-03).
type lessonResolvedMsg struct {
	payload contracts.LessonCompletedPayload
	classID int64
	found   bool
	warning string
}

// materialSavedMsg confirma a criação/indexação de um material didático (RF-DOC-05).
type materialSavedMsg struct {
	material contracts.TeachingMaterial
	err      error
}

// ollamaModelsMsg entrega a disponibilidade do Ollama e os modelos retornados por /api/tags (RF-DOC-06, RNF-06).
type ollamaModelsMsg struct {
	online bool
	models []string
	cycle  bool
	err    error
}

// aiGenerateResultMsg entrega o texto gerado pelo Ollama ou o erro para degradação graciosa (RF-DOC-06, RNF-06).
type aiGenerateResultMsg struct {
	draftKind aiDraftKind
	prompt    string
	model     string
	text      string
	err       error
}

// ragSearchResultMsg entrega o relatório formatado da busca RAG híbrida ou fallback lexical (RF-DOC-06, RNF-06).
type ragSearchResultMsg struct {
	query      string
	mode       string
	online     bool
	resultText string
	matchCount int
	err        error
}

// lineInput implementa um campo de entrada textual de linha única seguro para
// RNF-02, com transliteração automática de acentos (ou preservação UTF-8 em
// caminhos de arquivo) e cursor visual reverso.
type lineInput struct {
	prompt       string
	runes        []rune
	pos          int
	focused      bool
	preserveUTF8 bool
}

// newLineInput cria um lineInput com o prefixo de prompt informado.
func newLineInput(prompt string) lineInput {
	return lineInput{prompt: prompt}
}

// Focus ativa a captura de teclas e a exibição de cursor no campo.
func (li *lineInput) Focus() {
	li.focused = true
}

// Blur remove o foco visual e impede alterações de teclado no campo.
func (li *lineInput) Blur() {
	li.focused = false
}

// Reset limpa o texto digitado e reposiciona o cursor na coluna 0.
func (li *lineInput) Reset() {
	li.runes = nil
	li.pos = 0
}

// Value retorna o texto atual armazenado no lineInput.
func (li *lineInput) Value() string {
	return string(li.runes)
}

// SetValue preenche o campo após normalizar quebras de linha/tabulações e sanitizar para RNF-02 (ou manter UTF-8 em caminhos).
func (li *lineInput) SetValue(s string) {
	flat := strings.ReplaceAll(strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", " "), "\n", " "), "\t", " ")
	flat = strings.ReplaceAll(flat, "\r", " ")
	if li.preserveUTF8 {
		cleaned := make([]rune, 0, len(flat))
		for _, r := range flat {
			if r < 0x20 || r == 0x7f || !unicode.IsPrint(r) {
				continue
			}
			cleaned = append(cleaned, r)
		}
		li.runes = cleaned
		li.pos = len(li.runes)
		return
	}
	clean := sanitizeRNF02(flat)
	li.runes = []rune(clean)
	li.pos = len(li.runes)
}

// Update processa teclas de navegação e edição de linha quando o campo está focado (RNF-03).
func (li *lineInput) Update(msg tea.KeyMsg) {
	if !li.focused {
		return
	}
	switch msg.Type {
	case tea.KeyLeft, tea.KeyCtrlB:
		if li.pos > 0 {
			li.pos--
		}
	case tea.KeyRight, tea.KeyCtrlF:
		if li.pos < len(li.runes) {
			li.pos++
		}
	case tea.KeyHome, tea.KeyCtrlA:
		li.pos = 0
	case tea.KeyEnd, tea.KeyCtrlE:
		li.pos = len(li.runes)
	case tea.KeyBackspace, tea.KeyCtrlH:
		if li.pos > 0 {
			li.runes = append(li.runes[:li.pos-1], li.runes[li.pos:]...)
			li.pos--
		}
	case tea.KeyDelete, tea.KeyCtrlD:
		if li.pos < len(li.runes) {
			li.runes = append(li.runes[:li.pos], li.runes[li.pos+1:]...)
		}
	case tea.KeyCtrlU:
		if li.pos > 0 {
			li.runes = append([]rune{}, li.runes[li.pos:]...)
			li.pos = 0
		}
	case tea.KeyCtrlW:
		if li.pos > 0 {
			i := li.pos
			for i > 0 && unicode.IsSpace(li.runes[i-1]) {
				i--
			}
			for i > 0 && !unicode.IsSpace(li.runes[i-1]) {
				i--
			}
			li.runes = append(li.runes[:i], li.runes[li.pos:]...)
			li.pos = i
		}
	case tea.KeySpace:
		li.insertRunes([]rune{' '})
	case tea.KeyRunes:
		if len(msg.Runes) > 0 {
			li.insertRunes(msg.Runes)
		}
	}
}

// insertRunes filtra caracteres de controle, translitera acentos para ASCII (ou
// preserva UTF-8 imprimível quando preserveUTF8 é true) e insere no cursor.
func (li *lineInput) insertRunes(in []rune) {
	cleaned := make([]rune, 0, len(in))
	for _, r := range in {
		if r == '\n' || r == '\r' || r == '\t' {
			cleaned = append(cleaned, ' ')
			continue
		}
		if r < 0x20 || r == 0x7f {
			continue
		}
		if li.preserveUTF8 {
			if unicode.IsPrint(r) {
				cleaned = append(cleaned, r)
			}
			continue
		}
		if r > 0x7E {
			if ascii, ok := asciiTranslit[r]; ok {
				for _, ar := range ascii {
					cleaned = append(cleaned, ar)
				}
			}
			continue
		}
		cleaned = append(cleaned, r)
	}
	if len(cleaned) == 0 {
		return
	}
	head := make([]rune, li.pos)
	copy(head, li.runes[:li.pos])
	tail := make([]rune, len(li.runes)-li.pos)
	copy(tail, li.runes[li.pos:])
	li.runes = append(append(head, cleaned...), tail...)
	li.pos += len(cleaned)
}

// View renderiza o rótulo, o conteúdo visível dentro de maxWidth e o cursor reverso quando focado (RNF-02).
func (li *lineInput) View(styles *ui.Styles, maxWidth int, placeholder string) string {
	prompt := styles.StateAI.Render(sanitizeRNF02(li.prompt))
	avail := maxWidth - lipgloss.Width(li.prompt)
	if avail < 4 {
		avail = 4
	}
	cursorStyle := lipgloss.NewStyle().Reverse(true)

	if len(li.runes) == 0 {
		ph := components.Truncate(sanitizeRNF02(placeholder), avail-1)
		if !li.focused {
			if ph == "" {
				return prompt + styles.TextMuted.Render("(vazio)")
			}
			return prompt + styles.TextMuted.Render(ph)
		}
		if ph == "" {
			return prompt + cursorStyle.Render(" ")
		}
		return prompt + cursorStyle.Render(" ") + styles.TextMuted.Render(ph)
	}

	start := 0
	if li.pos >= avail {
		start = li.pos - avail + 1
	}
	end := start + avail
	if end > len(li.runes) {
		end = len(li.runes)
	}
	vis := li.runes[start:end]
	cur := li.pos - start

	var b strings.Builder
	b.WriteString(prompt)
	if !li.focused {
		b.WriteString(styles.TextPrimary.Render(sanitizeRNF02(string(vis))))
		return b.String()
	}
	if cur > 0 {
		b.WriteString(styles.TextPrimary.Render(sanitizeRNF02(string(vis[:cur]))))
	}
	if cur < len(vis) {
		b.WriteString(cursorStyle.Render(sanitizeRNF02(string(vis[cur : cur+1]))))
		if cur+1 < len(vis) {
			b.WriteString(styles.TextPrimary.Render(sanitizeRNF02(string(vis[cur+1:]))))
		}
	} else {
		b.WriteString(cursorStyle.Render(" "))
	}
	return b.String()
}

// sanitizeRNF02 garante que toda string renderizada obedeça estritamente a RNF-02:
// ASCII imprimível (0x20..0x7E), '\n', '\t', Box-Drawing (U+2500..U+257F)
// e Block Elements (U+2580..U+259F), evitando quebras em TTY puro.
func sanitizeRNF02(s string) string {
	if s == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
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

// asciiFold normaliza uma string para minúsculas sem acentuação para comparação lexical na busca RAG (RF-DOC-06).
func asciiFold(s string) string {
	return strings.ToLower(sanitizeRNF02(s))
}

// asciiTranslit mapeia acentos latinos, travessões, marcadores e símbolos para ASCII compatível com RNF-02.
var asciiTranslit = map[rune]string{
	'á': "a", 'à': "a", 'â': "a", 'ã': "a", 'ä': "a", 'å': "a",
	'Á': "A", 'À': "A", 'Â': "A", 'Ã': "A", 'Ä': "A", 'Å': "A",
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
	'—': "-", '–': "-", '•': "*", '…': "...",
	'▸': ">", '▼': "v", '▶': ">", '●': "*", '✦': "*",
	'✓': "x", '✕': "x", '✖': "x", 'º': "o", 'ª': "a",
	'“': "\"", '”': "\"", '‘': "'", '’': "'",
}

// clampInt restringe v ao intervalo inclusivo [minVal, maxVal].
func clampInt(v, minVal, maxVal int) int {
	if v < minVal {
		return minVal
	}
	if v > maxVal {
		return maxVal
	}
	return v
}

// maxInt retorna o maior inteiro entre a e b.
func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// minInt retorna o menor inteiro entre a e b.
func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
