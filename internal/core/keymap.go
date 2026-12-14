package core

import tea "github.com/charmbracelet/bubbletea"

// GlobalAction represents a top-level keyboard action handled by App.
type GlobalAction int

const (
	ActionNone GlobalAction = iota
	ActionQuit
	ActionSwitchTab
	ActionPrevTab
	ActionNextTab
	ActionQuickCapture
	ActionPalette
	ActionToggleTunnel
	ActionHelp
)

const (
	KeyQuitCtrlC         = "ctrl+c"
	KeyQuitCtrlQ         = "ctrl+q"
	KeyPrevTab           = "f9"
	KeyNextTab           = "f10"
	KeyQuickCaptureAt    = "ctrl+@"
	KeyQuickCaptureSpace = "ctrl+space"
	KeyQuickCaptureBlank = "ctrl+ "
	KeyPalette           = "ctrl+k"
	KeyTunnelF11         = "f11"
	KeyTunnelCtrlF       = "ctrl+f"
	KeyHelp              = "?"
)

// ParseAltTabIndex extracts a 0-based module index (0..6) from Alt+1..Alt+7
// (including Esc followed by 1..7, which Bubble Tea decodes as alt+1..alt+7).
func ParseAltTabIndex(msg tea.KeyMsg) (int, bool) {
	if msg.Alt && msg.Type == tea.KeyRunes && len(msg.Runes) == 1 {
		r := msg.Runes[0]
		if r >= '1' && r <= '7' {
			return int(r - '1'), true
		}
	}
	s := msg.String()
	if len(s) == 5 && s[:4] == "alt+" && s[4] >= '1' && s[4] <= '7' {
		return int(s[4] - '1'), true
	}
	return 0, false
}

// IsQuickCaptureKey reports whether msg triggers TDAH Quick Capture (Ctrl+Space).
func IsQuickCaptureKey(msg tea.KeyMsg) bool {
	if msg.Type == tea.KeyCtrlAt {
		return true
	}
	switch msg.String() {
	case KeyQuickCaptureAt, KeyQuickCaptureSpace, KeyQuickCaptureBlank:
		return true
	default:
		return false
	}
}

// IsPaletteKey reports whether msg triggers the Command Palette (Ctrl+K).
func IsPaletteKey(msg tea.KeyMsg) bool {
	return msg.Type == tea.KeyCtrlK || msg.String() == KeyPalette
}

// IsTunnelKey reports whether msg toggles Tunnel Mode (F11 or Ctrl+F).
func IsTunnelKey(msg tea.KeyMsg) bool {
	if msg.Type == tea.KeyF11 || msg.Type == tea.KeyCtrlF {
		return true
	}
	s := msg.String()
	return s == KeyTunnelF11 || s == KeyTunnelCtrlF
}

// IsPrevTabKey reports whether msg switches to the previous tab (F9).
func IsPrevTabKey(msg tea.KeyMsg) bool {
	return msg.Type == tea.KeyF9 || msg.String() == KeyPrevTab
}

// IsNextTabKey reports whether msg switches to the next tab (F10).
func IsNextTabKey(msg tea.KeyMsg) bool {
	return msg.Type == tea.KeyF10 || msg.String() == KeyNextTab
}

// IsQuitKey reports whether msg terminates the application (Ctrl+C or Ctrl+Q).
func IsQuitKey(msg tea.KeyMsg) bool {
	if msg.Type == tea.KeyCtrlC || msg.Type == tea.KeyCtrlQ {
		return true
	}
	s := msg.String()
	return s == KeyQuitCtrlC || s == KeyQuitCtrlQ
}

// IsHelpKey reports whether msg opens the global help modal ('?').
func IsHelpKey(msg tea.KeyMsg) bool {
	if !msg.Alt && msg.Type == tea.KeyRunes && len(msg.Runes) == 1 && msg.Runes[0] == '?' {
		return true
	}
	return msg.String() == KeyHelp
}

// ClassifyGlobalKey classifies a Bubble Tea KeyMsg into a GlobalAction and optional tab index.
func ClassifyGlobalKey(msg tea.KeyMsg) (GlobalAction, int) {
	if IsQuitKey(msg) {
		return ActionQuit, -1
	}
	if idx, ok := ParseAltTabIndex(msg); ok {
		return ActionSwitchTab, idx
	}
	if IsPrevTabKey(msg) {
		return ActionPrevTab, -1
	}
	if IsNextTabKey(msg) {
		return ActionNextTab, -1
	}
	if IsQuickCaptureKey(msg) {
		return ActionQuickCapture, -1
	}
	if IsPaletteKey(msg) {
		return ActionPalette, -1
	}
	if IsTunnelKey(msg) {
		return ActionToggleTunnel, -1
	}
	if IsHelpKey(msg) {
		return ActionHelp, -1
	}
	return ActionNone, -1
}
