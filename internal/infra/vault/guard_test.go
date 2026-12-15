package vault

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// writeMountsFile grava um arquivo de montagens falso (formato /proc/mounts) em
// diretório temporário e devolve seu caminho.
func writeMountsFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "mounts")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write mounts file: %v", err)
	}
	return path
}

// TestMountGuardDefaults valida os valores padrão para entradas vazias/zero.
func TestMountGuardDefaults(t *testing.T) {
	g := NewMountGuard("", 0, "")
	if g.MountPoint() != DefaultMountPoint {
		t.Fatalf("expected default mount point %q, got %q", DefaultMountPoint, g.MountPoint())
	}
	if g.autoLockDuration != DefaultAutoLockDuration {
		t.Fatalf("expected default autoLockDuration %v, got %v", DefaultAutoLockDuration, g.autoLockDuration)
	}
	if g.mountsFile != DefaultMountsFile {
		t.Fatalf("expected default mountsFile %q, got %q", DefaultMountsFile, g.mountsFile)
	}
}

// TestMountGuardProcMountsScenarios cobre os cenários da barreira de
// isolamento físico (RF-PSI-01): dispositivo separado, mesmo da raiz, ausente,
// escapes octais e erros (fail-closed).
func TestMountGuardProcMountsScenarios(t *testing.T) {
	t.Run("separate device mounted", func(t *testing.T) {
		mounts := writeMountsFile(t, ""+
			"rootfs / rootfs rw 0 0\n"+
			"/dev/nvme0n1p2 / ext4 rw,relatime 0 0\n"+
			"/dev/mapper/cofre_clinico /mnt/cofre_clinico ext4 rw,nosuid,nodev 0 0\n")

		g := NewMountGuard("/mnt/cofre_clinico/", 5*time.Minute, mounts)
		mounted, dev, err := g.IsMountedOnSeparateDevice()
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !mounted {
			t.Fatalf("expected mounted=true, got false (dev=%q)", dev)
		}
		if dev != "/dev/mapper/cofre_clinico" {
			t.Fatalf("expected device /dev/mapper/cofre_clinico, got %q", dev)
		}
	})

	t.Run("same device as root rejected", func(t *testing.T) {
		mounts := writeMountsFile(t, ""+
			"/dev/nvme0n1p2 / ext4 rw,relatime 0 0\n"+
			"/dev/nvme0n1p2 /mnt/cofre_clinico ext4 rw,relatime 0 0\n")

		g := NewMountGuard("/mnt/cofre_clinico", 5*time.Minute, mounts)
		mounted, dev, err := g.IsMountedOnSeparateDevice()
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if mounted {
			t.Fatalf("expected mounted=false when sharing root device, got true (dev=%q)", dev)
		}
		if dev != "/dev/nvme0n1p2" {
			t.Fatalf("expected dev=/dev/nvme0n1p2, got %q", dev)
		}
	})

	t.Run("mountpoint absent", func(t *testing.T) {
		mounts := writeMountsFile(t, ""+
			"/dev/nvme0n1p2 / ext4 rw,relatime 0 0\n"+
			"tmpfs /tmp tmpfs rw,nosuid,nodev 0 0\n")

		g := NewMountGuard("/mnt/cofre_clinico", 5*time.Minute, mounts)
		mounted, dev, err := g.IsMountedOnSeparateDevice()
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if mounted || dev != "" {
			t.Fatalf("expected mounted=false, dev=\"\", got mounted=%v dev=%q", mounted, dev)
		}
	})

	t.Run("escaped spaces in mount point", func(t *testing.T) {
		mounts := writeMountsFile(t, ""+
			"/dev/sda1 / ext4 rw 0 0\n"+
			"/dev/sdb1 /mnt/cofre\\040clinico ext4 rw 0 0\n")

		g := NewMountGuard("/mnt/cofre clinico", 5*time.Minute, mounts)
		mounted, dev, err := g.IsMountedOnSeparateDevice()
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !mounted || dev != "/dev/sdb1" {
			t.Fatalf("expected mounted=true dev=/dev/sdb1, got mounted=%v dev=%q", mounted, dev)
		}
	})

	t.Run("missing mounts file returns error", func(t *testing.T) {
		g := NewMountGuard("/mnt/cofre_clinico", 5*time.Minute, filepath.Join(t.TempDir(), "does-not-exist"))
		mounted, _, err := g.IsMountedOnSeparateDevice()
		if err == nil || mounted {
			t.Fatalf("expected error and mounted=false, got mounted=%v err=%v", mounted, err)
		}
	})

	t.Run("root mount missing returns error when vault entry exists", func(t *testing.T) {
		mounts := writeMountsFile(t, "/dev/sdb1 /mnt/cofre_clinico ext4 rw 0 0\n")
		g := NewMountGuard("/mnt/cofre_clinico", 5*time.Minute, mounts)
		mounted, _, err := g.IsMountedOnSeparateDevice()
		if err == nil || mounted {
			t.Fatalf("expected error when '/' missing, got mounted=%v err=%v", mounted, err)
		}
	})
}

