package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/BurntSushi/toml"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"tui-workspace/configs"
)

// ThemeMeta holds top-level metadata and behavioral flags from theme.toml.
type ThemeMeta struct {
	Name             string `toml:"name"`
	Fallback16Colors bool   `toml:"fallback_16_colors"`
	MaxReadingWidth  int    `toml:"max_reading_width"`
}

// Palette defines all semantic surface, text, context, and state color tokens.
type Palette struct {
	BgBase        string `toml:"bg_base"`
	BgSurface     string `toml:"bg_surface"`
	BorderMuted   string `toml:"border_muted"`
	BorderFocus   string `toml:"border_focus"`
	TextPrimary   string `toml:"text_primary"`
	TextSecondary string `toml:"text_secondary"`
	TextMuted     string `toml:"text_muted"`
	CtxPsi        string `toml:"ctx_psi"`
	CtxDoc        string `toml:"ctx_doc"`
	CtxDev        string `toml:"ctx_dev"`
	CtxTDAH       string `toml:"ctx_tdah"`
	CtxFiles      string `toml:"ctx_files"`
	StateOK       string `toml:"state_ok"`
	StateWarn     string `toml:"state_warn"`
	StateErr      string `toml:"state_err"`
	StateAI       string `toml:"state_ai"`
}

// ThemeBorders configures border styles for inactive cards, active cards, and modals.
type ThemeBorders struct {
	Inactive string `toml:"inactive"`
	Active   string `toml:"active"`
	Modal    string `toml:"modal"`
}

type paletteSection struct {
	TrueColor Palette `toml:"truecolor"`
	ANSI16    Palette `toml:"ansi16"`
}

type rawTheme struct {
	Meta    ThemeMeta      `toml:"meta"`
	Palette paletteSection `toml:"palette"`
	Borders ThemeBorders   `toml:"borders"`
}

// Theme represents the loaded visual configuration and active color palette.
type Theme struct {
	Meta          ThemeMeta    `toml:"meta"`
	TrueColor     Palette      `toml:"palette.truecolor"`
	ANSI16        Palette      `toml:"palette.ansi16"`
	Borders       ThemeBorders `toml:"borders"`
	ActivePalette Palette      `toml:"-"`
	IsANSI16      bool         `toml:"-"`
}

// DetectANSI16 reports whether the terminal environment should degrade to 16 ANSI colors.
func DetectANSI16(term, colorterm string) bool {
	t := strings.ToLower(strings.TrimSpace(term))
	ct := strings.ToLower(strings.TrimSpace(colorterm))

	if t == "linux" || t == "dumb" || t == "" {
		return true
	}
	return ct != "truecolor" && ct != "24bit"
}

func decodeDefaultRawTheme() (rawTheme, error) {
	var raw rawTheme
	if _, err := toml.Decode(string(configs.DefaultThemeTOML), &raw); err != nil {
		return rawTheme{}, fmt.Errorf("decode embedded default theme: %w", err)
	}
	return raw, nil
}

func defaultThemeInMemory() *Theme {
	raw, err := decodeDefaultRawTheme()
	if err != nil {
		raw = rawTheme{
			Meta: ThemeMeta{
				Name:             "Calm Focus",
				Fallback16Colors: true,
				MaxReadingWidth:  78,
			},
			Palette: paletteSection{
				TrueColor: Palette{
					BgBase:        "#181825",
					BgSurface:     "#242436",
					BorderMuted:   "#45475A",
					BorderFocus:   "#B4BEFE",
					TextPrimary:   "#CDD6F4",
					TextSecondary: "#A6ADC8",
					TextMuted:     "#6C7086",
					CtxPsi:        "#A6E3A1",
					CtxDoc:        "#89B4FA",
					CtxDev:        "#FAB387",
					CtxTDAH:       "#CBA6F7",
					CtxFiles:      "#94E2D5",
					StateOK:       "#A6E3A1",
					StateWarn:     "#F9E2AF",
					StateErr:      "#F38BA8",
					StateAI:       "#F5C2E7",
				},
				ANSI16: Palette{
					BgBase:        "0",
					BgSurface:     "8",
					BorderMuted:   "8",
					BorderFocus:   "12",
					TextPrimary:   "15",
					TextSecondary: "7",
					TextMuted:     "8",
					CtxPsi:        "10",
					CtxDoc:        "12",
					CtxDev:        "11",
					CtxTDAH:       "13",
					CtxFiles:      "14",
					StateOK:       "2",
					StateWarn:     "3",
					StateErr:      "1",
					StateAI:       "13",
				},
			},
			Borders: ThemeBorders{
				Inactive: "rounded",
				Active:   "double",
				Modal:    "double",
			},
		}
	}
	return finalizeTheme(raw)
}

