package healthpsi

import (
	"strings"
	"unicode"

	tea "github.com/charmbracelet/bubbletea"
)

// secretInput holds a passphrase in a mutable rune slice so it can be
// explicitly zeroed in memory immediately after submission or cancellation.
type secretInput struct {
	runes []rune
}

func (s *secretInput) Len() int {
	return len(s.runes)
}

func (s *secretInput) Masked() string {
	if len(s.runes) == 0 {
		return ""
	}
	return strings.Repeat("*", len(s.runes))
}

func (s *secretInput) BytesAndZero() []byte {
	if len(s.runes) == 0 {
		return nil
	}
	b := []byte(string(s.runes))
	s.ZeroAndClear()
	return b
}

func (s *secretInput) ZeroAndClear() {
	for i := range s.runes {
		s.runes[i] = 0
	}
	s.runes = nil
}

func (s *secretInput) HandleKey(msg tea.KeyMsg) bool {
	switch msg.Type {
	case tea.KeyBackspace, tea.KeyCtrlH:
		if len(s.runes) > 0 {
			last := len(s.runes) - 1
			s.runes[last] = 0
			s.runes = s.runes[:last]
		}
		return true
	case tea.KeyCtrlU:
		s.ZeroAndClear()
		return true
	case tea.KeySpace:
		s.runes = append(s.runes, ' ')
		return true
	case tea.KeyRunes:
		if len(msg.Runes) > 0 && !msg.Alt {
			for _, r := range msg.Runes {
				if r >= 0x20 && r != 0x7f {
					s.runes = append(s.runes, r)
				}
			}
			return true
		}
	}
	return false
}

// lineBuffer is an ASCII/RNF-02 safe single-line input buffer with explicit zeroing.
type lineBuffer struct {
	runes []rune
	pos   int
}

func (lb *lineBuffer) Value() string {
	return string(lb.runes)
}

func (lb *lineBuffer) SetValue(val string) {
	lb.ZeroAndClear()
	if val == "" {
		return
	}
	lb.runes = []rune(val)
	lb.pos = len(lb.runes)
}

func (lb *lineBuffer) ZeroAndClear() {
	for i := range lb.runes {
		lb.runes[i] = 0
	}
	lb.runes = nil
	lb.pos = 0
}

func (lb *lineBuffer) HandleKey(msg tea.KeyMsg) bool {
	switch msg.Type {
	case tea.KeyLeft, tea.KeyCtrlB:
		if lb.pos > 0 {
			lb.pos--
		}
		return true
	case tea.KeyRight, tea.KeyCtrlF:
		if lb.pos < len(lb.runes) {
			lb.pos++
		}
		return true
	case tea.KeyHome, tea.KeyCtrlA:
		lb.pos = 0
		return true
	case tea.KeyEnd, tea.KeyCtrlE:
		lb.pos = len(lb.runes)
		return true
	case tea.KeyBackspace, tea.KeyCtrlH:
		if lb.pos > 0 {
			copy(lb.runes[lb.pos-1:], lb.runes[lb.pos:])
			lb.runes[len(lb.runes)-1] = 0
			lb.runes = lb.runes[:len(lb.runes)-1]
			lb.pos--
		}
		return true
	case tea.KeyDelete, tea.KeyCtrlD:
		if lb.pos < len(lb.runes) {
			copy(lb.runes[lb.pos:], lb.runes[lb.pos+1:])
			lb.runes[len(lb.runes)-1] = 0
			lb.runes = lb.runes[:len(lb.runes)-1]
		}
		return true
	case tea.KeyCtrlU:
		lb.ZeroAndClear()
		return true
	case tea.KeyCtrlW:
		if lb.pos > 0 {
			i := lb.pos
			for i > 0 && unicode.IsSpace(lb.runes[i-1]) {
				i--
			}
			for i > 0 && !unicode.IsSpace(lb.runes[i-1]) {
				i--
			}
			deleted := lb.pos - i
			copy(lb.runes[i:], lb.runes[lb.pos:])
			for k := len(lb.runes) - deleted; k < len(lb.runes); k++ {
				lb.runes[k] = 0
			}
			lb.runes = lb.runes[:len(lb.runes)-deleted]
			lb.pos = i
		}
		return true
	case tea.KeySpace:
		lb.insert([]rune{' '})
		return true
	case tea.KeyRunes:
		if len(msg.Runes) > 0 && !msg.Alt {
			lb.insert(msg.Runes)
			return true
		}
	}
	return false
}

