# AGENTS.md — Guia de Orquestração e Execução para Agentes de IA

> **Contexto do Ambiente:** Desenvolvido para orquestração híbrida (Modelo Orquestrador via API + Subagentes de Execução via Ollama local, ex.: OpenCode).
> **Documento de Referência Obrigatória:** `especificacao-requisitos-tui-workspace-v2.md`

---

## 1. Regras Globais de Arquitetura e Isolamento (Invioláveis)

Todos os agentes (Orquestrador e Subagentes) devem obedecer estritamente às seguintes restrições antes de escrever qualquer linha de código:

1. **Regra de Isolamento de Módulos (`internal/modules/*`):**
   * Nenhum pacote dentro de `internal/modules/<nome>` pode importar outro pacote de `internal/modules/<outro>`.
   * Toda comunicação entre módulos ocorre **exclusivamente** através das interfaces definidas em `internal/contracts` e via eventos publicados no `EventBus`.
2. **Regra de Compatibilidade TTY e SSH (`RNF-01` e `RNF-02`):**
   * É **estritamente proibido** utilizar emojis, ícones de *Nerd Fonts* ou caracteres fora do padrão ASCII e Unicode *Box-Drawing* (`U+2500`–`U+257F`) / *Block Elements* (`U+2580`–`U+259F`).
   * Toda cor deve vir dos tokens do `theme.toml` via `internal/ui/styles.go` (nunca use códigos Hex fixos dentro dos módulos) para garantir fallback automático para 16 cores ANSI nos TTYs `1-7`.
3. **Barreira de Privacidade Clínica (`RF-PSI-01` a `RF-PSI-06`):**
   * Dados do módulo `health_psi` (parte clínica) residem **exclusivamente** em `/mnt/cofre_clinico/clinica.db` (SQLCipher).
   * É **proibido** indexar dados clínicos no `SearchRegistry` (`Ctrl+K`) ou enviá-los ao `AIService` (Ollama). A implementação de `AIService` deve rejeitar qualquer chamada onde `CallerModule == ModHealthPsi`.
4. **Operação 100% Teclado e Assincronicidade (`RNF-03` e `RNF-05`):**
   * Nenhum fluxo pode depender exclusivamente de mouse.
   * Chamadas de rede (Ollama) e I/O pesado (leitura de PDF, `lsblk`, cópia de arquivos) devem retornar um `tea.Cmd` assíncrono para nunca travar o loop de renderização da UI.

---

## 2. Comandos Padrão de Build, Lint e Testes (QA)

O Orquestrador deve executar a validação após cada onda de implementação antes de avançar para a próxima:

```bash
# 1. Inicializar dependências e verificar módulos Go
go mod tidy && go mod verify

# 2. Compilar binário estático (garantindo zero erro de tipo entre contratos)
CGO_ENABLED=1 go build -o bin/tui-workspace ./cmd/workspace

# 3. Executar suíte completa de testes unitários e detector de Race Condition
go test -race -v ./...

# 4. Verificar proibição de imports cruzados entre módulos (deve retornar vazio)
go list -f '{{.ImportPath}} -> {{.Imports}}' ./internal/modules/... | grep "internal/modules/" | grep -v -E '([^/]+).*internal/modules/'

# 5. Teste de degradação graciosa em modo 16 cores (simulando TTY puro)
TERM=linux COLORTERM="" ./bin/tui-workspace --dry-run-ui
```

---

## 3. Protocolo de Orquestração em 3 Ondas

O **Agente Orquestrador** deve gerenciar o ciclo de vida das tarefas seguindo estritamente esta ordem de dependências (ideal para subagentes locais de 3B–8B parâmetros, mantendo escopo pequeno e arquivos isolados por tarefa):

