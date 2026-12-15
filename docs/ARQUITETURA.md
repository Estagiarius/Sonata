# Arquitetura do Sistema — `tui-workspace`

Documento técnico de referência da arquitetura, fluxo de execução TEA + EventBus, contratos de eventos e Design System do **TUI All-in-One Workspace**. Todo o conteúdo abaixo reflete exatamente a implementação em Go do repositório.

---

## 1. Visão em Camadas e Regras de Isolamento

O projeto segue uma arquitetura **Clean Modular orientada a eventos sobre TEA (The Elm Architecture)** com `Bubble Tea`, organizada em seis camadas com direção estrita de dependências de fora para dentro:

1. **Composição e Bootstrap (`cmd/workspace`)**:
   * `main.go` lê configurações de tema (`ui.LoadTheme`, `ConfigureLipgloss`), inicializa o armazenamento local (`db.OpenSQLite`), o guarda do volume clínico (`vault.NewMountGuard`), o cofre cifrado (`db.NewEncryptedVault`), o cliente Ollama (`ollama.NewClient`), o barramento em memória (`core.NewInMemoryBus`) e o registro de módulos (`core.NewRegistry`).
   * Instancia os 7 módulos de domínio injetando apenas interfaces de `internal/contracts` e estilos de `internal/ui`.
   * Registra automações globais em `wireGlobalAutomations` e inicia `tea.NewProgram` com `tea.WithAltScreen()`. No encerramento (`defer`), garante `vault.Lock()` e `store.Close()`.
2. **Orquestração e Ciclo TEA (`internal/core`)**:
   * `App` é o `tea.Model` raiz: renderiza cabeçalho (`components.RenderHeader`), conteúdo da aba ativa ou Modo Túnel (`F11`/`Ctrl+F`), rodapé dinâmico (`components.RenderFooter`) e overlays globais (`Ctrl+Space`, `Ctrl+K`, `?`).
   * `InMemoryBus` (`EventBus`) distribui `contracts.DomainEvent` entre assinantes de forma thread-safe (`sync.RWMutex`) e notifica o loop do Bubble Tea via canal sem bloqueio (`eventSignal` -> `busWakeupMsg`).
   * `Registry` mantém a ordem canônica das 7 abas (`Alt+1`..`Alt+7`) e `keymap.go` centraliza classificação de teclas globais e parsing da Captura Rápida (`ParseQuickCapture`).
3. **Contratos Puros (`internal/contracts`)**:
   * Contém exclusivamente interfaces, DTOs, constantes de tópicos/contextos e erros sentinela (`ErrVaultDiskMissing`, `ErrVaultLocked`, `ErrInvalidVaultPass`, `ErrClinicalPrivacyViolation`).
   * Depende apenas da biblioteca padrão Go e `github.com/charmbracelet/bubbletea` (sem importar `core`, `infra`, `ui` ou `modules`).
4. **Apresentação e Design System (`configs`, `internal/ui`, `internal/ui/components`)**:
   * `configs` embute `theme.default.toml` via `//go:embed`.
   * `internal/ui` implementa carga/criação do `theme.toml` (XDG), detecção TrueColor/ANSI 16 (`DetectANSI16`), estilos Lipgloss (`Styles`) e validação/sanitização `RNF-02` (`ValidateRNF02`, `StripANSI`).
   * `internal/ui/components` fornece widgets reutilizáveis independentes de domínio (`RenderCard`, `OverlayModal`, `RenderProgress`, `RenderSparkline`, `RenderHeader`, `RenderFooter`, `RenderZen`, `SpinnerFrame`, `Truncate`).
5. **Infraestrutura (`internal/infra/db`, `internal/infra/vault`, `internal/infra/ollama`)**:
   * `db.SQLiteStore` (`core.db`): persistência Pure-Go (`modernc.org/sqlite`) em WAL mode cobrindo todas as interfaces de armazenamento não clínico, `SearchRegistry` e `LinkGraph`.
   * `db.EncryptedVault` (`clinica.db`): banco isolado com criptografia Pure-Go AES-256-GCM + Argon2id, conectado ao `vault.MountGuard`.
   * `vault.MountGuard`: monitora `/proc/mounts`, verifica dispositivo distinto de `/` para `/mnt/cofre_clinico` e controla auto-lock de 5 minutos.
   * `ollama.Client`: cliente HTTP assíncrono para `http://localhost:11434` (`/api/tags`, `/api/generate`, `/api/embeddings`) com bloqueio explícito para `contracts.ModHealthPsi`.
