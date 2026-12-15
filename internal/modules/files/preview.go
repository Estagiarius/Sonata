package files

import (
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"

	tea "github.com/charmbracelet/bubbletea"

	"tui-workspace/internal/ui"
	"tui-workspace/internal/ui/components"
)

// Limites de leitura e renderização do painel de pré-visualização para evitar travamentos com arquivos grandes (RF-ARQ-02, RNF-05).
const (
	// maxTextPreviewBytes limita a leitura inicial de arquivos de texto e código (256 KiB).
	maxTextPreviewBytes = 256 * 1024
	// maxCSVPreviewBytes limita a leitura inicial de planilhas CSV (512 KiB).
	maxCSVPreviewBytes = 512 * 1024
	// maxPreviewLines limita a quantidade de linhas mantidas em memória no preview.
	maxPreviewLines = 1500
	// maxCSVRows limita a quantidade de linhas tabulares parseadas em CSVs extensos.
	maxCSVRows = 300
)

// errPdftotextMissing sinaliza ausência do binário externo `pdftotext` para degradação graciosa (RNF-06).
var errPdftotextMissing = errors.New("pdftotext indisponivel no sistema")

// defaultPdftotextRunner extrai texto bruto de um arquivo PDF via `pdftotext -- <absPath> -`
// limitando a leitura padrão a 512 KiB para evitar consumo excessivo de RAM (RF-ARQ-02, RNF-05, RNF-06).
func defaultPdftotextRunner(ctx context.Context, path string) ([]byte, error) {
	if _, err := exec.LookPath("pdftotext"); err != nil {
		return nil, errPdftotextMissing
	}
	absPath, err := filepath.Abs(path)
	if err != nil {
		absPath = filepath.Clean(path)
	}
	cmd := exec.CommandContext(ctx, "pdftotext", "--", absPath, "-")
	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	out, readErr := io.ReadAll(io.LimitReader(stdoutPipe, maxCSVPreviewBytes+1))
	truncated := len(out) > maxCSVPreviewBytes
	if truncated {
		out = out[:maxCSVPreviewBytes]
	}
	_ = stdoutPipe.Close()
	waitErr := cmd.Wait()
	if readErr != nil && !truncated {
		return nil, readErr
	}
	if waitErr != nil && !truncated {
		msg := strings.TrimSpace(sanitizeSingleLine(stderr.String()))
		if msg == "" {
			msg = sanitizeSingleLine(waitErr.Error())
		}
		return nil, errors.New(msg)
	}
	return out, nil
}