### Onda 1: Fundação e Contratos (Execução Paralela: 2 Subagentes)
* **Subagente 1A (Contratos & Core):** Cria `internal/contracts/*` e `internal/core/*`.
* **Subagente 1B (Design System & Widgets):** Cria `configs/theme.default.toml`, `internal/ui/theme.go`, `internal/ui/styles.go` e `internal/ui/components/*`.
* **Gate de Validação 1:** `go build ./internal/...` deve compilar sem erros antes de iniciar a Onda 2.

### Onda 2: Infraestrutura e Módulos de Domínio (Execução Paralela: 8 Subagentes)
* **Subagente 2A (Infraestrutura):** Implementa `internal/infra/db/*`, `internal/infra/vault/guard.go` e `internal/infra/ollama/client.go`.
* **Subagentes 2B a 2H (7 Módulos):** Cada subagente recebe apenas a pasta do seu módulo (`dashboard`, `calendar`, `files`, `health_psi`, `teaching`, `coding`, `tdah`) e os arquivos de `internal/contracts` como contexto.
* **Gate de Validação 2:** Cada subagente deve entregar testes unitários (`*_test.go`) dentro da própria pasta usando mocks das interfaces de `contracts`.

### Onda 3: Integração Final e Validação QA (Agente Integrador)
* Conecta todas as instâncias em `cmd/workspace/main.go`.
* Executa os 4 cenários de QA descritos na Seção 7 da Especificação de Requisitos (`TTY Puro`, `Isolamento Clínico`, `Fluxo TDAH Ctrl+Space` e `Degradação Ollama`).

---

## 4. Prompts de Delegação Prontos para Subagentes (Ollama / OpenCode)

Copie e envie os blocos abaixo para delegar cada fatia de trabalho de forma autocontida, minimizando o uso de janela de contexto dos modelos locais:

### Prompt 1 — Subagente Contratos & Core (Onda 1A)
```text
Atue como Engenheiro Go Sênior. Leia as Seções 2.1 e 5.2 de `especificacao-requisitos-tui-workspace-v2.md`.
Sua tarefa é implementar APENAS os pacotes `internal/contracts` e `internal/core`:
1. Crie `module.go`, `events.go`, `storage.go`, `ai.go` e `search.go` em `internal/contracts/` exatamente conforme os contratos especificados.
2. Em `internal/core/`, implemente:
   - `bus.go`: EventBus thread-safe (sync.RWMutex) com Publish/Subscribe.
   - `keymap.go`: Mapeamento global (Alt+1..6 para trocar abas, Ctrl+K para Paleta, Ctrl+Space para Captura Rápida TDAH, ? para Ajuda).
   - `app.go`: Model raiz do Bubble Tea (`tea.Model`) que gerencia o módulo ativo, repassa `tea.WindowSizeMsg` (SIGWINCH), renderiza Header/Footer e sobrepõe modais globais.
Regras: Não use emojis. Escreva testes unitários para o `EventBus` e troca de abas.
```

### Prompt 2 — Subagente UI & Design System (Onda 1B)
```text
Atue como Especialista em TUI/Lipgloss. Leia a Seção 4 de `especificacao-requisitos-tui-workspace-v2.md`.
Sua tarefa é implementar APENAS `configs/theme.default.toml` e o pacote `internal/ui/`:
1. `theme.go`: Carregue `~/.config/tui-workspace/theme.toml` (criando-o a partir do embed se não existir) e detecte se o terminal é TTY puro (`TERM=linux` ou ausência de TrueColor) para alternar automaticamente entre `[palette.truecolor]` e `[palette.ansi16]`.
2. `styles.go`: Exponha estilos Lipgloss prontos para os tokens `ctx_psi`, `ctx_doc`, `ctx_dev`, `ctx_tdah`, `ctx_files` e estados `state_ok`, `state_warn`, `state_err`, `state_ai`.
3. `components/`: Crie widgets reutilizáveis usando apenas Box-Drawing (`╭─╮`, `╔═╗`) e blocos (`█░`, `▁▂▃▄▅▆▇█`):
   - `card.go` (borda arredondada se inativo, dupla se focado, padding 0 1).
   - `modal.go` (caixa centralizada com borda dupla).
   - `progress.go` e `sparkline.go`.
   - `statusbar.go` (Header fixo + Footer dinâmico estilo which-key).
   - `zenview.go` (viewport centralizado limitado a 78 colunas).
Regras: Zero emojis ou Nerd Fonts. Escreva testes de snapshot de renderização para cada componente.
```