6. **Módulos de Domínio (`internal/modules/*`)**:
   * Sete pacotes independentes (`dashboard`, `calendar`, `files`, `health_psi`, `teaching`, `coding`, `tdah`) implementando `contracts.WorkspaceModule` (e interfaces opcionais `SubTabsProvider`, `InputCaptureChecker`, `TunnelCapable`).

### Regras Estritas de Isolamento

* **Proibição de acoplamento lateral**: nenhum pacote em `internal/modules/*` pode importar outro pacote em `internal/modules/*`. Toda integração entre domínios passa por interfaces de `internal/contracts` e eventos no `EventBus`.
* **Proibição de infra nos módulos**: módulos não importam `internal/infra/*` nem `internal/core`; recebem capacidades apenas via `Config` com interfaces de `contracts`.
* **Barreira de privacidade clínica (`RF-PSI-06`)**: `health_psi.Config` não possui campos para `SearchRegistry` nem `AIService` (validado por reflexão em `TestContractsAndPrivacyBarrierConfig`), enquanto `ollama.Client` e `db.SQLiteStore` rejeitam ativamente dados ou chamadas originadas em `ModHealthPsi`.

```mermaid
flowchart TD
    CMD["cmd/workspace (main.go)"] --> CORE["internal/core (App, Registry, InMemoryBus, Keymap)"]
    CMD --> INFRA_DB["internal/infra/db (SQLiteStore, EncryptedVault)"]
    CMD --> INFRA_VAULT["internal/infra/vault (MountGuard)"]
    CMD --> INFRA_AI["internal/infra/ollama (Client)"]
    CMD --> UI["internal/ui + internal/ui/components"]
    CMD --> MODS

    subgraph MODS["internal/modules/* (Isolados: ZERO imports cruzados entre si)"]
        M1["dashboard (Alt+1)"]
        M2["calendar (Alt+2)"]
        M3["files (Alt+3)"]
        M4["health_psi (Alt+4)"]
        M5["teaching (Alt+5)"]
        M6["coding (Alt+6)"]
        M7["tdah (Alt+7)"]
    end

    CORE --> CONTRACTS["internal/contracts (Interfaces, Eventos, DTOs)"]
    CORE --> UI
    INFRA_DB --> CONTRACTS
    INFRA_DB --> INFRA_VAULT
    INFRA_AI --> CONTRACTS
    MODS --> CONTRACTS
    MODS --> UI
    UI --> CONFIGS["configs (embed theme.default.toml)"]
    UI --> CONTRACTS

    M4 -. "Sem SearchRegistry / Sem AIService (RF-PSI-06)" .-x INFRA_AI
    M4 -. "Exclusivamente clinica.db + HealthPersonalStore" .-> INFRA_DB
```

---

## 2. Ciclo TEA (`Init`/`Update`/`View`) e Fluxo do `EventBus`

O `core.App` gerencia o ciclo Bubble Tea de todos os módulos registrados mantendo suas instâncias em memória para preservar estado ao trocar de aba (`RF-CORE-01`).

