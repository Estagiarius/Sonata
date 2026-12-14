package files

import (
	"context"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"tui-workspace/internal/contracts"
	"tui-workspace/internal/ui"
)

const defaultVaultMountPoint = "/mnt/cofre_clinico"
const defaultMountsFile = "/proc/mounts"

// Config holds dependencies and options for the Files & Disks workspace module.
type Config struct {
	Styles          *ui.Styles
	Bus             contracts.EventBus
	Bookmarks       contracts.BookmarkStore
	Search          contracts.SearchRegistry
	StartDir        string
	VaultMountPoint string
	MountsFile      string
}

type focusZone int

const (
	focusLeft focusZone = iota
	focusRight
	focusDisks
)

type rightPaneMode int

const (
	rightModeDir rightPaneMode = iota
	rightModePreview
)

type modalMode int

const (
	modalNone modalMode = iota
	modalConfirmDelete
	modalDisks
	modalBookmarks
)

type fileEntry struct {
	Name     string
	Path     string
	IsDir    bool
	IsParent bool
	Size     int64
	ModTime  time.Time
	Ext      string
	Badge    string
}

type paneState struct {
	dir          string
	entries      []fileEntry
	cursor       int
	scrollOffset int
	selected     map[string]bool
	loaded       bool
	loading      bool
	err          string
	reqSeq       uint64
	pendingFocus string
}

type diskEntry struct {
	Name       string
	Device     string
	Mountpoint string
	Size       string
	FSSize     string
	FSUsed     string
	UsePercent float64
	UseText    string
	Mounted    bool
	IsVault    bool
	Source     string
}

type previewKind int

const (
	previewText previewKind = iota
	previewMarkdown
	previewCode
	previewCSV
	previewPDF
	previewDir
	previewBinary
	previewError
)

type previewState struct {
	path         string
	title        string
	kind         previewKind
	lines        []string
	notice       string
	scrollOffset int
	loading      bool
	reqSeq       uint64
}

type opKind string

const (
	opCopy   opKind = "COPIANDO"
	opMove   opKind = "MOVENDO"
	opDelete opKind = "REMOVENDO"
)

type fileOpTarget struct {
	Path  string
	Name  string
	IsDir bool
}

type fileOpJob struct {
	id      uint64
	kind    opKind
	targets []fileOpTarget
	srcDir  string
	destDir string
	srcPane focusZone
	dstPane focusZone
	nextIdx int
}

type bgOpState struct {
	active  bool
	jobID   uint64
	kind    opKind
	done    int
	total   int
	percent float64
	current string
}

// Async TEA messages
type disksLoadedMsg struct {
	seq   uint64
	disks []diskEntry
	err   string
}

type dirLoadedMsg struct {
	pane         focusZone
	seq          uint64
	dir          string
	entries      []fileEntry
	err          string
	pendingFocus string
}

type previewLoadedMsg struct {
	seq    uint64
	path   string
	title  string
	kind   previewKind
	lines  []string
	notice string
}

type fileOpProgressMsg struct {
	job     fileOpJob
	done    int
	total   int
	percent float64
	current string
}

type fileOpDoneMsg struct {
	jobID   uint64
	kind    opKind
	srcDir  string
	destDir string
	srcPane focusZone
	dstPane focusZone
	count   int
	err     string
}

type udisksResultMsg struct {
	device string
	mount  bool
	output string
	err    string
}

type bookmarksLoadedMsg struct {
	items []contracts.FileBookmark
	err   string
}

type bookmarkAddedMsg struct {
	item    contracts.FileBookmark
	indexed bool
	vaulted bool
	err     string
}

type bookmarkRemovedMsg struct {
	id   int64
	path string
	err  string
}

// Module implements contracts.WorkspaceModule and contracts.InputCaptureChecker
// for dual-pane file management, disk mount inspection, and async file preview.
type Module struct {
	cfg    Config
	styles *ui.Styles

	width  int
	height int

	focus     focusZone
	rightMode rightPaneMode
	modal     modalMode

	left  paneState
	right paneState

	disks        []diskEntry
	diskCursor   int
	diskScroll   int
	disksLoading bool
	disksErr     string
	disksReqSeq  uint64

	preview previewState

	bgOp      bgOpState
	nextJobID uint64

	pendingDelete []fileOpTarget
	deletePane    focusZone

	bookmarks      []contracts.FileBookmark
	bookmarkCursor int
	bookmarkScroll int
	nextLocalBmID  int64

	statusMsg string
	statusErr bool

	// Injectable system command runners for tests.
	lsblkRunner     func(ctx context.Context) ([]byte, error)
	pdftotextRunner func(ctx context.Context, path string) ([]byte, error)
	udisksRunner    func(ctx context.Context, mount bool, dev string) (string, error)
}

var (
	_ contracts.WorkspaceModule     = (*Module)(nil)
	_ contracts.InputCaptureChecker = (*Module)(nil)
)

// Compile-time check that tea.Cmd is referenced.
var _ tea.Cmd
