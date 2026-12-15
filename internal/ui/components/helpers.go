package components

import (
	"strconv"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"tui-workspace/internal/ui"
)

// spinnerFrames define a sequência de animação exclusivamente em ASCII ("|", "/", "-", "\")
// usada no lugar de caracteres Braille para atender estritamente o RNF-02 em TTYs Linux.
var spinnerFrames = []string{"|", "/", "-", "\\"}

// SpinnerFrame devolve o quadro ASCII de carregamento correspondente ao tick informado,
// normalizando ticks negativos e mantendo compatibilidade total com RNF-02 e RNF-06.
func SpinnerFrame(tick int) string {
	idx := tick % len(spinnerFrames)
	if idx < 0 {
		idx += len(spinnerFrames)
	}
	return spinnerFrames[idx]
}

// Truncate limita s a no máximo maxWidth células visuais sem quebrar sequências ANSI
// de cor (RNF-04), anexando "..." quando maxWidth > 3 e adicionando reset "\x1b[0m"
// caso algum atributo SGR permaneça aberto após o corte (RNF-02).
func Truncate(s string, maxWidth int) string {
	if maxWidth <= 0 {
		return ""
	}
	if lipgloss.Width(s) <= maxWidth {
		return s
	}

	var out string
	if maxWidth <= 3 {
		out = ansi.Truncate(s, maxWidth, "")
	} else {
		out = ansi.Truncate(s, maxWidth, "...")
	}

	if hasOpenSGR(out) {
		out += "\x1b[0m"
	}
	return out
}

// ensureStyles garante um *ui.Styles não nulo e com Theme preenchido para qualquer
// widget: quando styles é nil inicializa estilos padrão via ui.NewStyles(nil);
// quando styles.Theme é nil, clona styles com o Theme padrão em memória para evitar
// panic ao ler ActivePalette ou MaxReadingWidth (RNF-01, RNF-06).
func ensureStyles(styles *ui.Styles) *ui.Styles {
	if styles == nil {
		return ui.NewStyles(nil)
	}
	if styles.Theme == nil {
		clone := *styles
		clone.Theme = ui.NewStyles(nil).Theme
		return &clone
	}
	return styles
}

// padRightCells ajusta s para ocupar exatamente targetWidth células visuais,
// truncando de forma segura para ANSI quando excede o limite, fechando eventual
// estilo SGR aberto antes dos espaços à direita para evitar vazamento de fundo no
// padding (RNF-01, RNF-04).
func padRightCells(s string, targetWidth int) string {
	if targetWidth <= 0 {
		return ""
	}
	w := lipgloss.Width(s)
	if w > targetWidth {
		s = ansi.Truncate(s, targetWidth, "")
		if hasOpenSGR(s) {
			s += "\x1b[0m"
		}
		w = lipgloss.Width(s)
	}
	if hasOpenSGR(s) {
		s += "\x1b[0m"
	}
	if w < targetWidth {
		return s + strings.Repeat(" ", targetWidth-w)
	}
	return s
}

// normalizeLines padroniza quebras de linha (CRLF/CR para LF) e converte tabulações
// em 4 espaços antes de dividir s por "\n", evitando variação de largura entre
// terminais e garantindo medição determinística (RNF-02 e RNF-04).
func normalizeLines(s string) []string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "")
	s = strings.ReplaceAll(s, "\t", "    ")
	return strings.Split(s, "\n")
}

// sgrState representa o conjunto ativo de atributos gráficos ANSI SGR (cores,
// intensidade, sublinhado, inversão e extras) durante a varredura de linhas
// quebradas para evitar perda de estilo após wrap ou rolagem (RNF-01, RNF-04).
type sgrState struct {
	// bold indica atributo negrito ativo (SGR 1).
	bold bool
	// faint indica atributo esmaecido ativo (SGR 2).
	faint bool
	// italic indica atributo itálico ativo (SGR 3).
	italic bool
	// underline guarda o parâmetro de sublinhado ativo (ex.: "4" ou "4:2").
	underline string
	// blink guarda o parâmetro de piscagem ativo ("5" ou "6").
	blink string
	// reverse indica inversão de vídeo ativa (SGR 7).
	reverse bool
	// conceal indica texto oculto ativo (SGR 8).
	conceal bool
	// strikethrough indica texto tachado ativo (SGR 9).
	strikethrough bool
	// fg armazena a cor de frente ativa (30..37, 90..97, 38;5;n ou 38;2;r;g;b).
	fg string
	// bg armazena a cor de fundo ativa (40..47, 100..107, 48;5;n ou 48;2;r;g;b).
	bg string
	// ulColor armazena a cor de sublinhado ativa (58;5;n ou 58;2;r;g;b).
	ulColor string
	// extra preserva parâmetros SGR adicionais não mapeados até um reset (RNF-06).
	extra []string
}