* **`Init()`**: inicializa o comando de wakeup do `EventBus` (`waitBusEventCmd` aguardando `eventSignal`) e dispara `Init()` em **todos** os módulos registrados via `tea.Batch`.
* **`Update(msg)`**:
  1. Intercepta mensagens globais: `tea.WindowSizeMsg` (propagado a todos os módulos para recalcular layouts sob `RNF-04`), `busWakeupMsg` (drena `pendingNavs` de `EvtNavigateModule` e replica para o módulo ativo se necessário), resultados de overlays (`quickCaptureSavedMsg`, `globalSearchResultMsg`, `vaultStatusCheckMsg`, `ollamaCheckMsg`), e `tea.KeyMsg`.
  2. Para `tea.KeyMsg`: quando um overlay global (`modalQuickCapture`, `modalPalette`, `modalHelp`) está aberto, o `App` trata a tecla localmente e devolve o foco ao módulo anterior ao fechar; quando `tunnelMode` está ativo, `F11`/`Ctrl+F` (ou `Esc` sem `TunnelCapable`) sai do túnel, e as demais teclas são roteadas para o módulo em foco no túnel (`TunnelCapable` ativo ou `ModTDAH`); caso contrário, teclas globais (`Alt+1..7`, `F9`/`F10`, `Ctrl+Space`, `Ctrl+K`, `F11`/`Ctrl+F`, `?` se `!IsCapturingText()`) são tratadas pelo `App`, e as demais descem para `active.Update(msg)`.
  3. Ao trocar de aba (`switchToID`), o `App` chama `prev.OnBlur()` e `next.OnFocus()` em `tea.Batch`.
* **`View()`**: compõe `RenderHeader`, o corpo do módulo ativo (`active.View(w, bodyH)`), `RenderFooter` (com até 5 `ContextualHints()`) e aplica `OverlayModal` se houver modal global aberto.

### Ponte Assíncrona de Eventos, `Ctrl+Space` e Automação `EvtLessonCompleted -> EvtNavigateModule`

Como `EventBus.Publish` pode ser chamado de goroutines (`tea.Cmd`), os assinantes sincronizam filas com `sync.Mutex` e o `InMemoryBus` acorda o loop TEA através de `eventSignal` -> `busWakeupMsg`. Módulos como `teaching`, `calendar`, `dashboard`, `tdah`, `coding` e `health_psi` drenam suas filas em `OnFocus()` e/ou `Update()`.

```mermaid
sequenceDiagram
    actor User as Usuario
    participant App as core.App (TEA Root)
    participant Bus as core.InMemoryBus
    participant Store as infra/db (SQLiteStore)
    participant Cal as modules/calendar
    participant Teach as modules/teaching
    participant TDAH as modules/tdah

    Note over User,TDAH: Fluxo 1: Captura Rapida Universal (Ctrl+Space) sem perder contexto
    User->>App: Pressiona Ctrl+Space (ex: na planilha de Notas)
    App->>App: Abre modalQuickCapture (modulo ativo preservado)
    User->>App: Digita "Revisar PR #dev @hoje" + Enter
    App->>App: Fecha modal imediatamente e restaura foco ao modulo ativo
    App->>Store: submitQuickCaptureCmd -> SaveTask(INBOX) + Search.Upsert
    App->>Bus: Publish(EvtQuickCaptureCreated) [Source: ModTDAH]
    App->>Store: Tag @hoje detectada -> SaveEvent(bloco 30m hoje)
    App->>Bus: Publish(EvtTaskScheduled) [Source: ModTDAH]
    Bus-->>TDAH: Enfileira pendingCaptures -> Update/OnFocus drena
    Bus-->>Cal: Marca reloadPending -> OnFocus recarrega eventos

    Note over User,Teach: Fluxo 2: Automacao EvtLessonCompleted -> EvtNavigateModule
    User->>Cal: Pressiona "x" em evento [DOC] no Calendario
    Cal->>Bus: Publish(EvtLessonCompleted) [Source: ModCalendar, PlanID/ClassID/Topic]
    Bus-->>Teach: Assinatura em teaching.New() enfileira em pendingLessonEvts
    Bus-->>App: wireGlobalAutomations (ev.Source == ModCalendar)
    App->>Bus: Publish(EvtNavigateModule Target=ModTeaching SubAction="diary")
    Bus-->>App: Enfileira pendingNavs + envia sinal eventSignal
    App->>App: waitBusEventCmd emite busWakeupMsg -> drainPendingNavs()
    App->>Cal: OnBlur()
    App->>App: switchToID(ModTeaching)
    App->>Teach: OnFocus() -> drainPendingLessonEvents()
    Teach->>Teach: Seleciona turma/plano e abre sub-aba [2]Diario
```

---

## 3. Matriz Completa de Eventos (`internal/contracts/events.go`)

