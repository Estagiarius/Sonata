package components_test

import (
	"math"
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

// TestRenderHeaderNilThemeAndNarrowWidths valida que RenderHeader, RenderFooter e
// demais widgets não entram em panic quando styles.Theme == nil e que o fallback
// estreito (availLeft < 12) prioriza compactBadge usando shortBrand ou "" em vez
// de fullBrand, preservando RNF-02 e dimensões exatas (RNF-04, RNF-06).
func TestRenderHeaderNilThemeAndNarrowWidths(t *testing.T) {
	now := time.Date(2026, 12, 14, 19, 25, 0, 0, time.UTC)
	nilThemeStyles := &ui.Styles{}

	hdrNil := components.RenderHeader(nilThemeStyles, 0, "INICIO", "[1]Resumo", contracts.VaultLocked, 0, false, "", "", now, 80)
	assertRNF02(t, hdrNil)
	assertExactDimensions(t, hdrNil, 80, 1)

	ftrNil := components.RenderFooter(nilThemeStyles, []contracts.KeyHint{{Key: "Tab", Desc: "Painel"}}, 80)
	assertRNF02(t, ftrNil)
	assertExactDimensions(t, ftrNil, 80, 1)

	cardNil := components.RenderCard(nilThemeStyles, "TITULO", "Corpo", 30, 5, true, "")
	assertRNF02(t, cardNil)
	assertExactDimensions(t, cardNil, 30, 5)

	zenNil := components.RenderZen(nilThemeStyles, "Leitura sem tema", 40, 4, 0, 0)
	assertRNF02(t, zenNil)
	assertExactDimensions(t, zenNil, 40, 4)

	styles := newTestStyles(t, false)
	// rightPart: "Cofre: [LOCK] | Ollama: off | 19:25" = 35 células.
	const rightW = 35
	for _, availLeft := range []int{11, 10, 8, 5, 4} {
		w := rightW + 1 + availLeft
		h := components.RenderHeader(styles, 3, "SAUDE & PSICOLOGIA", "", contracts.VaultLocked, 0, false, "", "", now, w)
		assertRNF02(t, h)
		assertExactDimensions(t, h, w, 1)
		plain := ui.StripANSI(h)
		if strings.Contains(plain, "WORKSPACE") || strings.Contains(plain, "WS //") {
			t.Fatalf("availLeft=%d width=%d expected compactBadge without brand prefix, got %q", availLeft, w, plain)
		}
		if !strings.HasPrefix(plain, "[4.") || !strings.Contains(plain, "]") {
			t.Fatalf("availLeft=%d width=%d expected preserved compactBadge [4...], got %q", availLeft, w, plain)
		}
	}

	// Quando shortBrand + badge curto cabem em availLeft < 12, shortBrand é mantido com badge completo.
	wShort := rightW + 1 + 10
	hShort := components.RenderHeader(styles, 3, "", "", contracts.VaultLocked, 0, false, "", "", now, wShort)
	assertRNF02(t, hShort)
	assertExactDimensions(t, hShort, wShort, 1)
	if plain := ui.StripANSI(hShort); !strings.HasPrefix(plain, "WS // [4]") {
		t.Fatalf("expected shortBrand + [4] when it fits in availLeft=10, got %q", plain)
	}

	// Em availLeft == 12, usa shortBrand ("WS // ") + compactBadge.
	w12 := rightW + 1 + 12
	h12 := components.RenderHeader(styles, 3, "SAUDE & PSICOLOGIA", "", contracts.VaultLocked, 0, false, "", "", now, w12)
	assertRNF02(t, h12)
	assertExactDimensions(t, h12, w12, 1)
	if plain := ui.StripANSI(h12); !strings.HasPrefix(plain, "WS // [4.") {
		t.Fatalf("availLeft=12 expected shortBrand + compactBadge, got %q", plain)
	}

	// Largura extremamente estreita (menor que rightW + 4) ainda respeita dimensões e RNF-02.
	hTiny := components.RenderHeader(styles, 0, "INICIO", "", contracts.VaultLocked, 0, false, "", "", now, 15)
	assertRNF02(t, hTiny)
	assertExactDimensions(t, hTiny, 15, 1)
}

// TestRenderCardTopBorderCRAndSGRPadding valida a remoção de '\r' em renderCardTopBorder
// e o fechamento de '\x1b[0m' antes dos espaços de padding quando linhas chegam com
// estilo SGR aberto, impedindo vazamento de cor de fundo no preenchimento (RNF-01, RNF-02, RNF-04).
func TestRenderCardTopBorderCRAndSGRPadding(t *testing.T) {
	styles := newTestStyles(t, false)

	cardCR := components.RenderCard(styles, "TITULO\r\nCOM\rCR", "Conteudo", 36, 5, false, "")
	assertRNF02(t, cardCR)
	assertExactDimensions(t, cardCR, 36, 5)
	if strings.Contains(cardCR, "\r") {
		t.Fatalf("RenderCard output must not contain carriage return: %q", cardCR)
	}

	singleOpen := components.RenderCard(styles, "BG", "\x1b[48;2;36;36;54mcurta", 30, 5, false, "")
	assertRNF02(t, singleOpen)
	assertExactDimensions(t, singleOpen, 30, 5)
	row1 := strings.Split(singleOpen, "\n")[1]
	if !strings.Contains(row1, "48;2;36;36;54") {
		t.Fatalf("expected background SGR in row 1: %q", row1)
	}
	if !strings.Contains(row1, "curta\x1b[0m ") {
		t.Fatalf("expected \\x1b[0m immediately before padding spaces in row 1, got %q", row1)
	}

	multiOpen := components.RenderCard(styles, "MULTI", "\x1b[48;2;36;36;54mlinha 1\nlinha 2\x1b[0m", 30, 5, true, "")
	assertRNF02(t, multiOpen)
	assertExactDimensions(t, multiOpen, 30, 5)
	multiRows := strings.Split(multiOpen, "\n")
	for idx, text := range []string{"linha 1", "linha 2"} {
		row := multiRows[idx+1]
		if !strings.Contains(row, "48;2;36;36;54") {
			t.Fatalf("expected propagated background SGR on card row %d: %q", idx+1, row)
		}
		if !strings.Contains(row, text+"\x1b[0m ") {
			t.Fatalf("expected \\x1b[0m before padding on card row %d: %q", idx+1, row)
		}
	}
}

// TestOverlayModalAndRenderZenSGRWrapAndScroll valida a propagação de estado SGR
// ativo após quebra com ansi.Wrap em OverlayModal e RenderZen (incluindo scroll),
// fechamento antes do padding sem vazar fundo e aplicação de TextPrimary em
// continuações que só continham '\x1b[0m' (RNF-01, RNF-02, RNF-04).
func TestOverlayModalAndRenderZenSGRWrapAndScroll(t *testing.T) {
	styles := newTestStyles(t, false)

	modalBody := styles.SelectedRow.Render("palavra1 palavra2 palavra3 palavra4 palavra5 palavra6")
	modalOut := components.OverlayModal(styles, "", "MODAL SGR", modalBody, 60, 14, 24)
	assertRNF02(t, modalOut)
	assertExactDimensions(t, modalOut, 60, 14)

	modalLines := strings.Split(modalOut, "\n")
	seenWords := 0
	for _, line := range modalLines {
		plain := ui.StripANSI(line)
		if !strings.Contains(plain, "palavra") {
			continue
		}
		seenWords++
		if !strings.Contains(line, "48;2;36;36;54") {
			t.Fatalf("modal wrapped line lost background SGR: %q", line)
		}
		if !strings.Contains(line, "\x1b[0m ") {
			t.Fatalf("modal wrapped line leaked background into padding: %q", line)
		}
	}
	if seenWords < 2 {
		t.Fatalf("expected modal body to wrap across >= 2 lines, saw %d\n%s", seenWords, ui.StripANSI(modalOut))
	}

	zenBody := styles.SelectedRow.Render("alfa beta gama delta epsilon zeta")
	for _, offset := range []int{0, 1} {
		zen := components.RenderZen(styles, zenBody, 30, 6, 14, offset)
		assertRNF02(t, zen)
		assertExactDimensions(t, zen, 30, 6)

		foundStyledLine := false
		for _, line := range strings.Split(zen, "\n") {
			plain := strings.TrimSpace(ui.StripANSI(line))
			if plain == "" {
				continue
			}
			foundStyledLine = true
			if !strings.Contains(line, "48;2;36;36;54") {
				t.Fatalf("RenderZen (offset=%d) lost SGR on wrapped line: %q", offset, line)
			}
			if !strings.Contains(line, "\x1b[0m ") {
				t.Fatalf("RenderZen (offset=%d) leaked SGR into padding: %q", offset, line)
			}
		}
		if !foundStyledLine {
			t.Fatalf("RenderZen (offset=%d) expected styled content lines", offset)
		}
	}

	// Continuação após reset ou linha contendo apenas "\x1b[0m" deve receber TextPrimary.
	splitAfterReset := styles.CtxDev.Render("aaaaa") + "bbbbb"
	zenReset := components.RenderZen(styles, splitAfterReset, 20, 4, 5, 0)
	assertRNF02(t, zenReset)
	assertExactDimensions(t, zenReset, 20, 4)
	zenResetLines := strings.Split(zenReset, "\n")
	wantPrimary := styles.TextPrimary.Render("bbbbb")
	if !strings.Contains(zenResetLines[1], wantPrimary) {
		t.Fatalf("expected RenderZen continuation after reset to receive TextPrimary (%q), got %q", wantPrimary, zenResetLines[1])
	}

	trailingResetOnly := components.RenderZen(styles, "primeira\nsegunda\x1b[0m", 30, 4, 20, 0)
	assertRNF02(t, trailingResetOnly)
	assertExactDimensions(t, trailingResetOnly, 30, 4)
	wantSecond := styles.TextPrimary.Render("segunda")
	if !strings.Contains(strings.Split(trailingResetOnly, "\n")[1], wantSecond) {
		t.Fatalf("expected RenderZen line with only trailing \\x1b[0m to receive TextPrimary (%q), got %q", wantSecond, trailingResetOnly)
	}
}

// TestRenderSparklineNaNAndInf valida o tratamento seguro de math.NaN e ±math.Inf em
// values, minVal e maxVal em RenderSparkline, mapeando -Inf para '▁' e +Inf para '█'
// sem produzir glifos inválidos fora do RNF-02 (RF-PSI-05, RNF-02, RNF-06).
func TestRenderSparklineNaNAndInf(t *testing.T) {
	explicit := components.RenderSparkline([]float64{math.Inf(-1), 0, 5, 10, math.Inf(1), math.NaN()}, 0, 10)
	assertRNF02(t, explicit)
	runes := []rune(explicit)
	if len(runes) != 6 {
		t.Fatalf("explicit sparkline rune len = %d, want 6 (%q)", len(runes), explicit)
	}
	if runes[0] != '▁' || runes[4] != '█' {
		t.Fatalf("expected -Inf -> ▁ and +Inf -> █, got %q", explicit)
	}

	autoInf := components.RenderSparkline([]float64{math.Inf(-1), 2, 6, 10, math.Inf(1)}, 0, 0)
	assertRNF02(t, autoInf)
	autoRunes := []rune(autoInf)
	if len(autoRunes) != 5 || autoRunes[0] != '▁' || autoRunes[1] != '▁' || autoRunes[3] != '█' || autoRunes[4] != '█' {
		t.Fatalf("unexpected auto-scaled sparkline with ±Inf: %q", autoInf)
	}

	for _, bounds := range []struct {
		min float64
		max float64
	}{
		{math.NaN(), 10},
		{0, math.NaN()},
		{math.NaN(), math.NaN()},
		{math.Inf(-1), math.Inf(1)},
		{0, math.Inf(1)},
		{math.Inf(-1), 10},
	} {
		got := components.RenderSparkline([]float64{1, 5, 9}, bounds.min, bounds.max)
		assertRNF02(t, got)
		rs := []rune(got)
		if len(rs) != 3 || rs[0] != '▁' || rs[2] != '█' {
			t.Fatalf("RenderSparkline({1,5,9}, %v, %v) = %q, want min ▁ and max █", bounds.min, bounds.max, got)
		}
	}

	allNonFinite := components.RenderSparkline([]float64{math.Inf(-1), math.NaN(), math.Inf(1)}, math.NaN(), math.Inf(1))
	assertRNF02(t, allNonFinite)
	nonFiniteRunes := []rune(allNonFinite)
	if len(nonFiniteRunes) != 3 || nonFiniteRunes[0] != '▁' || nonFiniteRunes[2] != '█' {
		t.Fatalf("unexpected all-non-finite sparkline: %q", allNonFinite)
	}

	extremeFinite := components.RenderSparkline([]float64{-math.MaxFloat64, 0, math.MaxFloat64}, -math.MaxFloat64, math.MaxFloat64)
	assertRNF02(t, extremeFinite)
	extremeRunes := []rune(extremeFinite)
	if len(extremeRunes) != 3 || extremeRunes[0] != '▁' || extremeRunes[2] != '█' {
		t.Fatalf("unexpected extreme finite sparkline: %q", extremeFinite)
	}
}