// TestMountGuardAutoLockAndConcurrency valida o auto-lock por inatividade
// (RF-PSI-03) com relógio simulado e exercita acesso concorrente sob -race.
func TestMountGuardAutoLockAndConcurrency(t *testing.T) {
	mounts := writeMountsFile(t, "/dev/sda1 / ext4 rw 0 0\n/dev/sdb1 /mnt/cofre_clinico ext4 rw 0 0\n")
	g := NewMountGuard("/mnt/cofre_clinico", 5*time.Minute, mounts)

	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	var clockMu sync.Mutex
	g.nowFn = func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	}
	advance := func(d time.Duration) {
		clockMu.Lock()
		now = now.Add(d)
		clockMu.Unlock()
	}

	// Inicialmente trancada.
	if g.IsAutoLockExpired() {
		t.Fatalf("expected locked guard not to report expired")
	}
	if secs := g.RemainingLockSeconds(); secs != 0 {
		t.Fatalf("expected 0 remaining seconds when locked, got %d", secs)
	}

	// TouchActivity com a sessão trancada é no-op.
	g.TouchActivity()
	if g.RemainingLockSeconds() != 0 {
		t.Fatalf("expected 0 remaining seconds after TouchActivity while locked")
	}

	// Destranca -> 300s restantes.
	g.MarkUnlocked()
	if g.IsAutoLockExpired() {
		t.Fatalf("expected not expired right after MarkUnlocked")
	}
	if secs := g.RemainingLockSeconds(); secs != 300 {
		t.Fatalf("expected 300 remaining seconds, got %d", secs)
	}

	// Avança 4min; TouchActivity restaura para 300s.
	advance(4 * time.Minute)
	if g.IsAutoLockExpired() {
		t.Fatalf("expected not expired at 4m")
	}
	if secs := g.RemainingLockSeconds(); secs != 60 {
		t.Fatalf("expected 60 remaining seconds at 4m, got %d", secs)
	}
	g.TouchActivity()
	if secs := g.RemainingLockSeconds(); secs != 300 {
		t.Fatalf("expected 300 remaining seconds after TouchActivity, got %d", secs)
	}

	// Avança 5min -> expirada.
	advance(5 * time.Minute)
	if !g.IsAutoLockExpired() {
		t.Fatalf("expected auto-lock expired after 5m")
	}
	if secs := g.RemainingLockSeconds(); secs != 0 {
		t.Fatalf("expected 0 remaining seconds when expired, got %d", secs)
	}

	// TouchActivity após a expiração NÃO pode reviver a sessão expirada.
	g.TouchActivity()
	if !g.IsAutoLockExpired() {
		t.Fatalf("TouchActivity must not un-expire already expired session")
	}

	// MarkLocked zera o estado.
	g.MarkLocked()
	if g.IsAutoLockExpired() || g.RemainingLockSeconds() != 0 {
		t.Fatalf("expected clean state after MarkLocked")
	}

	// Teste de estresse concorrente para o detector -race.
	g.MarkUnlocked()
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				g.TouchActivity()
				_ = g.RemainingLockSeconds()
				_ = g.IsAutoLockExpired()
				_, _, _ = g.IsMountedOnSeparateDevice()
			}
		}()
	}
	wg.Wait()
}

