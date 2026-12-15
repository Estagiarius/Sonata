package vault

import (
	"bufio"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Valores padrão usados quando a configuração não é informada.
const (
	// DefaultMountPoint é o ponto de montagem obrigatório do volume do cofre clínico (RF-PSI-01).
	DefaultMountPoint = "/mnt/cofre_clinico"
	// DefaultAutoLockDuration é o tempo de inatividade padrão antes do auto-lock (RF-PSI-03).
	DefaultAutoLockDuration = 5 * time.Minute
	// DefaultMountsFile é a fonte da tabela de montagens do kernel consultada pela guarda.
	DefaultMountsFile = "/proc/mounts"
	// mountsScannerInitBuf define o tamanho inicial do buffer de leitura de mountsFile (64 KiB, RNF-06).
	mountsScannerInitBuf = 64 * 1024
	// mountsScannerMaxBuf define o limite máximo de linha em mountsFile (4 MiB, RF-PSI-01).
	mountsScannerMaxBuf = 4 * 1024 * 1024
)

// volatileFSTypes lista sistemas de arquivos voláteis e pseudo-fs rejeitados para o cofre clínico (RF-PSI-01).
var volatileFSTypes = map[string]bool{
	"tmpfs":      true,
	"ramfs":      true,
	"overlay":    true,
	"proc":       true,
	"sysfs":      true,
	"devtmpfs":   true,
	"cgroup":     true,
	"cgroup2":    true,
	"squashfs":   true,
	"autofs":     true,
	"devpts":     true,
	"mqueue":     true,
	"hugetlbfs":  true,
	"pstore":     true,
	"securityfs": true,
	"debugfs":    true,
	"tracefs":    true,
}

// MountGuard verifica o isolamento físico do ponto de montagem do cofre clínico
// (RF-PSI-01) e controla o temporizador de auto-lock por inatividade
// (RF-PSI-03). É seguro para uso concorrente: mu protege todo o estado mutável
// (unlocked e lastActivity). Não executa criptografia; apenas atua como barreira.
type MountGuard struct {
	mu               sync.Mutex // protege unlocked e lastActivity contra corridas de dados
	mountPoint       string
	mountsFile       string
	autoLockDuration time.Duration
	nowFn            func() time.Time // relógio injetável para testes determinísticos
	// forceRealChecks força validações reais de sistema em testes unitários (RF-PSI-01).
	forceRealChecks bool
	// lstatFn permite injetar os.Lstat determinístico em testes do MountGuard (RF-PSI-01).
	lstatFn func(string) (os.FileInfo, error)
	// statFn permite injetar os.Stat determinístico em testes do MountGuard (RF-PSI-01).
	statFn func(string) (os.FileInfo, error)
	// evalSymlinksFn permite injetar filepath.EvalSymlinks em testes de caminhos /dev/* (RF-PSI-01).
	evalSymlinksFn func(string) (string, error)

	unlocked     bool      // sessão clínica destrancada?
	lastActivity time.Time // instante da última atividade; zero quando trancado
}

// NewMountGuard constrói um MountGuard aplicando os valores padrão para entradas
// vazias ou não positivas. O ponto de montagem é normalizado com filepath.Clean.
// A guarda inicia trancada (RF-PSI-01, RF-PSI-03).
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

// MountPoint devolve o caminho (normalizado) do ponto de montagem do cofre clínico.
func (g *MountGuard) MountPoint() string {
	return g.mountPoint
}

// IsMountedOnSeparateDevice lê mountsFile (ex.: /proc/mounts) e verifica se
// MountPoint está montado em um dispositivo de bloco/persistente distinto de "/"
// (RF-PSI-01). Rejeita sistemas de arquivos voláteis/pseudo-fs e, quando
// mountsFile == DefaultMountsFile, rejeita mountPoint symlink, resolve symlinks
// de /dev/* antes de comparar dispositivos e compara syscall.Stat_t.Dev entre "/"
// e MountPoint para barrar bind mounts da partição raiz.
func (g *MountGuard) IsMountedOnSeparateDevice() (mounted bool, device string, err error) {
	f, err := os.Open(g.mountsFile)
	if err != nil {
		return false, "", fmt.Errorf("open mounts file %s: %w", g.mountsFile, err)
	}
	defer f.Close()

	var rootDev string
	var vaultDev string
	var vaultFSType string

	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, mountsScannerInitBuf), mountsScannerMaxBuf)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 3 {
			continue
		}
		dev := unescapeMountField(fields[0])
		mp := filepath.Clean(unescapeMountField(fields[1]))
		fsType := unescapeMountField(fields[2])
		if mp == "/" {
			rootDev = dev
		}
		if mp == g.mountPoint {
			vaultDev = dev
			vaultFSType = fsType
		}
	}
	if err := scanner.Err(); err != nil {
		return false, "", fmt.Errorf("read mounts file %s: %w", g.mountsFile, err)
	}

	isRealSystem := g.mountsFile == DefaultMountsFile || g.forceRealChecks
	var mountLstatInfo os.FileInfo
	var mountLstatErr error
	if isRealSystem {
		lstat := os.Lstat
		if g.lstatFn != nil {
			lstat = g.lstatFn
		}
		mountLstatInfo, mountLstatErr = lstat(g.mountPoint)
		if mountLstatErr == nil {
			if mountLstatInfo.Mode()&os.ModeSymlink != 0 {
				return false, "", fmt.Errorf("mountpoint %s must not be a symlink", g.mountPoint)
			}
			if !mountLstatInfo.IsDir() {
				return false, "", fmt.Errorf("mountpoint %s is not a directory", g.mountPoint)
			}
		} else if !os.IsNotExist(mountLstatErr) {
			return false, "", fmt.Errorf("lstat mountpoint %s: %w", g.mountPoint, mountLstatErr)
		}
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
	if isVolatileFSType(vaultFSType) {
		return false, "", nil
	}

	if isRealSystem {
		if mountLstatErr != nil {
			return false, "", fmt.Errorf("mountpoint %s not accessible: %w", g.mountPoint, mountLstatErr)
		}

		evalSymlinks := filepath.EvalSymlinks
		if g.evalSymlinksFn != nil {
			evalSymlinks = g.evalSymlinksFn
		}
		resolvedRoot := resolveDevPath(rootDev, evalSymlinks)
		resolvedVault := resolveDevPath(vaultDev, evalSymlinks)
		if resolvedVault == resolvedRoot {
			return false, resolvedVault, nil
		}

		stat := os.Stat
		if g.statFn != nil {
			stat = g.statFn
		}
		rootInfo, rErr := stat("/")
		if rErr != nil {
			return false, "", fmt.Errorf("stat root '/': %w", rErr)
		}
		mountInfo, mErr := stat(g.mountPoint)
		if mErr != nil {
			return false, "", fmt.Errorf("stat mountpoint %s: %w", g.mountPoint, mErr)
		}
		rootStat, okRoot := rootInfo.Sys().(*syscall.Stat_t)
		mountStat, okMount := mountInfo.Sys().(*syscall.Stat_t)
		if !okRoot || !okMount {
			return false, "", errors.New("unable to inspect device id via syscall.Stat_t")
		}
		if rootStat.Dev == mountStat.Dev {
			return false, vaultDev, nil
		}
		return true, vaultDev, nil
	}

	if vaultDev == rootDev {
		return false, vaultDev, nil
	}
	return true, vaultDev, nil
}

