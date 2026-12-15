# Mapa do Código e Rastreabilidade (`tui-workspace`)

Inventário completo dos **16 pacotes Go** (com lista exata de arquivos e status de `doc.go`) e matriz de rastreabilidade ligando cada requisito de [especificacao-requisitos-tui-workspace-v2.md](especificacao-requisitos-tui-workspace-v2.md) ao pacote, símbolo principal e testes automatizados correspondentes.

---

## 1. Inventário Completo dos 16 Pacotes Go

A árvore abaixo reflete integralmente a saída de `go list ./...` no workspace. Todos os **16 pacotes Go possuem `doc.go`** (inspecionáveis via `go doc <pacote>`).

| # | Pacote Go | Possui `doc.go`? | Arquivos Reais no Pacote | Papel no Sistema |
| :---: | :--- | :---: | :--- | :--- |
| 1 | `tui-workspace/cmd/workspace` | Sim | `doc.go`, `main.go`, `qa_acceptance_test.go` | Entrypoint, injeção de dependências (`wireGlobalAutomations`), ciclo `tea.NewProgram` e testes QA |
| 2 | `tui-workspace/configs` | Sim | `doc.go`, `embed.go`, `theme.default.toml` | Embedding do tema padrão "Calm Focus" via `//go:embed` |
| 3 | `tui-workspace/internal/contracts` | Sim | `ai.go`, `doc.go`, `events.go`, `module.go`, `search.go`, `storage.go` | Interfaces puras, `ModuleID`, eventos `EventTopic`, DTOs de domínio e sentinelas de erro |
| 4 | `tui-workspace/internal/core` | Sim | `app.go`, `bus.go`, `core_test.go`, `doc.go`, `keymap.go`, `registry.go` | Model raiz TEA (`App`), barramento `InMemoryBus`, `Registry` das 7 abas, overlays e `ParseQuickCapture` |
| 5 | `tui-workspace/internal/ui` | Sim | `doc.go`, `styles.go`, `syncwriter.go`, `theme.go`, `theme_test.go` | Loader XDG do `theme.toml`, escritor thread-safe (`SyncTTYOutput`, `SyncWriter`), detecção TrueColor/ANSI 16 (`DetectANSI16`), `Styles` e `ValidateRNF02` |
| 6 | `tui-workspace/internal/ui/components` | Sim | `card.go`, `components_test.go`, `doc.go`, `helpers.go`, `modal.go`, `progress.go`, `sparkline.go`, `statusbar.go`, `zenview.go` | Widgets ASCII/Box-Drawing reutilizáveis independentes de domínio |
| 7 | `tui-workspace/internal/infra/db` | Sim | `db_test.go`, `doc.go`, `sqlcipher.go`, `sqlite.go` | `SQLiteStore` (`core.db`, 13 tabelas) e `EncryptedVault` (`clinica.db`, AES-256-GCM + Argon2id) |
| 8 | `tui-workspace/internal/infra/ollama` | Sim | `client.go`, `client_test.go`, `doc.go` | Cliente HTTP `localhost:11434` (`AIService`) com barreira bloqueando `ModHealthPsi` |
| 9 | `tui-workspace/internal/infra/vault` | Sim | `doc.go`, `guard.go`, `guard_test.go` | `MountGuard` (`/proc/mounts`, dispositivo distinto de `/`) e auto-lock após 5 minutos |
| 10 | `tui-workspace/internal/modules/dashboard` | Sim | `doc.go`, `module.go`, `module_test.go`, `render.go` | Aba `Alt+1` (`INICIO`): visão 2x2 de Agenda, Foco/Pomodoro, Inbox e Saúde/Sistema |
| 11 | `tui-workspace/internal/modules/calendar` | Sim | `doc.go`, `ics.go`, `module.go`, `module_test.go`, `timeline.go`, `views.go` | Aba `Alt+2` (`CALENDARIO`): visões Diário/Semanal/Mensal, transições e `.ics` |
| 12 | `tui-workspace/internal/modules/files` | Sim | `bookmarks.go`, `browser.go`, `disks.go`, `doc.go`, `module.go`, `module_test.go`, `preview.go`, `sanitize.go`, `types.go` | Aba `Alt+3` (`ARQUIVOS & DISCOS`): dual-pane, preview assíncrono, discos e fila em background |
| 13 | `tui-workspace/internal/modules/health_psi` | Sim | `doc.go`, `inputs.go`, `module.go`, `module_test.go`, `views.go` | Aba `Alt+4` (`SAUDE & PSICOLOGIA`): cofre clínico (Estado A/B) e Saúde Pessoal |
| 14 | `tui-workspace/internal/modules/teaching` | Sim | `ai.go`, `doc.go`, `grades.go`, `hierarchy.go`, `materials.go`, `module.go`, `module_test.go`, `plans_diary.go`, `types.go` | Aba `Alt+5` (`DOCENCIA`): árvore acadêmica, planos, diário, notas, materiais e RAG/Ollama |
| 15 | `tui-workspace/internal/modules/coding` | Sim | `cheatsheets.go`, `commands.go`, `doc.go`, `kanban.go`, `manuals.go`, `module.go`, `module_test.go`, `repos.go` | Aba `Alt+6` (`PROGRAMACAO`): Kanban, Context Snapshot, Manuais/Snippets e Repos Git |
| 16 | `tui-workspace/internal/modules/tdah` | Sim | `doc.go`, `module.go`, `module_test.go`, `views.go` | Aba `Alt+7` (`ORGANIZACAO & TDAH`): 3 Focos, Pomodoro, Zumbis, Rotinas, Ritual e Modo Túnel |

