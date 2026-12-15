package components_test

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"tui-workspace/internal/contracts"
	"tui-workspace/internal/ui"
	"tui-workspace/internal/ui/components"
)

// assertExactDimensions verifica que rendered possui exatamente wantHeight linhas e
// que cada linha ocupa exatamente wantWidth células visuais (RNF-04).
func assertExactDimensions(t *testing.T, rendered string, wantWidth, wantHeight int) {
	t.Helper()
	lines := strings.Split(rendered, "\n")
	if len(lines) != wantHeight {
		t.Fatalf("line count = %d, want %d\nrendered:\n%s", len(lines), wantHeight, rendered)
	}
	for i, line := range lines {
		if w := lipgloss.Width(line); w != wantWidth {
			t.Fatalf("line %d visual width = %d, want %d\nline: %q", i, w, wantWidth, line)
		}
	}
}

// assertRNF02 garante nos testes de snapshot que rendered passa por ui.ValidateRNF02
// sem conter emojis, Nerd Fonts ou caracteres fora de ASCII/Box-Drawing/Block Elements (RNF-02).
func assertRNF02(t *testing.T, rendered string) {
	t.Helper()
	if err := ui.ValidateRNF02(rendered); err != nil {
		t.Fatalf("RNF-02 validation failed: %v\nrendered:\n%s", err, rendered)
	}
}

// newTestStyles inicializa um *ui.Styles isolado em diretório temporário, alternando
// entre modo TrueColor e modo ANSI16 (TERM=linux) e restaurando o perfil global do
// lipgloss ao final do teste (RNF-01).
func newTestStyles(t *testing.T, ansi16 bool) *ui.Styles {
	t.Helper()
	prev := lipgloss.ColorProfile()
	t.Cleanup(func() {
		lipgloss.SetColorProfile(prev)
	})

	if ansi16 {
		t.Setenv("TERM", "linux")
		t.Setenv("COLORTERM", "")
	} else {
		t.Setenv("TERM", "xterm-256color")
		t.Setenv("COLORTERM", "truecolor")
	}

	theme, err := ui.LoadTheme(t.TempDir())
	if err != nil {
		t.Fatalf("LoadTheme error: %v", err)
	}
	theme.ConfigureLipgloss()
	return ui.NewStyles(theme)
}

// TestRenderCardWidths80And100 valida RenderCard em larguras 80 e 100 tanto em
// TrueColor quanto em ANSI16 (RNF-01), conferindo bordas arredondadas (inativo) e
// duplas (focado com ctx_tdah), conformidade com RNF-02 e composição lado a lado
// sem estourar dimensões (RNF-04, Seção 4.1 e 4.3).
func TestRenderCardWidths80And100(t *testing.T) {
	for _, ansiMode := range []bool{false, true} {
		styles := newTestStyles(t, ansiMode)

		for _, totalWidth := range []int{80, 100} {
			leftW := (totalWidth - 1) / 2
			rightW := totalWidth - 1 - leftW
			cardH := 10

			left := components.RenderCard(
				styles,
				"AGENDA DE HOJE",
				"> [*] 09:00 [PSI] Atendimento - Paciente com nome muito longo para testar truncamento seguro\n  [ ] 14:00 [DOC] Aula Estrut. Dados\n\nCarga: 6.5h / 8.0h [OK]",
				leftW,
				cardH,
				false,
				"",
			)
			right := components.RenderCard(
				styles,
				"FOCO ATUAL (TDAH)",
				"[>] Refatorar parser SQLite\n\n"+components.RenderProgress(styles, 60, 20, "60% (15m/25m)")+"\nProximo passo: testar migration v2",
				rightW,
				cardH,
				true,
				"ctx_tdah",
			)

			assertRNF02(t, left)
			assertRNF02(t, right)
			assertExactDimensions(t, left, leftW, cardH)
			assertExactDimensions(t, right, rightW, cardH)

			plainLeft := ui.StripANSI(left)
			if !strings.HasPrefix(plainLeft, "╭─ [ AGENDA DE HOJE ]") {
				t.Fatalf("inactive card missing rounded header: %q", strings.Split(plainLeft, "\n")[0])
			}
			plainRight := ui.StripANSI(right)
			if !strings.HasPrefix(plainRight, "╔═ [ FOCO ATUAL (TDAH) ]") {
				t.Fatalf("focused card missing double header: %q", strings.Split(plainRight, "\n")[0])
			}

			gridRow := lipgloss.JoinHorizontal(lipgloss.Top, left, " ", right)
			assertRNF02(t, gridRow)
			assertExactDimensions(t, gridRow, totalWidth, cardH)
		}
	}
}

