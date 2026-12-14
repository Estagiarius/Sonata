package vault

import (
	"bufio"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	DefaultMountPoint       = "/mnt/cofre_clinico"
	DefaultAutoLockDuration = 5 * time.Minute
	DefaultMountsFile       = "/proc/mounts"
)

// MountGuard verifies physical isolation of the clinical vault mountpoint and
// tracks the inactivity auto-lock timer.
type MountGuard struct {
	mu               sync.Mutex
	mountPoint       string
	mountsFile       string
	autoLockDuration time.Duration
	nowFn            func() time.Time

	unlocked     bool
	lastActivity time.Time
}

// NewMountGuard constructs a MountGuard with defaults for empty/non-positive inputs.
func NewMountGuard(mountPoint string, autoLockDuration time.Duration, mountsFile string) *MountGuard {
	mp := strings.TrimSpace(mountPoint)
	if mp == "" {
		mp = DefaultMountPoint
	} else {
		mp = filepath.Clean(mp)
	}

	if autoLockDuration <= 0 {
		autoLockDuration = DefaultAutoLockDuration
	}

	mf := strings.TrimSpace(mountsFile)
	if mf == "" {
		mf = DefaultMountsFile
	}

	return &MountGuard{
		mountPoint:       mp,
		mountsFile:       mf,
		autoLockDuration: autoLockDuration,
		nowFn:            time.Now,
	}
}

// MountPoint returns the configured clinical vault mountpoint path.
func (g *MountGuard) MountPoint() string {
	return g.mountPoint
}

// IsMountedOnSeparateDevice parses mountsFile (e.g. /proc/mounts) and checks
// whether MountPoint is mounted on a block/virtual device distinct from "/".
func (g *MountGuard) IsMountedOnSeparateDevice() (mounted bool, device string, err error) {
	f, err := os.Open(g.mountsFile)
	if err != nil {
		return false, "", fmt.Errorf("open mounts file %s: %w", g.mountsFile, err)
	}
	defer f.Close()

	var rootDev string
	var vaultDev string

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		dev := unescapeMountField(fields[0])
		mp := filepath.Clean(unescapeMountField(fields[1]))
		if mp == "/" {
			rootDev = dev
		}
		if mp == g.mountPoint {
			vaultDev = dev
		}
	}
	if err := scanner.Err(); err != nil {
		return false, "", fmt.Errorf("read mounts file %s: %w", g.mountsFile, err)
	}

	if vaultDev == "" {
		return false, "", nil
	}
	if g.mountPoint == "/" {
		return false, rootDev, nil
	}
	if rootDev == "" {
		return false, "", fmt.Errorf("root filesystem '/' not found in %s", g.mountsFile)
	}
	if vaultDev == rootDev {
		return false, vaultDev, nil
	}
	return true, vaultDev, nil
}

// TouchActivity resets the inactivity auto-lock timer when currently unlocked
// and not yet expired.
func (g *MountGuard) TouchActivity() {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.unlocked || g.isAutoLockExpiredLocked() {
		return
	}
	g.lastActivity = g.nowLocked()
}

// MarkUnlocked marks the vault session as unlocked and starts the inactivity timer.
func (g *MountGuard) MarkUnlocked() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.unlocked = true
	g.lastActivity = g.nowLocked()
}

// MarkLocked clears unlocked state and resets the inactivity timer.
func (g *MountGuard) MarkLocked() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.unlocked = false
	g.lastActivity = time.Time{}
}

// IsAutoLockExpired reports whether an unlocked session has exceeded autoLockDuration.
func (g *MountGuard) IsAutoLockExpired() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.isAutoLockExpiredLocked()
}

// RemainingLockSeconds returns the remaining seconds before auto-lock, or 0 when locked/expired.
func (g *MountGuard) RemainingLockSeconds() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.unlocked || g.lastActivity.IsZero() {
		return 0
	}
	elapsed := g.nowLocked().Sub(g.lastActivity)
	if elapsed < 0 {
		elapsed = 0
	}
	rem := g.autoLockDuration - elapsed
	if rem <= 0 {
		return 0
	}
	secs := int(math.Ceil(rem.Seconds()))
	if secs < 0 {
		return 0
	}
	return secs
}

func (g *MountGuard) isAutoLockExpiredLocked() bool {
	if !g.unlocked {
		return false
	}
	if g.lastActivity.IsZero() {
		return true
	}
	return g.nowLocked().Sub(g.lastActivity) >= g.autoLockDuration
}

func (g *MountGuard) nowLocked() time.Time {
	if g.nowFn != nil {
		return g.nowFn()
	}
	return time.Now()
}

func unescapeMountField(s string) string {
	if !strings.ContainsRune(s, '\\') {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) {
			oct := s[i+1 : i+4]
			if isOctal3(oct) {
				v, err := strconv.ParseUint(oct, 8, 8)
				if err == nil {
					b.WriteByte(byte(v))
					i += 3
					continue
				}
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func isOctal3(s string) bool {
	if len(s) != 3 {
		return false
	}
	for i := 0; i < 3; i++ {
		if s[i] < '0' || s[i] > '7' {
			return false
		}
	}
	return true
}