---

## 2. Matriz de Rastreabilidade (`RF`/`RNF` -> Pacote -> Símbolo -> Testes)

### 2.1 Núcleo Global (`RF-CORE`)

| Requisito | Descrição Resumida | Pacote(s) | Símbolo(s) Principal(is) | Arquivo / Função(ões) de Teste |
| :--- | :--- | :--- | :--- | :--- |
| `RF-CORE-01` | Navegação `Alt+1..7` / `F9`/`F10` preservando estado | `internal/core`, `internal/contracts` | `App`, `Registry`, `WorkspaceModule` | `internal/core/core_test.go`: `TestRegistryAndAppPreserveModuleState`, `TestKeymapClassifications` |
| `RF-CORE-02` | Paleta de comandos e busca global `Ctrl+K` | `internal/core`, `internal/infra/db` | `App`, `executePaletteSelection`, `SQLiteStore` (`SearchRegistry`) | `internal/core/core_test.go`: `TestCommandPaletteAndGlobalSearch`; `internal/infra/db/db_test.go`: `TestSQLiteStoreSearchRegistryClinicalBarrier` |
| `RF-CORE-03` | Grafo polimórfico `entity_links` (`LinkGraph`) | `internal/contracts`, `internal/infra/db`, `internal/modules/coding` | `LinkGraph`, `SQLiteStore`, `loadLinksCmd` | `internal/infra/db/db_test.go`: `TestSQLiteStoreOpenPragmasSeedAndAllInterfaces`, `TestSQLiteStoreSearchRegistryClinicalBarrier` |
| `RF-CORE-04` | EventBus e automações inter-módulos | `internal/core`, `cmd/workspace`, `internal/contracts` | `InMemoryBus`, `wireGlobalAutomations`, `EvtLessonCompleted`, `EvtNavigateModule` | `internal/core/core_test.go`: `TestInMemoryBusConcurrentAndReentry`, `TestTunnelModeAndBusNavigationAndSizing`; `internal/modules/calendar/module_test.go`: `TestCrossLinksDOCLessonCompletionAndEvtTaskScheduled`; `internal/modules/teaching/module_test.go`: `TestLessonPlansMarkMinistradaAndDiarioEventFlow` |
| `RF-CORE-05` | Dashboard inicial 2x2 (`Alt+1`) | `internal/modules/dashboard` | `dashboard.Module` | `internal/modules/dashboard/module_test.go`: `TestModuleIdentityAndHints`, `TestOnFocusAndContentRendering`, `TestInitAndAsyncBusEvents`, `TestKeyboardNavigationAndModuleEvents` |