func mergePalette(dst *Palette, fallback Palette) {
	if strings.TrimSpace(dst.BgBase) == "" {
		dst.BgBase = fallback.BgBase
	}
	if strings.TrimSpace(dst.BgSurface) == "" {
		dst.BgSurface = fallback.BgSurface
	}
	if strings.TrimSpace(dst.BorderMuted) == "" {
		dst.BorderMuted = fallback.BorderMuted
	}
	if strings.TrimSpace(dst.BorderFocus) == "" {
		dst.BorderFocus = fallback.BorderFocus
	}
	if strings.TrimSpace(dst.TextPrimary) == "" {
		dst.TextPrimary = fallback.TextPrimary
	}
	if strings.TrimSpace(dst.TextSecondary) == "" {
		dst.TextSecondary = fallback.TextSecondary
	}
	if strings.TrimSpace(dst.TextMuted) == "" {
		dst.TextMuted = fallback.TextMuted
	}
	if strings.TrimSpace(dst.CtxPsi) == "" {
		dst.CtxPsi = fallback.CtxPsi
	}
	if strings.TrimSpace(dst.CtxDoc) == "" {
		dst.CtxDoc = fallback.CtxDoc
	}
	if strings.TrimSpace(dst.CtxDev) == "" {
		dst.CtxDev = fallback.CtxDev
	}
	if strings.TrimSpace(dst.CtxTDAH) == "" {
		dst.CtxTDAH = fallback.CtxTDAH
	}
	if strings.TrimSpace(dst.CtxFiles) == "" {
		dst.CtxFiles = fallback.CtxFiles
	}
	if strings.TrimSpace(dst.StateOK) == "" {
		dst.StateOK = fallback.StateOK
	}
	if strings.TrimSpace(dst.StateWarn) == "" {
		dst.StateWarn = fallback.StateWarn
	}
	if strings.TrimSpace(dst.StateErr) == "" {
		dst.StateErr = fallback.StateErr
	}
	if strings.TrimSpace(dst.StateAI) == "" {
		dst.StateAI = fallback.StateAI
	}
}

func finalizeTheme(raw rawTheme) *Theme {
	t := &Theme{
		Meta:      raw.Meta,
		TrueColor: raw.Palette.TrueColor,
		ANSI16:    raw.Palette.ANSI16,
		Borders:   raw.Borders,
	}

	if t.Meta.Fallback16Colors {
		t.IsANSI16 = DetectANSI16(os.Getenv("TERM"), os.Getenv("COLORTERM"))
	} else {
		t.IsANSI16 = false
	}

	if t.IsANSI16 {
		t.ActivePalette = t.ANSI16
	} else {
		t.ActivePalette = t.TrueColor
	}

	return t
}

func resolveConfigDir(configDir string) (string, error) {
	if strings.TrimSpace(configDir) != "" {
		return configDir, nil
	}
	if xdg := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); xdg != "" {
		return filepath.Join(xdg, "tui-workspace"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve user home dir: %w", err)
	}
	return filepath.Join(home, ".config", "tui-workspace"), nil
}

// LoadTheme loads theme.toml from configDir (or XDG/home config dir when empty).
// When theme.toml does not exist, it creates configDir and writes configs.DefaultThemeTOML.
func LoadTheme(configDir string) (*Theme, error) {
	dir, err := resolveConfigDir(configDir)
	if err != nil {
		return nil, err
	}

	themePath := filepath.Join(dir, "theme.toml")
	if _, err := os.Stat(themePath); err != nil {
		if !os.IsNotExist(err) {
			return nil, fmt.Errorf("stat theme file %s: %w", themePath, err)
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("create theme config dir %s: %w", dir, err)
		}
		if err := os.WriteFile(themePath, configs.DefaultThemeTOML, 0o644); err != nil {
			return nil, fmt.Errorf("write default theme %s: %w", themePath, err)
		}
	}

	data, err := os.ReadFile(themePath)
	if err != nil {
		return nil, fmt.Errorf("read theme file %s: %w", themePath, err)
	}

	defaults, err := decodeDefaultRawTheme()
	if err != nil {
		return nil, err
	}

	parsed := defaults
	if _, err := toml.Decode(string(data), &parsed); err != nil {
		return nil, fmt.Errorf("decode theme file %s: %w", themePath, err)
	}

	if strings.TrimSpace(parsed.Meta.Name) == "" {
		parsed.Meta.Name = defaults.Meta.Name
	}
	if parsed.Meta.MaxReadingWidth <= 0 {
		parsed.Meta.MaxReadingWidth = defaults.Meta.MaxReadingWidth
	}
	if strings.TrimSpace(parsed.Borders.Inactive) == "" {
		parsed.Borders.Inactive = defaults.Borders.Inactive
	}
	if strings.TrimSpace(parsed.Borders.Active) == "" {
		parsed.Borders.Active = defaults.Borders.Active
	}
	if strings.TrimSpace(parsed.Borders.Modal) == "" {
		parsed.Borders.Modal = defaults.Borders.Modal
	}

	mergePalette(&parsed.Palette.TrueColor, defaults.Palette.TrueColor)
	mergePalette(&parsed.Palette.ANSI16, defaults.Palette.ANSI16)

	return finalizeTheme(parsed), nil
}

// ConfigureLipgloss sets lipgloss's global color profile according to the detected terminal capability.
func (t *Theme) ConfigureLipgloss() {
	if t == nil {
		return
	}
	if t.IsANSI16 {
		lipgloss.SetColorProfile(termenv.ANSI)
		return
	}
	lipgloss.SetColorProfile(termenv.TrueColor)
}
