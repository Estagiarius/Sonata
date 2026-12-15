package ui_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"tui-workspace/configs"
	"tui-workspace/internal/ui"
)

// TestDetectANSI16 valida a detecção automática de degradação para 16 cores ANSI
// em função de TERM e COLORTERM (RNF-01 e RNF-06), garantindo que TERM=linux e
// terminais sem truecolor/24bit sempre ativem o modo ANSI16.
func TestDetectANSI16(t *testing.T) {
	tests := []struct {
		name      string
		term      string
		colorterm string
		want      bool
	}{
		{name: "linux tty", term: "linux", colorterm: "", want: true},
		{name: "linux tty ignores truecolor", term: "linux", colorterm: "truecolor", want: true},
		{name: "dumb terminal", term: "dumb", colorterm: "24bit", want: true},
		{name: "empty term", term: "", colorterm: "truecolor", want: true},
		{name: "xterm-256color without colorterm", term: "xterm-256color", colorterm: "", want: true},
		{name: "xterm-256color with non-truecolor", term: "xterm-256color", colorterm: "ansi", want: true},
		{name: "xterm-256color with truecolor", term: "xterm-256color", colorterm: "truecolor", want: false},
		{name: "xterm-256color with TrueColor case-insensitive", term: "xterm-256color", colorterm: "TrueColor", want: false},
		{name: "xterm-256color with 24bit", term: "xterm-256color", colorterm: "24bit", want: false},
		{name: "tmux-256color with 24BIT", term: "tmux-256color", colorterm: "24BIT", want: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := ui.DetectANSI16(tc.term, tc.colorterm)
			if got != tc.want {
				t.Fatalf("DetectANSI16(%q, %q) = %v, want %v", tc.term, tc.colorterm, got, tc.want)
			}
		})
	}
}

// TestLoadThemeAutoCreatesDefaultInTempDir verifica que LoadTheme cria o diretório
// e grava configs.DefaultThemeTOML ("Calm Focus") quando theme.toml ainda não existe,
// selecionando a paleta TrueColor quando o terminal suporta 24 bits (RNF-01, RNF-06, Seção 4.4).
func TestLoadThemeAutoCreatesDefaultInTempDir(t *testing.T) {
	t.Setenv("TERM", "xterm-256color")
	t.Setenv("COLORTERM", "truecolor")

	dir := filepath.Join(t.TempDir(), "nested-config")
	theme, err := ui.LoadTheme(dir)
	if err != nil {
		t.Fatalf("LoadTheme(%q) unexpected error: %v", dir, err)
	}

	themePath := filepath.Join(dir, "theme.toml")
	written, err := os.ReadFile(themePath)
	if err != nil {
		t.Fatalf("expected theme.toml to be created at %q: %v", themePath, err)
	}
	if !bytes.Equal(written, configs.DefaultThemeTOML) {
		t.Fatalf("created theme.toml differs from configs.DefaultThemeTOML")
	}

	if theme.Meta.Name != "Calm Focus" {
		t.Fatalf("Meta.Name = %q, want %q", theme.Meta.Name, "Calm Focus")
	}
	if theme.Meta.MaxReadingWidth != 78 {
		t.Fatalf("Meta.MaxReadingWidth = %d, want 78", theme.Meta.MaxReadingWidth)
	}
	if theme.IsANSI16 {
		t.Fatalf("expected IsANSI16 = false for xterm-256color + truecolor")
	}
	if theme.ActivePalette != theme.TrueColor {
		t.Fatalf("expected ActivePalette to equal TrueColor palette")
	}
	if theme.ActivePalette.CtxPsi != "#A6E3A1" {
		t.Fatalf("ActivePalette.CtxPsi = %q, want #A6E3A1", theme.ActivePalette.CtxPsi)
	}
}