### 2.2 Calendário e Gestão de Tempo (`RF-CAL`)

| Requisito | Descrição Resumida | Pacote(s) | Símbolo(s) Principal(is) | Arquivo / Função(ões) de Teste |
| :--- | :--- | :--- | :--- | :--- |
| `RF-CAL-01` | Visões Diário, Semanal e Mensal em ASCII | `internal/modules/calendar` | `calendar.Module` (`modeDaily`, `modeWeekly`, `modeMonthly`) | `internal/modules/calendar/module_test.go`: `TestViewModesToggleAndSubTabsHeader`, `TestArrowNavigationFormValidationConflictsAndNilStore` |
| `RF-CAL-02` | Codificação semântica e badges por contexto | `internal/modules/calendar`, `internal/ui` | `Styles.ContextBadge`, `NewEventForm` | `internal/modules/calendar/module_test.go`: `TestModuleContractsAndHints`, `TestResponsiveViewsAndRNF02AcrossSizesAndThemes` |
| `RF-CAL-03` | Time-blocking e margem de transição (`15m`) | `internal/modules/calendar` | `calendar.Module`, `NewEventForm` | `internal/modules/calendar/module_test.go`: `TestCreateEventFormAndTransitionSuggestionAndInsertT` |
| `RF-CAL-04` | Detector de conflitos e sobrecarga cognitiva | `internal/modules/calendar` | `calendar.Module` | `internal/modules/calendar/module_test.go`: `TestCognitiveOverloadAlertAndTransitionsExcluded`, `TestArrowNavigationFormValidationConflictsAndNilStore` |
| `RF-CAL-05` | Importação/exportação `.ics` (RFC 5545) | `internal/modules/calendar` | `calendar.Module` (`ics.go`) | `internal/modules/calendar/module_test.go`: `TestICSRoundtripExportAndImportCmd` |

### 2.3 Gestão de Arquivos e Armazenamento (`RF-ARQ`)

| Requisito | Descrição Resumida | Pacote(s) | Símbolo(s) Principal(is) | Arquivo / Função(ões) de Teste |
| :--- | :--- | :--- | :--- | :--- |
| `RF-ARQ-01` | Navegador dual-pane via teclado | `internal/modules/files` | `files.Module` (`browser.go`) | `internal/modules/files/module_test.go`: `TestModuleContractsAndHints`, `TestListingNavigationAndViewsRNF02` |
| `RF-ARQ-02` | Preview assíncrono (`.md`, código, `.csv`, `.pdf`) | `internal/modules/files` | `files.Module` (`preview.go`) | `internal/modules/files/module_test.go`: `TestAsyncPreviewMarkdownCSVCodeAndPDF`, `TestBinaryPreviewDiskFocusAndBookmarkRemoval` |
| `RF-ARQ-03` | Discos e montagens (`lsblk` / `/proc/mounts` / `udisksctl`) | `internal/modules/files` | `files.Module` (`disks.go`) | `internal/modules/files/module_test.go`: `TestDiskFallbackAndUdisksDegradation`, `TestRealSystemLsblkAndMissingExternalBinaries` |
| `RF-ARQ-04` | Bookmarks e tags virtuais em SQLite | `internal/modules/files`, `internal/infra/db` | `files.Module` (`bookmarks.go`), `FileBookmarkStore` | `internal/modules/files/module_test.go`: `TestBookmarksAndClinicalVaultSearchIsolation`, `TestBinaryPreviewDiskFocusAndBookmarkRemoval` |
| `RF-ARQ-05` | Fila de cópia/movimentação/remoção em background | `internal/modules/files` | `files.Module` (`bgOpState`) | `internal/modules/files/module_test.go`: `TestBackgroundCopyMoveAndDelete` |

