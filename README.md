# TUI All-in-One Workspace

Aplicação de terminal (*TUI*) *local-first* e 100% orientada a teclado para integrar em um único binário estático as rotinas de **Psicologia/Saúde** (com cofre clínico criptografado e fisicamente isolado), **Docência** (hierarquia acadêmica, planos, diário de classe, notas e assistente Ollama), **Programação** (Kanban, *Context Snapshot*, `man`/`tldr`/snippets e status Git), **Calendário** (`.ics` e *time-blocking*) e **Suporte ao TDAH** (captura rápida universal, regra dos 3 focos, Pomodoro e Modo Túnel).

## Índice de Navegação (Humanos e Agentes de IA)

| Documento / Recurso | Público-Alvo | Conteúdo |
| :--- | :--- | :--- |
| [AGENTS.md](AGENTS.md) | Agentes de IA & Orquestradores | Regras invioláveis, comandos de build/lint/isolamento, prompts de domínio e checklist pré-merge |
| [.agents/rules/documentacao-ptbr.md](.agents/rules/documentacao-ptbr.md) | Agentes de IA & Contribuidores | Regra 5 de documentação viva (`doc.go`, comentários pt-BR com `RF`/`RNF`, política `RNF-02` e sincronia de guias) |
| [docs/ARQUITETURA.md](docs/ARQUITETURA.md) | Humanos & Agentes de IA | Arquitetura em camadas, diagramas Mermaid (isolamento e ciclo TEA + EventBus), matriz de eventos e Design System |
| [docs/MODULOS-E-FLUXOS.md](docs/MODULOS-E-FLUXOS.md) | Humanos & Agentes de IA | Todas as 7 abas (`Alt+1..Alt+7`), overlays globais, máquinas de estado, atalhos reais e fluxos inter-módulos |
| [docs/SEGURANCA-E-DADOS.md](docs/SEGURANCA-E-DADOS.md) | Humanos & Agentes de IA | Dicionário de dados (`core.db` e `clinica.db`), criptografia Pure-Go AES-256-GCM + Argon2id, `MountGuard` e barreiras `RF-PSI-06` |
| [docs/MAPA-DO-CODIGO.md](docs/MAPA-DO-CODIGO.md) | Humanos & Agentes de IA | Inventário completo dos 16 pacotes Go (incluindo `doc.go`) e matriz de rastreabilidade `RF/RNF -> pacote -> símbolo -> teste` |
| [docs/MANUAL-CONFIGURACAO.md](docs/MANUAL-CONFIGURACAO.md) | Usuários & Operadores | Manual completo de compilação, flags CLI, diretórios XDG, `theme.toml`, navegação, TTY/`tmux`, Cofre Clínico LUKS, Ollama, backup e solução de problemas |
| [docs/PROTOCOLO-TESTES-QA.md](docs/PROTOCOLO-TESTES-QA.md) | Testers Humanos & QA | Suite algorítmica `TA-00`–`TA-12`, oráculos verificáveis, rúbricas (`D1`–`D6`), critério Go/No-Go e ficha de registro |
| [docs/especificacao-requisitos-tui-workspace-v2.md](docs/especificacao-requisitos-tui-workspace-v2.md) | Humanos & Agentes de IA | Especificação original de requisitos funcionais (`RF-*`), não funcionais (`RNF-*`), paleta e contratos |
| [docs/wireframes-ascii-tui-workspace.md](docs/wireframes-ascii-tui-workspace.md) | Humanos & Agentes de UI | Wireframes ASCII de referência em `100x30` e degradação para `80x24` |

Inspeção rápida da documentação inline de todos os pacotes Go via `go doc`:

```bash
for pkg in $(go list ./...); do go doc "$pkg" | head -n 5; done
```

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
| `Alt+0` / `F12` (`Esc` seguido de `0`) | Voltar à última aba visitada |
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