func (lb *lineBuffer) insert(in []rune) {
	cleaned := make([]rune, 0, len(in))
	for _, r := range in {
		if r == '\n' || r == '\r' || r == '\t' {
			cleaned = append(cleaned, ' ')
			continue
		}
		if r < 0x20 || r == 0x7f {
			continue
		}
		cleaned = append(cleaned, r)
	}
	if len(cleaned) == 0 {
		return
	}
	next := make([]rune, len(lb.runes)+len(cleaned))
	copy(next, lb.runes[:lb.pos])
	copy(next[lb.pos:], cleaned)
	copy(next[lb.pos+len(cleaned):], lb.runes[lb.pos:])
	for i := range lb.runes {
		lb.runes[i] = 0
	}
	lb.runes = next
	lb.pos += len(cleaned)
}

func (lb *lineBuffer) RenderWithCursor(maxWidth int, focused bool, placeholder string) string {
	if maxWidth < 1 {
		return ""
	}
	if len(lb.runes) == 0 {
		if focused {
			if maxWidth == 1 {
				return "_"
			}
			ph := sanitizeRNF02(placeholder)
			if len(ph) > maxWidth-2 {
				ph = ph[:maxWidth-2]
			}
			if ph == "" {
				return "_"
			}
			return "_ " + ph
		}
		ph := sanitizeRNF02(placeholder)
		if len(ph) > maxWidth {
			ph = ph[:maxWidth]
		}
		return ph
	}

	raw := sanitizeRNF02(string(lb.runes))
	runes := []rune(raw)
	pos := lb.pos
	if pos < 0 {
		pos = 0
	}
	if pos > len(runes) {
		pos = len(runes)
	}

	if !focused {
		if len(runes) > maxWidth {
			if maxWidth > 3 {
				return string(runes[:maxWidth-3]) + "..."
			}
			return string(runes[:maxWidth])
		}
		return string(runes)
	}

	// Render with visible '_' cursor at insertion point (or brackets around char).
	withCursor := make([]rune, 0, len(runes)+1)
	withCursor = append(withCursor, runes[:pos]...)
	withCursor = append(withCursor, '_')
	withCursor = append(withCursor, runes[pos:]...)

	start := 0
	if pos >= maxWidth {
		start = pos - maxWidth + 1
	}
	end := start + maxWidth
	if end > len(withCursor) {
		end = len(withCursor)
	}
	return string(withCursor[start:end])
}

// markdownEditor holds multi-line clinical evolution text in a mutable buffer
// so it can be explicitly zeroed on lock, save, or cancel.
type markdownEditor struct {
	runes []rune
	pos   int
}

func (me *markdownEditor) SetValue(val string) {
	me.ZeroAndClear()
	val = strings.ReplaceAll(val, "\r\n", "\n")
	val = strings.ReplaceAll(val, "\r", "")
	if val == "" {
		return
	}
	me.runes = []rune(val)
	me.pos = len(me.runes)
}

func (me *markdownEditor) Value() string {
	return string(me.runes)
}

func (me *markdownEditor) ZeroAndClear() {
	for i := range me.runes {
		me.runes[i] = 0
	}
	me.runes = nil
	me.pos = 0
}