### 2.4 Saúde e Psicologia (`RF-PSI`)

| Requisito | Descrição Resumida | Pacote(s) | Símbolo(s) Principal(is) | Arquivo / Função(ões) de Teste |
| :--- | :--- | :--- | :--- | :--- |
| `RF-PSI-01` | Isolamento físico obrigatório via `/proc/mounts` | `internal/infra/vault`, `internal/modules/health_psi` | `MountGuard`, `DefaultMountPoint` | `internal/infra/vault/guard_test.go`: `TestMountGuardDefaults`, `TestMountGuardProcMountsScenarios`; `internal/modules/health_psi/module_test.go`: `TestEstadoADiskMissingAndPersonalOnlyIsolation`; `cmd/workspace/qa_acceptance_test.go`: `TestQA2_ClinicalVaultIsolationAndPrivacyBarrier` |
| `RF-PSI-02` | Criptografia em repouso Zero-Knowledge (AES-256-GCM + Argon2id) | `internal/infra/db`, `internal/modules/health_psi` | `EncryptedVault`, `NewEncryptedVault` | `internal/infra/db/db_test.go`: `TestEncryptedVaultLifecycleAndRawEncryption`; `internal/modules/health_psi/module_test.go`: `TestEstadoAUnlockTransitionToEstadoBAndPasswordZeroing` |
| `RF-PSI-03` | Auto-lock 5 min e zeramento de memória RAM | `internal/infra/vault`, `internal/infra/db`, `internal/modules/health_psi` | `MountGuard.TouchActivity`, `EncryptedVault.Lock`, `wipeClinicalDataLocked` | `internal/infra/vault/guard_test.go`: `TestMountGuardAutoLockAndConcurrency`; `internal/modules/health_psi/module_test.go`: `TestCtrlLAndEvtVaultLockedAndExternalLockWipeMemory` |
| `RF-PSI-04` | Prontuários, sessões, comparecimento e Markdown Zen | `internal/modules/health_psi`, `internal/infra/db` | `healthpsi.Module`, `ClinicalVault` | `internal/modules/health_psi/module_test.go`: `TestEstadoBClinicalWorkflowsAndZenWrapping` |
| `RF-PSI-05` | Rastreador de Saúde Pessoal + sparklines + `EvtHealthEnergyLogged` | `internal/modules/health_psi`, `internal/ui/components`, `internal/infra/db` | `savePersonalHealthCmd`, `RenderSparkline`, `PersonalHealthStore` | `internal/modules/health_psi/module_test.go`: `TestPersonalHealthFormPublishesEvtHealthEnergyLogged`; `internal/ui/components/components_test.go`: `TestRenderProgressAndSparkline` |
| `RF-PSI-06` | Barreira arquitetural de privacidade IA e busca global | `internal/modules/health_psi`, `internal/infra/ollama`, `internal/infra/db`, `internal/modules/files` | `healthpsi.Config`, `ollama.Client`, `SQLiteStore`, `isInsideVault` | `internal/modules/health_psi/module_test.go`: `TestContractsAndPrivacyBarrierConfig`; `internal/infra/ollama/client_test.go`: `TestOllamaClientDefaultsAndClinicalBarrier`; `internal/infra/db/db_test.go`: `TestSQLiteStoreSearchRegistryClinicalBarrier`; `internal/modules/files/module_test.go`: `TestBookmarksAndClinicalVaultSearchIsolation`; `cmd/workspace/qa_acceptance_test.go`: `TestQA2_ClinicalVaultIsolationAndPrivacyBarrier` |

### 2.5 Docência e Planejamento Acadêmico (`RF-DOC`)

