package coding

import (
	"strings"
	"unicode"

	"tui-workspace/internal/ui"
)

// cheatSheet representa um guia técnico embutido para consulta offline
// instantânea na aba de Manuais e na busca rápida do Board (RF-DEV-03).
type cheatSheet struct {
	ID       string
	Category string
	Title    string
	Tags     []string
	Summary  string
	Language string
	Body     string
}

// embeddedCheatSheets contém os cinco guias técnicos offline (Git, Linux/Bash,
// SQL/SQLite, Go e Python) disponíveis mesmo sem man/tldr instalados (RF-DEV-03, RNF-06).
var embeddedCheatSheets = []cheatSheet{
	{
		ID:       "cs:git-workflow",
		Category: "Git",
		Title:    "Git: Branches, Rebase & Reflog",
		Tags:     []string{"git", "branch", "rebase", "reflog", "stash"},
		Summary:  "Fluxo diario de branches, rebase interativo e recuperacao com reflog",
		Language: "bash",
		Body: `# Git: Branches, Rebase & Reflog

## Status e diff
git status -sb                   # branch, ahead/behind e arquivos dirty
git diff --staged                # diferencas prontas para commit

## Branches e trabalho paralelo
git switch -c feat/novo-modulo   # cria e troca para branch
git worktree add ../wt feat/x    # checkout paralelo sem stash

## Limpeza de historico (antes de push)
git rebase -i HEAD~3             # squash/fixup dos ultimos 3 commits
git commit --amend --no-edit     # incorpora staged no ultimo commit

## Recuperacao de emergencia
git reflog                       # historico local de HEAD
git reset --hard HEAD@{2}        # restaura estado antes do erro
git cherry-pick <sha>            # aplica commit especifico`,
	},
	{
		ID:       "cs:linux-bash",
		Category: "Linux/Bash",
		Title:    "Linux/Bash: Processos, Arquivos & SSH",
		Tags:     []string{"linux", "bash", "systemd", "ss", "grep", "ssh", "tmux"},
		Summary:  "Comandos essenciais de inspecao de processos, portas, logs e SSH",
		Language: "bash",
		Body: `# Linux / Bash: Operacao e Diagnostico

## Processos, portas e discos
ss -tulpen                       # sockets TCP/UDP em escuta + PID
lsof -i :8080                    # processo usando a porta 8080
lsblk -f                         # discos, particoes e filesystems
df -hT                           # uso de disco por ponto de montagem

## Logs e servicos (systemd)
journalctl -u servico -n 80 -f   # ultimas 80 linhas em tempo real
systemctl --user status app      # status de unit do usuario

## Busca rapida e pipes
rg -n "pattern" internal/        # busca com ripgrep e numero de linha
find . -maxdepth 2 -name "*.go"  # busca arquivos ate 2 niveis

## SSH e tmux
ssh -L 11434:127.0.0.1:11434 srv # tunel local para Ollama remoto
tmux new -As work                # cria ou anexa na sessao work`,
	},
	{
		ID:       "cs:sql-sqlite",
		Category: "SQL/SQLite",
		Title:    "SQL/SQLite: WAL Mode, Indices & CTEs",
		Tags:     []string{"sql", "sqlite", "sqlite3", "wal", "pragma", "cte", "fts5"},
		Summary:  "Configuracao concorrente SQLite WAL, CTEs e planos de consulta",
		Language: "sql",
		Body: `# SQL / SQLite: Concorrencia e Consultas

## Pragmas recomendados (local-first)
PRAGMA journal_mode=WAL;         -- leitura concorrente sem bloquear escrita
PRAGMA busy_timeout=5000;        -- espera ate 5s em lock transitorio
PRAGMA foreign_keys=ON;          -- integridade referencial ativa
PRAGMA synchronous=NORMAL;       -- balanco seguro com WAL

## Diagnostico de performance
EXPLAIN QUERY PLAN
SELECT id, title FROM dev_cards WHERE column = 'FOCUS';

## CTE e Upsert
WITH ativos AS (
  SELECT id, title FROM tasks WHERE status = 'FOCUS'
)
SELECT * FROM ativos LIMIT 3;

INSERT INTO health_logs (date, energy_level)
VALUES ('2026-12-14', 4)
ON CONFLICT(date) DO UPDATE SET energy_level = excluded.energy_level;`,
	},
	{
		ID:       "cs:go-patterns",
		Category: "Go",
		Title:    "Go: Concorrencia, Context & Testes -race",
		Tags:     []string{"go", "golang", "goroutine", "context", "race", "bubbletea"},
		Summary:  "Padroes seguros com context, sync, erros e Bubble Tea",
		Language: "go",
		Body: `# Go: Concorrencia, Context e Testes

## Context com timeout para subprocessos
ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
defer cancel()
cmd := exec.CommandContext(ctx, "git", "-C", dir, "status", "--porcelain=v1")

## Tratamento moderno de erros
if errors.Is(err, os.ErrNotExist) {
    return nil
}

## Bubble Tea: I/O sempre via tea.Cmd
func loadDataCmd(store CodingStore) tea.Cmd {
    return func() tea.Msg {
        items, err := store.ListDevCards()
        return cardsLoadedMsg{items: items, err: err}
    }
}

## Verificacao obrigatoria de data races
// CGO_ENABLED=1 go test -race -v ./internal/modules/coding/...`,
	},
	{
		ID:       "cs:python-core",
		Category: "Python",
		Title:    "Python: Typing, Dataclasses & SQLite",
		Tags:     []string{"python", "py", "dataclass", "sqlite3", "pytest", "uv"},
		Summary:  "Padroes modernos Python 3.11+ com dataclasses, typing e sqlite3",
		Language: "python",
		Body: `# Python 3.11+: Estruturas, Typing e Banco

## Dataclass imutavel
from dataclasses import dataclass

@dataclass(frozen=True)
class ContextSnapshot:
    project_dir: str
    branch: str
    next_step: str

## SQLite com transacao automatica
import sqlite3

with sqlite3.connect("core.db") as conn:
    conn.execute("PRAGMA journal_mode=WAL")
    rows = conn.execute("SELECT id, title FROM dev_cards").fetchall()

## Ambientes virtuais e testes
# uv venv && source .venv/bin/activate
# pytest -q -k "kanban"`,
	},
}