// TestOverlayModalPreservesLayoutAndDimsBackground valida que OverlayModal (usado
// em Ctrl+Space de RF-TDAH-01 e Ctrl+K de RF-CORE-02) preserva dimensões exatas
// 80x24 e 100x30 (RNF-04), cumpre RNF-02 e exibe borda dupla centralizada sobre
// o fundo completo (RF-CORE-05, Seção 4.3).
func TestOverlayModalPreservesLayoutAndDimsBackground(t *testing.T) {
	for _, tc := range []struct {
		width  int
		height int
		modalW int
	}{
		{width: 80, height: 24, modalW: 54},
		{width: 100, height: 30, modalW: 60},
	} {
		styles := newTestStyles(t, false)
		leftW := (tc.width - 1) / 2
		rightW := tc.width - 1 - leftW
		bodyH := tc.height - 2

		bgTop := lipgloss.JoinHorizontal(
			lipgloss.Top,
			components.RenderCard(styles, "INBOX", "Item 1\nItem 2\nItem 3", leftW, bodyH, false, ""),
			" ",
			components.RenderCard(styles, "SISTEMA", "Sono: "+components.RenderSparkline([]float64{6, 7, 5, 6, 7, 8, 6}, 0, 10), rightW, bodyH, false, ""),
		)
		hdr := components.RenderHeader(styles, 0, "INICIO", "", contracts.VaultLocked, 0, true, "llama3:8b", "", time.Date(2026, 12, 14, 19, 25, 0, 0, time.UTC), tc.width)
		ftr := components.RenderFooter(styles, []contracts.KeyHint{{Key: "Tab", Desc: "Painel"}, {Key: "?", Desc: "Ajuda"}}, tc.width)
		bg := hdr + "\n" + bgTop + "\n" + ftr

		overlaid := components.OverlayModal(
			styles,
			bg,
			"CAPTURA RAPIDA TDAH",
			"Digite a tarefa ou ideia (#psi #doc #dev @hoje):\n> [ Revisar testes do core ]\n\n[Enter] Salvar   [Esc] Cancelar",
			tc.width,
			tc.height,
			tc.modalW,
		)

		assertRNF02(t, overlaid)
		assertExactDimensions(t, overlaid, tc.width, tc.height)

		plain := ui.StripANSI(overlaid)
		if !strings.Contains(plain, "╔═ [ CAPTURA RAPIDA TDAH ]") {
			t.Fatalf("expected modal double-border title in overlaid output")
		}
		if !strings.Contains(plain, "[Enter] Salvar") {
			t.Fatalf("expected modal body text in overlaid output")
		}
	}
}

// TestRenderProgressAndSparkline valida RenderProgress (saturação 0..100, blocos █░,
// RF-TDAH-04 e RF-ARQ-03) e RenderSparkline (escala explícita e autoescala com
// blocos ▁..█, RF-PSI-05) sob ValidateRNF02 (RNF-02, Seção 4.3).
func TestRenderProgressAndSparkline(t *testing.T) {
	styles := newTestStyles(t, false)

	bar60 := components.RenderProgress(styles, 60, 20, "60%")
	assertRNF02(t, bar60)
	plain60 := ui.StripANSI(bar60)
	if !strings.HasPrefix(plain60, "████████████░░░░░░░░ 60%") {
		t.Fatalf("RenderProgress(60, 20, \"60%%\") = %q", plain60)
	}

	bar0 := components.RenderProgress(styles, -10, 10, "")
	assertRNF02(t, bar0)
	if ui.StripANSI(bar0) != "░░░░░░░░░░" {
		t.Fatalf("RenderProgress(-10, 10, \"\") = %q", ui.StripANSI(bar0))
	}

	bar100 := components.RenderProgress(styles, 150, 10, "DONE")
	assertRNF02(t, bar100)
	if ui.StripANSI(bar100) != "██████████ DONE" {
		t.Fatalf("RenderProgress(150, 10, \"DONE\") = %q", ui.StripANSI(bar100))
	}

	if got := components.RenderSparkline(nil, 0, 10); got != "" {
		t.Fatalf("expected empty string for empty sparkline, got %q", got)
	}
	spark := components.RenderSparkline([]float64{1, 2, 3, 4, 5, 6, 7, 8}, 1, 8)
	assertRNF02(t, spark)
	if spark != "▁▂▃▄▅▆▇█" {
		t.Fatalf("RenderSparkline = %q, want ▁▂▃▄▅▆▇█", spark)
	}
	autoSpark := components.RenderSparkline([]float64{10, 20, 30}, 0, 0)
	assertRNF02(t, autoSpark)
	if autoSpark != "▁▄█" && autoSpark != "▁▅█" {
		t.Fatalf("unexpected auto-scaled sparkline: %q", autoSpark)
	}
}

