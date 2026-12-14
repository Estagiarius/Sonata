package coding

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"tui-workspace/internal/contracts"
	"tui-workspace/internal/ui"
)

type cardsLoadedMsg struct {
	cards []contracts.DevCard
	err   error
}

type cardSavedMsg struct {
	tempID int64
	card   contracts.DevCard
	err    error
}

type cardDeletedMsg struct {
	id  int64
	err error
}

type snippetsLoadedMsg struct {
	query    string
	snippets []contracts.CodeSnippet
	err      error
}

type snippetSavedMsg struct {
	tempID  int64
	snippet contracts.CodeSnippet
	err     error
}

type cardLinksLoadedMsg struct {
	cardID int64
	links  []contracts.SearchItem
	err    error
}

type branchDetectedMsg struct {
	dir    string
	branch string
	err    error
}

type manualLookupMsg struct {
	query         string
	tldrAvailable bool
	tldrText      string
	manAvailable  bool
	manText       string
	errMsg        string
}

type clipboardCopiedMsg struct {
	method   string
	osc52Seq string
	err      error
}

type editorFeedbackMsg struct {
	ok      bool
	message string
}

type launchEditorMsg struct {
	args   []string
	target string
	line   int
}

type editorFinishedMsg struct {
	err error
}

type reposScannedMsg struct {
	repos []RepoStatus
	err   error
}

func loadCardsCmd(store contracts.CodingStore, search contracts.SearchRegistry) tea.Cmd {
	return func() tea.Msg {
		if store == nil {
			return cardsLoadedMsg{}
		}
		cards, err := store.ListDevCards()
		if err == nil && search != nil {
			for _, c := range cards {
				_ = search.Upsert(cardToSearchItem(c))
			}
		}
		return cardsLoadedMsg{cards: cards, err: err}
	}
}

func saveCardCmd(store contracts.CodingStore, search contracts.SearchRegistry, card contracts.DevCard, tempID int64) tea.Cmd {
	cardToSave := card
	if cardToSave.ID < 0 {
		cardToSave.ID = 0
	}
	return func() tea.Msg {
		if store == nil {
			return cardSavedMsg{tempID: tempID, card: card}
		}
		saved, err := store.SaveDevCard(cardToSave)
		if err == nil && search != nil {
			_ = search.Upsert(cardToSearchItem(saved))
		}
		return cardSavedMsg{tempID: tempID, card: saved, err: err}
	}
}

func deleteCardCmd(store contracts.CodingStore, search contracts.SearchRegistry, id int64) tea.Cmd {
	return func() tea.Msg {
		if store == nil {
			return cardDeletedMsg{id: id}
		}
		err := store.DeleteDevCard(id)
		if err == nil && search != nil && id > 0 {
			_ = search.Delete(fmt.Sprintf("devcard:%d", id))
		}
		return cardDeletedMsg{id: id, err: err}
	}
}

func loadSnippetsCmd(store contracts.CodingStore, search contracts.SearchRegistry, query string) tea.Cmd {
	return func() tea.Msg {
		if store == nil {
			return snippetsLoadedMsg{query: query}
		}
		snippets, err := store.ListSnippets(query)
		if err == nil && search != nil && strings.TrimSpace(query) == "" {
			for _, s := range snippets {
				_ = search.Upsert(snippetToSearchItem(s))
			}
		}
		return snippetsLoadedMsg{
			query:    query,
			snippets: snippets,
			err:      err,
		}
	}
}

func saveSnippetCmd(store contracts.CodingStore, search contracts.SearchRegistry, snip contracts.CodeSnippet, tempID int64) tea.Cmd {
	snipCopy := snip
	if snipCopy.ID < 0 {
		snipCopy.ID = 0
	}
	if len(snip.Tags) > 0 {
		snipCopy.Tags = append([]string(nil), snip.Tags...)
	}
	return func() tea.Msg {
		if store == nil {
			return snippetSavedMsg{tempID: tempID, snippet: snip}
		}
		saved, err := store.SaveSnippet(snipCopy)
		if err == nil && search != nil {
			_ = search.Upsert(snippetToSearchItem(saved))
		}
		return snippetSavedMsg{tempID: tempID, snippet: saved, err: err}
	}
}