// highlightCode aplica realce de sintaxe léxico próprio (alternativa leve
// equivalente ao Chroma, sem dependências externas) usando exclusivamente tokens
// de tema Lipgloss para compatibilidade TrueColor/ANSI 16 e RNF-02 (RF-DEV-03, RF-DEV-04, RNF-01).
func highlightCode(styles *ui.Styles, lang string, code string) string {
	if styles == nil {
		styles = ui.NewStyles(nil)
	}
	clean := sanitizeRNF02(strings.ReplaceAll(strings.ReplaceAll(code, "\r\n", "\n"), "\r", ""))
	if clean == "" {
		return ""
	}

	normLang := normalizeLang(lang)
	lines := strings.Split(clean, "\n")
	out := make([]string, len(lines))
	for i, line := range lines {
		out[i] = highlightLine(styles, normLang, line)
	}
	return strings.Join(out, "\n")
}

// normalizeLang padroniza apelidos de linguagem ("golang", "sh", "sqlite3", "py")
// para os analisadores suportados por highlightLine (RF-DEV-04).
func normalizeLang(lang string) string {
	l := strings.ToLower(strings.TrimSpace(lang))
	switch l {
	case "golang":
		return "go"
	case "sh", "zsh", "shell", "git", "linux":
		return "bash"
	case "sqlite", "sqlite3":
		return "sql"
	case "py":
		return "python"
	default:
		return l
	}
}