// loadPreviewCmd agenda um tea.Cmd assíncrono para inspecionar diretórios, extrair PDFs ou
// ler e formatar Markdown, código, CSV, texto ou binários, aplicando sanitização RNF-02 e
// descartando respostas antigas via m.preview.reqSeq (RF-ARQ-02, RNF-05, RNF-06).
func (m *Module) loadPreviewCmd(targetPath string) tea.Cmd {
	m.preview.reqSeq++
	seq := m.preview.reqSeq
	m.preview.loading = true
	m.preview.path = targetPath
	m.preview.title = sanitizeSingleLine(filepath.Base(targetPath))
	if m.preview.title == "" {
		m.preview.title = sanitizeSingleLine(targetPath)
	}

	styles := m.styles
	pdfRunner := m.pdftotextRunner
	if pdfRunner == nil {
		pdfRunner = defaultPdftotextRunner
	}

	return func() tea.Msg {
		title := sanitizeSingleLine(filepath.Base(targetPath))
		if title == "" {
			title = sanitizeSingleLine(targetPath)
		}

		info, err := os.Stat(targetPath)
		if err != nil {
			return previewLoadedMsg{
				seq:   seq,
				path:  targetPath,
				title: title,
				kind:  previewError,
				lines: []string{styles.StateErr.Render("Erro ao abrir: " + sanitizeSingleLine(err.Error()))},
			}
		}

		if info.IsDir() {
			lines := buildDirPreviewLines(targetPath, styles)
			return previewLoadedMsg{
				seq:   seq,
				path:  targetPath,
				title: title + "/",
				kind:  previewDir,
				lines: lines,
			}
		}

		if !info.Mode().IsRegular() {
			return previewLoadedMsg{
				seq:   seq,
				path:  targetPath,
				title: title,
				kind:  previewBinary,
				lines: []string{
					styles.StateWarn.Render("[Arquivo especial / nao regular - preview indisponivel]"),
					"",
					styles.TextSecondary.Render("Arquivo: " + title),
				},
			}
		}

		ext := strings.ToLower(filepath.Ext(targetPath))
		if ext == ".pdf" {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			out, pErr := pdfRunner(ctx, targetPath)
			if pErr != nil {
				msg := sanitizeSingleLine(pErr.Error())
				lines := []string{
					styles.StateWarn.Bold(true).Render(msg),
					"",
					styles.TextSecondary.Render("Arquivo: " + title),
					styles.TextSecondary.Render("Tamanho: " + formatFileSize(info.Size())),
				}
				if !errors.Is(pErr, errPdftotextMissing) && !strings.Contains(msg, "pdftotext indisponivel") {
					lines = append(lines, styles.TextMuted.Render("(Falha ao extrair texto com pdftotext)"))
				} else {
					lines = append(lines, styles.TextMuted.Render("Instale poppler-utils para visualizar texto de PDFs."))
				}
				return previewLoadedMsg{
					seq:   seq,
					path:  targetPath,
					title: title,
					kind:  previewPDF,
					lines: lines,
				}
			}
			clean := sanitizeRNF02(string(out))
			if strings.TrimSpace(clean) == "" {
				return previewLoadedMsg{
					seq:   seq,
					path:  targetPath,
					title: title,
					kind:  previewPDF,
					lines: []string{styles.TextMuted.Render("(PDF sem texto extraivel)")},
				}
			}
			rawLines := splitBoundedLines(clean, maxPreviewLines)
			return previewLoadedMsg{
				seq:   seq,
				path:  targetPath,
				title: title,
				kind:  previewPDF,
				lines: renderNumberedPlainLines(rawLines, styles),
			}
		}

		limit := maxTextPreviewBytes
		if ext == ".csv" {
			limit = maxCSVPreviewBytes
		}
		raw, truncated, err := readFilePrefix(targetPath, limit)
		if err != nil {
			return previewLoadedMsg{
				seq:   seq,
				path:  targetPath,
				title: title,
				kind:  previewError,
				lines: []string{styles.StateErr.Render("Erro ao ler arquivo: " + sanitizeSingleLine(err.Error()))},
			}
		}

		if isProbablyBinary(raw) {
			return previewLoadedMsg{
				seq:   seq,
				path:  targetPath,
				title: title,
				kind:  previewBinary,
				lines: []string{
					styles.StateWarn.Render("[Arquivo binario - preview textual indisponivel]"),
					"",
					styles.TextSecondary.Render("Arquivo: " + title),
					styles.TextSecondary.Render("Tamanho: " + formatFileSize(info.Size())),
				},
			}
		}

		clean := sanitizeRNF02(string(raw))
		if ext == ".csv" {
			lines := renderCSVPreviewLines(clean, styles)
			if truncated {
				lines = append(lines, styles.TextMuted.Render("... [CSV truncado para preview] ..."))
			}
			return previewLoadedMsg{
				seq:   seq,
				path:  targetPath,
				title: title,
				kind:  previewCSV,
				lines: lines,
			}
		}

		rawLines := splitBoundedLines(clean, maxPreviewLines)
		var lines []string
		var kind previewKind

		switch {
		case ext == ".md" || ext == ".markdown":
			kind = previewMarkdown
			lines = renderMarkdownPreviewLines(rawLines, styles)
		case isCodeExtension(ext) || isCodeFilename(filepath.Base(targetPath)):
			kind = previewCode
			lines = renderCodePreviewLines(rawLines, ext, styles)
		default:
			kind = previewText
			lines = renderNumberedPlainLines(rawLines, styles)
		}

		if truncated || len(rawLines) >= maxPreviewLines {
			lines = append(lines, styles.TextMuted.Render("... [conteudo truncado para preview] ..."))
		}

		return previewLoadedMsg{
			seq:   seq,
			path:  targetPath,
			title: title,
			kind:  kind,
			lines: lines,
		}
	}
}