// reset limpa todos os atributos gráficos ativos em s (SGR 0 / vazio, RNF-06).
func (s *sgrState) reset() {
	*s = sgrState{}
}

// isZero informa se nenhum atributo SGR está ativo em s (RNF-06).
func (s sgrState) isZero() bool {
	return !s.bold &&
		!s.faint &&
		!s.italic &&
		s.underline == "" &&
		s.blink == "" &&
		!s.reverse &&
		!s.conceal &&
		!s.strikethrough &&
		s.fg == "" &&
		s.bg == "" &&
		s.ulColor == "" &&
		len(s.extra) == 0
}

// addExtra registra um parâmetro SGR adicional em s.extra evitando duplicatas (RNF-06).
func (s *sgrState) addExtra(tok string) {
	for _, existing := range s.extra {
		if existing == tok {
			return
		}
	}
	s.extra = append(s.extra, tok)
}

// removeExtra remove tok de s.extra quando um código de desligamento específico ocorre (RNF-06).
func (s *sgrState) removeExtra(tok string) {
	for i, existing := range s.extra {
		if existing == tok {
			s.extra = append(s.extra[:i], s.extra[i+1:]...)
			return
		}
	}
}

// seq reconstrói a sequência CSI SGR necessária para reabrir o estado ativo s
// no início de uma linha quebrada, retornando "" quando s está zerado (RNF-01, RNF-04).
func (s sgrState) seq() string {
	if s.isZero() {
		return ""
	}
	parts := make([]string, 0, 8+len(s.extra))
	if s.bold {
		parts = append(parts, "1")
	}
	if s.faint {
		parts = append(parts, "2")
	}
	if s.italic {
		parts = append(parts, "3")
	}
	if s.underline != "" {
		parts = append(parts, s.underline)
	}
	if s.blink != "" {
		parts = append(parts, s.blink)
	}
	if s.reverse {
		parts = append(parts, "7")
	}
	if s.conceal {
		parts = append(parts, "8")
	}
	if s.strikethrough {
		parts = append(parts, "9")
	}
	if s.fg != "" {
		parts = append(parts, s.fg)
	}
	if s.bg != "" {
		parts = append(parts, s.bg)
	}
	if s.ulColor != "" {
		parts = append(parts, s.ulColor)
	}
	parts = append(parts, s.extra...)
	return "\x1b[" + strings.Join(parts, ";") + "m"
}