// TestLoadThemeANSI16AndPartialFallback valida que, sob TERM=linux, LoadTheme ativa
// a paleta ANSI16 e preenche tokens, metadados e campos ausentes de um theme.toml
// parcial a partir dos padrões embutidos em configs.DefaultThemeTOML (RNF-01, RNF-06).
func TestLoadThemeANSI16AndPartialFallback(t *testing.T) {
	t.Setenv("TERM", "linux")
	t.Setenv("COLORTERM", "")

	dir := t.TempDir()
	customTOML := `
[meta]
name = "TTY Custom"
fallback_16_colors = true

[palette.ansi16]
ctx_psi = "2"
`
	if err := os.WriteFile(filepath.Join(dir, "theme.toml"), []byte(customTOML), 0o644); err != nil {
		t.Fatalf("write custom theme: %v", err)
	}

	theme, err := ui.LoadTheme(dir)
	if err != nil {
		t.Fatalf("LoadTheme error: %v", err)
	}
	if !theme.IsANSI16 {
		t.Fatalf("expected IsANSI16 = true when TERM=linux")
	}
	if theme.ActivePalette.CtxPsi != "2" {
		t.Fatalf("ActivePalette.CtxPsi = %q, want %q", theme.ActivePalette.CtxPsi, "2")
	}
	if theme.ActivePalette.CtxDoc != "12" {
		t.Fatalf("expected empty ansi16 field CtxDoc to fallback to \"12\", got %q", theme.ActivePalette.CtxDoc)
	}
	if theme.TrueColor.BgBase != "#181825" {
		t.Fatalf("expected empty truecolor field BgBase to fallback to \"#181825\", got %q", theme.TrueColor.BgBase)
	}
	if theme.Meta.MaxReadingWidth != 78 {
		t.Fatalf("expected MaxReadingWidth fallback to 78, got %d", theme.Meta.MaxReadingWidth)
	}
}

// TestLoadThemeFallbackDisabledUsesTrueColor confirma que definir fallback_16_colors = false
// no theme.toml preserva a paleta TrueColor mesmo quando TERM=linux (RNF-01).
func TestLoadThemeFallbackDisabledUsesTrueColor(t *testing.T) {
	t.Setenv("TERM", "linux")
	t.Setenv("COLORTERM", "")

	dir := t.TempDir()
	customTOML := `
[meta]
name = "Force TrueColor"
fallback_16_colors = false
`
	if err := os.WriteFile(filepath.Join(dir, "theme.toml"), []byte(customTOML), 0o644); err != nil {
		t.Fatalf("write custom theme: %v", err)
	}

	theme, err := ui.LoadTheme(dir)
	if err != nil {
		t.Fatalf("LoadTheme error: %v", err)
	}
	if theme.IsANSI16 {
		t.Fatalf("expected IsANSI16 = false when fallback_16_colors = false")
	}
	if theme.ActivePalette != theme.TrueColor {
		t.Fatalf("expected ActivePalette to be TrueColor when fallback is disabled")
	}
}

// TestLoadThemeResolvesXDGConfigHome valida a resolução automática do diretório
// $XDG_CONFIG_HOME/tui-workspace quando configDir é passado vazio (RNF-08, Seção 4.4).
func TestLoadThemeResolvesXDGConfigHome(t *testing.T) {
	t.Setenv("TERM", "xterm-256color")
	t.Setenv("COLORTERM", "truecolor")
	xdgDir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdgDir)

	theme, err := ui.LoadTheme("")
	if err != nil {
		t.Fatalf("LoadTheme(\"\") error: %v", err)
	}
	if theme == nil {
		t.Fatalf("expected non-nil theme")
	}
	expected := filepath.Join(xdgDir, "tui-workspace", "theme.toml")
	if _, err := os.Stat(expected); err != nil {
		t.Fatalf("expected theme.toml at %q: %v", expected, err)
	}
}