// readFilePrefix lê até maxBytes do início do arquivo indicando se o conteúdo foi truncado (RNF-05).
func readFilePrefix(path string, maxBytes int) ([]byte, bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, false, err
	}
	defer f.Close()

	buf := make([]byte, maxBytes+1)
	n, err := io.ReadFull(f, buf)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return nil, false, err
	}
	if n > maxBytes {
		return buf[:maxBytes], true, nil
	}
	return buf[:n], false, nil
}

// isProbablyBinary detecta bytes nulos ou excesso (>20%) de bytes de controle nos primeiros 4 KiB (RF-ARQ-02).
func isProbablyBinary(data []byte) bool {
	if len(data) == 0 {
		return false
	}
	sample := data
	if len(sample) > 4096 {
		sample = sample[:4096]
	}
	nonText := 0
	for _, b := range sample {
		if b == 0 {
			return true
		}
		if b < 0x20 && b != '\n' && b != '\r' && b != '\t' && b != '\f' {
			nonText++
		}
	}
	return float64(nonText)/float64(len(sample)) > 0.20
}

// splitBoundedLines divide s em linhas limitando o resultado a maxLines.
func splitBoundedLines(s string, maxLines int) []string {
	lines := strings.Split(s, "\n")
	if len(lines) > 1 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	if len(lines) == 0 {
		return []string{""}
	}
	if len(lines) > maxLines {
		return lines[:maxLines]
	}
	return lines
}

// buildDirPreviewLines constrói um sumário estilizado dos primeiros 40 itens de um diretório (RF-ARQ-02).
func buildDirPreviewLines(dirPath string, styles *ui.Styles) []string {
	entries, err := readDirectoryEntries(dirPath)
	if err != nil {
		return []string{styles.StateErr.Render("Erro: " + sanitizeSingleLine(err.Error()))}
	}
	lines := []string{
		styles.CtxFiles.Bold(true).Render("[DIR] " + sanitizeSingleLine(dirPath)),
		styles.BorderMuted.Render(strings.Repeat("-", 32)),
	}
	nonParentTotal := 0
	for _, e := range entries {
		if !e.IsParent {
			nonParentTotal++
		}
	}
	count := 0
	for _, e := range entries {
		if e.IsParent {
			continue
		}
		count++
		if count > 40 {
			lines = append(lines, styles.TextMuted.Render(fmt.Sprintf("... (+%d itens)", nonParentTotal-40)))
			break
		}
		name := sanitizeSingleLine(e.Name)
		if e.IsDir {
			lines = append(lines, styles.CtxFiles.Render("  [DIR] "+name+"/"))
		} else {
			lines = append(lines, styles.TextPrimary.Render(fmt.Sprintf("  %-6s %s (%s)", e.Badge, name, formatFileSize(e.Size))))
		}
	}
	if count == 0 {
		lines = append(lines, styles.TextMuted.Render("  (Diretorio vazio)"))
	}
	return lines
}