| Requisito | Descrição Resumida | Pacote(s) | Símbolo(s) Principal(is) | Arquivo / Função(ões) de Teste |
| :--- | :--- | :--- | :--- | :--- |
| `RF-DOC-01` | Hierarquia `INST -> COURSE -> SUBJECT -> CLASS` | `internal/modules/teaching`, `internal/infra/db` | `teaching.Module` (`hierarchy.go`), `AcademicNode` | `internal/modules/teaching/module_test.go`: `TestAcademicHierarchyNavigationAndAddNode` |
| `RF-DOC-02` | Planos de aula e status (`Planejada`/`Ministrada`/`Reagendada`) | `internal/modules/teaching`, `internal/infra/db` | `teaching.Module` (`plans_diary.go`), `LessonPlan` | `internal/modules/teaching/module_test.go`: `TestLessonPlansMarkMinistradaAndDiarioEventFlow` |
| `RF-DOC-03` | Diário pós-aula conectado a `EvtLessonCompleted` | `internal/modules/teaching`, `cmd/workspace` | `markLessonCompletedCmd`, `drainPendingLessonEvents`, `wireGlobalAutomations` | `internal/modules/teaching/module_test.go`: `TestLessonPlansMarkMinistradaAndDiarioEventFlow` |
| `RF-DOC-04` | Planilha navegável de notas/faltas e média ponderada | `internal/modules/teaching` | `computeWeightedAverage`, `SelectedGradeCell`, `StudentGrade` | `internal/modules/teaching/module_test.go`: `TestGradesNavigationPreservesCellAcrossBlurFocusAndQuickCapture`, `TestGradesWeightedAverageAndStateWarnHighlight`; `cmd/workspace/qa_acceptance_test.go`: `TestQA3_TDAHQuickCapturePreservesTeachingGradeCell` |
| `RF-DOC-05` | Repositório de materiais indexados por tags | `internal/modules/teaching`, `internal/infra/db` | `saveMaterialCmd`, `TeachingMaterial` | `internal/modules/teaching/module_test.go`: `TestMaterialsCreationAndSearchIndexing` |
| `RF-DOC-06` | Assistente Ollama (`/api/tags`, geração) + RAG híbrido/lexical | `internal/modules/teaching`, `internal/infra/ollama` | `generateWithOllamaCmd`, `runRAGSearchCmd`, `ollama.Client` | `internal/infra/ollama/client_test.go`: `TestOllamaClientSuccessEndpoints`; `internal/modules/teaching/module_test.go`: `TestOllamaGracefulDegradationOfflineAndNil`, `TestOllamaOnlineGenerateHybridRAGAndCycleModels`; `cmd/workspace/qa_acceptance_test.go`: `TestQA4_OllamaOfflineGracefulDegradation` |

### 2.6 Programação e Base Técnica (`RF-DEV`)

| Requisito | Descrição Resumida | Pacote(s) | Símbolo(s) Principal(is) | Arquivo / Função(ões) de Teste |
| :--- | :--- | :--- | :--- | :--- |
| `RF-DEV-01` | Board Kanban com movimentação `H`/`L` e prioridades | `internal/modules/coding`, `internal/infra/db` | `coding.Module` (`kanban.go`), `DevCard` | `internal/modules/coding/module_test.go`: `TestKanbanNavigationAndMoveHL`, `TestModuleInterfacesAndMetadata` |
| `RF-DEV-02` | Context Snapshot e abertura em `$EDITOR` | `internal/modules/coding` | `ContextSnapshot`, `detectBranchCmd`, `prepareEditorCmd` | `internal/modules/coding/module_test.go`: `TestContextSnapshotSaveAndHeadlessEditor`, `TestClipboardToolsMockManualsAndSnapshotBranchAutoDetect` |
| `RF-DEV-03` | Cheat sheets offline + consulta `man`/`tldr` paginada | `internal/modules/coding` | `embeddedCheatSheets`, `lookupSystemManualCmd` | `internal/modules/coding/module_test.go`: `TestOfflineCheatSheetsAndGracefulManualsAndSnippets` |
| `RF-DEV-04` | Cofre de snippets com highlight e cópia (`wl-copy`/`xclip`/OSC 52) | `internal/modules/coding` | `highlightCode`, `copyClipboardCmd`, `CodeSnippet` | `internal/modules/coding/module_test.go`: `TestOfflineCheatSheetsAndGracefulManualsAndSnippets`, `TestClipboardToolsMockManualsAndSnapshotBranchAutoDetect` |
| `RF-DEV-05` | Scanner de repositórios Git locais e status porcelain | `internal/modules/coding` | `scanGitRepos`, `parseGitStatusPorcelain`, `RepoStatus` | `internal/modules/coding/module_test.go`: `TestGitReposScanAndPorcelainParsing` |

