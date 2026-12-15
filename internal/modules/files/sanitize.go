package files

import (
	"strings"
	"unicode/utf8"

	"tui-workspace/internal/ui"
)

// rnf02Translit mapeia diacríticos e símbolos tipográficos comuns para equivalentes ASCII seguros (RNF-02).
var rnf02Translit = map[rune]string{
	'á': "a", 'à': "a", 'â': "a", 'ã': "a", 'ä': "a", 'å': "a",
	'Á': "A", 'À': "A", 'Â': "A", 'Ã': "A", 'Ä': "A", 'Å': "A",
	'é': "e", 'è': "e", 'ê': "e", 'ë': "e",
	'É': "E", 'È': "E", 'Ê': "E", 'Ë': "E",
	'í': "i", 'ì': "i", 'î': "i", 'ï': "i",
	'Í': "I", 'Ì': "I", 'Î': "I", 'Ï': "I",
	'ó': "o", 'ò': "o", 'ô': "o", 'õ': "o", 'ö': "o", 'ø': "o",
	'Ó': "O", 'Ò': "O", 'Ô': "O", 'Õ': "O", 'Ö': "O", 'Ø': "O",
	'ú': "u", 'ù': "u", 'û': "u", 'ü': "u",
	'Ú': "U", 'Ù': "U", 'Û': "U", 'Ü': "U",
	'ç': "c", 'Ç': "C",
	'ñ': "n", 'Ñ': "N",
	'ý': "y", 'ÿ': "y", 'Ý': "Y",
	'—': "-", '–': "-", '−': "-",
	'•': "*", '·': "*", '▪': "*", '▸': ">", '►': ">", '◂': "<",
	'…': "...",
	'“': "\"", '”': "\"", '„': "\"", '«': "\"", '»': "\"",
	'‘': "'", '’': "'", '‚': "'",
	'✓': "[OK]", '✔': "[OK]", '✕': "[X]", '✖': "[X]", '✗': "[X]",
	'\u00a0': " ",
}

// sanitizeRNF02 remove sequências de escape ANSI não confiáveis e garante que toda runa
// pertença estritamente aos conjuntos permitidos pela RNF-02: ASCII imprimível (0x20..0x7E),
// '\n', '\t', Box-Drawing (U+2500..U+257F) e Block Elements (U+2580..U+259F).
// Caracteres de controle e zero-width são descartados; acentos e símbolos são transliterados.
func sanitizeRNF02(s string) string {
	if s == "" {
		return ""
	}
	s = ui.StripANSI(s)
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "")

	var b strings.Builder
	b.Grow(len(s))

	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && size <= 1 {
			b.WriteByte('?')
			i++
			continue
		}
		i += size

		switch {
		case r == '\n':
			b.WriteByte('\n')
		case r == '\t':
			b.WriteString("    ")
		case r == '\f' || r == '\v':
			b.WriteByte('\n')
		case r >= 0x20 && r <= 0x7E:
			b.WriteRune(r)
		case r >= 0x2500 && r <= 0x259F:
			b.WriteRune(r)
		case r < 0x20 || r == 0x7F || (r >= 0x80 && r <= 0x9F):
			// Descarta caracteres de controle não imprimíveis.
		case r == 0x200B || r == 0x200C || r == 0x200D || r == 0xFEFF:
			// Descarta runas invisíveis de largura zero.
		default:
			if repl, ok := rnf02Translit[r]; ok {
				b.WriteString(repl)
			} else {
				b.WriteByte('?')
			}
		}
	}

	return b.String()
}

// sanitizeSingleLine limpa nomes de arquivos, mensagens e rótulos para exibição em linha única,
// substituindo quebras de linha e tabulações por espaços após sanitização RNF-02.
func sanitizeSingleLine(s string) string {
	s = sanitizeRNF02(s)
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, "\t", " ")
	return s
}