// TestMountGuardVolatileAndPseudoFSRejection valida a rejeição de todos os
// sistemas de arquivos voláteis e pseudo-fs no ponto de montagem do cofre,
// incluindo sobreposição sobre dispositivo de bloco (RF-PSI-01).
func TestMountGuardVolatileAndPseudoFSRejection(t *testing.T) {
	volatileTypes := []string{
		"tmpfs", "ramfs", "overlay", "proc", "sysfs", "devtmpfs",
		"cgroup", "cgroup2", "squashfs", "autofs", "devpts", "mqueue",
		"hugetlbfs", "pstore", "securityfs", "debugfs", "tracefs",
		"TMPFS",
	}

	for _, fsType := range volatileTypes {
		t.Run(fsType, func(t *testing.T) {
			mounts := writeMountsFile(t, fmt.Sprintf(
				"/dev/sda1 / ext4 rw 0 0\n%s /mnt/cofre_clinico %s rw,nosuid,nodev 0 0\n",
				strings.ToLower(fsType), fsType,
			))
			g := NewMountGuard("/mnt/cofre_clinico", 5*time.Minute, mounts)
			mounted, _, err := g.IsMountedOnSeparateDevice()
			if err != nil {
				t.Fatalf("unexpected error for %s: %v", fsType, err)
			}
			if mounted {
				t.Fatalf("expected volatile/pseudo fs %q to be rejected", fsType)
			}
		})
	}

	t.Run("stacked tmpfs over ext4 rejected", func(t *testing.T) {
		mounts := writeMountsFile(t, ""+
			"/dev/sda1 / ext4 rw 0 0\n"+
			"/dev/sdb1 /mnt/cofre_clinico ext4 rw 0 0\n"+
			"tmpfs /mnt/cofre_clinico tmpfs rw 0 0\n")
		g := NewMountGuard("/mnt/cofre_clinico", 5*time.Minute, mounts)
		mounted, _, err := g.IsMountedOnSeparateDevice()
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if mounted {
			t.Fatalf("expected stacked tmpfs mount to be rejected")
		}
	})

	t.Run("root overlay does not break separate block device", func(t *testing.T) {
		mounts := writeMountsFile(t, ""+
			"overlay / overlay rw 0 0\n"+
			"/dev/sdb1 /mnt/cofre_clinico ext4 rw 0 0\n")
		g := NewMountGuard("/mnt/cofre_clinico", 5*time.Minute, mounts)
		mounted, dev, err := g.IsMountedOnSeparateDevice()
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !mounted || dev != "/dev/sdb1" {
			t.Fatalf("expected mounted=true dev=/dev/sdb1, got mounted=%v dev=%q", mounted, dev)
		}
	})
}

// TestMountGuardLongMountsLines valida que linhas longas (> 64 KiB) em
// /proc/mounts são processadas sem erro pelo buffer de 4 MiB (RF-PSI-01, RNF-06).
func TestMountGuardLongMountsLines(t *testing.T) {
	longOpts := strings.Repeat("lowerdir=/var/lib/overlay/layer,", 8000) + "rw"
	mounts := writeMountsFile(t, fmt.Sprintf(
		"overlay /var/lib/containers overlay %s 0 0\n/dev/sda1 / ext4 rw 0 0\n/dev/sdb1 /mnt/cofre_clinico ext4 rw 0 0\n",
		longOpts,
	))
	g := NewMountGuard("/mnt/cofre_clinico", 5*time.Minute, mounts)
	mounted, dev, err := g.IsMountedOnSeparateDevice()
	if err != nil {
		t.Fatalf("expected long mounts line to succeed with 4 MiB buffer, got err: %v", err)
	}
	if !mounted || dev != "/dev/sdb1" {
		t.Fatalf("expected mounted=true dev=/dev/sdb1, got mounted=%v dev=%q", mounted, dev)
	}
}

