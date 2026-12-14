package coding

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"tui-workspace/internal/ui/components"
)

// RepoStatus summarizes a discovered local Git repository.
type RepoStatus struct {
	Name           string
	Path           string
	Branch         string
	Upstream       string
	Ahead          int
	Behind         int
	Gone           bool
	DirtyCount     int
	StagedCount    int
	ModifiedCount  int
	UntrackedCount int
	DirtyFiles     []string
	Err            string
}

func scanGitRepos(roots []string, maxDepth int) ([]RepoStatus, error) {
	if maxDepth < 0 {
		maxDepth = 0
	}

	seen := make(map[string]bool)
	var repoPaths []string

	var walkDir func(dir string, depth int)
	walkDir = func(dir string, depth int) {
		abs, err := filepath.Abs(dir)
		if err != nil {
			abs = filepath.Clean(dir)
		}
		canon := abs
		if resolved, err := filepath.EvalSymlinks(abs); err == nil {
			canon = resolved
		}

		gitMarker := filepath.Join(abs, ".git")
		if _, err := os.Stat(gitMarker); err == nil {
			if !seen[canon] {
				seen[canon] = true
				repoPaths = append(repoPaths, abs)
			}
			// Do not descend into a discovered repository's internals when scanning parent roots,
			// unless maxDepth still allows sibling sub-projects? Usually stopping at .git avoids
			// scanning vendor/build/subtrees inside large repositories.
			return
		}

		if depth >= maxDepth {
			return
		}

		entries, err := os.ReadDir(abs)
		if err != nil {
			return
		}
		for _, ent := range entries {
			if !ent.IsDir() {
				continue
			}
			name := ent.Name()
			if shouldSkipScanDir(name) {
				continue
			}
			walkDir(filepath.Join(abs, name), depth+1)
		}
	}

	for _, r := range roots {
		expanded := expandHome(r)
		if expanded == "" {
			continue
		}
		info, err := os.Stat(expanded)
		if err != nil || !info.IsDir() {
			continue
		}
		walkDir(expanded, 0)
	}

	out := make([]RepoStatus, 0, len(repoPaths))
	for _, p := range repoPaths {
		out = append(out, inspectGitRepo(p))
	}

	sort.Slice(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
		}
		return out[i].Path < out[j].Path
	})

	return out, nil
}

func shouldSkipScanDir(name string) bool {
	if name == "" || name == ".git" || name == "node_modules" || name == "vendor" ||
		name == ".venv" || name == "venv" || name == "target" || name == ".cache" {
		return true
	}
	return strings.HasPrefix(name, ".")
}

func inspectGitRepo(dir string) RepoStatus {
	st := RepoStatus{
		Name: sanitizeRNF02(filepath.Base(dir)),
		Path: sanitizeRNF02(dir),
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, "git", "-C", dir, "status", "--porcelain=v1", "--branch")
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "LC_ALL=C")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		st.Branch = "?"
		st.Err = sanitizeRNF02(msg)
		return st
	}

	parsed := parseGitStatusPorcelain(stdout.String())
	parsed.Name = st.Name
	parsed.Path = st.Path
	return parsed
}

func parseGitStatusPorcelain(raw string) RepoStatus {
	st := RepoStatus{Branch: "HEAD"}
	lines := strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n")
	for _, line := range lines {
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "## ") {
			parseBranchHeader(line[3:], &st)
			continue
		}
		if len(line) < 3 {
			continue
		}
		st.DirtyCount++
		x := line[0]
		y := line[1]
		switch {
		case x == '?' && y == '?':
			st.UntrackedCount++
		default:
			if x != ' ' && x != '?' {
				st.StagedCount++
			}
			if y != ' ' && y != '?' {
				st.ModifiedCount++
			}
		}
		if len(st.DirtyFiles) < 40 {
			st.DirtyFiles = append(st.DirtyFiles, sanitizeRNF02(line))
		}
	}
	return st
}

