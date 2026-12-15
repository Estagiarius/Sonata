package files

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"tui-workspace/internal/ui/components"
)

// lsblkOutput mapeia o objeto raiz retornado por `lsblk -J` (RF-ARQ-03).
type lsblkOutput struct {
	BlockDevices []lsblkRawDevice `json:"blockdevices"`
}

// lsblkRawDevice representa um dispositivo de bloco ou partição filha no JSON de `lsblk` (RF-ARQ-03).
type lsblkRawDevice struct {
	Name       string           `json:"name"`
	Path       string           `json:"path"`
	Mountpoint *string          `json:"mountpoint"`
	Size       json.RawMessage  `json:"size"`
	FSSize     json.RawMessage  `json:"fssize"`
	FSUsed     json.RawMessage  `json:"fsused"`
	FSUsePct   json.RawMessage  `json:"fsuse%"`
	Children   []lsblkRawDevice `json:"children"`
}

// defaultLsblkRunner executa `lsblk -J` respeitando o contexto para detecção de dispositivos sem travar a UI (RF-ARQ-03, RNF-05).
func defaultLsblkRunner(ctx context.Context) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "lsblk", "-J", "-o", "NAME,PATH,MOUNTPOINT,SIZE,FSSIZE,FSUSED,FSUSE%")
	return cmd.Output()
}

// defaultUdisksRunner valida o dispositivo e invoca `udisksctl mount|unmount -b` com degradação graciosa se ausente (RF-ARQ-03, RNF-06).
func defaultUdisksRunner(ctx context.Context, mount bool, dev string) (string, error) {
	if _, err := exec.LookPath("udisksctl"); err != nil {
		return "", errors.New("udisksctl indisponivel no sistema")
	}
	if !strings.HasPrefix(dev, "/dev/") || strings.ContainsAny(dev, " \t\n;|&$`") {
		return "", fmt.Errorf("dispositivo invalido: %s", dev)
	}
	action := "mount"
	if !mount {
		action = "unmount"
	}
	cmd := exec.CommandContext(ctx, "udisksctl", action, "-b", dev)
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(sanitizeSingleLine(string(out)))
		if msg == "" {
			msg = sanitizeSingleLine(err.Error())
		}
		return "", errors.New(msg)
	}
	return strings.TrimSpace(sanitizeSingleLine(string(out))), nil
}

// loadDisksCmd consulta assincronamente os dispositivos de bloco via lsblkRunner, aplicando
// fallback automático para /proc/mounts + Statfs e destacando o Cofre Clínico (RF-ARQ-03, RF-PSI-01, RNF-05, RNF-06).
func (m *Module) loadDisksCmd() tea.Cmd {
	m.disksReqSeq++
	seq := m.disksReqSeq
	m.disksLoading = true

	vaultMount := m.cfg.VaultMountPoint
	mountsFile := m.cfg.MountsFile
	runner := m.lsblkRunner
	if runner == nil {
		runner = defaultLsblkRunner
	}

	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()

		var disks []diskEntry
		var lsblkErr error

		raw, err := runner(ctx)
		if err != nil {
			lsblkErr = err
		} else {
			parsed, pErr := parseLsblkJSON(raw, vaultMount)
			if pErr != nil {
				lsblkErr = pErr
			} else {
				disks = parsed
			}
		}

		if lsblkErr != nil || len(disks) == 0 {
			fallbackDisks, fErr := readMountsFallback(mountsFile, vaultMount, true)
			if fErr == nil && len(fallbackDisks) > 0 {
				disks = fallbackDisks
				lsblkErr = nil
			} else if lsblkErr != nil && fErr != nil {
				return disksLoadedMsg{
					seq: seq,
					err: fmt.Sprintf("lsblk e mounts falharam: %s", sanitizeSingleLine(fErr.Error())),
				}
			}
		} else {
			// Mescla entradas de MountsFile customizado ou pontos raiz/cofre ausentes (ex.: overlayfs).
			customMode := mountsFile != "" && mountsFile != defaultMountsFile
			if extra, fErr := readMountsFallback(mountsFile, vaultMount, customMode); fErr == nil {
				disks = mergeDiskEntries(disks, extra, vaultMount, customMode)
			}
		}

		sortDiskEntries(disks)
		errText := ""
		if lsblkErr != nil && len(disks) == 0 {
			errText = sanitizeSingleLine(lsblkErr.Error())
		}
		return disksLoadedMsg{
			seq:   seq,
			disks: disks,
			err:   errText,
		}
	}
}