// highlightLine tokeniza uma linha de código ou cheat sheet destacando títulos
// Markdown, comentários, strings literais, palavras-chave, números e flags CLI (RF-DEV-04).
func highlightLine(styles *ui.Styles, lang string, line string) string {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return line
	}

	// Cabeçalhos Markdown / seções internas dos cheat sheets.
	if strings.HasPrefix(trimmed, "# ") || strings.HasPrefix(trimmed, "## ") || strings.HasPrefix(trimmed, "### ") {
		return styles.CtxDev.Bold(true).Render(line)
	}

	// Comentários de linha inteira conforme a linguagem.
	if (lang == "go" && strings.HasPrefix(trimmed, "//")) ||
		(lang == "sql" && strings.HasPrefix(trimmed, "--")) ||
		((lang == "bash" || lang == "python" || lang == "") && strings.HasPrefix(trimmed, "#")) {
		return styles.TextMuted.Render(line)
	}

	var b strings.Builder
	i := 0
	n := len(line)
	for i < n {
		// Comentários inline até o fim da linha.
		if lang == "go" && i+1 < n && line[i] == '/' && line[i+1] == '/' {
			b.WriteString(styles.TextMuted.Render(line[i:]))
			break
		}
		if lang == "sql" && i+1 < n && line[i] == '-' && line[i+1] == '-' {
			b.WriteString(styles.TextMuted.Render(line[i:]))
			break
		}
		if (lang == "bash" || lang == "python") && line[i] == '#' && (i == 0 || line[i-1] == ' ' || line[i-1] == '\t') {
			b.WriteString(styles.TextMuted.Render(line[i:]))
			break
		}

		// Literais de string ("...", '...', `...`).
		if line[i] == '"' || line[i] == '\'' || line[i] == '`' {
			quote := line[i]
			j := i + 1
			for j < n {
				if line[j] == '\\' && quote != '`' && j+1 < n {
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

		// Identificadores, palavras-chave e comandos CLI iniciais.
		if isIdentStart(line[i]) {
			j := i + 1
			for j < n && isIdentPart(line[j]) {
				j++
			}
			tok := line[i:j]
			if isLangKeyword(lang, tok) {
				b.WriteString(styles.CtxDoc.Bold(true).Render(tok))
			} else if isCommandOrBuiltin(lang, tok) && i == firstNonSpaceIdx(line) {
				b.WriteString(styles.CtxDev.Render(tok))
			} else {
				b.WriteString(styles.TextPrimary.Render(tok))
			}
			i = j
			continue
		}

		// Literais numéricos.
		if unicode.IsDigit(rune(line[i])) {
			j := i + 1
			for j < n && (unicode.IsDigit(rune(line[j])) || line[j] == '.' || line[j] == '_') {
				j++
			}
			b.WriteString(styles.StateWarn.Render(line[i:j]))
			i = j
			continue
		}

		// Flags de linha de comando como --porcelain ou -C em bash.
		if lang == "bash" && line[i] == '-' && (i == 0 || line[i-1] == ' ') && i+1 < n && isIdentPart(line[i+1]) {
			j := i + 1
			for j < n && (isIdentPart(line[j]) || line[j] == '-' || line[j] == '=') {
				j++
			}
			b.WriteString(styles.CtxFiles.Render(line[i:j]))
			i = j
			continue
		}

		// Demais pontuações e espaços em branco.
		j := i + 1
		for j < n && !isTokenBoundary(line[j]) {
			j++
		}
		b.WriteString(styles.TextPrimary.Render(line[i:j]))
		i = j
	}
	return b.String()
}

// firstNonSpaceIdx retorna o índice do primeiro caractere não branco em s.
func firstNonSpaceIdx(s string) int {
	for i := 0; i < len(s); i++ {
		if s[i] != ' ' && s[i] != '\t' {
			return i
		}
	}
	return len(s)
}

// isTokenBoundary indica se o byte b inicia um novo token léxico no realce.
func isTokenBoundary(b byte) bool {
	return b == '"' || b == '\'' || b == '`' || b == '#' || b == '/' || b == '-' || isIdentStart(b) || (b >= '0' && b <= '9')
}

// isIdentStart verifica se b pode iniciar um identificador ASCII.
func isIdentStart(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || b == '_'
}

// isIdentPart verifica se b pode compor o corpo de um identificador ASCII.
func isIdentPart(b byte) bool {
	return isIdentStart(b) || (b >= '0' && b <= '9')
}

// isCommandOrBuiltin identifica utilitários comuns de terminal em linhas bash para destaque.
func isCommandOrBuiltin(lang, tok string) bool {
	if lang != "bash" {
		return false
	}
	switch tok {
	case "git", "ss", "lsof", "lsblk", "df", "journalctl", "systemctl", "rg", "find", "ssh", "tmux", "sqlite3", "pytest", "uv", "go":
		return true
	}
	return false
}

// isLangKeyword verifica se tok é palavra reservada em Go, SQL, Python ou Bash.
func isLangKeyword(lang, tok string) bool {
	switch lang {
	case "go":
		switch tok {
		case "package", "import", "func", "type", "struct", "interface", "return", "if", "else", "for", "range", "switch", "case", "default", "defer", "go", "select", "var", "const", "chan", "map", "nil", "true", "false":
			return true
		}
	case "sql":
		switch strings.ToUpper(tok) {
		case "SELECT", "FROM", "WHERE", "INSERT", "INTO", "VALUES", "UPDATE", "SET", "DELETE", "WITH", "AS", "ON", "CONFLICT", "DO", "PRAGMA", "EXPLAIN", "QUERY", "PLAN", "LIMIT", "ORDER", "BY", "JOIN", "AND", "OR":
			return true
		}
	case "python":
		switch tok {
		case "from", "import", "def", "class", "with", "as", "return", "if", "elif", "else", "for", "in", "while", "try", "except", "async", "await", "True", "False", "None":
			return true
		}
	case "bash":
		switch tok {
		case "if", "then", "else", "fi", "for", "do", "done", "case", "esac", "export", "source", "local":
			return true
		}
	}
	return false
}

// stripOverstrikes remove formatação de backspace do groff/nroff (ex.: "N\bNA\bAM\bME\bE"
// ou "_\bx") em páginas `man` para leitura limpa no terminal (RF-DEV-03, RNF-02).
func stripOverstrikes(s string) string {
	if !strings.ContainsRune(s, '\b') {
		return s
	}
	runes := []rune(s)
	out := make([]rune, 0, len(runes))
	for _, r := range runes {
		if r == '\b' {
			if len(out) > 0 {
				out = out[:len(out)-1]
			}
			continue
		}
		out = append(out, r)
	}
	return string(out)
}