// TestRenderHeaderAndFooter valida RenderHeader e RenderFooter em TrueColor e ANSI16
// (RNF-01) nas larguras 80 e 100 (RNF-04), cobrindo os três estados do Cofre Clínico
// ([LOCK], [OPEN] com contagem regressiva, [NO-DISK], RF-PSI-01 e RF-PSI-03), Pomodoro
// (RF-TDAH-04), status do Ollama (RNF-06), rodapé which-key (RNF-03) e RNF-02.
func TestRenderHeaderAndFooter(t *testing.T) {
	now := time.Date(2026, 12, 14, 19, 25, 0, 0, time.UTC)

	for _, ansiMode := range []bool{false, true} {
		styles := newTestStyles(t, ansiMode)

		for _, width := range []int{80, 100} {
			hLocked := components.RenderHeader(styles, 0, "INICIO", "", contracts.VaultLocked, 0, true, "llama3:8b", "", now, width)
			assertRNF02(t, hLocked)
			assertExactDimensions(t, hLocked, width, 1)
			plainLocked := ui.StripANSI(hLocked)
			for _, substr := range []string{"WORKSPACE // [1. INICIO]", "Cofre: [LOCK]", "Ollama: *", "19:25"} {
				if !strings.Contains(plainLocked, substr) {
					t.Fatalf("width=%d locked header missing %q in %q", width, substr, plainLocked)
				}
			}

			hOpen := components.RenderHeader(styles, 3, "SAUDE & PSICOLOGIA", "[1]Prontuarios [2]Saude", contracts.VaultUnlocked, 252, false, "", "", now, width)
			assertRNF02(t, hOpen)
			assertExactDimensions(t, hOpen, width, 1)
			plainOpen := ui.StripANSI(hOpen)
			for _, substr := range []string{"WORKSPACE // [4. SAUDE & PSICOLOGIA]", "Cofre: [OPEN] 04:12", "Ollama: off", "19:25"} {
				if !strings.Contains(plainOpen, substr) {
					t.Fatalf("width=%d open header missing %q in %q", width, substr, plainOpen)
				}
			}

			hPomo := components.RenderHeader(styles, 3, "SAUDE & PSICOLOGIA", "[1]Prontuarios", contracts.VaultUnlocked, 252, false, "", "[>] 15m/25m", now, width)
			assertRNF02(t, hPomo)
			assertExactDimensions(t, hPomo, width, 1)
			plainPomo := ui.StripANSI(hPomo)
			for _, substr := range []string{"[4.", "]", "[>] 15m/25m", "Cofre: [OPEN] 04:12", "Ollama: off", "19:25"} {
				if !strings.Contains(plainPomo, substr) {
					t.Fatalf("width=%d pomo header missing %q in %q", width, substr, plainPomo)
				}
			}
			if width >= 100 && !strings.Contains(plainPomo, "[4. SAUDE & PSICOLOGIA]") {
				t.Fatalf("width=%d expected full title in pomo header: %q", width, plainPomo)
			}

			hNoDisk := components.RenderHeader(styles, 1, "CALENDARIO", "[D]iario [S]emanal [M]ensal", contracts.VaultDiskMissing, 0, true, "", "", now, width)
			assertRNF02(t, hNoDisk)
			assertExactDimensions(t, hNoDisk, width, 1)
			if !strings.Contains(ui.StripANSI(hNoDisk), "Cofre: [NO-DISK]") {
				t.Fatalf("expected Cofre: [NO-DISK] in %q", ui.StripANSI(hNoDisk))
			}

			hints := []contracts.KeyHint{
				{Key: "Tab", Desc: "Alternar Painel"},
				{Key: "Ctrl+Space", Desc: "Captura"},
				{Key: "Ctrl+K", Desc: "Busca"},
				{Key: "Alt+1..7", Desc: "Modulos"},
				{Key: "?", Desc: "Ajuda"},
			}
			ftr := components.RenderFooter(styles, hints, width)
			assertRNF02(t, ftr)
			assertExactDimensions(t, ftr, width, 1)
			plainFtr := ui.StripANSI(ftr)
			if !strings.Contains(plainFtr, " | ") {
				t.Fatalf("expected separator \" | \" in footer %q", plainFtr)
			}
		}
	}
}