// renderCSVPreviewLines formata dados CSV como tabela ASCII com larguras alinhadas e cabeçalho destacado (RF-ARQ-02, RNF-02).
func renderCSVPreviewLines(clean string, styles *ui.Styles) []string {
	if strings.TrimSpace(clean) == "" {
		return []string{styles.TextMuted.Render("(CSV vazio)")}
	}

	records, err := parseCSVFlexible(clean)
	if err != nil || len(records) == 0 {
		rawLines := splitBoundedLines(clean, maxPreviewLines)
		return renderNumberedPlainLines(rawLines, styles)
	}

	if len(records) > maxCSVRows {
		records = records[:maxCSVRows]
	}

	maxCols := 0
	for _, r := range records {
		if len(r) > maxCols {
			maxCols = len(r)
		}
	}
	if maxCols == 0 {
		return []string{styles.TextMuted.Render("(CSV vazio)")}
	}

	colWidths := make([]int, maxCols)
	for rowIdx, row := range records {
		for c := 0; c < len(row); c++ {
			cell := sanitizeSingleLine(strings.TrimSpace(row[c]))
			records[rowIdx][c] = cell
			w := len(cell)
			if w > colWidths[c] {
				colWidths[c] = w
			}
		}
	}

	const maxCellWidth = 22
	for c := range colWidths {
		if colWidths[c] < 1 {
			colWidths[c] = 1
		}
		if colWidths[c] > maxCellWidth {
			colWidths[c] = maxCellWidth
		}
	}

	out := make([]string, 0, len(records)+1)
	for rowIdx, row := range records {
		cells := make([]string, maxCols)
		for c := 0; c < maxCols; c++ {
			val := ""
			if c < len(row) {
				val = row[c]
			}
			val = components.Truncate(val, colWidths[c])
			if len(val) < colWidths[c] {
				val += strings.Repeat(" ", colWidths[c]-len(val))
			}
			cells[c] = val
		}
		line := strings.Join(cells, " | ")
		if rowIdx == 0 {
			out = append(out, styles.CtxFiles.Bold(true).Render(line))
			seps := make([]string, maxCols)
			for c := 0; c < maxCols; c++ {
				seps[c] = strings.Repeat("-", colWidths[c])
			}
			out = append(out, styles.BorderMuted.Render(strings.Join(seps, "-+-")))
		} else {
			out = append(out, styles.TextPrimary.Render(line))
		}
	}
	return out
}

// parseCSVFlexible analisa CSV separado por vírgula e faz fallback automático para ponto e vírgula ';'.
func parseCSVFlexible(clean string) ([][]string, error) {
	r := csv.NewReader(strings.NewReader(clean))
	r.FieldsPerRecord = -1
	r.LazyQuotes = true
	records, err := r.ReadAll()
	if err == nil && len(records) > 0 && len(records[0]) == 1 && strings.Contains(records[0][0], ";") {
		rSemi := csv.NewReader(strings.NewReader(clean))
		rSemi.Comma = ';'
		rSemi.FieldsPerRecord = -1
		rSemi.LazyQuotes = true
		if semiRecords, sErr := rSemi.ReadAll(); sErr == nil && len(semiRecords) > 0 && len(semiRecords[0]) > 1 {
			return semiRecords, nil
		}
	}
	return records, err
}

// renderNumberedPlainLines adiciona numeração de linhas alinhada à direita para texto plano e PDFs.
func renderNumberedPlainLines(rawLines []string, styles *ui.Styles) []string {
	numW := len(strconv.Itoa(len(rawLines)))
	if numW < 2 {
		numW = 2
	}
	out := make([]string, len(rawLines))
	for i, line := range rawLines {
		prefix := styles.TextMuted.Render(fmt.Sprintf("%*d | ", numW, i+1))
		out[i] = prefix + styles.TextPrimary.Render(line)
	}
	return out
}

// renderMarkdownPreviewLines aplica realce estrutural para títulos, citações, listas, divisores e cercas de código Markdown (RF-ARQ-02).
func renderMarkdownPreviewLines(rawLines []string, styles *ui.Styles) []string {
	numW := len(strconv.Itoa(len(rawLines)))
	if numW < 2 {
		numW = 2
	}
	out := make([]string, len(rawLines))
	inFence := false

	for i, line := range rawLines {
		prefix := styles.TextMuted.Render(fmt.Sprintf("%*d | ", numW, i+1))
		trimmed := strings.TrimSpace(line)

		if strings.HasPrefix(trimmed, "```") {
			inFence = !inFence
			out[i] = prefix + styles.StateAI.Render(line)
			continue
		}
		if inFence {
			out[i] = prefix + styles.CtxDev.Render(line)
			continue
		}

		switch {
		case strings.HasPrefix(trimmed, "#"):
			out[i] = prefix + styles.CtxDoc.Bold(true).Render(line)
		case strings.HasPrefix(trimmed, ">"):
			out[i] = prefix + styles.TextSecondary.Render(line)
		case strings.HasPrefix(trimmed, "- ") || strings.HasPrefix(trimmed, "* "):
			idx := strings.IndexAny(line, "-*")
			if idx >= 0 {
				out[i] = prefix + styles.TextPrimary.Render(line[:idx]) + styles.CtxFiles.Bold(true).Render(line[idx:idx+1]) + styles.TextPrimary.Render(line[idx+1:])
			} else {
				out[i] = prefix + styles.TextPrimary.Render(line)
			}
		case strings.HasPrefix(trimmed, "---") || strings.HasPrefix(trimmed, "==="):
			out[i] = prefix + styles.BorderMuted.Render(line)
		default:
			out[i] = prefix + styles.TextPrimary.Render(line)
		}
	}
	return out
}