### Prompt 3 — Subagente Infraestrutura & Segurança (Onda 2A)
```text
Atue como Engenheiro de Backend e Segurança. Leia as Seções 2.4, 5.2 e 6 de `especificacao-requisitos-tui-workspace-v2.md`.
Implemente APENAS o pacote `internal/infra/` cumprindo as interfaces de `internal/contracts`:
1. `db/sqlite.go`: Inicialize `core.db` em `~/.local/share/tui-workspace/` com todas as tabelas da Seção 6.1 e implemente `SearchRegistry` e `LinkGraph`.
2. `vault/guard.go` e `db/sqlcipher.go`: Implemente `ClinicalVault`. Verifique via `/proc/mounts` se `/mnt/cofre_clinico` está montado em dispositivo distinto de `/`. Exija senha mestre para abrir `clinica.db` (SQLCipher), implemente `TouchActivity()` com auto-lock após 5 minutos e limpeza de buffer em memória ao executar `Lock()`.
3. `ollama/client.go`: Implemente `AIService` via HTTP local (`localhost:11434`) com timeout curto para `IsAvailable()`. BLOQUEIE explicitamente qualquer requisição onde `req.CallerModule == contracts.ModHealthPsi`.
Regras: Degradação graciosa obrigatória se Ollama ou disco externo estiverem offline. Inclua testes unitários.
```

### Prompt 4 — Template para Subagentes de Módulo (Onda 2B–2H)
*(O Orquestrador deve substituir `<NOME_MODULO>`, `<SECAO_RF>` e `<CONTEXT_TOKEN>` para cada um dos 7 módulos)*
```text
Atue como Desenvolvedor Go especializado em Bubble Tea. Leia a `<SECAO_RF>` e a Seção 5.2 de `especificacao-requisitos-tui-workspace-v2.md`.
Implemente APENAS o módulo `internal/modules/<NOME_MODULO>/` satisfazendo a interface `contracts.WorkspaceModule`:
- ID: `<NOME_MODULO>` | Token de cor: `<CONTEXT_TOKEN>`
- Importe APENAS `internal/contracts`, `internal/ui` e bibliotecas padrão/Bubble Tea. NÃO importe outros módulos.
- Use os widgets de `internal/ui/components` (`Card`, `Modal`, `Progress`, `Sparkline`, `ZenView`).
- Toda operação de I/O, banco ou IA deve ser executada via `tea.Cmd` assíncrono.
- Implemente `ContextualHints()` retornando os 4 atalhos de teclado principais da tela atual.
- Crie `module_test.go` testando navegação por teclado, atualização de estado (`Update`) e renderização (`View`) sem panic em larguras pequenas (80x24).
```

---

## 5. Checklist de Revisão do Orquestrador (Antes do Merge)

- [ ] O binário compila e abre em menos de 200ms sem erros quando Ollama está parado?
- [ ] A navegação entre `Alt+1` e `Alt+6` preserva o estado de cada módulo?
- [ ] O atalho `Ctrl+Space` abre a Captura Rápida TDAH de qualquer tela e devolve o foco ao salvar?
- [ ] Com `/mnt/cofre_clinico` desmontado, o módulo `health_psi` exibe tela de bloqueio segura sem vazar dados?
- [ ] Em `TERM=linux` (TTY puro), todas as bordas, barras de progresso e cores ANSI 16 renderizam sem caracteres quebrados (`□`)?

---

*This is for informational purposes only. For medical advice or diagnosis, consult a professional. AI responses may include mistakes.*