### 2.7 Organização Diária e Suporte ao TDAH (`RF-TDAH`)

| Requisito | Descrição Resumida | Pacote(s) | Símbolo(s) Principal(is) | Arquivo / Função(ões) de Teste |
| :--- | :--- | :--- | :--- | :--- |
| `RF-TDAH-01` | Captura Rápida universal `Ctrl+Space` com tags inline | `internal/core`, `internal/modules/tdah` | `ParseQuickCapture`, `submitQuickCaptureCmd` | `internal/core/core_test.go`: `TestParseQuickCapture`, `TestQuickCaptureFlow`; `internal/modules/tdah/module_test.go`: `TestInboxTriageAndQuickCaptureEvent`; `cmd/workspace/qa_acceptance_test.go`: `TestQA3_TDAHQuickCapturePreservesTeachingGradeCell` |
| `RF-TDAH-02` | Regra dos 3 Focos Diários | `internal/modules/tdah` | `tdah.Module` (`modeFocusPicker`) | `internal/modules/tdah/module_test.go`: `TestMaxThreeFocusesAndPickerSwap` |
| `RF-TDAH-03` | Decomposição em micro-passos (Ollama + fallback) | `internal/modules/tdah` | `tdah.Module` | `internal/modules/tdah/module_test.go`: `TestMicroStepsOnlineAIAndOfflineDegradation` |
| `RF-TDAH-04` | Timer Pomodoro 25/5 e 50/10 + BEL `\a` | `internal/modules/tdah`, `internal/ui/components` | `publishPomodoro`, `RenderProgress` | `internal/modules/tdah/module_test.go`: `TestPomodoroTimerTicksBellAndPhaseTransition` |
| `RF-TDAH-05` | Modo Túnel (`F11` / `Ctrl+F`) | `internal/core`, `internal/modules/tdah`, `internal/contracts` | `TunnelCapable`, `App.renderTunnelBase` | `internal/core/core_test.go`: `TestTunnelModeAndBusNavigationAndSizing`; `internal/modules/tdah/module_test.go`: `TestTunnelModeViewAndActions` |
| `RF-TDAH-06` | Checklists de rotina recorrente com reset diário | `internal/modules/tdah`, `internal/infra/db` | `RoutineStore`, `SeedDefaultsIfEmpty` | `internal/modules/tdah/module_test.go`: `TestRoutinesResetOnNewDayAndToggle` |
| `RF-TDAH-07` | Detector de tarefas zumbis (`postpone_count >= 3`) | `internal/modules/tdah` | `tdah.Module` | `internal/modules/tdah/module_test.go`: `TestZombieDetectionPostponeBreakdownAndArchive` |
| `RF-TDAH-08` | Ritual guiado de encerramento em 3 passos | `internal/modules/tdah` | `tdah.Module` (`modeRitual`) | `internal/modules/tdah/module_test.go`: `TestGuidedClosingRitualThreeSteps` |

### 2.8 Requisitos Não Funcionais (`RNF`)