func parseBranchHeader(header string, st *RepoStatus) {
	h := strings.TrimSpace(header)
	if strings.HasPrefix(h, "HEAD (no branch)") {
		st.Branch = "HEAD (detached)"
		return
	}
	if strings.HasPrefix(h, "No commits yet on ") {
		st.Branch = sanitizeRNF02(strings.TrimSpace(strings.TrimPrefix(h, "No commits yet on ")))
		return
	}
	if strings.HasPrefix(h, "Initial commit on ") {
		st.Branch = sanitizeRNF02(strings.TrimSpace(strings.TrimPrefix(h, "Initial commit on ")))
		return
	}

	// Extract optional trailing bracket block: " [ahead 2, behind 1]" or " [gone]".
	if idx := strings.LastIndex(h, " ["); idx >= 0 && strings.HasSuffix(h, "]") {
		meta := h[idx+2 : len(h)-1]
		h = strings.TrimSpace(h[:idx])
		for _, part := range strings.Split(meta, ",") {
			p := strings.TrimSpace(part)
			switch {
			case p == "gone":
				st.Gone = true
			case strings.HasPrefix(p, "ahead "):
				if n, err := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(p, "ahead "))); err == nil {
					st.Ahead = n
				}
			case strings.HasPrefix(p, "behind "):
				if n, err := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(p, "behind "))); err == nil {
					st.Behind = n
				}
			}
		}
	}

	if dotIdx := strings.Index(h, "..."); dotIdx >= 0 {
		st.Branch = sanitizeRNF02(strings.TrimSpace(h[:dotIdx]))
		st.Upstream = sanitizeRNF02(strings.TrimSpace(h[dotIdx+3:]))
	} else {
		st.Branch = sanitizeRNF02(h)
	}
	if st.Branch == "" {
		st.Branch = "HEAD"
	}
}

func (m *Module) updateReposKey(msg tea.KeyMsg) tea.Cmd {
	switch msg.String() {
	case "j", "down":
		if len(m.repos) > 0 && m.repoIdx < len(m.repos)-1 {
			m.repoIdx++
		}
		return nil
	case "k", "up":
		if m.repoIdx > 0 {
			m.repoIdx--
		}
		return nil
	case "g", "home":
		m.repoIdx = 0
		return nil
	case "G", "end":
		if len(m.repos) > 0 {
			m.repoIdx = len(m.repos) - 1
		}
		return nil
	case "r":
		m.reposLoading = true
		m.setStatus("Escaneando repositorios git...", false)
		return scanReposCmd(m.repoRoots)
	case "o":
		if len(m.repos) == 0 {
			m.setStatus("[!] Nenhum repositorio selecionado", true)
			return nil
		}
		r := m.selectedRepo()
		return prepareEditorCmd(r.Path, "", 0)
	case "n":
		// Open new Kanban card modal prefilled with selected repo and branch.
		var repoPath, branch string
		if len(m.repos) > 0 {
			r := m.selectedRepo()
			repoPath = r.Path
			branch = r.Branch
		}
		m.openNewCardModal(repoPath, branch)
		return nil
	}
	return nil
}

func (m *Module) selectedRepo() RepoStatus {
	if len(m.repos) == 0 {
		return RepoStatus{}
	}
	idx := m.repoIdx
	if idx < 0 {
		idx = 0
	}
	if idx >= len(m.repos) {
		idx = len(m.repos) - 1
	}
	return m.repos[idx]
}

func (m *Module) viewRepos(width, height int) string {
	bodyH := height
	statusLine := ""
	if m.statusMsg != "" && height >= 8 {
		bodyH = height - 1
		statusLine = m.renderStatusLine(width)
	}

	leftW := width * 52 / 100
	if leftW < 28 {
		leftW = width / 2
	}
	if leftW > width-20 && width > 40 {
		leftW = width - 24
	}
	if leftW < 12 {
		leftW = width
	}
	rightW := width - 1 - leftW

	listTitle := fmt.Sprintf("REPOSITORIOS LOCAIS (%d)", len(m.repos))
	listBody := m.renderReposListBody(leftW-4, bodyH-2)
	leftCard := components.RenderCard(m.styles, listTitle, listBody, leftW, bodyH, true, "ctx_dev")

	var mainView string
	if rightW >= 18 {
		detailTitle := "STATUS GIT & ARQUIVOS"
		detailBody := m.renderRepoDetailBody(rightW-4, bodyH-2)
		rightCard := components.RenderCard(m.styles, detailTitle, detailBody, rightW, bodyH, false, "")
		mainView = lipgloss.JoinHorizontal(lipgloss.Top, leftCard, " ", rightCard)
	} else {
		mainView = leftCard
	}

	if statusLine != "" {
		return mainView + "\n" + statusLine
	}
	return mainView
}