Todos os tópicos abaixo estão definidos em `internal/contracts/events.go`. O `InMemoryBus` invoca `SetOnPublish` (configurado por `core.App`) após despachar os handlers inscritos para sinalizar `eventSignal`.

| Tópico (`EventTopic`) | Valor da Constante | Payload Real | Publicadores Reais | Assinantes Reais e Ação |
| :--- | :--- | :--- | :--- | :--- |
| `EvtQuickCaptureCreated` | `"tdah.capture.created"` | `QuickCapturePayload{TaskID int64, Title string, Context string, Today bool, Tags []string}` | `core.App.submitQuickCaptureCmd` (`Source: ModTDAH`) | `dashboard.Module` (`pendingReload=true`), `tdah.Module` (`pendingReload=true`, `pendingCaptures`), `coding.Module` (se `Context == "DEV"`, cria `DevCard` em `BACKLOG`) |
| `EvtTaskScheduled` | `"task.scheduled"` | `TaskScheduledPayload{TaskID int64, Title string, Context string, StartTime time.Time, EndTime time.Time}` | `core.App.submitQuickCaptureCmd` (quando `@hoje`/`@today` e `CalendarStore != nil`, `Source: ModTDAH`) | `dashboard.Module` (`pendingReload=true`), `calendar.Module` (`reloadPending.Store(true)`) |
| `EvtLessonCompleted` | `"doc.lesson.completed"` | `LessonCompletedPayload{PlanID int64, ClassID int64, Date time.Time, Topic string}` | `calendar.Module.completeSelectedDOCLesson` (`Source: ModCalendar`, tecla `x`), `teaching.Module.markLessonCompletedCmd` (`Source: ModTeaching`, tecla `m`) | `main.wireGlobalAutomations` (quando `Source == ModCalendar`, publica `EvtNavigateModule` para `ModTeaching` / `"diary"`), `teaching.Module` (enfileira em `pendingLessonEvts` e abre `[2]Diario`) |
| `EvtHealthEnergyLogged` | `"psi.health.energy"` | `HealthEnergyPayload{Date string, SleepHours float64, SleepQuality int, EnergyLevel int, MoodScore int, MedicationTaken bool}` | `healthpsi.Module.savePersonalHealthCmd` (`Source: ModHealthPsi`) | `dashboard.Module` (`pendingReload=true`), `tdah.Module` (ativa alerta `[!] Baixa energia` se `EnergyLevel <= 2` ou `SleepHours < 6`) |
| `EvtVaultLocked` | `"psi.vault.locked"` | `nil` (sem struct de payload) | `db.EncryptedVault.publishLocked` (`Lock()`, auto-lock em `Status()`/`requireUnlockedLocked()`, `Source: ModHealthPsi`), `healthpsi.Module.lockVaultNow` (`Ctrl+L`), `core.App.executePaletteSelection` (comando `"Trancar Cofre Clinico"`) | `dashboard.Module` (`pendingReload=true`), `healthpsi.Module` (`handleVaultLockedEvent` limpa RAM e retorna ao Estado A) |
| `EvtEntityLinked` | `"core.entity.linked"` | `EntityLinkedPayload{SourceType string, SourceID string, TargetType string, TargetID string, Relation string}` | Nenhum publicador ativo no runtime atual (contrato reservado para expansão; vínculos atuais usam `contracts.LinkGraph` diretamente) | Nenhum assinante ativo no runtime atual |
| `EvtPomodoroUpdated` | `"tdah.pomodoro.updated"` | `PomodoroStatusPayload{Running bool, ActiveTitle string, RemainingSecs int, TotalSecs int, Phase string}` | `tdah.Module.publishPomodoro` (`Source: ModTDAH`) | `core.App` (`pomodoro` no header e fallback do Modo Túnel), `dashboard.Module` (`pomodoro` no quadrante Foco) |
| `EvtNavigateModule` | `"core.navigate.module"` | `NavigateModulePayload{Target ModuleID, SubAction string, EntityID string}` | `main.wireGlobalAutomations` (`Target: ModTeaching, SubAction: "diary"`), `dashboard.Module` (`Enter`/`Space` -> `ModCalendar`, `ModTDAH`, `ModHealthPsi`) | `core.App` (`pendingNavs` -> `exitTunnelMode()` + `switchToID(nav.Target)`), `coding.Module` (`Target == ModCoding` -> seleciona `snippet:<id>` ou `devcard:<id>` em `drainBusEvents`) |

