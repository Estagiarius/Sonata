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

// cardsLoadedMsg entrega a lista de cards Kanban carregada assincronamente da CodingStore (RF-DEV-01, RNF-05).
type cardsLoadedMsg struct {
	cards []contracts.DevCard
	err   error
}

// cardSavedMsg confirma a persistência de um card Kanban e permite reconciliar o ID temporário local (RF-DEV-01).
type cardSavedMsg struct {
	tempID int64
	card   contracts.DevCard
	err    error
}

// cardDeletedMsg reporta o resultado da remoção assíncrona de um card Kanban (RF-DEV-01).
type cardDeletedMsg struct {
	id  int64
	err error
}

// snippetsLoadedMsg entrega os snippets retornados por ListSnippets para o termo consultado (RF-DEV-04, RNF-05).
type snippetsLoadedMsg struct {
	query    string
	snippets []contracts.CodeSnippet
	err      error
}

// snippetSavedMsg confirma a criação/atualização de um snippet no cofre técnico e reconcilia tempID (RF-DEV-04).
type snippetSavedMsg struct {
	tempID  int64
	snippet contracts.CodeSnippet
	err     error
}

// cardLinksLoadedMsg entrega os vínculos cruzados consultados no LinkGraph para um card (RF-CORE-03).
type cardLinksLoadedMsg struct {
	cardID int64
	links  []contracts.SearchItem
	err    error
}

// branchDetectedMsg transporta o branch Git detectado automaticamente ao abrir o Context Snapshot (RF-DEV-02).
type branchDetectedMsg struct {
	dir    string
	branch string
	err    error
}

// manualLookupTarget identifica qual painel originou a consulta tldr/man para rotear a resposta corretamente.
type manualLookupTarget int

const (
	// lookupTargetManuals encaminha resultados para a sub-aba [2] Manuais.
	lookupTargetManuals manualLookupTarget = iota
	// lookupTargetQuick encaminha resultados para o painel TLDR/MAN do Board.
	lookupTargetQuick
)

// manualLookupMsg contém os textos extraídos de tldr e man (ou erro gracioso) para uma consulta (RF-DEV-03, RNF-06).
type manualLookupMsg struct {
	target        manualLookupTarget
	query         string
	tldrAvailable bool
	tldrText      string
	manAvailable  bool
	manText       string
	errMsg        string
}

// clipboardCopiedMsg confirma o método usado na cópia de snippet/manual (wl-copy, xclip ou OSC 52, RF-DEV-04).
type clipboardCopiedMsg struct {
	method   string
	osc52Seq string
	err      error
}

// editorFeedbackMsg retorna feedback seguro quando o $EDITOR não está configurado ou falta no PATH (RF-DEV-02, RNF-06).
type editorFeedbackMsg struct {
	ok      bool
	message string
}

// launchEditorMsg carrega os argumentos preparados para suspender a TUI e abrir o editor externo via tea.ExecProcess (RF-DEV-02).
type launchEditorMsg struct {
	args   []string
	target string
	line   int
}

// editorFinishedMsg sinaliza o retorno do processo externo $EDITOR para atualizar o status dos repositórios (RF-DEV-02).
type editorFinishedMsg struct {
	err error
}

// reposScannedMsg entrega a lista ordenada de repositórios Git locais inspecionados (RF-DEV-05, RNF-05).
type reposScannedMsg struct {
	repos []RepoStatus
	err   error
}

// loadCardsCmd carrega os cards Kanban da CodingStore em background e os indexa
// no SearchRegistry global para busca via Ctrl+K (RF-DEV-01, RF-CORE-02, RNF-05).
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

// saveCardCmd persiste card na CodingStore (convertendo ID negativo temporário em
// novo registro) e atualiza o índice global de busca (RF-DEV-01, RNF-05).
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

// deleteCardCmd remove assincronamente um card Kanban por id e limpa sua entrada
// do SearchRegistry (RF-DEV-01, RNF-05).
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

// loadSnippetsCmd consulta snippets do cofre técnico filtrando por query e
// sincroniza o índice de busca global quando a consulta é vazia (RF-DEV-04, RNF-05).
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

