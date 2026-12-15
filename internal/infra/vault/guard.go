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

// Valores padrão usados quando a configuração não é informada.
const (
	// DefaultMountPoint é o ponto de montagem obrigatório do volume do cofre clínico (RF-PSI-01).
	DefaultMountPoint = "/mnt/cofre_clinico"
	// DefaultAutoLockDuration é o tempo de inatividade padrão antes do auto-lock (RF-PSI-03).
	DefaultAutoLockDuration = 5 * time.Minute
	// DefaultMountsFile é a fonte da tabela de montagens do kernel consultada pela guarda.
	DefaultMountsFile = "/proc/mounts"
)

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

	unlocked     bool      // sessão clínica destrancada?
	lastActivity time.Time // instante da última atividade; zero quando trancado
}

// NewMountGuard constrói um MountGuard aplicando os valores padrão para entradas
// vazias ou não positivas. O ponto de montagem é normalizado com filepath.Clean.
// A guarda inicia trancada.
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
// MountPoint está montado em um dispositivo de bloco/virtual distinto de "/"
// (RF-PSI-01). Devolve o dispositivo encontrado. Retorna mounted=false sem erro
// quando o ponto não está montado ou divide o dispositivo da raiz; retorna erro
// se o arquivo não puder ser lido ou se "/" estiver ausente (o chamador deve
// tratar erro como cofre bloqueado, fail-closed). Campos com escapes octais
// (ex.: \040 para espaço) são decodificados. Em caso de linhas duplicadas, a
// última entrada vence, como na semântica de montagens sobrepostas.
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