// applySGR interpreta os parâmetros de uma sequência CSI SGR ("\x1b[" + params + "m")
// e atualiza o estado ativo s (RNF-01, RNF-06).
func (s *sgrState) applySGR(params string) {
	if !isSGRParams(params) {
		return
	}
	if params == "" {
		s.reset()
		return
	}

	tokens := strings.Split(params, ";")
	for idx := 0; idx < len(tokens); {
		tok := tokens[idx]
		if tok == "" || tok == "0" {
			s.reset()
			idx++
			continue
		}

		if strings.ContainsRune(tok, ':') {
			switch {
			case strings.HasPrefix(tok, "38:"):
				s.fg = tok
			case strings.HasPrefix(tok, "48:"):
				s.bg = tok
			case strings.HasPrefix(tok, "58:"):
				s.ulColor = tok
			case tok == "4:0":
				s.underline = ""
			case strings.HasPrefix(tok, "4:"):
				s.underline = tok
			default:
				s.addExtra(tok)
			}
			idx++
			continue
		}

		if (tok == "38" || tok == "48" || tok == "58") && idx+1 < len(tokens) {
			mode := tokens[idx+1]
			if mode == "5" && idx+2 < len(tokens) {
				val := tok + ";5;" + tokens[idx+2]
				switch tok {
				case "38":
					s.fg = val
				case "48":
					s.bg = val
				case "58":
					s.ulColor = val
				}
				idx += 3
				continue
			}
			if mode == "2" && idx+4 < len(tokens) {
				val := tok + ";2;" + tokens[idx+2] + ";" + tokens[idx+3] + ";" + tokens[idx+4]
				switch tok {
				case "38":
					s.fg = val
				case "48":
					s.bg = val
				case "58":
					s.ulColor = val
				}
				idx += 5
				continue
			}
		}

		n, err := strconv.Atoi(tok)
		if err != nil {
			idx++
			continue
		}
		switch n {
		case 0:
			s.reset()
		case 1:
			s.bold = true
		case 2:
			s.faint = true
		case 3:
			s.italic = true
		case 4:
			s.underline = "4"
		case 5:
			s.blink = "5"
		case 6:
			s.blink = "6"
		case 7:
			s.reverse = true
		case 8:
			s.conceal = true
		case 9:
			s.strikethrough = true
		case 22:
			s.bold = false
			s.faint = false
		case 23:
			s.italic = false
		case 24:
			s.underline = ""
		case 25:
			s.blink = ""
		case 27:
			s.reverse = false
		case 28:
			s.conceal = false
		case 29:
			s.strikethrough = false
		case 30, 31, 32, 33, 34, 35, 36, 37, 90, 91, 92, 93, 94, 95, 96, 97:
			s.fg = tok
		case 39:
			s.fg = ""
		case 40, 41, 42, 43, 44, 45, 46, 47, 100, 101, 102, 103, 104, 105, 106, 107:
			s.bg = tok
		case 49:
			s.bg = ""
		case 55:
			s.removeExtra("53")
		case 59:
			s.ulColor = ""
		default:
			s.addExtra(tok)
		}
		idx++
	}
}

// isSGRParams valida se params contém exclusivamente bytes válidos de parâmetros
// SGR ('0'..'9', ';', ':'), ignorando prefixos privados como '?' ou '>' (RNF-02).
func isSGRParams(params string) bool {
	for i := 0; i < len(params); i++ {
		c := params[i]
		if (c < '0' || c > '9') && c != ';' && c != ':' {
			return false
		}
	}
	return true
}

// isResetOnlySGR informa se uma sequência CSI SGR possui apenas parâmetros de reset
// completo (vazio ou zeros como "\x1b[0m" ou "\x1b[m") sem aplicar estilo visual (RNF-01).
func isResetOnlySGR(params string) bool {
	if !isSGRParams(params) {
		return false
	}
	if params == "" {
		return true
	}
	for _, tok := range strings.Split(params, ";") {
		if tok != "" && tok != "0" {
			return false
		}
	}
	return true
}

// skipANSIAt tenta reconhecer uma sequência ANSI bem-formada e terminada a partir
// do índice i (onde s[i] == '\x1b'), retornando o índice seguinte, parâmetros/byte final
// quando for CSI e ok=true quando válida (RNF-02, RNF-04).
func skipANSIAt(s string, i int) (next int, csiParams string, csiFinal byte, ok bool) {
	if i+1 >= len(s) {
		return 0, "", 0, false
	}
	switch s[i+1] {
	case '[':
		j := i + 2
		for j < len(s) && s[j] >= 0x20 && s[j] <= 0x3F {
			j++
		}
		if j < len(s) && s[j] >= 0x40 && s[j] <= 0x7E {
			return j + 1, s[i+2 : j], s[j], true
		}
		return 0, "", 0, false
	case ']':
		j := i + 2
		for j < len(s) {
			if s[j] == '\x07' {
				return j + 1, "", 0, true
			}
			if s[j] == '\x1b' {
				if j+1 < len(s) && s[j+1] == '\\' {
					return j + 2, "", 0, true
				}
				return 0, "", 0, false
			}
			if s[j] == '\n' || s[j] == '\r' || s[j] == 0x18 || s[j] == 0x1a {
				return 0, "", 0, false
			}
			j++
		}
		return 0, "", 0, false
	case 'P', 'X', '^', '_':
		j := i + 2
		for j < len(s) {
			if s[j] == '\x1b' {
				if j+1 < len(s) && s[j+1] == '\\' {
					return j + 2, "", 0, true
				}
				return 0, "", 0, false
			}
			if s[j] == 0x18 || s[j] == 0x1a {
				return 0, "", 0, false
			}
			j++
		}
		return 0, "", 0, false
	default:
		j := i + 1
		for j < len(s) && s[j] >= 0x20 && s[j] <= 0x2F {
			j++
		}
		if j < len(s) && s[j] >= 0x30 && s[j] <= 0x7E {
			return j + 1, "", 0, true
		}
		return 0, "", 0, false
	}
}

