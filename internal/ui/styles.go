package ui

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/charmbracelet/lipgloss"
)

// Styles holds precompiled lipgloss styles derived from the active Theme palette.
type Styles struct {
	Theme *Theme

	Base          lipgloss.Style
	Surface       lipgloss.Style
	TextPrimary   lipgloss.Style
	TextSecondary lipgloss.Style
	TextMuted     lipgloss.Style
	BorderMuted   lipgloss.Style
	BorderFocus   lipgloss.Style

	TitleFocused lipgloss.Style
	TitleMuted   lipgloss.Style

	CtxPsi   lipgloss.Style
	CtxDoc   lipgloss.Style
	CtxDev   lipgloss.Style
	CtxTDAH  lipgloss.Style
	CtxFiles lipgloss.Style

	StateOK   lipgloss.Style
	StateWarn lipgloss.Style
	StateErr  lipgloss.Style
	StateAI   lipgloss.Style

	HeaderBar   lipgloss.Style
	FooterBar   lipgloss.Style
	SelectedRow lipgloss.Style
	Dimmed      lipgloss.Style
}

// NewStyles compiles all lipgloss styles from t (creating an in-memory default Theme when t is nil).
func NewStyles(t *Theme) *Styles {
	if t == nil {
		t = defaultThemeInMemory()
	}

	p := t.ActivePalette
	if p == (Palette{}) {
		if t.IsANSI16 {
			p = t.ANSI16
		} else {
			p = t.TrueColor
		}
		def := defaultThemeInMemory()
		if t.IsANSI16 {
			mergePalette(&p, def.ANSI16)
		} else {
			mergePalette(&p, def.TrueColor)
		}
	}

	return &Styles{
		Theme: t,

		Base:          lipgloss.NewStyle().Background(lipgloss.Color(p.BgBase)).Foreground(lipgloss.Color(p.TextPrimary)),
		Surface:       lipgloss.NewStyle().Background(lipgloss.Color(p.BgSurface)).Foreground(lipgloss.Color(p.TextPrimary)),
		TextPrimary:   lipgloss.NewStyle().Foreground(lipgloss.Color(p.TextPrimary)),
		TextSecondary: lipgloss.NewStyle().Foreground(lipgloss.Color(p.TextSecondary)),
		TextMuted:     lipgloss.NewStyle().Foreground(lipgloss.Color(p.TextMuted)).Faint(t.IsANSI16),
		BorderMuted:   lipgloss.NewStyle().Foreground(lipgloss.Color(p.BorderMuted)).Faint(t.IsANSI16),
		BorderFocus:   lipgloss.NewStyle().Foreground(lipgloss.Color(p.BorderFocus)).Bold(true),

		TitleFocused: lipgloss.NewStyle().Foreground(lipgloss.Color(p.TextPrimary)).Bold(true),
		TitleMuted:   lipgloss.NewStyle().Foreground(lipgloss.Color(p.TextSecondary)),

		CtxPsi:   lipgloss.NewStyle().Foreground(lipgloss.Color(p.CtxPsi)),
		CtxDoc:   lipgloss.NewStyle().Foreground(lipgloss.Color(p.CtxDoc)),
		CtxDev:   lipgloss.NewStyle().Foreground(lipgloss.Color(p.CtxDev)),
		CtxTDAH:  lipgloss.NewStyle().Foreground(lipgloss.Color(p.CtxTDAH)),
		CtxFiles: lipgloss.NewStyle().Foreground(lipgloss.Color(p.CtxFiles)),

		StateOK:   lipgloss.NewStyle().Foreground(lipgloss.Color(p.StateOK)),
		StateWarn: lipgloss.NewStyle().Foreground(lipgloss.Color(p.StateWarn)),
		StateErr:  lipgloss.NewStyle().Foreground(lipgloss.Color(p.StateErr)),
		StateAI:   lipgloss.NewStyle().Foreground(lipgloss.Color(p.StateAI)),

		HeaderBar:   lipgloss.NewStyle().Background(lipgloss.Color(p.BgSurface)).Foreground(lipgloss.Color(p.TextPrimary)),
		FooterBar:   lipgloss.NewStyle().Background(lipgloss.Color(p.BgBase)).Foreground(lipgloss.Color(p.TextSecondary)),
		SelectedRow: lipgloss.NewStyle().Background(lipgloss.Color(p.BgSurface)).Foreground(lipgloss.Color(p.TextPrimary)).Bold(true),
		Dimmed:      lipgloss.NewStyle().Foreground(lipgloss.Color(p.TextMuted)).Faint(true),
	}
}

