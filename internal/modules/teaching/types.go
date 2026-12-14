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

type focusPane int

const (
	paneSidebar focusPane = iota
	paneMain
)

type subTab int

const (
	subTabPlanos subTab = iota
	subTabDiario
	subTabNotas
	subTabMateriais
)

type modalKind int

const (
	modalNone modalKind = iota
	modalAddNode
	modalLessonForm
	modalGradeCell
	modalAddGrade
	modalAddMaterial
	modalAIGenerate
	modalRAGQuery
	modalAIResult
)

type aiDraftKind int

const (
	draftLessonPlan aiDraftKind = iota
	draftRubric
	draftQuestions
)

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

func (k aiDraftKind) next() aiDraftKind {
	return (k + 1) % 3
}

// Async tea.Msg definitions for TeachingStore, AIService, SearchRegistry, and EventBus.

type academicNodesLoadedMsg struct {
	nodes []contracts.AcademicNode
	err   error
}

type classDataLoadedMsg struct {
	seq       int
	classID   int64
	subjectID int64
	plans     []contracts.LessonPlan
	grades    []contracts.StudentGrade
	materials []contracts.TeachingMaterial
	err       error
}

type nodeCreatedMsg struct {
	node contracts.AcademicNode
	err  error
}

type planSavedMsg struct {
	plan contracts.LessonPlan
	err  error
}

type lessonMarkedCompletedMsg struct {
	plan contracts.LessonPlan
	err  error
}

type gradeSavedMsg struct {
	classID int64
	grades  []contracts.StudentGrade
	err     error
}

type materialSavedMsg struct {
	material contracts.TeachingMaterial
	err      error
}

type ollamaModelsMsg struct {
	online bool
	models []string
	cycle  bool
	err    error
}

type aiGenerateResultMsg struct {
	draftKind aiDraftKind
	prompt    string
	model     string
	text      string
	err       error
}

type ragSearchResultMsg struct {
	query      string
	mode       string
	online     bool
	resultText string
	matchCount int
	err        error
}

// lineInput is an ASCII-safe single-line text input with cursor editing.
type lineInput struct {
	prompt  string
	runes   []rune
	pos     int
	focused bool
}

func newLineInput(prompt string) lineInput {
	return lineInput{prompt: prompt}
}

func (li *lineInput) Focus() {
	li.focused = true
}

func (li *lineInput) Blur() {
	li.focused = false
}

func (li *lineInput) Reset() {
	li.runes = nil
	li.pos = 0
}

func (li *lineInput) Value() string {
	return string(li.runes)
}

func (li *lineInput) SetValue(s string) {
	clean := sanitizeRNF02(strings.ReplaceAll(strings.ReplaceAll(s, "\n", " "), "\t", " "))
	li.runes = []rune(clean)
	li.pos = len(li.runes)
}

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

// sanitizeRNF02 ensures every rendered string strictly satisfies RNF-02:
// printable ASCII (0x20..0x7E), '\n', '\t', Box-Drawing (U+2500..U+257F),
// and Block Elements (U+2580..U+259F).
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

func asciiFold(s string) string {
	return strings.ToLower(sanitizeRNF02(s))
}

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

func clampInt(v, minVal, maxVal int) int {
	if v < minVal {
		return minVal
	}
	if v > maxVal {
		return maxVal
	}
	return v
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