// udisksMountCmd dispara via tea.Cmd a montagem ou desmontagem assíncrona de dev via udisksRunner (RF-ARQ-03, RNF-05).
func (m *Module) udisksMountCmd(mount bool, dev string) tea.Cmd {
	runner := m.udisksRunner
	if runner == nil {
		runner = defaultUdisksRunner
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		out, err := runner(ctx, mount, dev)
		if err != nil {
			return udisksResultMsg{
				device: dev,
				mount:  mount,
				err:    sanitizeSingleLine(err.Error()),
			}
		}
		return udisksResultMsg{
			device: dev,
			mount:  mount,
			output: out,
		}
	}
}

// parseLsblkJSON decodifica a saída JSON de `lsblk`, ignorando swap e discos-pai não montados
// quando possuem partições filhas, sanitizando nomes e sinalizando o ponto de montagem do cofre (RF-ARQ-03, RF-PSI-01).
func parseLsblkJSON(raw []byte, vaultMount string) ([]diskEntry, error) {
	var out lsblkOutput
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	var res []diskEntry
	var walk func(devs []lsblkRawDevice)
	walk = func(devs []lsblkRawDevice) {
		for _, d := range devs {
			mp := ""
			if d.Mountpoint != nil {
				mp = strings.TrimSpace(*d.Mountpoint)
			}
			if strings.EqualFold(mp, "[SWAP]") {
				if len(d.Children) > 0 {
					walk(d.Children)
				}
				continue
			}

			// Ignora disco contêiner desmontado quando possui partições filhas.
			if len(d.Children) > 0 && mp == "" {
				walk(d.Children)
				continue
			}

			name := strings.TrimSpace(sanitizeSingleLine(d.Name))
			devPath := strings.TrimSpace(sanitizeSingleLine(d.Path))
			if devPath == "" {
				if name == "" {
					continue
				}
				devPath = name
				if !strings.HasPrefix(devPath, "/") {
					devPath = "/dev/" + name
				}
			} else if name == "" {
				name = filepath.Base(devPath)
			}

			cleanMP := ""
			if mp != "" {
				cleanMP = filepath.Clean(sanitizeSingleLine(mp))
			}

			sizeStr := parseLsblkSizeField(d.Size)
			fsSizeStr := parseLsblkSizeField(d.FSSize)
			fsUsedStr := parseLsblkSizeField(d.FSUsed)
			pct := parseLsblkPercentField(d.FSUsePct)
			mounted := cleanMP != ""
			isVault := mounted && isMountVault(cleanMP, vaultMount)

			totalLabel := fsSizeStr
			if totalLabel == "" {
				totalLabel = sizeStr
			}
			useText := formatDiskUseText(mounted, pct, fsUsedStr, totalLabel)

			res = append(res, diskEntry{
				Name:       name,
				Device:     devPath,
				Mountpoint: cleanMP,
				Size:       sizeStr,
				FSSize:     fsSizeStr,
				FSUsed:     fsUsedStr,
				UsePercent: pct,
				UseText:    useText,
				Mounted:    mounted,
				IsVault:    isVault,
				Source:     "lsblk",
			})

			if len(d.Children) > 0 {
				walk(d.Children)
			}
		}
	}
	walk(out.BlockDevices)
	return res, nil
}