// ContextStyle returns the semantic lipgloss style for a context token or domain code.
func (s *Styles) ContextStyle(token string) lipgloss.Style {
	if s == nil {
		return lipgloss.NewStyle()
	}
	switch strings.ToLower(strings.TrimSpace(token)) {
	case "ctx_psi", "ctx.psi", "psi", "health_psi":
		return s.CtxPsi
	case "ctx_doc", "ctx.doc", "doc", "teaching":
		return s.CtxDoc
	case "ctx_dev", "ctx.dev", "dev", "coding":
		return s.CtxDev
	case "ctx_tdah", "ctx.tdah", "tdah", "foco":
		return s.CtxTDAH
	case "ctx_files", "ctx.files", "arq", "files":
		return s.CtxFiles
	default:
		return s.TextSecondary
	}
}

// ContextBadge returns the RNF-02 ASCII bracket badge for a given context identifier.
func (s *Styles) ContextBadge(ctx string) string {
	switch strings.ToUpper(strings.TrimSpace(ctx)) {
	case "PSI", "CTX_PSI", "CTX.PSI", "HEALTH_PSI":
		return "[PSI]"
	case "DOC", "CTX_DOC", "CTX.DOC", "TEACHING":
		return "[DOC]"
	case "DEV", "CTX_DEV", "CTX.DEV", "CODING":
		return "[DEV]"
	case "TDAH", "FOCO", "CTX_TDAH", "CTX.TDAH":
		return "[FOCO]"
	case "ARQ", "FILES", "CTX_FILES", "CTX.FILES":
		return "[ARQ]"
	case "PESSOAL", "PERSONAL":
		return "[PESSOAL]"
	default:
		return "[---]"
	}
}

// StripANSI removes ANSI escape sequences (CSI, OSC, DCS/PM/APC/SOS, and standard ESC sequences).
func StripANSI(s string) string {
	if !strings.ContainsRune(s, '\x1b') {
		return s
	}

	var b strings.Builder
	b.Grow(len(s))

	i := 0
	for i < len(s) {
		if s[i] != '\x1b' {
			b.WriteByte(s[i])
			i++
			continue
		}

		if i+1 >= len(s) {
			i++
			break
		}

		switch s[i+1] {
		case '[': // CSI: ESC [ ... final(0x40..0x7E)
			i += 2
			for i < len(s) {
				c := s[i]
				if c >= 0x40 && c <= 0x7E {
					i++
					break
				}
				if c < 0x20 || c > 0x7E {
					break
				}
				i++
			}
		case ']': // OSC: ESC ] ... BEL(\x07) or ST(ESC \)
			i += 2
			for i < len(s) {
				if s[i] == '\x07' {
					i++
					break
				}
				if s[i] == '\x1b' && i+1 < len(s) && s[i+1] == '\\' {
					i += 2
					break
				}
				i++
			}
		case 'P', 'X', '^', '_': // DCS, SOS, PM, APC terminated by ST or BEL
			i += 2
			for i < len(s) {
				if s[i] == '\x07' {
					i++
					break
				}
				if s[i] == '\x1b' && i+1 < len(s) && s[i+1] == '\\' {
					i += 2
					break
				}
				i++
			}
		default:
			// Standard ESC sequence: zero or more intermediates (0x20..0x2F) followed by final byte (0x30..0x7E)
			i += 2
			for i-1 < len(s) && s[i-1] >= 0x20 && s[i-1] <= 0x2F {
				if i >= len(s) {
					break
				}
				i++
			}
		}
	}

	return b.String()
}

// ValidateRNF02 verifies that s (after stripping ANSI escapes) contains strictly
// printable ASCII (0x20..0x7E), '\n', '\t', Box-Drawing (U+2500..U+257F),
// or Block Elements (U+2580..U+259F).
func ValidateRNF02(s string) error {
	clean := StripANSI(s)
	runeIdx := 0
	for pos := 0; pos < len(clean); {
		r, size := utf8.DecodeRuneInString(clean[pos:])
		if r == utf8.RuneError && size <= 1 {
			return fmt.Errorf("RNF-02 violation at byte %d (rune %d): invalid UTF-8 byte 0x%02X", pos, runeIdx, clean[pos])
		}
		if !isAllowedRNF02Rune(r) {
			return fmt.Errorf("RNF-02 violation at byte %d (rune %d): forbidden rune %q (U+%04X)", pos, runeIdx, r, r)
		}
		pos += size
		runeIdx++
	}
	return nil
}

func isAllowedRNF02Rune(r rune) bool {
	if r == '\n' || r == '\t' {
		return true
	}
	if r >= 0x20 && r <= 0x7E {
		return true
	}
	if r >= 0x2500 && r <= 0x259F {
		return true
	}
	return false
}