func (m *Module) renderReposListBody(innerW, innerH int) string {
	if innerW < 6 || innerH < 1 {
		return ""
	}
	var lines []string
	rootsLabel := strings.Join(m.repoRoots, ", ")
	if rootsLabel == "" {
		rootsLabel = "."
	}
	lines = append(lines, m.styles.TextMuted.Render(components.Truncate("Roots: "+sanitizeRNF02(rootsLabel), innerW)))

	if m.reposLoading && len(m.repos) == 0 {
		lines = append(lines, m.styles.CtxDev.Render(components.SpinnerFrame(m.spinnerTick)+" Escaneando .git (ate 2 niveis)..."))
		return strings.Join(lines, "\n")
	}

	if len(m.repos) == 0 {
		lines = append(lines,
			"",
			m.styles.TextMuted.Render("Nenhum repositorio .git encontrado."),
			m.styles.TextSecondary.Render("[r] Re-escanear diretorios"),
		)
		return strings.Join(lines, "\n")
	}

	listSlots := innerH - 1
	if listSlots < 1 {
		listSlots = 1
	}
	start := 0
	if m.repoIdx >= listSlots {
		start = m.repoIdx - listSlots + 1
	}
	end := start + listSlots
	if end > len(m.repos) {
		end = len(m.repos)
	}

	for i := start; i < end; i++ {
		r := m.repos[i]
		prefix := "  "
		if i == m.repoIdx {
			prefix = "> "
		}

		stateMark := "[OK]"
		if r.Err != "" {
			stateMark = "[!]"
		} else if r.DirtyCount > 0 || r.Ahead > 0 || r.Behind > 0 {
			stateMark = fmt.Sprintf("*%d", r.DirtyCount)
		}

		syncTag := fmt.Sprintf("+%d/-%d", r.Ahead, r.Behind)
		branchPart := r.Branch
		if r.DirtyCount > 0 && r.Err == "" {
			branchPart += "*"
		}

		lineText := fmt.Sprintf("%s%-14s [%s] %-4s %s", prefix, components.Truncate(r.Name, 14), components.Truncate(branchPart, 14), stateMark, syncTag)
		lineText = components.Truncate(lineText, innerW)

		switch {
		case i == m.repoIdx:
			lines = append(lines, m.styles.SelectedRow.Render(padRightCells(lineText, innerW)))
		case r.Err != "":
			lines = append(lines, m.styles.StateErr.Render(lineText))
		case r.DirtyCount > 0 || r.Ahead > 0 || r.Behind > 0:
			lines = append(lines, m.styles.StateWarn.Render(lineText))
		default:
			lines = append(lines, m.styles.StateOK.Render(lineText))
		}
	}

	return strings.Join(lines, "\n")
}

func (m *Module) renderRepoDetailBody(innerW, innerH int) string {
	if innerW < 8 || innerH < 1 {
		return ""
	}
	if len(m.repos) == 0 {
		return m.styles.TextMuted.Render("Selecione um repositorio para ver status detalhado.")
	}
	r := m.selectedRepo()

	var lines []string
	lines = append(lines,
		m.styles.TitleFocused.Render(components.Truncate("Repo: "+r.Name, innerW)),
		m.styles.TextSecondary.Render(components.Truncate("Dir:  "+r.Path, innerW)),
	)

	branchStr := r.Branch
	if r.Upstream != "" {
		branchStr += " -> " + r.Upstream
	}
	if r.Gone {
		branchStr += " [gone]"
	}
	lines = append(lines, m.styles.CtxDev.Render(components.Truncate("Branch: "+branchStr, innerW)))
	lines = append(lines, m.styles.TextPrimary.Render(components.Truncate(
		fmt.Sprintf("Sync: +%d ahead / -%d behind | Dirty: %d (S:%d M:%d U:%d)",
			r.Ahead, r.Behind, r.DirtyCount, r.StagedCount, r.ModifiedCount, r.UntrackedCount),
		innerW,
	)))
	lines = append(lines, m.styles.BorderMuted.Render(strings.Repeat("┄", innerW)))

	if r.Err != "" {
		lines = append(lines, m.styles.StateErr.Render(components.Truncate("Erro: "+r.Err, innerW)))
	} else if len(r.DirtyFiles) == 0 {
		lines = append(lines, m.styles.StateOK.Render("[OK] Working tree limpo"))
	} else {
		avail := innerH - len(lines) - 1
		if avail < 1 {
			avail = 1
		}
		for i, df := range r.DirtyFiles {
			if i >= avail {
				lines = append(lines, m.styles.TextMuted.Render(fmt.Sprintf("... +%d arquivos", len(r.DirtyFiles)-i)))
				break
			}
			lines = append(lines, m.styles.StateWarn.Render(components.Truncate(df, innerW)))
		}
	}

	for len(lines) < innerH-1 {
		lines = append(lines, "")
	}
	if len(lines) >= innerH {
		lines = lines[:innerH-1]
	}
	lines = append(lines, m.styles.TextMuted.Render(components.Truncate("[r] Atualizar  [o] $EDITOR  [n] Novo Card", innerW)))
	return strings.Join(lines, "\n")
}