func loadLinksCmd(links contracts.LinkGraph, cardID int64) tea.Cmd {
	return func() tea.Msg {
		if links == nil || cardID <= 0 {
			return cardLinksLoadedMsg{cardID: cardID}
		}
		items, err := links.GetLinks("devcard", strconv.FormatInt(cardID, 10))
		return cardLinksLoadedMsg{cardID: cardID, links: items, err: err}
	}
}

func detectBranchCmd(dir string) tea.Cmd {
	rawDir := strings.TrimSpace(dir)
	return func() tea.Msg {
		resolved := expandHome(rawDir)
		if resolved == "" {
			resolved = "."
		}
		ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
		defer cancel()

		cmd := exec.CommandContext(ctx, "git", "-C", resolved, "symbolic-ref", "--short", "HEAD")
		cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
		var out bytes.Buffer
		cmd.Stdout = &out
		if err := cmd.Run(); err == nil {
			if branch := strings.TrimSpace(out.String()); branch != "" {
				return branchDetectedMsg{dir: rawDir, branch: sanitizeRNF02(branch)}
			}
		}

		out.Reset()
		cmd2 := exec.CommandContext(ctx, "git", "-C", resolved, "rev-parse", "--abbrev-ref", "HEAD")
		cmd2.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
		cmd2.Stdout = &out
		if err := cmd2.Run(); err != nil {
			return branchDetectedMsg{dir: rawDir, err: err}
		}
		branch := strings.TrimSpace(out.String())
		if branch == "HEAD" {
			branch = "HEAD (detached)"
		}
		return branchDetectedMsg{dir: rawDir, branch: sanitizeRNF02(branch)}
	}
}

func prepareEditorCmd(projectDir, filePath string, line int) tea.Cmd {
	return func() tea.Msg {
		editorEnv := strings.TrimSpace(os.Getenv("EDITOR"))
		if editorEnv == "" {
			return editorFeedbackMsg{
				ok:      false,
				message: "[!] Variavel $EDITOR nao configurada (modo headless)",
			}
		}
		fields := strings.Fields(editorEnv)
		if len(fields) == 0 {
			return editorFeedbackMsg{
				ok:      false,
				message: "[!] Variavel $EDITOR invalida",
			}
		}
		binPath, err := exec.LookPath(fields[0])
		if err != nil {
			return editorFeedbackMsg{
				ok:      false,
				message: fmt.Sprintf("[!] Editor %q nao encontrado no PATH", sanitizeRNF02(fields[0])),
			}
		}
		args := append([]string{binPath}, fields[1:]...)
		target := resolveEditorTarget(projectDir, filePath)
		return launchEditorMsg{
			args:   args,
			target: target,
			line:   line,
		}
	}
}

func resolveEditorTarget(projectDir, filePath string) string {
	dir := expandHome(strings.TrimSpace(projectDir))
	fp := expandHome(strings.TrimSpace(filePath))

	if fp != "" {
		if !filepath.IsAbs(fp) && dir != "" {
			joined := filepath.Join(dir, fp)
			if _, err := os.Stat(joined); err == nil {
				return joined
			}
			fp = joined
		}
		if _, err := os.Stat(fp); err == nil {
			return fp
		}
	}
	if dir != "" {
		if _, err := os.Stat(dir); err == nil {
			return dir
		}
		return dir
	}
	if fp != "" {
		return fp
	}
	return "."
}

