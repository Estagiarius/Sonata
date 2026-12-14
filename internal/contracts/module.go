package contracts

import tea "github.com/charmbracelet/bubbletea"

type ModuleID string

const (
	ModDashboard ModuleID = "dashboard"
	ModCalendar  ModuleID = "calendar"
	ModFiles     ModuleID = "files"
	ModHealthPsi ModuleID = "health_psi"
	ModTeaching  ModuleID = "teaching"
	ModCoding    ModuleID = "coding"
	ModTDAH      ModuleID = "tdah"
)

// KeyHint represents a keyboard shortcut rendered in the dynamic footer (which-key).
type KeyHint struct {
	Key  string
	Desc string
}

// WorkspaceModule is the mandatory interface implemented by every domain module.
type WorkspaceModule interface {
	ID() ModuleID
	Title() string
	ContextColorToken() string // Ex: "ctx_psi", "ctx_doc", "ctx_dev"

	// TEA lifecycle
	Init() tea.Cmd
	Update(msg tea.Msg) (WorkspaceModule, tea.Cmd)
	View(width, height int) string

	// Ergonomic navigation hooks
	OnFocus() tea.Cmd
	OnBlur() tea.Cmd
	ContextualHints() []KeyHint
}

// TunnelCapable may be implemented by modules that support distraction-free Tunnel Mode (F11).
type TunnelCapable interface {
	IsTunnelMode() bool
	SetTunnelMode(active bool)
	RenderTunnelView(width, height int) string
}

// SubTabsProvider may be implemented by modules that render sub-tab indicators in the top header.
type SubTabsProvider interface {
	SubTabsHeader() string
}

// InputCaptureChecker may be implemented by modules with active text inputs so global single-key
// shortcuts (like '?') do not swallow typed characters.
type InputCaptureChecker interface {
	IsCapturingText() bool
}