// TouchActivity reinicia o temporizador de auto-lock quando a sessão está
// destrancada e ainda não expirou. É no-op se trancada ou expirada, de modo que
// uma sessão expirada jamais é revivida por atividade tardia (RF-PSI-03).
func (g *MountGuard) TouchActivity() {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.unlocked || g.isAutoLockExpiredLocked() {
		return
	}
	g.lastActivity = g.nowLocked()
}

// MarkUnlocked marca a sessão do cofre como destrancada e inicia o temporizador
// de inatividade. Deve ser chamado apenas após a barreira de montagem e a
// autenticação serem satisfeitas.
func (g *MountGuard) MarkUnlocked() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.unlocked = true
	g.lastActivity = g.nowLocked()
}

// MarkLocked limpa o estado destrancado e zera o temporizador de inatividade
// (RF-PSI-03). A limpeza de dados sensíveis em RAM é responsabilidade do chamador.
func (g *MountGuard) MarkLocked() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.unlocked = false
	g.lastActivity = time.Time{}
}

// IsAutoLockExpired informa se uma sessão destrancada excedeu autoLockDuration
// sem atividade (RF-PSI-03). Sessão trancada nunca é considerada expirada.
func (g *MountGuard) IsAutoLockExpired() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.isAutoLockExpiredLocked()
}

// RemainingLockSeconds devolve os segundos restantes (arredondados para cima)
// antes do auto-lock, ou 0 quando trancada/expirada. Útil para exibir a
// contagem regressiva na interface.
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

// isAutoLockExpiredLocked avalia a expiração; o chamador DEVE manter g.mu.
// Destrancada sem lastActivity é tratada como expirada (fail-closed).
func (g *MountGuard) isAutoLockExpiredLocked() bool {
	if !g.unlocked {
		return false
	}
	if g.lastActivity.IsZero() {
		return true
	}
	return g.nowLocked().Sub(g.lastActivity) >= g.autoLockDuration
}

// nowLocked devolve o instante atual via relógio injetável (ou time.Now);
// chamado com g.mu mantido.
func (g *MountGuard) nowLocked() time.Time {
	if g.nowFn != nil {
		return g.nowFn()
	}
	return time.Now()
}

// unescapeMountField decodifica sequências octais \\NNN (ex.: \\040 = espaço)
// usadas pelo kernel em /proc/mounts para caracteres especiais.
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

// isOctal3 informa se s tem exatamente três dígitos octais.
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

// isVolatileFSType informa se fsType corresponde a um sistema de arquivos
// volátil ou pseudo-fs inadequado para persistência do cofre clínico (RF-PSI-01).
func isVolatileFSType(fsType string) bool {
	return volatileFSTypes[strings.ToLower(strings.TrimSpace(fsType))]
}

// resolveDevPath resolve symlinks de caminhos /dev/* utilizando evalFn (padrão
// filepath.EvalSymlinks) antes de comparar dispositivos contra a raiz (RF-PSI-01).
func resolveDevPath(dev string, evalFn func(string) (string, error)) string {
	clean := filepath.Clean(strings.TrimSpace(dev))
	if !strings.HasPrefix(clean, "/dev/") || evalFn == nil {
		return clean
	}
	resolved, err := evalFn(clean)
	if err != nil || strings.TrimSpace(resolved) == "" {
		return clean
	}
	return filepath.Clean(resolved)
}