func buildEditorExecCmd(msg launchEditorMsg) *exec.Cmd {
	args := append([]string(nil), msg.args[1:]...)
	base := strings.ToLower(filepath.Base(msg.args[0]))
	if msg.line > 0 && isLineFlagEditor(base) && msg.target != "" {
		if info, err := os.Stat(msg.target); err == nil && !info.IsDir() {
			args = append(args, fmt.Sprintf("+%d", msg.line))
		}
	}
	if msg.target != "" {
		args = append(args, msg.target)
	}
	return exec.Command(msg.args[0], args...)
}

func isLineFlagEditor(base string) bool {
	switch base {
	case "vi", "vim", "nvim", "nano", "emacs", "hx", "helix", "micro":
		return true
	default:
		return false
	}
}

func lookupSystemManualCmd(query string) tea.Cmd {
	q := strings.TrimSpace(query)
	return func() tea.Msg {
		topic := sanitizeManualTopic(q)
		if topic == "" {
			return manualLookupMsg{
				query:  q,
				errMsg: "Informe um comando valido para consultar man/tldr.",
			}
		}

		res := manualLookupMsg{query: q}

		if tldrPath, err := exec.LookPath("tldr"); err == nil {
			res.tldrAvailable = true
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			cmd := exec.CommandContext(ctx, tldrPath, topic)
			cmd.Env = append(os.Environ(), "NO_COLOR=1", "CLICOLOR=0", "LC_ALL=C.UTF-8")
			var stdout, stderr bytes.Buffer
			cmd.Stdout = &stdout
			cmd.Stderr = &stderr
			runErr := cmd.Run()
			cancel()
			if runErr == nil && strings.TrimSpace(stdout.String()) != "" {
				res.tldrText = cleanManualOutput(stdout.String())
			}
		}

		if manPath, err := exec.LookPath("man"); err == nil {
			res.manAvailable = true
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			cmd := exec.CommandContext(ctx, manPath, topic)
			cmd.Env = append(os.Environ(), "MANPAGER=cat", "PAGER=cat", "MANWIDTH=76", "LC_ALL=C.UTF-8", "GROFF_NO_SGR=1")
			var stdout, stderr bytes.Buffer
			cmd.Stdout = &stdout
			cmd.Stderr = &stderr
			runErr := cmd.Run()
			cancel()
			if runErr == nil && strings.TrimSpace(stdout.String()) != "" {
				res.manText = cleanManualOutput(stdout.String())
			}
		}

		if res.tldrText == "" && res.manText == "" {
			switch {
			case !res.tldrAvailable && !res.manAvailable:
				res.errMsg = fmt.Sprintf("Utilitarios 'tldr' e 'man' nao instalados para %q (modo offline ativo).", topic)
			case !res.tldrAvailable && res.manAvailable:
				res.errMsg = fmt.Sprintf("Pagina 'man %s' nao encontrada ('tldr' indisponivel).", topic)
			case res.tldrAvailable && !res.manAvailable:
				res.errMsg = fmt.Sprintf("Entrada 'tldr %s' nao encontrada ('man' indisponivel).", topic)
			default:
				res.errMsg = fmt.Sprintf("Nenhuma pagina 'tldr' ou 'man' encontrada para %q.", topic)
			}
		}

		return res
	}
}