// isCodeExtension identifica extensões de código-fonte e configuração elegíveis para realce léxico (RF-ARQ-02).
func isCodeExtension(ext string) bool {
	switch ext {
	case ".go", ".py", ".js", ".ts", ".jsx", ".tsx", ".rs", ".c", ".h", ".cpp", ".hpp",
		".java", ".sh", ".bash", ".zsh", ".sql", ".json", ".toml", ".yaml", ".yml",
		".html", ".css", ".xml", ".rb", ".php", ".lua", ".vim", ".conf", ".ini":
		return true
	default:
		return false
	}
}

// isCodeFilename identifica arquivos técnicos conhecidos sem extensão padrão (ex.: Makefile, go.mod).
func isCodeFilename(base string) bool {
	switch strings.ToLower(base) {
	case "makefile", "dockerfile", "go.mod", "go.sum", ".gitignore":
		return true
	default:
		return false
	}
}

// codeKeywords lista palavras reservadas de Go, Python, Rust, JS/TS e SQL para realce léxico sem dependências pesadas.
var codeKeywords = map[string]bool{
	"package": true, "import": true, "func": true, "type": true, "struct": true,
	"interface": true, "var": true, "const": true, "return": true, "if": true,
	"else": true, "for": true, "range": true, "switch": true, "case": true,
	"default": true, "select": true, "go": true, "defer": true, "chan": true,
	"map": true, "make": true, "new": true, "nil": true, "true": true, "false": true,
	"def": true, "class": true, "from": true, "as": true, "with": true, "try": true,
	"except": true, "async": true, "await": true, "yield": true, "lambda": true,
	"let": true, "fn": true, "pub": true, "use": true, "mod": true, "impl": true,
	"match": true, "enum": true, "export": true, "function": true, "while": true,
	"SELECT": true, "FROM": true, "WHERE": true, "INSERT": true, "UPDATE": true,
	"DELETE": true, "CREATE": true, "TABLE": true, "INTO": true, "VALUES": true,
}

// renderCodePreviewLines numera as linhas e aplica highlightCodeLine usando tokens semânticos do tema (RF-ARQ-02, RNF-01).
func renderCodePreviewLines(rawLines []string, ext string, styles *ui.Styles) []string {
	numW := len(strconv.Itoa(len(rawLines)))
	if numW < 2 {
		numW = 2
	}
	out := make([]string, len(rawLines))
	for i, line := range rawLines {
		prefix := styles.TextMuted.Render(fmt.Sprintf("%*d | ", numW, i+1))
		out[i] = prefix + highlightCodeLine(line, ext, styles)
	}
	return out
}