> **Observação arquitetural**: na paleta global (`Ctrl+K`) de `core.App`, selecionar um resultado de busca (`item`) navega chamando `switchToID(item.Module)` diretamente (e `OnFocus`), enquanto `SubAction`/`EntityID` em `EvtNavigateModule` ficam disponíveis no payload para o módulo de destino (como `coding`, que já inspeciona `nav.EntityID`).

---

## 4. Design System, Fallback TrueColor/ANSI 16 e Política `RNF-02`

### 4.1 Tema e Carregamento (`configs/theme.default.toml` e `internal/ui/theme.go`)

O tema padrão **"Calm Focus"** fica embutido no binário via `configs.DefaultThemeTOML` (`//go:embed theme.default.toml`), com `fallback_16_colors = true` e `max_reading_width = 78`.

`ui.LoadTheme(configDir)` resolve o arquivo `theme.toml` na ordem:
1. `configDir` explícito (se não vazio);
2. `$XDG_CONFIG_HOME/tui-workspace`;
3. `~/.config/tui-workspace`.

Se `theme.toml` não existir, cria os diretórios e grava automaticamente `configs.DefaultThemeTOML`. Ao fazer unmarshal de um `theme.toml` customizado ou parcial, `mergePalette` preenche qualquer campo vazio com os valores padrão de TrueColor e ANSI 16.

### 4.2 Detecção TrueColor vs. ANSI 16 (`DetectANSI16` e `ConfigureLipgloss`)

`ui.DetectANSI16(term, colorterm)` determina o perfil de cores com prioridade estrita para compatibilidade com TTYs Linux puros (`RNF-01`):

* Normaliza `term` (`strings.TrimSpace` + `ToLower`). Se `term` for `"linux"`, `"dumb"` ou `""`, retorna `true` (**ANSI 16**), mesmo que `$COLORTERM=truecolor` esteja presente.
* Caso contrário, retorna `true` **a menos que** `colorterm` (trimmed lowercase) seja `"truecolor"` ou `"24bit"`.

`Theme.ConfigureLipgloss()` aplica `lipgloss.SetColorProfile(termenv.ANSI)` quando `IsANSI16 == true` (respeitando `fallback_16_colors = true`), ou `termenv.TrueColor` caso contrário. Sob `IsANSI16`, `Styles.TextMuted` e `Styles.BorderMuted` aplicam adicionalmente `.Faint(true)`.

### 4.3 Paleta de Tokens (`Palette`) e Badges de Contexto

| Token (`theme.default.toml`) | TrueColor (SSH) | ANSI 16 (TTY) | Papel semântico / Badge em `internal/ui/styles.go` |
| :--- | :--- | :--- | :--- |
| `bg_base` | `#181825` | `0` | Fundo base (`Base`) |
| `bg_surface` | `#242436` | `8` | Superfície de cards/modais e `SelectedRow` |
| `border_muted` | `#45475A` | `8` (+ Faint) | Bordas de painéis inativos e separadores (`BorderMuted`) |
| `border_focus` | `#B4BEFE` | `12` (+ Bold) | Borda dupla do painel em foco e títulos focados (`BorderFocus`, `TitleFocused`) |
| `text_primary` | `#CDD6F4` | `15` | Texto principal (`TextPrimary`) |
| `text_secondary` | `#A6ADC8` | `7` | Subtítulos e rótulos (`TextSecondary`) |
| `text_muted` | `#6C7086` | `8` (+ Faint) | Dicas, placeholders, rodapé (`TextMuted`) |
| `ctx_psi` | `#A6E3A1` | `10` | Domínio Saúde/Psicologia (`CtxPsi`) — badge `[PSI]` |
| `ctx_doc` | `#89B4FA` | `12` | Domínio Docência (`CtxDoc`) — badge `[DOC]` |
| `ctx_dev` | `#FAB387` | `11` | Domínio Programação (`CtxDev`) — badge `[DEV]` |
| `ctx_tdah` | `#CBA6F7` | `13` | Domínio Organização/TDAH (`CtxTDAH`) — badge `[FOCO]` |
| `ctx_files` | `#94E2D5` | `14` | Domínio Arquivos/Discos (`CtxFiles`) — badge `[ARQ]` |
| `state_ok` | `#A6E3A1` | `2` | Sucesso / Online / Dentro da meta (`StateOK`) |
| `state_warn` | `#F9E2AF` | `3` | Alerta / Zumbi / Sobrecarga / Média `< 6.0` (`StateWarn`) |
| `state_err` | `#F38BA8` | `1` | Erro / Cofre trancado / Disco ausente (`StateErr`) |
| `state_ai` | `#F5C2E7` | `13` | Processamento e ações Ollama/IA (`StateAI`) |