// TestConfigureLipglossAndStyles testa a alternância do perfil global do lipgloss entre
// termenv.ANSI (TERM=linux) e termenv.TrueColor, o funcionamento de NewStyles(nil) em
// memória e a consistência dos tokens semânticos e selos ASCII em ContextBadge/ContextStyle
// (RNF-01, RNF-02, RF-CAL-02).
func TestConfigureLipglossAndStyles(t *testing.T) {
	prevProfile := lipgloss.ColorProfile()
	t.Cleanup(func() {
		lipgloss.SetColorProfile(prevProfile)
	})

	t.Setenv("TERM", "linux")
	t.Setenv("COLORTERM", "")
	ansiTheme, err := ui.LoadTheme(t.TempDir())
	if err != nil {
		t.Fatalf("LoadTheme error: %v", err)
	}
	ansiTheme.ConfigureLipgloss()
	if got := lipgloss.ColorProfile(); got != termenv.ANSI {
		t.Fatalf("lipgloss.ColorProfile() = %v, want termenv.ANSI", got)
	}

	ansiStyles := ui.NewStyles(ansiTheme)
	rendered := ansiStyles.CtxPsi.Render("[PSI]")
	if !strings.Contains(rendered, "\x1b[") {
		t.Fatalf("expected ANSI escape sequence in rendered output under termenv.ANSI, got %q", rendered)
	}
	if err := ui.ValidateRNF02(rendered); err != nil {
		t.Fatalf("ValidateRNF02 failed on ANSI styled output: %v", err)
	}

	t.Setenv("TERM", "xterm-256color")
	t.Setenv("COLORTERM", "truecolor")
	tcTheme, err := ui.LoadTheme(t.TempDir())
	if err != nil {
		t.Fatalf("LoadTheme error: %v", err)
	}
	tcTheme.ConfigureLipgloss()
	if got := lipgloss.ColorProfile(); got != termenv.TrueColor {
		t.Fatalf("lipgloss.ColorProfile() = %v, want termenv.TrueColor", got)
	}

	// Garante que NewStyles(nil) funcione em memória sem tocar o disco.
	defaultStyles := ui.NewStyles(nil)
	if defaultStyles.Theme == nil {
		t.Fatalf("expected NewStyles(nil) to initialize Theme")
	}

	badgeCases := map[string]string{
		"PSI":     "[PSI]",
		"ctx_psi": "[PSI]",
		"DOC":     "[DOC]",
		"ctx_doc": "[DOC]",
		"DEV":     "[DEV]",
		"ctx_dev": "[DEV]",
		"TDAH":    "[FOCO]",
		"ARQ":     "[ARQ]",
		"PESSOAL": "[PESSOAL]",
		"":        "[---]",
	}
	for input, want := range badgeCases {
		if got := defaultStyles.ContextBadge(input); got != want {
			t.Fatalf("ContextBadge(%q) = %q, want %q", input, got, want)
		}
	}

	// Verificações de fumaça de ContextStyle para todos os tokens semânticos.
	for _, token := range []string{"ctx_psi", "PSI", "ctx_doc", "DOC", "ctx_dev", "DEV", "ctx_tdah", "TDAH", "ctx_files", "ARQ", "unknown"} {
		st := defaultStyles.ContextStyle(token)
		out := st.Render("OK")
		if ui.StripANSI(out) != "OK" {
			t.Fatalf("ContextStyle(%q) altered plain text: %q", token, out)
		}
	}
}

// TestStripANSIAndValidateRNF02 valida a remoção de sequências CSI/OSC/ESC por StripANSI
// e garante que ValidateRNF02 aceita apenas ASCII + Box-Drawing + Block Elements,
// rejeitando emojis, acentos, símbolos dingbat, spinners Braille e formas geométricas
// fora da faixa permitida (RNF-02).
func TestStripANSIAndValidateRNF02(t *testing.T) {
	csi := "\x1b[38;2;166;227;161mHello\x1b[0m"
	if got := ui.StripANSI(csi); got != "Hello" {
		t.Fatalf("StripANSI(CSI) = %q, want %q", got, "Hello")
	}

	oscBEL := "\x1b]8;;https://example.com\x07Click\x1b]8;;\x07"
	if got := ui.StripANSI(oscBEL); got != "Click" {
		t.Fatalf("StripANSI(OSC BEL) = %q, want %q", got, "Click")
	}

	oscST := "\x1b]0;Window Title\x1b\\Body"
	if got := ui.StripANSI(oscST); got != "Body" {
		t.Fatalf("StripANSI(OSC ST) = %q, want %q", got, "Body")
	}

	escSeq := "\x1b(BPlain\x1b="
	if got := ui.StripANSI(escSeq); got != "Plain" {
		t.Fatalf("StripANSI(ESC) = %q, want %q", got, "Plain")
	}

	valid := "\x1b[1;34m╭─ [ TITULO ] ─╮\n│ [OK] █░▁▂▃▄▅▆▇█\t| / - \\\n╰──────────────╯\x1b[0m"
	if err := ui.ValidateRNF02(valid); err != nil {
		t.Fatalf("ValidateRNF02 rejected valid RNF-02 output: %v", err)
	}

	invalidSamples := []struct {
		name string
		text string
	}{
		{name: "emoji", text: "Cofre: 🔒"},
		{name: "accented latin", text: "INÍCIO"},
		{name: "dingbat checkmark", text: "[✓]"},
		{name: "braille spinner", text: "Loading ⠋"},
		{name: "geometric circle outside U+259F", text: "Ollama: ●"},
		{name: "geometric triangle outside U+259F", text: "▸ Item"},
	}
	for _, tc := range invalidSamples {
		t.Run(tc.name, func(t *testing.T) {
			if err := ui.ValidateRNF02(tc.text); err == nil {
				t.Fatalf("ValidateRNF02(%q) returned nil, expected error", tc.text)
			}
		})
	}
}
