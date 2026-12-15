package components

import (
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/charmbracelet/lipgloss"

	"tui-workspace/internal/contracts"
	"tui-workspace/internal/ui"
)

// hasNumericPrefix informa se s já inicia com prefixo numérico seguido de ponto
// (ex.: "1. INICIO"), evitando duplicação da numeração pelo formatModuleBadge.
func hasNumericPrefix(s string) bool {
	s = strings.TrimSpace(s)
	if len(s) < 2 {
		return false
	}
	i := 0
	for i < len(s) && unicode.IsDigit(rune(s[i])) {
		i++
	}
	return i > 0 && i < len(s) && s[i] == '.'
}

// formatModuleBadge formata o selo ASCII do módulo ativo na barra superior
// (ex.: "[1. INICIO]", "[WORKSPACE]"), removendo sequências ANSI de moduleTitle e
// garantindo compatibilidade estrita com RNF-02 (RF-CORE-01).
func formatModuleBadge(activeIdx int, moduleTitle string) string {
	clean := strings.TrimSpace(ui.StripANSI(moduleTitle))
	if clean == "" {
		if activeIdx >= 0 {
			return fmt.Sprintf("[%d]", activeIdx+1)
		}
		return "[WORKSPACE]"
	}
	if strings.HasPrefix(clean, "[") && strings.HasSuffix(clean, "]") {
		return clean
	}
	if activeIdx >= 0 && !hasNumericPrefix(clean) {
		return fmt.Sprintf("[%d. %s]", activeIdx+1, clean)
	}
	return fmt.Sprintf("[%s]", clean)
}

// RenderHeader renderiza a barra de status superior fixa de 1 linha ocupando exatamente
// width colunas com símbolos estritamente compatíveis com RNF-02 (Seção 4.3).
//
// Exibe à esquerda a marca ("WORKSPACE // " ou "WS // " em larguras estreitas), o
// selo do módulo ativo (RF-CORE-01) e eventuais sub-abas (SubTabsProvider); à direita,
// renderiza o cronômetro Pomodoro opcional (RF-TDAH-04), o estado do Cofre Clínico
// ("Cofre: [OPEN] MM:SS", "[LOCK]" ou "[NO-DISK]", conforme RF-PSI-01 e RF-PSI-03),
// a disponibilidade do Ollama local ("Ollama: *" ou "Ollama: off", RNF-06) e o
// relógio atual ("HH:MM"), aplicando truncamento responsivo para SIGWINCH (RNF-04).
func RenderHeader(
	styles *ui.Styles,
	activeIdx int,
	moduleTitle string,
	subTabs string,
	vaultStatus contracts.VaultStatus,
	autoLockSecs int,
	ollamaOnline bool,
	ollamaModel string,
	pomodoroText string,
	now time.Time,
	width int,
) string {
	_ = ollamaModel
	styles = ensureStyles(styles)
	if width <= 0 {
		return ""
	}

	bg := lipgloss.Color(styles.Theme.ActivePalette.BgSurface)
	hdrBase := styles.HeaderBar
	hdrSecondary := styles.TextSecondary.Background(bg)
	hdrMuted := styles.TextMuted.Background(bg)
	hdrTitle := styles.TitleFocused.Background(bg)
	hdrFocus := styles.BorderFocus.Background(bg)
	hdrOK := styles.StateOK.Background(bg)
	hdrWarn := styles.StateWarn.Background(bg)
	hdrErr := styles.StateErr.Background(bg)
	hdrTDAH := styles.CtxTDAH.Background(bg)

	badge := formatModuleBadge(activeIdx, moduleTitle)
	fullBrand := "WORKSPACE // "
	shortBrand := "WS // "
	leftPrefix := hdrSecondary.Render(fullBrand) + hdrFocus.Render(badge)

	cleanSub := strings.TrimSpace(subTabs)
	var renderedSub string
	if cleanSub != "" {
		if strings.Contains(cleanSub, "\x1b") {
			renderedSub = cleanSub
		} else {
			renderedSub = hdrSecondary.Render(cleanSub)
		}
	}

	sep := hdrMuted.Render(" | ")
	var rightSegments []string

	if p := strings.TrimSpace(pomodoroText); p != "" {
		if strings.Contains(p, "\x1b") {
			rightSegments = append(rightSegments, p)
		} else {
			rightSegments = append(rightSegments, hdrTDAH.Render(p))
		}
	}

	switch vaultStatus {
	case contracts.VaultUnlocked:
		if autoLockSecs > 0 {
			mins := autoLockSecs / 60
			secs := autoLockSecs % 60
			rightSegments = append(rightSegments, hdrOK.Render(fmt.Sprintf("Cofre: [OPEN] %02d:%02d", mins, secs)))
		} else {
			rightSegments = append(rightSegments, hdrOK.Render("Cofre: [OPEN]"))
		}
	case contracts.VaultLocked:
		rightSegments = append(rightSegments, hdrErr.Render("Cofre: [LOCK]"))
	default:
		rightSegments = append(rightSegments, hdrWarn.Render("Cofre: [NO-DISK]"))
	}

	if ollamaOnline {
		rightSegments = append(rightSegments, hdrOK.Render("Ollama: *"))
	} else {
		rightSegments = append(rightSegments, hdrMuted.Render("Ollama: off"))
	}

	if !now.IsZero() {
		rightSegments = append(rightSegments, hdrTitle.Render(now.Format("15:04")))
	} else {
		rightSegments = append(rightSegments, hdrTitle.Render("--:--"))
	}

	rightPart := strings.Join(rightSegments, sep)
	rightW := lipgloss.Width(rightPart)
	prefixW := lipgloss.Width(leftPrefix)

	var leftPart string
	if renderedSub != "" {
		candidate := leftPrefix + hdrBase.Render("  ") + renderedSub
		if lipgloss.Width(candidate)+1+rightW <= width {
			leftPart = candidate
		} else {
			availSub := width - prefixW - 2 - 1 - rightW
			if availSub >= 6 {
				leftPart = leftPrefix + hdrBase.Render("  ") + Truncate(renderedSub, availSub)
			} else {
				leftPart = leftPrefix
			}
		}
	} else {
		leftPart = leftPrefix
	}

	leftW := lipgloss.Width(leftPart)
	if leftW+1+rightW <= width {
		gap := width - leftW - rightW
		return leftPart + hdrBase.Render(strings.Repeat(" ", gap)) + rightPart
	}

	// Fallback responsivo quando o terminal é muito estreito: usa shortBrand ou omite a marca para priorizar o selo entre colchetes.
	if width > rightW+4 {
		availLeft := width - rightW - 1
		brand := ""
		if lipgloss.Width(shortBrand)+lipgloss.Width(badge) <= availLeft {
			brand = shortBrand
		} else if availLeft >= 12 {
			brand = shortBrand
		}

		availBadge := availLeft - lipgloss.Width(brand)
		compactBadge := badge
		if lipgloss.Width(compactBadge) > availBadge && availBadge >= 3 {
			innerMax := availBadge - 2 // colchetes [ ... ]
			inner := strings.TrimSuffix(strings.TrimPrefix(badge, "["), "]")
			compactBadge = "[" + Truncate(inner, innerMax) + "]"
		}

		compactLeft := hdrFocus.Render(compactBadge)
		if brand != "" {
			compactLeft = hdrSecondary.Render(brand) + compactLeft
		}
		if lipgloss.Width(compactLeft) > availLeft {
			compactLeft = Truncate(compactLeft, availLeft)
		}
		gap := width - lipgloss.Width(compactLeft) - rightW
		if gap < 0 {
			gap = 0
		}
		return compactLeft + hdrBase.Render(strings.Repeat(" ", gap)) + rightPart
	}

	res := Truncate(leftPart+hdrBase.Render(" ")+rightPart, width)
	if rw := lipgloss.Width(res); rw < width {
		res += hdrBase.Render(strings.Repeat(" ", width-rw))
	}
	return res
}