`Styles.ContextBadge(ctx)` também estiliza `PESSOAL` como `[PESSOAL]` (`TextSecondary`) e qualquer contexto desconhecido/vazio como `[---]` (`TextMuted`). Em `borders`, `inactive = "rounded"` (`╭─╮╰─╯`), `active = "double"` (`╔═╗╚═╝`) e `modal = "double"`.

### 4.4 Biblioteca de Componentes (`internal/ui/components`)

| Arquivo | Função / Símbolo Principal | Responsabilidade e Comportamento |
| :--- | :--- | :--- |
| `card.go` | `RenderCard(styles, title, body, width, height, focused, contextToken)` | Renderiza contêiner com dimensões exatas `width x height`, borda arredondada (inativo) ou dupla (ativo), e título colorido pelo `contextToken`. |
| `modal.go` | `OverlayModal(styles, base, title, body, totalWidth, totalHeight, modalWidth)` | Aplica escurecimento (`Dim`/`Faint` após `StripANSI`) no fundo e centraliza janela modal com borda dupla. |
| `progress.go` | `RenderProgress(styles, ratio, barWidth, colorToken)` | Renderiza barra proporcional usando exclusivamente `█` e `░` (`RNF-02`). |
| `sparkline.go` | `RenderSparkline(styles, values, colorToken)` | Normaliza séries numéricas nos 8 níveis Unicode `▁▂▃▄▅▆▇█`. |
| `statusbar.go` | `RenderHeader(...)`, `RenderFooter(...)` | Header de 1 linha (`WORKSPACE // [ABA]`, sub-abas opcionais, Pomodoro, `PSI: [OK/LOCK/NO-DISK]`, `Ollama: [ON/OFF]`, `HH:MM`) e Footer estilo `which-key` (até 5 hints). |
| `zenview.go` | `RenderZen(styles, text, width, height, maxReadingWidth, scrollOffset)` | Centraliza textos longos em coluna de leitura editorial com largura máxima de `78` colunas (`maxReadingWidth`) e suporte a scroll vertical. |
| `helpers.go` | `SpinnerFrame(tick)`, `Truncate(text, maxWidth)` | Animação ASCII pura (`|`, `/`, `-`, `\`) e truncamento seguro respeitando largura visual e sequências ANSI. |

### 4.5 Política `RNF-02` (Zero Dependência de Fontes Especiais)

Para garantir renderização sem glifos quebrados (`□`) em TTYs Linux e sessões SSH:

* `ui.StripANSI(s)` remove sequências CSI (`\x1b[...`), OSC (`\x1b]...`), DCS/SOS/PM/APC e escapes de 2 bytes.
* `ui.ValidateRNF02(rendered)` valida que **todo** caractere visível após remover ANSI pertence exclusivamente a:
  * `\n`, `\t`;
  * ASCII imprimível (`0x20`..`0x7E`);
  * *Box-Drawing* (`U+2500`..`U+257F`);
  * *Block Elements* (`U+2580`..`U+259F`).
* **Proibições explícitas**: zero emojis, zero ícones Nerd Fonts, zero spinners Braille (substituídos por `| / - \`) e **zero acentos Unicode nas strings renderizadas de UI** (módulos aplicam helpers `sanitizeRNF02` / `asciiTranslit` tanto em rótulos estáticos quanto em dados vindos do usuário ou do banco).