// TestMountGuardRealSystemChecks valida as proteções de sistema real quando
// mountsFile == DefaultMountsFile (ou forceRealChecks): rejeição de mountPoint
// symlink via os.Lstat, resolução de symlinks /dev/* e comparação de
// syscall.Stat_t.Dev entre "/" e mountPoint contra bind mounts (RF-PSI-01).
func TestMountGuardRealSystemChecks(t *testing.T) {
	t.Run("DefaultMountsFile rejects symlink mountpoint", func(t *testing.T) {
		tmp := t.TempDir()
		realDir := filepath.Join(tmp, "real")
		if err := os.MkdirAll(realDir, 0o700); err != nil {
			t.Fatal(err)
		}
		sym := filepath.Join(tmp, "vault_link")
		if err := os.Symlink(realDir, sym); err != nil {
			t.Fatal(err)
		}
		g := NewMountGuard(sym, 5*time.Minute, DefaultMountsFile)
		mounted, _, err := g.IsMountedOnSeparateDevice()
		if mounted || err == nil {
			t.Fatalf("expected symlink mountpoint rejected with error, got mounted=%v err=%v", mounted, err)
		}
	})

	t.Run("forceRealChecks rejects /dev symlink resolving to root device", func(t *testing.T) {
		tmp := t.TempDir()
		mountDir := filepath.Join(tmp, "vault")
		if err := os.MkdirAll(mountDir, 0o700); err != nil {
			t.Fatal(err)
		}
		mounts := writeMountsFile(t, fmt.Sprintf(
			"/dev/sda1 / ext4 rw 0 0\n/dev/disk/by-uuid/root-alias %s ext4 rw 0 0\n",
			mountDir,
		))
		g := NewMountGuard(mountDir, 5*time.Minute, mounts)
		g.forceRealChecks = true
		g.evalSymlinksFn = func(p string) (string, error) {
			if p == "/dev/disk/by-uuid/root-alias" {
				return "/dev/sda1", nil
			}
			return p, nil
		}
		mounted, dev, err := g.IsMountedOnSeparateDevice()
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if mounted {
			t.Fatalf("expected mounted=false when /dev symlink resolves to root device (dev=%q)", dev)
		}
	})

	t.Run("forceRealChecks rejects root bind mount via syscall.Stat_t.Dev", func(t *testing.T) {
		tmp := t.TempDir()
		mountDir := filepath.Join(tmp, "bind_root")
		if err := os.MkdirAll(mountDir, 0o700); err != nil {
			t.Fatal(err)
		}
		mounts := writeMountsFile(t, fmt.Sprintf(
			"overlay / overlay rw 0 0\n/dev/vda %s ext4 rw 0 0\n",
			mountDir,
		))
		g := NewMountGuard(mountDir, 5*time.Minute, mounts)
		g.forceRealChecks = true

		rootInfo, err := os.Stat("/")
		if err != nil {
			t.Fatalf("stat root: %v", err)
		}
		dirInfo, err := os.Stat(mountDir)
		if err != nil {
			t.Fatalf("stat mountDir: %v", err)
		}
		rootStat := rootInfo.Sys().(*syscall.Stat_t)
		dirStat := dirInfo.Sys().(*syscall.Stat_t)
		if rootStat.Dev != dirStat.Dev {
			// Caso /tmp esteja em particao distinta de "/", força o FileInfo raiz para exercitar a checagem Stat_t.Dev.
			g.statFn = func(string) (os.FileInfo, error) {
				return rootInfo, nil
			}
		}

		mounted, _, err := g.IsMountedOnSeparateDevice()
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if mounted {
			t.Fatalf("expected bind mount sharing '/' Stat_t.Dev to be rejected")
		}
	})

	t.Run("resolveDevPath resolves real /dev symlink", func(t *testing.T) {
		tmp := t.TempDir()
		target := filepath.Join(tmp, "dm-0")
		if err := os.WriteFile(target, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		link := filepath.Join(tmp, "mapper-vault")
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
		got := resolveDevPath("/dev/mapper/vault", func(p string) (string, error) {
			if p == "/dev/mapper/vault" {
				return filepath.EvalSymlinks(link)
			}
			return filepath.EvalSymlinks(p)
		})
		if got != target {
			t.Fatalf("expected resolved path %q, got %q", target, got)
		}
	})
}
