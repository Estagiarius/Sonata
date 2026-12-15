package components

import (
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
// caso uma sequência de estilo tenha sido interrompida (RNF-02).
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

	if strings.Contains(out, "\x1b") && !strings.HasSuffix(out, "\x1b[0m") {
		out += "\x1b[0m"
	}
	return out
}

// ensureStyles garante um *ui.Styles não nulo para qualquer widget: quando styles é nil,
// inicializa estilos padrão em memória a partir de configs.DefaultThemeTOML via
// ui.NewStyles(nil) (RNF-06).
func ensureStyles(styles *ui.Styles) *ui.Styles {
	if styles == nil {
		return ui.NewStyles(nil)
	}
	return styles
}

// padRightCells ajusta s para ocupar exatamente targetWidth células visuais,
// truncando de forma segura para ANSI quando excede o limite ou preenchendo com
// espaços à direita quando é menor (RNF-04).
func padRightCells(s string, targetWidth int) string {
	if targetWidth <= 0 {
		return ""
	}
	w := lipgloss.Width(s)
	if w > targetWidth {
		s = ansi.Truncate(s, targetWidth, "")
		if strings.Contains(s, "\x1b") && !strings.HasSuffix(s, "\x1b[0m") {
			s += "\x1b[0m"
		}
		w = lipgloss.Width(s)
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