| Requisito | Descrição Resumida | Pacote(s) | Símbolo(s) Principal(is) | Arquivo / Função(ões) de Teste |
| :--- | :--- | :--- | :--- | :--- |
| `RNF-01` | Compatibilidade TTY (`tty1-7` ANSI 16) e SSH (TrueColor) | `internal/ui`, `configs`, `cmd/workspace` | `DetectANSI16`, `LoadTheme`, `ConfigureLipgloss` | `internal/ui/theme_test.go`: `TestDetectANSI16`, `TestLoadThemeANSI16AndPartialFallback`, `TestConfigureLipglossAndStyles`; `cmd/workspace/qa_acceptance_test.go`: `TestQA1_PureTTYAndStrictRNF02` |
| `RNF-02` | Somente ASCII + Box-Drawing + Block Elements | `internal/ui`, `internal/ui/components`, todos módulos | `ValidateRNF02`, `StripANSI`, `SpinnerFrame` | `internal/ui/theme_test.go`: `TestStripANSIAndValidateRNF02`; `cmd/workspace/qa_acceptance_test.go`: `TestQA1_PureTTYAndStrictRNF02`; testes `View*RNF02*` em todos os 7 módulos |
| `RNF-03` | Operação 100% orientada a teclado | `internal/core`, todos módulos | `Keymap`, `ContextualHints`, `InputCaptureChecker` | `internal/core/core_test.go`: `TestKeymapClassifications`, `TestHelpModalAndInputCaptureChecker`; `module_test.go` de cada módulo |
| `RNF-04` | Responsividade a `tea.WindowSizeMsg` (`80x24` e menores) | `internal/core`, `internal/ui/components`, todos módulos | `App`, `RenderCard`, `OverlayModal`, `Truncate` | `internal/core/core_test.go`: `TestNarrowLayoutInitAndQuit`; `internal/ui/components/components_test.go`: `TestRenderCardWidths80And100`; testes `Responsive`/`Dimensions` dos 7 módulos |
| `RNF-05` | Cold-start < 200ms e E/S assíncrona via `tea.Cmd` | `internal/infra/*`, `internal/modules/*`, `internal/core` | `InMemoryBus`, goroutines em `tea.Cmd` | `internal/modules/tdah/module_test.go`: `TestConcurrentBusAndRenderRace`; `internal/core/core_test.go`: `TestInMemoryBusConcurrentAndReentry`; `internal/modules/files/module_test.go`: `TestBackgroundCopyMoveAndDelete` |
| `RNF-06` | Degradação graciosa (Ollama/disco/`pdftotext`/`tldr` ausentes) | `internal/infra/ollama`, `internal/modules/*` | `ollama.Client`, `files.Module`, `teaching.Module`, `coding.Module`, `tdah.Module` | `internal/infra/ollama/client_test.go`: `TestOllamaClientGracefulOfflineAndTimeout`; `internal/modules/teaching/module_test.go`: `TestOllamaGracefulDegradationOfflineAndNil`; `internal/modules/coding/module_test.go`: `TestOfflineCheatSheetsAndGracefulManualsAndSnippets`; `internal/modules/files/module_test.go`: `TestDiskFallbackAndUdisksDegradation`, `TestRealSystemLsblkAndMissingExternalBinaries`; `internal/modules/dashboard/module_test.go`: `TestGracefulDegradationWithNilAndErrors`; `cmd/workspace/qa_acceptance_test.go`: `TestQA4_OllamaOfflineGracefulDegradation` |
| `RNF-07` | Estabilidade em `tmux`/`screen` e sessões SSH (OSC 52) | `internal/ui`, `internal/modules/coding` | `DetectANSI16`, `copyClipboardCmd` | `internal/ui/theme_test.go`: `TestDetectANSI16`; `internal/modules/coding/module_test.go`: `TestOfflineCheatSheetsAndGracefulManualsAndSnippets` |
| `RNF-08` | Portabilidade XDG (`XDG_DATA_HOME` / `XDG_CONFIG_HOME`) | `cmd/workspace`, `internal/ui`, `internal/infra/db` | `LoadTheme`, `OpenSQLite` | `internal/ui/theme_test.go`: `TestLoadThemeAutoCreatesDefaultInTempDir`, `TestLoadThemeResolvesXDGConfigHome`; `internal/infra/db/db_test.go`: `TestSQLiteStoreOpenPragmasSeedAndAllInterfaces` |
