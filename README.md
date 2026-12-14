# TUI All-in-One Workspace

Aplicação de terminal (*TUI*) *local-first* e 100% orientada a teclado para integrar em um único binário estático as rotinas de **Psicologia/Saúde** (com cofre clínico criptografado e fisicamente isolado), **Docência** (hierarquia acadêmica, planos, diário de classe, notas e assistente Ollama), **Programação** (Kanban, *Context Snapshot*, `man`/`tldr`/snippets e status Git), **Calendário** (`.ics` e *time-blocking*) e **Suporte ao TDAH** (captura rápida universal, regra dos 3 focos, Pomodoro e Modo Túnel).

## Arquitetura Modular

- `cmd/workspace/main.go`: ponto de entrada único com injeção de dependências e `--dry-run-ui`.
- `internal/contracts/`: interfaces puras de comunicação entre módulos (`WorkspaceModule`, `EventBus`, `AIService`, `SearchRegistry`, `LinkGraph`, `ClinicalVault` e repositórios de domínio).
- `internal/core/`: roteador Bubble Tea (`App`), `InMemoryBus` thread-safe, `Registry` sem perda de estado e modais globais (`Ctrl+Space`, `Ctrl+K`, `?`, Modo Túnel `F11`).
- `internal/ui/`: carregador de tema (`theme.toml`) com detecção automática de TTY puro (`ANSI 16`) vs `TrueColor`, tokens de estilo e widgets ASCII/Box-Drawing (`Card`, `Modal`, `Progress`, `Sparkline`, `StatusBar`, `ZenView`).
- `internal/infra/`:
  - `db/sqlite.go`: banco principal `core.db` via `modernc.org/sqlite` (Pure-Go) em modo WAL.
  - `vault/guard.go` + `db/sqlcipher.go`: validação de dispositivo separado via `/proc/mounts`, auto-lock por inatividade (5 min) e banco clínico `clinica.db` cifrado com `AES-256-GCM` + `Argon2id`.
  - `ollama/client.go`: cliente HTTP assíncrono para `localhost:11434` com barreira arquitetural bloqueando qualquer requisição originada em `health_psi`.
- `internal/modules/`: 7 módulos independentes (`dashboard`, `calendar`, `files`, `health_psi`, `teaching`, `coding`, `tdah`) sem imports cruzados entre si.

## Build Estático (Pure-Go, Zero Dependências C)

```bash
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/tui-workspace ./cmd/workspace
```

Flags disponíveis:

- `--dry-run-ui`: renderiza todas as 7 abas em `80x24` e `100x30`, valida a regra estrita `RNF-02` e imprime diagnóstico sem exigir terminal interativo.
- `--data-dir`: diretório para `core.db` e exportações `.ics` (padrão `$XDG_DATA_HOME/tui-workspace`).
- `--config-dir`: diretório para `theme.toml` (padrão `$XDG_CONFIG_HOME/tui-workspace`).
- `--vault-path`: ponto de montagem do volume externo clínico (padrão `/mnt/cofre_clinico`).
- `--ollama-url`: endereço do Ollama local (padrão `http://localhost:11434`).

## Atalhos Globais

| Atalho | Ação |
| :--- | :--- |
| `Alt+1` .. `Alt+7` (ou `Esc` seguido de `1`..`7`) | Alternar entre os 7 módulos preservando estado |
| `F9` / `F10` | Aba anterior / Próxima aba (fallback para TTY Linux) |
| `Ctrl+Space` (`Ctrl+@`) | Captura Rápida TDAH (`#psi`, `#doc`, `#dev`, `#tdah`, `#arq`, `@hoje`) |
| `Ctrl+K` | Paleta de Comandos & Busca Global |
| `F11` / `Ctrl+F` | Alternar Modo Túnel (Foco Único) |
| `?` | Ajuda global e atalhos contextuais |
| `Ctrl+C` / `Ctrl+Q` | Encerrar aplicação trancando o cofre clínico |

## Privacidade e Cofre Clínico (`/mnt/cofre_clinico`)

- O módulo `health_psi` exige que `/mnt/cofre_clinico` esteja montado em um dispositivo distinto de `/` (verificado via `/proc/mounts`).
- Todos os registros de pacientes e evoluções residem exclusivamente em `/mnt/cofre_clinico/clinica.db` cifrados com `AES-256-GCM` e chave derivada por `Argon2id`.
- A chave é zerada da RAM após 5 minutos de inatividade ou via `Ctrl+L`.
- O `SearchRegistry` e o cliente Ollama (`AIService`) rejeitam qualquer operação vinda de `health_psi`.

## Testes e Verificação

```bash
go mod tidy && go mod verify
CGO_ENABLED=1 go test -race -v ./...
TERM=linux COLORTERM="" ./bin/tui-workspace --dry-run-ui
```