// parseLsblkSizeField normaliza campos de tamanho do lsblk que podem vir como string ou número JSON.
func parseLsblkSizeField(raw json.RawMessage) string {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return strings.TrimSpace(sanitizeSingleLine(s))
	}
	var u uint64
	if err := json.Unmarshal(raw, &u); err == nil {
		return humanBytes(u)
	}
	var f float64
	if err := json.Unmarshal(raw, &f); err == nil && f >= 0 {
		return humanBytes(uint64(f))
	}
	return ""
}

// parseLsblkPercentField interpreta o campo fsuse% do lsblk tanto como string ("48%") quanto como número JSON (48).
func parseLsblkPercentField(raw json.RawMessage) float64 {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return 0
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return parsePercent(s)
	}
	var f float64
	if err := json.Unmarshal(raw, &f); err == nil {
		if f < 0 {
			return 0
		}
		if f > 100 {
			return 100
		}
		return f
	}
	return 0
}

// parsePercent converte texto percentual (ex.: "48%") em float64 limitado a [0, 100].
func parsePercent(s string) float64 {
	s = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(s), "%"))
	if s == "" {
		return 0
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0
	}
	if v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return v
}

// readMountsFallback lê mountsFile (padrão /proc/mounts) filtrando pseudo-sistemas de arquivos e
// consultando syscall.Statfs como alternativa resiliente quando lsblk falha ou é parcial (RF-ARQ-03, RNF-06).
func readMountsFallback(mountsFile, vaultMount string, includeAllNonPseudo bool) ([]diskEntry, error) {
	if strings.TrimSpace(mountsFile) == "" {
		mountsFile = defaultMountsFile
	}
	f, err := os.Open(mountsFile)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	cleanVault := ""
	if strings.TrimSpace(vaultMount) != "" {
		cleanVault = filepath.Clean(vaultMount)
	}

	seenMP := make(map[string]bool)
	seenDev := make(map[string]bool)
	var out []diskEntry

	scanner := bufio.NewScanner(f)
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
		fsType := strings.ToLower(fields[2])

		isVault := cleanVault != "" && isMountVault(mp, cleanVault)
		isRoot := mp == "/"

		if !isVault && !isRoot {
			if isPseudoFS(fsType) {
				continue
			}
			if !includeAllNonPseudo {
				continue
			}
			if !strings.HasPrefix(dev, "/dev/") && !strings.HasPrefix(mp, "/mnt/") && !strings.HasPrefix(mp, "/media/") {
				continue
			}
			// Evita duplicar bind mounts do Docker/containerd sobre o mesmo dispositivo de bloco.
			if seenDev[dev] && (strings.HasPrefix(mp, "/var/lib/docker") || strings.HasPrefix(mp, "/var/lib/containerd")) {
				continue
			}
		}

		if seenMP[mp] {
			continue
		}
		seenMP[mp] = true
		seenDev[dev] = true

		var pct float64
		var usedStr, totalStr string

		var st syscall.Statfs_t
		if err := syscall.Statfs(mp, &st); err == nil && st.Blocks > 0 && st.Bsize > 0 {
			bsize := uint64(st.Bsize)
			total := st.Blocks * bsize
			var used uint64
			if st.Blocks > st.Bfree {
				used = (st.Blocks - st.Bfree) * bsize
			}
			totalStr = humanBytes(total)
			usedStr = humanBytes(used)
			pct = (float64(used) / float64(total)) * 100.0
		}

		out = append(out, diskEntry{
			Name:       filepath.Base(dev),
			Device:     sanitizeSingleLine(dev),
			Mountpoint: sanitizeSingleLine(mp),
			Size:       totalStr,
			FSSize:     totalStr,
			FSUsed:     usedStr,
			UsePercent: pct,
			UseText:    formatDiskUseText(true, pct, usedStr, totalStr),
			Mounted:    true,
			IsVault:    isVault,
			Source:     "mounts",
		})
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// mergeDiskEntries incorpora pontos de montagem do fallback (como "/" ou o cofre clínico) ausentes na saída do lsblk.
func mergeDiskEntries(base, extra []diskEntry, vaultMount string, customMode bool) []diskEntry {
	hasMP := make(map[string]bool, len(base))
	for _, d := range base {
		if d.Mountpoint != "" {
			hasMP[filepath.Clean(d.Mountpoint)] = true
		}
	}
	for _, e := range extra {
		mp := filepath.Clean(e.Mountpoint)
		if hasMP[mp] {
			continue
		}
		if customMode || mp == "/" || isMountVault(mp, vaultMount) {
			hasMP[mp] = true
			base = append(base, e)
		}
	}
	return base
}

// sortDiskEntries prioriza o Cofre Clínico, depois "/", depois dispositivos montados/desmontados e por fim loop devices.
func sortDiskEntries(disks []diskEntry) {
	rank := func(d diskEntry) int {
		if d.IsVault {
			return 0
		}
		if d.Mountpoint == "/" {
			return 1
		}
		isLoop := strings.HasPrefix(filepath.Base(d.Device), "loop")
		if d.Mounted && !isLoop {
			return 2
		}
		if !d.Mounted && !isLoop {
			return 3
		}
		return 4
	}
	sort.SliceStable(disks, func(i, j int) bool {
		ri, rj := rank(disks[i]), rank(disks[j])
		if ri != rj {
			return ri < rj
		}
		return disks[i].Device < disks[j].Device
	})
}

// isPseudoFS identifica sistemas de arquivos virtuais/pseudo do kernel Linux que devem ser omitidos da lista.
func isPseudoFS(fsType string) bool {
	switch fsType {
	case "proc", "sysfs", "devtmpfs", "devpts", "tmpfs", "cgroup", "cgroup2",
		"pstore", "securityfs", "bpf", "tracefs", "debugfs", "configfs",
		"hugetlbfs", "mqueue", "fusectl", "autofs", "nsfs", "efivarfs",
		"ramfs", "binfmt_misc", "selinuxfs", "rpc_pipefs", "squashfs",
		"fuse.gvfsd-fuse", "fuse.portal":
		return true
	default:
		return false
	}
}

// unescapeMountField decodifica escapes octais (\040, \011, \012, \134) usados em /proc/mounts.
func unescapeMountField(s string) string {
	r := strings.NewReplacer(
		`\040`, " ",
		`\011`, "\t",
		`\012`, "\n",
		`\134`, `\`,
	)
	return r.Replace(s)
}

// formatDiskUseText formata a porcentagem e razão usado/total para exibição junto à barra de progresso.
func formatDiskUseText(mounted bool, pct float64, used, total string) string {
	if !mounted {
		if total != "" {
			return fmt.Sprintf("  0%% (%s)", total)
		}
		return "  0%"
	}
	p := int(pct + 0.5)
	if p < 0 {
		p = 0
	}
	if p > 100 {
		p = 100
	}
	if used != "" && total != "" {
		return fmt.Sprintf("%3d%% (%s/%s)", p, used, total)
	}
	if total != "" {
		return fmt.Sprintf("%3d%% (%s)", p, total)
	}
	return fmt.Sprintf("%3d%%", p)
}

// humanBytes converte quantidade de bytes em representação binária compacta (ex.: 480G, 12.4M).
func humanBytes(b uint64) string {
	const unit = 1024
	if b < unit {
		return fmt.Sprintf("%dB", b)
	}
	div, exp := uint64(unit), 0
	for n := b / unit; n >= unit && exp < 4; n /= unit {
		div *= unit
		exp++
	}
	suffixes := []string{"K", "M", "G", "T", "P"}
	val := float64(b) / float64(div)
	if val >= 100 {
		return fmt.Sprintf("%.0f%s", val, suffixes[exp])
	}
	return fmt.Sprintf("%.1f%s", val, suffixes[exp])
}

// isMountVault informa se mountpoint corresponde exatamente ao ponto de montagem isolado do Cofre Clínico (RF-PSI-01).
func isMountVault(mountpoint, vaultMount string) bool {
	if strings.TrimSpace(mountpoint) == "" || strings.TrimSpace(vaultMount) == "" {
		return false
	}
	return filepath.Clean(mountpoint) == filepath.Clean(vaultMount)
}

// isInsideVault verifica se path equivale ou reside dentro de vaultMountPoint, normalizando
// caminhos absolutos e percorrendo toda a cadeia de symlinks (inclusive em diretórios pais
// ou alvos com cofre desmontado, falhando de modo fechado em loops ou erros de leitura) (RF-PSI-01, RF-PSI-06).
func isInsideVault(path, vaultMountPoint string) bool {
	if strings.TrimSpace(path) == "" || strings.TrimSpace(vaultMountPoint) == "" {
		return false
	}
	absVault, err := filepath.Abs(vaultMountPoint)
	if err != nil {
		absVault = filepath.Clean(vaultMountPoint)
	}
	absVault = filepath.Clean(absVault)

	absPath, err := filepath.Abs(path)
	if err != nil {
		absPath = filepath.Clean(path)
	}
	absPath = filepath.Clean(absPath)

	vaultVariants := []string{absVault}
	if rv, rErr := resolveExistingForVault(absVault); rErr == nil && rv != "" && rv != absVault {
		vaultVariants = append(vaultVariants, rv)
	}

	cur := absPath
	seen := make(map[string]bool)
	for hop := 0; hop < 40; hop++ {
		for _, v := range vaultVariants {
			if checkPrefixPath(cur, v) {
				return true
			}
		}
		if seen[cur] {
			return true
		}
		seen[cur] = true

		next, followed, lErr := resolveFirstSymlinkStep(cur)
		if lErr != nil {
			return true
		}
		if !followed {
			return false
		}
		cur = filepath.Clean(next)
	}
	return true
}

// resolveExistingForVault normaliza os prefixos existentes de vaultPath através de symlinks
// mesmo quando o diretório final de montagem não existe (cofre desmontado).
func resolveExistingForVault(vaultPath string) (string, error) {
	cur := filepath.Clean(vaultPath)
	seen := make(map[string]bool)
	for hop := 0; hop < 40; hop++ {
		if seen[cur] {
			return "", errors.New("symlink loop")
		}
		seen[cur] = true
		next, followed, err := resolveFirstSymlinkStep(cur)
		if err != nil {
			return "", err
		}
		if !followed {
			return cur, nil
		}
		cur = filepath.Clean(next)
	}
	return "", errors.New("too many symlinks")
}

// resolveFirstSymlinkStep localiza o primeiro componente symlink ao longo de p,
// resolvendo seu alvo mesmo se os segmentos seguintes apontarem a destino inexistente.
func resolveFirstSymlinkStep(p string) (string, bool, error) {
	clean := filepath.Clean(p)
	if clean == string(filepath.Separator) || clean == "." {
		return clean, false, nil
	}
	trimmed := strings.TrimPrefix(clean, string(filepath.Separator))
	if trimmed == "" {
		return clean, false, nil
	}
	parts := strings.Split(trimmed, string(filepath.Separator))
	acc := ""
	if filepath.IsAbs(clean) {
		acc = string(filepath.Separator)
	}
	for i, part := range parts {
		if part == "" {
			continue
		}
		if acc == string(filepath.Separator) {
			acc = string(filepath.Separator) + part
		} else if acc == "" {
			acc = part
		} else {
			acc = acc + string(filepath.Separator) + part
		}
		info, err := os.Lstat(acc)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return clean, false, nil
			}
			return "", false, err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			target, rErr := os.Readlink(acc)
			if rErr != nil {
				return "", false, rErr
			}
			if !filepath.IsAbs(target) {
				target = filepath.Join(filepath.Dir(acc), target)
			}
			if i+1 < len(parts) {
				rest := filepath.Join(parts[i+1:]...)
				return filepath.Clean(filepath.Join(target, rest)), true, nil
			}
			return filepath.Clean(target), true, nil
		}
	}
	return clean, false, nil
}

// checkPrefixPath verifica com segurança de fronteira de diretório se cleanPath está contido em cleanVault.
func checkPrefixPath(cleanPath, cleanVault string) bool {
	if cleanPath == cleanVault {
		return true
	}
	if cleanVault == string(filepath.Separator) {
		return true
	}
	return strings.HasPrefix(cleanPath, cleanVault+string(filepath.Separator))
}

// clampDiskCursor mantém diskCursor e diskScroll alinhados à lista de dispositivos e altura visível.
func (m *Module) clampDiskCursor(visibleRows int) {
	if len(m.disks) == 0 {
		m.diskCursor = 0
		m.diskScroll = 0
		return
	}
	if m.diskCursor < 0 {
		m.diskCursor = 0
	}
	if m.diskCursor >= len(m.disks) {
		m.diskCursor = len(m.disks) - 1
	}
	if visibleRows < 1 {
		visibleRows = 1
	}
	if m.diskCursor < m.diskScroll {
		m.diskScroll = m.diskCursor
	}
	if m.diskCursor >= m.diskScroll+visibleRows {
		m.diskScroll = m.diskCursor - visibleRows + 1
	}
	if m.diskScroll < 0 {
		m.diskScroll = 0
	}
}

// renderDisksCard renderiza o cartão superior "DISCOS & MONTAGENS (lsblk)" com barras de uso e badges (RF-ARQ-03, RNF-02).
func (m *Module) renderDisksCard(width, height int) string {
	focused := m.focus == focusDisks && m.modal == modalNone
	innerW := width - 4
	if innerW < 10 {
		innerW = 10
	}
	innerH := height - 2
	if innerH < 1 {
		innerH = 1
	}

	var body string
	switch {
	case m.disksLoading && len(m.disks) == 0:
		body = m.styles.TextMuted.Render("Consultando dispositivos (lsblk)...")
	case m.disksErr != "" && len(m.disks) == 0:
		body = m.styles.StateErr.Render("Erro discos: " + m.disksErr)
	case len(m.disks) == 0:
		body = m.styles.TextMuted.Render("(Nenhum dispositivo detectado)")
	default:
		m.clampDiskCursor(innerH)
		end := m.diskScroll + innerH
		if end > len(m.disks) {
			end = len(m.disks)
		}

		barW := 18
		if innerW < 84 {
			barW = 10
		} else if innerW < 92 {
			barW = 14
		}

		lines := make([]string, 0, end-m.diskScroll)
		for i := m.diskScroll; i < end; i++ {
			d := m.disks[i]
			lines = append(lines, m.renderDiskRow(d, i == m.diskCursor && focused, innerW, barW))
		}
		body = strings.Join(lines, "\n")
	}

	return components.RenderCard(m.styles, "DISCOS & MONTAGENS (lsblk)", body, width, height, focused, "ctx_files")
}

// renderDiskRow formata uma linha de disco com dispositivo, ponto de montagem, barra em blocos █░ e selo [LOCK ISOLADO]/[MONTADO]/[DESMONTADO] (RNF-02).
func (m *Module) renderDiskRow(d diskEntry, selected bool, innerW, barW int) string {
	prefix := "  "
	if selected {
		prefix = "> "
	}

	mpLabel := "(nao montado)"
	if d.Mountpoint != "" {
		mpLabel = "(" + d.Mountpoint + ")"
	}
	devLabel := sanitizeSingleLine(d.Device + " " + mpLabel)

	var badgePlain string
	var badgeStyled string
	switch {
	case d.IsVault:
		badgePlain = "[LOCK ISOLADO]"
		badgeStyled = m.styles.StateWarn.Bold(true).Render(badgePlain)
	case d.Mounted:
		badgePlain = "[MONTADO]"
		badgeStyled = m.styles.StateOK.Render(badgePlain)
	default:
		badgePlain = "[DESMONTADO]"
		badgeStyled = m.styles.TextMuted.Render(badgePlain)
	}

	pctText := sanitizeSingleLine(d.UseText)
	progress := components.RenderProgress(m.styles, d.UsePercent, barW, pctText)
	progressW := lipgloss.Width(progress)
	badgeW := len(badgePlain)

	// Orçamento horizontal: prefix(2) + devCol + " "(1) + progress + " "(1) + badge.
	availDev := innerW - 2 - 1 - progressW - 1 - badgeW
	if availDev < 12 {
		barW = 6
		progress = components.RenderProgress(m.styles, d.UsePercent, barW, pctText)
		progressW = lipgloss.Width(progress)
		availDev = innerW - 2 - 1 - progressW - 1 - badgeW
	}
	if availDev < 8 {
		availDev = 8
	}

	devCol := components.Truncate(devLabel, availDev)
	if w := lipgloss.Width(devCol); w < availDev {
		devCol += strings.Repeat(" ", availDev-w)
	}

	var styledDev string
	switch {
	case selected:
		styledDev = m.styles.SelectedRow.Render(prefix + devCol)
	case d.IsVault:
		styledDev = m.styles.StateWarn.Render(prefix + devCol)
	default:
		styledDev = m.styles.TextPrimary.Render(prefix + devCol)
	}

	return styledDev + " " + progress + " " + badgeStyled
}

// renderDisksModalBody renderiza o corpo do modal interativo para selecionar e montar/desmontar discos via udisksctl (RF-ARQ-03, RNF-02).
func (m *Module) renderDisksModalBody(contentWidth int) string {
	if contentWidth < 20 {
		contentWidth = 20
	}
	var lines []string
	lines = append(lines, m.styles.TextSecondary.Render(components.Truncate("Selecione um dispositivo para montar/desmontar (udisksctl):", contentWidth)))
	lines = append(lines, m.styles.BorderMuted.Render(strings.Repeat("-", contentWidth)))

	if len(m.disks) == 0 {
		lines = append(lines, m.styles.TextMuted.Render("  (Nenhum dispositivo listado)"))
	} else {
		maxRows := 8
		m.clampDiskCursor(maxRows)
		end := m.diskScroll + maxRows
		if end > len(m.disks) {
			end = len(m.disks)
		}
		for i := m.diskScroll; i < end; i++ {
			d := m.disks[i]
			prefix := "  "
			if i == m.diskCursor {
				prefix = "> "
			}
			stateTag := "[DESMONTADO]"
			if d.IsVault {
				stateTag = "[LOCK ISOLADO]"
			} else if d.Mounted {
				stateTag = "[MONTADO]"
			}
			mp := "-"
			if d.Mountpoint != "" {
				mp = d.Mountpoint
			}
			row := fmt.Sprintf("%s%-15s %-18s %s", prefix, d.Device, mp, stateTag)
			row = components.Truncate(sanitizeSingleLine(row), contentWidth)
			if i == m.diskCursor {
				lines = append(lines, m.styles.SelectedRow.Render(row))
			} else if d.IsVault {
				lines = append(lines, m.styles.StateWarn.Render(row))
			} else {
				lines = append(lines, m.styles.TextPrimary.Render(row))
			}
		}
	}

	lines = append(lines, m.styles.BorderMuted.Render(strings.Repeat("-", contentWidth)))
	lines = append(lines, m.styles.TextMuted.Render(components.Truncate("[j/k] Mover  [m/Enter] Montar/Desmontar  [r] Atualizar  [Esc] Fechar", contentWidth)))
	return strings.Join(lines, "\n")
}