// scanSGR percorre s atualizando state com cada sequência CSI SGR bem-formada
// encontrada ao longo da linha (RNF-01, RNF-04).
func scanSGR(s string, state *sgrState) {
	if !strings.ContainsRune(s, '\x1b') {
		return
	}
	for i := 0; i < len(s); {
		if s[i] != '\x1b' {
			i++
			continue
		}
		next, params, final, ok := skipANSIAt(s, i)
		if !ok {
			i++
			continue
		}
		if final == 'm' {
			state.applySGR(params)
		}
		i = next
	}
}

// hasOpenSGR informa se s termina com algum atributo gráfico SGR ainda aberto,
// exigindo "\x1b[0m" antes de anexar espaços de padding ou encerrar a linha (RNF-01).
func hasOpenSGR(s string) bool {
	if !strings.ContainsRune(s, '\x1b') {
		return false
	}
	var state sgrState
	scanSGR(s, &state)
	return !state.isZero()
}

// hasNonResetANSI informa se s contém alguma sequência ANSI além de resets SGR
// simples ("\x1b[0m" ou "\x1b[m"), permitindo ao RenderZen estilizar linhas de
// continuação que só herdaram o fechamento de reset (RNF-01).
func hasNonResetANSI(s string) bool {
	if !strings.ContainsRune(s, '\x1b') {
		return false
	}
	for i := 0; i < len(s); {
		if s[i] != '\x1b' {
			i++
			continue
		}
		next, params, final, ok := skipANSIAt(s, i)
		if !ok {
			i++
			continue
		}
		if final == 'm' && isResetOnlySGR(params) {
			i = next
			continue
		}
		return true
	}
	return false
}

// trimLeadingFullResetSGR remove sequências iniciais de reset SGR completo ("\x1b[0m"
// ou "\x1b[m") produzidas imediatamente após quebras em ansi.Wrap, evitando reabrir e
// resetar estilos já encerrados na linha anterior (RNF-01, RNF-04).
func trimLeadingFullResetSGR(s string) (string, bool) {
	trimmed := false
	i := 0
	for i < len(s) && s[i] == '\x1b' {
		next, params, final, ok := skipANSIAt(s, i)
		if !ok || final != 'm' || !isResetOnlySGR(params) {
			break
		}
		i = next
		trimmed = true
	}
	if !trimmed {
		return s, false
	}
	return s[i:], true
}

// propagateSGRLines propaga o estado SGR ativo entre linhas quebradas (ex.: saída
// de ansi.Wrap), fechando "\x1b[0m" ao final de cada linha com estilo aberto e
// reabrindo o estado ativo no início da linha seguinte para preservar cores em
// quebras e rolagem sem vazar fundo para o padding (RNF-01, RNF-04).
func propagateSGRLines(lines []string) []string {
	if len(lines) == 0 {
		return lines
	}
	out := make([]string, len(lines))
	var state sgrState
	for idx, line := range lines {
		prefix := state.seq()
		if prefix != "" {
			if rest, hadReset := trimLeadingFullResetSGR(line); hadReset {
				line = rest
				state.reset()
				prefix = ""
			}
		}

		scanSGR(line, &state)

		if line == "" {
			out[idx] = ""
			continue
		}

		if prefix != "" {
			line = prefix + line
		}
		if !state.isZero() {
			line += "\x1b[0m"
		}
		out[idx] = line
	}
	return out
}
