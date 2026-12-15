package healthpsi

import (
	"strings"
	"unicode"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
)

// appendRuneSecure anexa r ao buffer secreto zerando explicitamente o slice antigo
// quando a capacidade atual se esgota e exige realocação em RAM (RF-PSI-03).
func appendRuneSecure(dst []rune, r rune) []rune {
	if len(dst) < cap(dst) {
		return append(dst, r)
	}
	newCap := cap(dst) * 2
	if newCap < 8 {
		newCap = 8
	}
	next := make([]rune, len(dst)+1, newCap)
	copy(next, dst)
	next[len(dst)] = r
	for i := range dst {
		dst[i] = 0
	}
	return next
}

// secretInput armazena uma senha mestre em slice mutável de runas para
// permitir zeragem explícita da memória imediatamente após envio,
// cancelamento ou troca de aba (RF-PSI-02, RF-PSI-03).
type secretInput struct {
	runes []rune
}

// Len retorna a quantidade atual de runas digitadas no buffer secreto.
func (s *secretInput) Len() int {
	return len(s.runes)
}

// Masked devolve uma máscara com '*' no mesmo comprimento da senha para nunca
// expor caracteres em texto claro na UI (RF-PSI-02).
func (s *secretInput) Masked() string {
	if len(s.runes) == 0 {
		return ""
	}
	return strings.Repeat("*", len(s.runes))
}

// BytesAndZero converte o buffer de runas diretamente para []byte sem string
// intermediária imutável e zera a slice interna antes de retornar (RF-PSI-03).
func (s *secretInput) BytesAndZero() []byte {
	if len(s.runes) == 0 {
		return nil
	}
	buf := make([]byte, 0, len(s.runes)*utf8.UTFMax)
	for _, r := range s.runes {
		buf = utf8.AppendRune(buf, r)
	}
	s.ZeroAndClear()
	return buf
}

// ZeroAndClear sobrescreve cada runa com zero e libera a slice interna de senha (RF-PSI-03).
func (s *secretInput) ZeroAndClear() {
	for i := range s.runes {
		s.runes[i] = 0
	}
	s.runes = nil
}

// HandleKey processa teclas de edição do campo de senha (Backspace, Ctrl+U, espaço e runas).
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
		s.runes = appendRuneSecure(s.runes, ' ')
		return true
	case tea.KeyRunes:
		if len(msg.Runes) > 0 && !msg.Alt {
			for _, r := range msg.Runes {
				if r >= 0x20 && r != 0x7f {
					s.runes = appendRuneSecure(s.runes, r)
				}
			}
			return true
		}
	}
	return false
}

// lineBuffer implementa um buffer de entrada de linha única seguro para RNF-02
// com movimentação de cursor e zeragem explícita em RAM (RF-PSI-03).
type lineBuffer struct {
	runes []rune
	pos   int
}

// Value retorna o conteúdo textual atual armazenado no lineBuffer.
func (lb *lineBuffer) Value() string {
	return string(lb.runes)
}

// SetValue substitui o texto do buffer, zerando primeiro o conteúdo anterior e
// posicionando o cursor ao final.
func (lb *lineBuffer) SetValue(val string) {
	lb.ZeroAndClear()
	if val == "" {
		return
	}
	lb.runes = []rune(val)
	lb.pos = len(lb.runes)
}

// ZeroAndClear sobrescreve as runas armazenadas com zero e reinicia o cursor (RF-PSI-03).
func (lb *lineBuffer) ZeroAndClear() {
	for i := range lb.runes {
		lb.runes[i] = 0
	}
	lb.runes = nil
	lb.pos = 0
}

// HandleKey processa atalhos de edição de linha (setas, Home/End, Backspace, Delete, Ctrl+U/Ctrl+W e runas).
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

// insert sanitiza caracteres de controle/quebra de linha, insere o texto na
// posição atual do cursor e substitui o slice antigo após zerar suas runas.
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

// RenderWithCursor renderiza o lineBuffer com cursor '_' visível quando focado,
// respeitando maxWidth e sanitizando saída conforme RNF-02.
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

// markdownEditor mantém o texto multi-linha da evolução clínica em slice mutável
// de runas para permitir zeragem explícita ao trancar o cofre, salvar ou cancelar (RF-PSI-03, RF-PSI-04).
type markdownEditor struct {
	runes []rune
	pos   int
}

// SetValue carrega um texto Markdown no editor após normalizar quebras de linha e zerar o conteúdo anterior.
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

// Value retorna o texto Markdown atualmente presente no editor.
func (me *markdownEditor) Value() string {
	return string(me.runes)
}

// ZeroAndClear sobrescreve todas as runas do editor com zero e libera a slice interna (RF-PSI-03).
func (me *markdownEditor) ZeroAndClear() {
	for i := range me.runes {
		me.runes[i] = 0
	}
	me.runes = nil
	me.pos = 0
}

// HandleKey processa navegação 2D (setas, Home/End, Ctrl+A/E), quebras de linha, Tab, remoção e inserção de texto.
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

// moveVertical move o cursor uma linha acima ou abaixo preservando a coluna aproximada.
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

// insert normaliza tabulações e quebras de linha, insere novas runas no editor
// e sobrescreve o slice anterior com zeros antes de descartá-lo (RF-PSI-03).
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

// CursorLine calcula o índice da linha atual (baseado em zero) do cursor para
// ajustar automaticamente a rolagem vertical do editor em Modo Zen.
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

// RenderWithCursor renderiza o conteúdo do editor com cursor '_' na posição atual
// e sanitização estrita para compatibilidade RNF-02.
func (me *markdownEditor) RenderWithCursor() string {
	return me.renderCursorInternal("_")
}

// RenderWithSentinel renderiza o conteúdo do editor marcando o cursor com
// sequência SGR reversa única para localizar a linha visual após quebra automática.
func (me *markdownEditor) RenderWithSentinel() string {
	return me.renderCursorInternal("\x1b[7m_\x1b[0m")
}

// renderCursorInternal renderiza o editor inserindo cursorMarker na posição atual do cursor.
func (me *markdownEditor) renderCursorInternal(cursorMarker string) string {
	if len(me.runes) == 0 {
		return cursorMarker
	}
	pos := me.pos
	if pos < 0 {
		pos = 0
	}
	if pos > len(me.runes) {
		pos = len(me.runes)
	}
	before := sanitizeRNF02(string(me.runes[:pos]))
	after := sanitizeRNF02(string(me.runes[pos:]))
	return before + cursorMarker + after
}

// sanitizeRNF02 garante que toda string renderizada obedeça estritamente a RNF-02:
// ASCII imprimível (0x20..0x7E), '\n', '\t', Box-Drawing (U+2500..U+257F)
// e Block Elements (U+2580..U+259F), transliterando acentos e substituindo ícones.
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

// asciiTranslit mapeia acentuação latina e símbolos comuns para equivalentes ASCII seguros (RNF-02).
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