func sanitizeManualTopic(raw string) string {
	fields := strings.Fields(strings.TrimSpace(raw))
	if len(fields) == 0 {
		return ""
	}
	tok := fields[0]
	if strings.HasPrefix(tok, "-") {
		return ""
	}
	var b strings.Builder
	for _, r := range tok {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') ||
			r == '_' || r == '-' || r == '.' || r == ':' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func cleanManualOutput(raw string) string {
	s := stripOverstrikes(raw)
	s = ui.StripANSI(s)
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "")
	s = sanitizeRNF02(s)
	return strings.TrimRight(s, "\n")
}

func copyClipboardCmd(text string, out io.Writer) tea.Cmd {
	payload := text
	return func() tea.Msg {
		if payload == "" {
			return clipboardCopiedMsg{err: errors.New("nenhum codigo selecionado para copiar")}
		}

		if runClipboardTool("wl-copy", nil, payload) {
			return clipboardCopiedMsg{method: "wl-copy"}
		}
		if runClipboardTool("xclip", []string{"-selection", "clipboard"}, payload) {
			return clipboardCopiedMsg{method: "xclip"}
		}

		// SSH fallback: emit OSC 52 sequence (\x1b]52;c;<base64>\x07)
		encoded := base64.StdEncoding.EncodeToString([]byte(payload))
		osc52 := "\x1b]52;c;" + encoded + "\x07"
		dest := out
		if dest == nil {
			dest = os.Stdout
		}
		_, err := io.WriteString(dest, osc52)
		if err != nil {
			return clipboardCopiedMsg{method: "osc52", osc52Seq: osc52, err: err}
		}
		return clipboardCopiedMsg{method: "osc52", osc52Seq: osc52}
	}
}

func runClipboardTool(bin string, args []string, payload string) bool {
	path, err := exec.LookPath(bin)
	if err != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()

	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Stdin = strings.NewReader(payload)
	cmd.WaitDelay = 200 * time.Millisecond
	return cmd.Run() == nil
}

func scanReposCmd(roots []string) tea.Cmd {
	copied := make([]string, len(roots))
	copy(copied, roots)
	return func() tea.Msg {
		if len(copied) == 0 {
			copied = []string{"."}
		}
		repos, err := scanGitRepos(copied, 2)
		return reposScannedMsg{repos: repos, err: err}
	}
}

func expandHome(p string) string {
	p = strings.TrimSpace(p)
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			if p == "~" {
				return home
			}
			return filepath.Join(home, p[2:])
		}
	}
	return p
}

func cardToSearchItem(c contracts.DevCard) contracts.SearchItem {
	snap, _ := parseSnapshot(c.ContextSnapshotJSON)
	snippetParts := []string{"[" + normalizeColumn(c.Column) + "]"}
	if c.RepoPath != "" {
		snippetParts = append(snippetParts, filepath.Base(c.RepoPath))
	}
	if c.Branch != "" {
		snippetParts = append(snippetParts, c.Branch)
	}
	if snap.NextStep != "" {
		snippetParts = append(snippetParts, snap.NextStep)
	}
	return contracts.SearchItem{
		ID:         fmt.Sprintf("devcard:%d", c.ID),
		Module:     contracts.ModCoding,
		EntityType: "task",
		Title:      sanitizeRNF02(c.Title),
		Snippet:    sanitizeRNF02(strings.Join(snippetParts, " ")),
		Tags:       []string{"dev", strings.ToLower(normalizeColumn(c.Column))},
	}
}

func snippetToSearchItem(s contracts.CodeSnippet) contracts.SearchItem {
	tags := append([]string(nil), s.Tags...)
	if s.Language != "" {
		tags = append(tags, strings.ToLower(s.Language))
	}
	snipText := strings.TrimSpace(s.Summary)
	if snipText == "" {
		snipText = firstNonEmptyLine(s.Code)
	}
	return contracts.SearchItem{
		ID:         fmt.Sprintf("snippet:%d", s.ID),
		Module:     contracts.ModCoding,
		EntityType: "snippet",
		Title:      sanitizeRNF02(s.Title),
		Snippet:    sanitizeRNF02(snipText),
		Tags:       tags,
	}
}

func firstNonEmptyLine(s string) string {
	for _, line := range strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n") {
		t := strings.TrimSpace(line)
		if t != "" {
			return t
		}
	}
	return ""
}

func parseCommaTags(raw string) []string {
	parts := strings.Split(raw, ",")
	seen := make(map[string]bool)
	var out []string
	for _, p := range parts {
		t := strings.ToLower(strings.TrimSpace(p))
		t = strings.TrimPrefix(t, "#")
		if t != "" && !seen[t] {
			seen[t] = true
			out = append(out, t)
		}
	}
	sort.Strings(out)
	return out
}