// saveSnippetCmd salva ou atualiza um snippet técnico na CodingStore (reconciliando
// ID temporário negativo) e indexa-o no SearchRegistry (RF-DEV-04, RNF-05).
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

// loadLinksCmd busca no LinkGraph os vínculos cruzados ligados ao devcard informado (RF-CORE-03, RNF-05).
func loadLinksCmd(links contracts.LinkGraph, cardID int64) tea.Cmd {
	return func() tea.Msg {
		if links == nil || cardID <= 0 {
			return cardLinksLoadedMsg{cardID: cardID}
		}
		items, err := links.GetLinks("devcard", strconv.FormatInt(cardID, 10))
		return cardLinksLoadedMsg{cardID: cardID, links: items, err: err}
	}
}

// detectBranchCmd descobre o branch Git atual de dir com timeout curto para
// preencher automaticamente o Context Snapshot sem travar a UI (RF-DEV-02, RNF-05).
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

// prepareEditorCmd valida $EDITOR no PATH (suportando argumentos com aspas) e resolve o alvo
// (arquivo/diretório e linha) antes de emitir launchEditorMsg ou feedback gracioso (RF-DEV-02, RNF-06).
func prepareEditorCmd(projectDir, filePath string, line int) tea.Cmd {
	return func() tea.Msg {
		editorEnv := strings.TrimSpace(os.Getenv("EDITOR"))
		if editorEnv == "" {
			return editorFeedbackMsg{
				ok:      false,
				message: "[!] Variavel $EDITOR nao configurada (modo headless)",
			}
		}
		fields, err := splitShellCommand(editorEnv)
		if err != nil || len(fields) == 0 {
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

// splitShellCommand interpreta argumentos de linha de comando suportando aspas
// simples, aspas duplas e escape por barra invertida (RF-DEV-02).
func splitShellCommand(raw string) ([]string, error) {
	var args []string
	var cur strings.Builder
	inToken := false
	inSingle := false
	inDouble := false
	escaped := false

	for _, r := range raw {
		switch {
		case escaped:
			cur.WriteRune(r)
			escaped = false
			inToken = true
		case inSingle:
			if r == '\'' {
				inSingle = false
			} else {
				cur.WriteRune(r)
			}
			inToken = true
		case inDouble:
			if r == '\\' {
				escaped = true
			} else if r == '"' {
				inDouble = false
			} else {
				cur.WriteRune(r)
			}
			inToken = true
		default:
			switch r {
			case '\\':
				escaped = true
				inToken = true
			case '\'':
				inSingle = true
				inToken = true
			case '"':
				inDouble = true
				inToken = true
			case ' ', '\t', '\n', '\r':
				if inToken {
					args = append(args, cur.String())
					cur.Reset()
					inToken = false
				}
			default:
				cur.WriteRune(r)
				inToken = true
			}
		}
	}
	if escaped || inSingle || inDouble {
		return nil, errors.New("aspas ou escape nao fechados no comando")
	}
	if inToken {
		args = append(args, cur.String())
	}
	return args, nil
}

// resolveEditorTarget combina projectDir e filePath (expandindo ~) para obter
// o caminho existente mais específico a passar ao editor externo (RF-DEV-02).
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

// buildEditorExecCmd monta o *exec.Cmd para tea.ExecProcess com os.Stdin/Stdout/Stderr
// reais conectados e incluindo +<linha> quando o editor suporta (RF-DEV-02).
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
	cmd := exec.Command(msg.args[0], args...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd
}

// isLineFlagEditor informa se o binário de editor aceita a sintaxe +N para ir à linha N.
func isLineFlagEditor(base string) bool {
	switch base {
	case "vi", "vim", "nvim", "nano", "emacs", "hx", "helix", "micro":
		return true
	default:
		return false
	}
}

// lookupSystemManualCmd consulta assincronamente páginas `tldr` e `man` do
// sistema com timeout de 3s, limpeza de overstrikes/ANSI e degradação graciosa
// quando os utilitários não estiverem instalados (RF-DEV-03, RNF-05, RNF-06).
func lookupSystemManualCmd(query string, target manualLookupTarget) tea.Cmd {
	q := strings.TrimSpace(query)
	return func() tea.Msg {
		topic := sanitizeManualTopic(q)
		if topic == "" {
			return manualLookupMsg{
				target: target,
				query:  q,
				errMsg: "Informe um comando valido para consultar man/tldr.",
			}
		}

		res := manualLookupMsg{target: target, query: q}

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
			cmd := exec.CommandContext(ctx, manPath, "--", topic)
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

// sanitizeManualTopic extrai o primeiro token seguro de comando, sanitiza caracteres
// permitidos e garante início alfanumérico ASCII antes de invocar man/tldr (RF-DEV-03).
func sanitizeManualTopic(raw string) string {
	fields := strings.Fields(strings.TrimSpace(raw))
	if len(fields) == 0 {
		return ""
	}
	var b strings.Builder
	for _, r := range fields[0] {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') ||
			r == '_' || r == '-' || r == '.' || r == ':' {
			b.WriteRune(r)
		}
	}
	cleaned := b.String()
	if cleaned == "" {
		return ""
	}
	first := cleaned[0]
	if !((first >= 'a' && first <= 'z') || (first >= 'A' && first <= 'Z') || (first >= '0' && first <= '9')) {
		return ""
	}
	return cleaned
}

// cleanManualOutput remove overstrikes groff, sequências ANSI e normaliza quebras
// de linha para garantir aderência estrita a RNF-02 na exibição de manuais (RF-DEV-03).
func cleanManualOutput(raw string) string {
	s := stripOverstrikes(raw)
	s = ui.StripANSI(s)
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "")
	s = sanitizeRNF02(s)
	return strings.TrimRight(s, "\n")
}

// osc52MaxEncodedBytes limita o payload Base64 de fallback OSC 52 conforme a maioria dos terminais (74 KiB).
const osc52MaxEncodedBytes = 74 * 1024

// copyClipboardCmd copia text em background tentando `wl-copy`, depois `xclip` e,
// por fim, emitindo sequência OSC 52 (com passthrough tmux e limite 74 KiB) para SSH (RF-DEV-04, RNF-05, RNF-07).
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

		// Fallback SSH: limita Base64 a 74 KiB e adapta DCS passthrough quando dentro de tmux.
		encoded := base64.StdEncoding.EncodeToString([]byte(payload))
		if len(encoded) > osc52MaxEncodedBytes {
			return clipboardCopiedMsg{
				method: "osc52",
				err:    errors.New("conteudo excede limite de 74 KiB do OSC 52"),
			}
		}
		osc52 := "\x1b]52;c;" + encoded + "\x07"
		if strings.TrimSpace(os.Getenv("TMUX")) != "" {
			osc52 = "\x1bPtmux;\x1b" + strings.ReplaceAll(osc52, "\x1b", "\x1b\x1b") + "\x1b\\"
		}
		dest := out
		if dest == nil {
			dest = io.Discard
		}
		_, err := io.WriteString(dest, osc52)
		if err != nil {
			return clipboardCopiedMsg{method: "osc52", osc52Seq: osc52, err: err}
		}
		return clipboardCopiedMsg{method: "osc52", osc52Seq: osc52}
	}
}

// runClipboardTool executa um utilitário de clipboard local (wl-copy/xclip) com
// timeout curto enviando payload pela entrada padrão (RF-DEV-04, RNF-05).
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

// scanReposCmd executa o escaneamento assíncrono de repositórios Git até 2 níveis
// abaixo dos diretórios configurados em roots (RF-DEV-05, RNF-05).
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

// expandHome expande o prefixo "~" para o diretório pessoal do usuário atual.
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

// cardToSearchItem converte um DevCard em contracts.SearchItem indexável na busca global (RF-CORE-02).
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

// snippetToSearchItem converte um CodeSnippet em contracts.SearchItem para o SearchRegistry (RF-CORE-02, RF-DEV-04).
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

// firstNonEmptyLine devolve a primeira linha não vazia de s para compor resumos de busca.
func firstNonEmptyLine(s string) string {
	for _, line := range strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n") {
		t := strings.TrimSpace(line)
		if t != "" {
			return t
		}
	}
	return ""
}

// parseCommaTags divide tags separadas por vírgula, normalizando em minúsculas,
// removendo prefixo '#' e ordenando sem duplicatas (RF-DEV-04).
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