// highlightCodeLine colore comentários, literais de string, palavras-chave e números em uma linha de código.
func highlightCodeLine(line, ext string, styles *ui.Styles) string {
	if line == "" {
		return ""
	}
	trimmed := strings.TrimSpace(line)
	if strings.HasPrefix(trimmed, "//") ||
		(ext == ".sql" && strings.HasPrefix(trimmed, "--")) ||
		((ext == ".py" || ext == ".sh" || ext == ".bash" || ext == ".toml" || ext == ".yaml" || ext == ".yml") && strings.HasPrefix(trimmed, "#")) {
		return styles.TextMuted.Render(line)
	}

	var b strings.Builder
	i := 0
	for i < len(line) {
		ch := line[i]

		// Comentários inline.
		if ch == '/' && i+1 < len(line) && line[i+1] == '/' {
			b.WriteString(styles.TextMuted.Render(line[i:]))
			break
		}
		if ch == '#' && (ext == ".py" || ext == ".sh" || ext == ".bash" || ext == ".toml" || ext == ".yaml" || ext == ".yml") {
			b.WriteString(styles.TextMuted.Render(line[i:]))
			break
		}

		// Literais de string entre aspas.
		if ch == '"' || ch == '\'' || ch == '`' {
			quote := ch
			j := i + 1
			for j < len(line) {
				if line[j] == '\\' && quote != '`' && j+1 < len(line) {
					j += 2
					continue
				}
				if line[j] == quote {
					j++
					break
				}
				j++
			}
			b.WriteString(styles.StateOK.Render(line[i:j]))
			i = j
			continue
		}

		// Identificadores e palavras reservadas.
		if isIdentStart(ch) {
			j := i + 1
			for j < len(line) && isIdentPart(line[j]) {
				j++
			}
			tok := line[i:j]
			if codeKeywords[tok] || codeKeywords[strings.ToUpper(tok)] && ext == ".sql" {
				b.WriteString(styles.CtxDoc.Bold(true).Render(tok))
			} else {
				b.WriteString(styles.TextPrimary.Render(tok))
			}
			i = j
			continue
		}

		// Literais numéricos.
		if ch >= '0' && ch <= '9' {
			j := i + 1
			for j < len(line) && (unicode.IsDigit(rune(line[j])) || line[j] == '.' || line[j] == 'x' || (line[j] >= 'a' && line[j] <= 'f') || (line[j] >= 'A' && line[j] <= 'F')) {
				j++
			}
			b.WriteString(styles.CtxDev.Render(line[i:j]))
			i = j
			continue
		}

		// Sequência de pontuação ou espaços.
		j := i + 1
		for j < len(line) {
			next := line[j]
			if next == '"' || next == '\'' || next == '`' || next == '/' || next == '#' || isIdentStart(next) || (next >= '0' && next <= '9') {
				break
			}
			j++
		}
		b.WriteString(styles.TextPrimary.Render(line[i:j]))
		i = j
	}
	return b.String()
}

// isIdentStart informa se b pode iniciar um identificador ASCII.
func isIdentStart(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || b == '_'
}

// isIdentPart informa se b pode compor um identificador ASCII.
func isIdentPart(b byte) bool {
	return isIdentStart(b) || (b >= '0' && b <= '9')
}

// clampPreviewScroll limita m.preview.scrollOffset ao intervalo rolável do conteúdo carregado.
func (m *Module) clampPreviewScroll(visibleRows int) {
	if len(m.preview.lines) == 0 {
		m.preview.scrollOffset = 0
		return
	}
	if visibleRows < 1 {
		visibleRows = 1
	}
	maxOff := len(m.preview.lines) - visibleRows
	if maxOff < 0 {
		maxOff = 0
	}
	if m.preview.scrollOffset < 0 {
		m.preview.scrollOffset = 0
	}
	if m.preview.scrollOffset > maxOff {
		m.preview.scrollOffset = maxOff
	}
}

// renderPreviewCard renderiza o painel direito em modo pré-visualização com título, carregamento e fatia rolada (RF-ARQ-02, RNF-02).
func (m *Module) renderPreviewCard(focused bool, width, height int) string {
	innerH := height - 2
	if innerH < 1 {
		innerH = 1
	}

	title := "PREVIEW"
	if m.preview.title != "" {
		title = "PREVIEW: " + m.preview.title
	}

	var body string
	switch {
	case m.preview.loading:
		body = m.styles.TextMuted.Render("Carregando preview...")
	case m.preview.path == "":
		body = m.styles.TextMuted.Render("Selecione um arquivo e pressione [Enter] ou [p] para visualizar.")
	case len(m.preview.lines) == 0:
		body = m.styles.TextMuted.Render("(Arquivo vazio)")
	default:
		m.clampPreviewScroll(innerH)
		end := m.preview.scrollOffset + innerH
		if end > len(m.preview.lines) {
			end = len(m.preview.lines)
		}
		body = strings.Join(m.preview.lines[m.preview.scrollOffset:end], "\n")
	}

	return components.RenderCard(m.styles, title, body, width, height, focused, "ctx_files")
}