// TestRenderZenCenteringWrapAndScroll valida centralização na coluna editorial de 78
// caracteres (Seção 4.1), quebra automática de linha, rolagem via scrollOffset,
// conformidade com RNF-02 e dimensões exatas em 80x24 e 100x30 (RNF-04).
func TestRenderZenCenteringWrapAndScroll(t *testing.T) {
	styles := newTestStyles(t, false)
	content := strings.Join([]string{
		"Linha 1: Este e um paragrafo suficientemente longo para forcar quebra automatica de linha respeitando exatamente o limite editorial de 78 colunas no modo Zen.",
		"Linha 2: Segundo bloco de texto clinico ou nota tecnica.",
		"Linha 3: Terceira linha.",
		"Linha 4: Quarta linha.",
		"Linha 5: Quinta linha.",
	}, "\n")

	for _, tc := range []struct {
		width  int
		height int
	}{
		{width: 80, height: 24},
		{width: 100, height: 30},
	} {
		zen := components.RenderZen(styles, content, tc.width, tc.height, 0, 0)
		assertRNF02(t, zen)
		assertExactDimensions(t, zen, tc.width, tc.height)

		// Verifica a margem de centralização para width == 100 e maxReadingWidth padrão == 78: (100-78)/2 == 11 espaços à esquerda.
		if tc.width == 100 {
			firstLine := ui.StripANSI(strings.Split(zen, "\n")[0])
			if !strings.HasPrefix(firstLine, strings.Repeat(" ", 11)+"Linha 1:") {
				t.Fatalf("expected 11-space centering margin for width=100, got %q", firstLine)
			}
		}

		scrolled := components.RenderZen(styles, content, tc.width, 4, 78, 2)
		assertRNF02(t, scrolled)
		assertExactDimensions(t, scrolled, tc.width, 4)
		if strings.Contains(ui.StripANSI(scrolled), "Linha 1:") {
			t.Fatalf("expected scrolled Zen view at offset 2 to skip Linha 1")
		}
	}
}

// TestSpinnerFrameAndTruncate valida o ciclo ASCII do spinner (incluindo ticks
// negativos) e o truncamento seguro quanto a sequências ANSI e limites reduzidos
// em Truncate (RNF-02 e RNF-04).
func TestSpinnerFrameAndTruncate(t *testing.T) {
	frames := []string{"|", "/", "-", "\\"}
	for i := 0; i < 8; i++ {
		got := components.SpinnerFrame(i)
		assertRNF02(t, got)
		if got != frames[i%4] {
			t.Fatalf("SpinnerFrame(%d) = %q, want %q", i, got, frames[i%4])
		}
	}
	if got := components.SpinnerFrame(-1); got != "\\" {
		t.Fatalf("SpinnerFrame(-1) = %q, want \\", got)
	}

	prev := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	t.Cleanup(func() { lipgloss.SetColorProfile(prev) })

	styles := ui.NewStyles(nil)
	styled := styles.CtxDev.Render("Long development task description")
	trunc := components.Truncate(styled, 12)
	assertRNF02(t, trunc)
	if w := lipgloss.Width(trunc); w > 12 {
		t.Fatalf("Truncate width = %d, want <= 12", w)
	}
	if ui.StripANSI(trunc) != "Long deve..." {
		t.Fatalf("Truncate plain = %q, want %q", ui.StripANSI(trunc), "Long deve...")
	}
	if got := components.Truncate("abcdef", 3); got != "abc" {
		t.Fatalf("Truncate(\"abcdef\", 3) = %q, want %q", got, "abc")
	}
	if got := components.Truncate("abcdef", 0); got != "" {
		t.Fatalf("Truncate(\"abcdef\", 0) = %q, want empty", got)
	}
}