// RenderFooter renderiza o rodapé dinâmico estilo which-key (Seção 4.1 e 4.3)
// exibindo os atalhos contextuais hints separados por " | " dentro de exatamente
// width colunas visuais, apoiando a operação 100% por teclado (RNF-03) e o
// ajuste responsivo ao redimensionar o terminal (RNF-04).
func RenderFooter(styles *ui.Styles, hints []contracts.KeyHint, width int) string {
	styles = ensureStyles(styles)
	if width <= 0 {
		return ""
	}

	bg := lipgloss.Color(styles.Theme.ActivePalette.BgBase)
	baseStyle := styles.FooterBar
	keyStyle := styles.BorderFocus.Background(bg)
	descStyle := styles.TextSecondary.Background(bg)
	sepStyle := styles.TextMuted.Background(bg)

	sep := sepStyle.Render(" | ")
	sepW := 3

	var b strings.Builder
	curW := 0

	for _, h := range hints {
		k := strings.TrimSpace(h.Key)
		d := strings.TrimSpace(h.Desc)
		if k == "" && d == "" {
			continue
		}

		var item string
		switch {
		case k != "" && d != "":
			item = keyStyle.Render(k) + baseStyle.Render(" ") + descStyle.Render(d)
		case k != "":
			item = keyStyle.Render(k)
		default:
			item = descStyle.Render(d)
		}

		itemW := lipgloss.Width(item)
		if curW == 0 {
			if itemW <= width {
				b.WriteString(item)
				curW = itemW
			} else {
				trunc := Truncate(item, width)
				b.WriteString(trunc)
				curW = lipgloss.Width(trunc)
				break
			}
			continue
		}

		if curW+sepW+itemW <= width {
			b.WriteString(sep)
			b.WriteString(item)
			curW += sepW + itemW
		} else {
			break
		}
	}

	if curW < width {
		b.WriteString(baseStyle.Render(strings.Repeat(" ", width-curW)))
	}

	return b.String()
}