func (me *markdownEditor) HandleKey(msg tea.KeyMsg) bool {
	switch msg.Type {
	case tea.KeyLeft:
		if me.pos > 0 {
			me.pos--
		}
		return true
	case tea.KeyRight:
		if me.pos < len(me.runes) {
			me.pos++
		}
		return true
	case tea.KeyHome, tea.KeyCtrlA:
		for me.pos > 0 && me.runes[me.pos-1] != '\n' {
			me.pos--
		}
		return true
	case tea.KeyEnd, tea.KeyCtrlE:
		for me.pos < len(me.runes) && me.runes[me.pos] != '\n' {
			me.pos++
		}
		return true
	case tea.KeyUp:
		me.moveVertical(-1)
		return true
	case tea.KeyDown:
		me.moveVertical(1)
		return true
	case tea.KeyEnter:
		me.insert([]rune{'\n'})
		return true
	case tea.KeyTab:
		me.insert([]rune("  "))
		return true
	case tea.KeyBackspace, tea.KeyCtrlH:
		if me.pos > 0 {
			copy(me.runes[me.pos-1:], me.runes[me.pos:])
			me.runes[len(me.runes)-1] = 0
			me.runes = me.runes[:len(me.runes)-1]
			me.pos--
		}
		return true
	case tea.KeyDelete, tea.KeyCtrlD:
		if me.pos < len(me.runes) {
			copy(me.runes[me.pos:], me.runes[me.pos+1:])
			me.runes[len(me.runes)-1] = 0
			me.runes = me.runes[:len(me.runes)-1]
		}
		return true
	case tea.KeySpace:
		me.insert([]rune{' '})
		return true
	case tea.KeyRunes:
		if len(msg.Runes) > 0 && !msg.Alt {
			me.insert(msg.Runes)
			return true
		}
	}
	return false
}

func (me *markdownEditor) moveVertical(delta int) {
	lineStart := me.pos
	for lineStart > 0 && me.runes[lineStart-1] != '\n' {
		lineStart--
	}
	col := me.pos - lineStart

	if delta < 0 {
		if lineStart == 0 {
			return
		}
		prevEnd := lineStart - 1
		prevStart := prevEnd
		for prevStart > 0 && me.runes[prevStart-1] != '\n' {
			prevStart--
		}
		prevLen := prevEnd - prevStart
		if col > prevLen {
			col = prevLen
		}
		me.pos = prevStart + col
		return
	}

	lineEnd := me.pos
	for lineEnd < len(me.runes) && me.runes[lineEnd] != '\n' {
		lineEnd++
	}
	if lineEnd >= len(me.runes) {
		return
	}
	nextStart := lineEnd + 1
	nextEnd := nextStart
	for nextEnd < len(me.runes) && me.runes[nextEnd] != '\n' {
		nextEnd++
	}
	nextLen := nextEnd - nextStart
	if col > nextLen {
		col = nextLen
	}
	me.pos = nextStart + col
}

func (me *markdownEditor) insert(in []rune) {
	cleaned := make([]rune, 0, len(in))
	for _, r := range in {
		if r == '\r' {
			continue
		}
		if r == '\t' {
			cleaned = append(cleaned, ' ', ' ')
			continue
		}
		if r == '\n' || (r >= 0x20 && r != 0x7f) {
			cleaned = append(cleaned, r)
		}
	}
	if len(cleaned) == 0 {
		return
	}
	next := make([]rune, len(me.runes)+len(cleaned))
	copy(next, me.runes[:me.pos])
	copy(next[me.pos:], cleaned)
	copy(next[me.pos+len(cleaned):], me.runes[me.pos:])
	for i := range me.runes {
		me.runes[i] = 0
	}
	me.runes = next
	me.pos += len(cleaned)
}

func (me *markdownEditor) CursorLine() int {
	pos := me.pos
	if pos > len(me.runes) {
		pos = len(me.runes)
	}
	line := 0
	for i := 0; i < pos; i++ {
		if me.runes[i] == '\n' {
			line++
		}
	}
	return line
}

func (me *markdownEditor) RenderWithCursor() string {
	if len(me.runes) == 0 {
		return "_"
	}
	pos := me.pos
	if pos < 0 {
		pos = 0
	}
	if pos > len(me.runes) {
		pos = len(me.runes)
	}
	withCursor := make([]rune, 0, len(me.runes)+1)
	withCursor = append(withCursor, me.runes[:pos]...)
	withCursor = append(withCursor, '_')
	withCursor = append(withCursor, me.runes[pos:]...)
	return sanitizeRNF02(string(withCursor))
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
		case r >= 0x2500 && r <= 0x257F:
			b.WriteRune(r)
		case r >= 0x2580 && r <= 0x259F:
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

var asciiTranslit = map[rune]string{
	'á': "a", 'à': "a", 'â': "a", 'ã': "a", 'ä': "a",
	'Á': "A", 'À': "A", 'Â': "A", 'Ã': "A", 'Ä': "A",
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
	'✓': "[OK]", '🔒': "[LOCK]", '🔓': "[OPEN]", '●': "*", '■': "[X]",
}
