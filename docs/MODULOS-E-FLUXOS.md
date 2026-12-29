# Módulos, Estados, Atalhos e Fluxos Inter-Módulos

Catálogo completo das 7 abas principais, overlays globais, máquinas de estado internas, tabelas de atalhos verificadas no código Go e integrações entre módulos via `EventBus` e `LinkGraph`.

---

## 1. Navegação Global e Overlays (`internal/core`)

### 1.1 Alternância entre as 7 Abas (`RF-CORE-01`)

O `core.Registry` registra as 7 abas em ordem canônica. Toda troca chama `prev.OnBlur()` e `next.OnFocus()` preservando integralmente o estado em memória de cada módulo (cursores, scroll, filtros, células selecionadas e formulários).

| Atalho | Alternativo | `ModuleID` | Título na Barra | Pacote |
| :--- | :--- | :--- | :--- | :--- |
| `Alt+1` | `Esc` seguido de `1` | `dashboard` | `INICIO` | `internal/modules/dashboard` |
| `Alt+2` | `Esc` seguido de `2` | `calendar` | `CALENDARIO` | `internal/modules/calendar` |
| `Alt+3` | `Esc` seguido de `3` | `files` | `ARQUIVOS & DISCOS` | `internal/modules/files` |
| `Alt+4` | `Esc` seguido de `4` | `health_psi` | `SAUDE & PSICOLOGIA` | `internal/modules/health_psi` |
| `Alt+5` | `Esc` seguido de `5` | `teaching` | `DOCENCIA` | `internal/modules/teaching` |
| `Alt+6` | `Esc` seguido de `6` | `coding` | `PROGRAMACAO` | `internal/modules/coding` |
| `Alt+7` | `Esc` seguido de `7` | `tdah` | `ORGANIZACAO & TDAH` | `internal/modules/tdah` |
| `F9` / `F10` | — | — | Aba anterior / próxima (circular) | `internal/core/app.go` |
| `Alt+0` / `F12` | `Esc` seguido de `0` | — | Voltar para a última aba visitada | `internal/core/app.go` |
| `Ctrl+C` / `Ctrl+Q` | — | — | Encerrar aplicação (`tea.Quit`, `vault.Lock()`, `store.Close()`) | `cmd/workspace/main.go` |

### 1.2 Overlays Globais

| Atalho | Overlay / Estado em `core.App` | Comportamento Real no Código |
| :--- | :--- | :--- |
| `Ctrl+Space` (`ctrl+@`, `ctrl+space`, `ctrl+ `) | `modalQuickCapture` (`RF-TDAH-01`) | Abre modal flutuante sobre qualquer tela sem desmontar o módulo ativo. `ParseQuickCapture` reconhece `#psi`, `#doc`, `#dev`, `#tdah`, `#pessoal`, `#arq`, `@hoje`/`@today` (preserva números como `#14` no título; contexto padrão `TDAH`). Ao pressionar `Enter`, fecha o modal imediatamente, grava na `TaskStore` (`INBOX`), indexa no `SearchRegistry`, publica `EvtQuickCaptureCreated` e, se `@hoje`, cria bloco de 30 min na próxima hora cheia (ou `23:00` se cruzar o dia) publicando `EvtTaskScheduled`. Devolve foco intacto à tela anterior. |
| `Ctrl+K` | `modalPalette` (`RF-CORE-02`) | Abre Paleta de Comandos e Busca Global. Filtra 7 saltos `[MOD]` (`Alt+1..Alt+7`), 5 comandos `[CMD]` (`Modo Tunel (F11)`, `Trancar Cofre Clinico`, `Verificar Ollama`, `Captura Rapida TDAH (Ctrl+Space)`, `Ajuda Global (?)`) e resultados assíncronos de `SearchRegistry.Query(text, 10)` (sem vazar dados clínicos). Navegação: `Up`/`Down`/`Ctrl+P`/`Ctrl+N`; `Enter` executa/navega; `Esc` fecha. |
| `?` | `modalHelp` | Exibe ajuda global e os `ContextualHints()` do módulo ativo. Ignorado como atalho global quando o módulo ativo implementa `InputCaptureChecker` e `IsCapturingText() == true`. Fecha com `Esc`, `Enter`, `?` ou `q`. |
| `F11` / `Ctrl+F` | `tunnelMode` (`RF-TDAH-05`) | Ativa Modo Túnel sem distrações. Chama `TunnelCapable.SetTunnelMode` preferindo o módulo ativo e com fallback para `ModTDAH`; se nenhum implementar `TunnelCapable`, `App.renderTunnelBase` renderiza o card `"MODO TUNEL"` com o `PomodoroStatusPayload`. `Esc` também sai do túnel quando não há `TunnelCapable`. |

---

## 2. Os 7 Módulos: Submodos, Estados e Atalhos Reais

### 2.1 `[Alt+1]` Dashboard Inicial (`internal/modules/dashboard`)

* **Estrutura de estados**: grade 2x2 com 4 quadrantes navegáveis (`quadAgenda = 0`, `quadFocus = 1`, `quadInbox = 2`, `quadHealth = 3`), mantendo cursor rolável em Agenda e Inbox e alerta de carga diária quando `>= 8.0h` (`dailyWorkloadLimitHours = 8.0`).
* **Ações inter-módulos**: integra Pomodoro (`EvtPomodoroUpdated`), eventos do dia, Inbox rápida, sparkline de saúde pessoal, discos e status do cofre clínico/Ollama.

| Tecla | Escopo | Ação |
| :--- | :--- | :--- |
| `Tab` / `Shift+Tab` | Global no módulo | Avança / retrocede entre os 4 quadrantes |
| `j` / `k` / `Up` / `Down` | `quadAgenda` e `quadInbox` | Move o cursor na lista do quadrante |
| `Space` | `quadFocus` | Publica `EvtNavigateModule` (`ModTDAH`, `SubAction: "toggle_timer"`) |
| `Enter` | Quadrante ativo | Dispara `EvtNavigateModule`: Agenda -> `ModCalendar` (`select_event`), Focus -> `ModTDAH`, Inbox -> `ModTDAH` (`triage`), Saúde/Sistema -> `ModHealthPsi` |
| `r` | Global no módulo | Recarrega dados locais e reconsulta `AIService.IsAvailable` |

---

### 2.2 `[Alt+2]` Calendário e Gestão de Tempo (`internal/modules/calendar`)

* **Modos de visualização**: `modeDaily` (`d`/`D`), `modeWeekly` (`s`/`S`/`w`/`W`), `modeMonthly` (`m`/`M`).
* **Modais**: `modalNewEvent` (`n`, formulário `NewEventForm` com 5 contextos: `PSI`, `DOC`, `DEV`, `TDAH`, `PESSOAL`), `modalImportICS` (`i`).
* **Regras de domínio**: detecta conflitos e sobrecarga diária (> teto configurado excluindo buffers de transição); propõe/insere bloco de descompressão (`TransitionMinutes`, padrão `15` min); exporta e importa iCalendar `.ics` com deduplicação por `ics_uid`.

| Tecla | Escopo | Ação |
| :--- | :--- | :--- |
| `d` / `D` | Qualquer visualização | Alterna para modo Diário |
| `s` / `S` / `w` / `W` | Qualquer visualização | Alterna para modo Semanal (7 colunas) |
| `m` / `M` | Qualquer visualização | Alterna para modo Mensal |
| `h` / `j` / `k` / `l` / Setas | Qualquer visualização | Navega entre horários/eventos ou dias/semanas |
| `Enter` | Semanal / Mensal | Muda para modo Diário no dia selecionado |
| `n` | Qualquer visualização | Abre `modalNewEvent` |
| `t` | Diário / evento selecionado | Insere bloco de transição (`TransitionMinutes`) após o evento selecionado |
| `x` | Evento de contexto `[DOC]` | Marca aula concluída e publica `EvtLessonCompleted` |
| `e` | Qualquer visualização | Exporta mês para `agenda-YYYY-MM.ics` |
| `i` | Qualquer visualização | Abre `modalImportICS` para importar `.ics` |
| `Delete` | Evento selecionado | Remove evento selecionado |
| `Tab` / `Shift+Tab` / `Up` / `Down` | `modalNewEvent` | Move entre campos do formulário |
| `Space` / `h` / `l` / `Left` / `Right` | `modalNewEvent` (campo Contexto) | Cicla entre os 5 contextos semânticos |
| `Enter` / `Esc` | Modais | Salva evento ou importa `.ics` / Cancela modal |

---

### 2.3 `[Alt+3]` Gestão de Arquivos e Armazenamento (`internal/modules/files`)

* **Zonas de foco**: `focusLeft` (painel esquerdo), `focusRight` (painel direito), `focusDisks` (barra superior de discos via `lsblk`/fallback).
* **Modos do painel direito**: `rightModeDir` (navegador dual-pane) e `rightModePreview` (preview assíncrono para texto, Markdown, código-fonte, CSV, `.pdf` via `pdftotext`, diretórios e indicador seguro para binários).
* **Modais e fila background**: `modalConfirmDelete`, `modalDisks`, `modalBookmarks`; fila `bgOpState` (`opCopy`, `opMove`, `opDelete`) executando em goroutines com barra de progresso inferior.
* **Isolamento clínico**: `isInsideVault` (com `filepath.EvalSymlinks`) bloqueia indexação no `SearchRegistry` de bookmarks apontando para dentro de `VaultMountPoint`.

| Tecla | Escopo | Ação |
| :--- | :--- | :--- |
| `Tab` | Dual-pane | Alterna foco entre painel esquerdo (`focusLeft`) e direito (`focusRight`) |
| `Shift+Tab` | Painéis / Discos | Alterna foco para/de barra de discos (`focusDisks`) |
| `j` / `k` / `Up` / `Down` | Lista / Preview / Discos | Move seleção ou rola preview |
| `PgUp` / `PgDn` / `g` / `Home` / `G` / `End` | Lista / Preview | Rola em página ou salta para início/fim |
| `Space` | Painel de arquivos | Marca/desmarca seleção múltipla |
| `Enter` / `l` / `Right` | Painel de arquivos | Entra no diretório ou abre preview do arquivo |
| `h` / `Backspace` / `Left` | Painel de arquivos / Preview | Sobe ao diretório pai ou sai do modo preview |
| `p` | Painel esquerdo/direito | Alterna `rightModePreview` no painel direito |
| `c` / `F5` | Arquivos selecionados | Copia para o diretório do painel oposto (background) |
| `v` / `F6` | Arquivos selecionados | Move para o diretório do painel oposto (background) |
| `d` / `F8` | Arquivos selecionados | Abre `modalConfirmDelete` (`y` confirma, `n` cancela) |
| `m` | Discos / Global | Monta/desmonta via `udisksctl` ou abre `modalDisks` |
| `b` | Diretório/arquivo atual | Adiciona bookmark virtual em `FileBookmarkStore` |
| `B` | Global no módulo | Abre `modalBookmarks` (`Enter` navega, `d`/`x`/`Delete` remove) |
| `r` | Global no módulo | Atualiza leitura de discos e listagens |

---

### 2.4 `[Alt+4]` Saúde e Psicologia (`internal/modules/health_psi`)

* **Máquina de estados (Isolamento Estrito)**:
  * **Estado A (`!open`)**:
    * `VaultDiskMissing` (`[NO-DISK]`): exibe instruções de montagem para `/mnt/cofre_clinico` e mantém dados clínicos inacessíveis.
    * `VaultLocked` (`[LOCK]`): exibe captura de senha mestre (`passwordFocused`, buffers zerados via `ZeroAndClear()`).
  * **Estado B (`open`)**:
    * Submodos clínicos: `clinicalModeBrowse`, `clinicalModeNewPatient`, `clinicalModeEditEvolution`.
    * Foco alternável: `focusPatients` <-> `focusEvolution` (leitor Zen máx. 78 colunas + scroll vertical).
  * **Submódulo Saúde Pessoal (`personalView`)**: acessível inclusive no **Estado A** (`s` ou `h`), armazenado em `core.db` (`health_personal_logs`), completamente independente do cofre clínico.

| Tecla | Estado / Submodo | Ação |
| :--- | :--- | :--- |
| `Enter` / `i` / `p` / `Tab` | Estado A (`VaultLocked`) | Foca campo de senha mestre; `Enter` quando focado tenta `Unlock` |
| `r` | Estado A | Re-verifica montagem do volume no `ClinicalVault` |
| `s` / `h` | Estado A ou Estado B | Abre o submódulo **Saúde Pessoal** |
| `Tab` | Estado B (`clinicalModeBrowse`) | Alterna entre `focusPatients` e `focusEvolution` |
| `j` / `k` / `Up` / `Down` | Estado B | Seleciona paciente (`focusPatients`) ou rola evolução Zen (`focusEvolution`) |
| `PgUp` / `PgDn` | Estado B (`focusEvolution`) | Rola leitura Zen 5 linhas por vez |
| `[` / `]` / `Left` / `Right` | Estado B | Navega entre sessões do paciente selecionado |
| `Enter` | Estado B (`focusPatients`) | Move foco para o leitor de evolução |
| `a` | Estado B | Abre `clinicalModeNewPatient` (`Tab` alterna `Ativo` / `Pausa` / `Alta`) |
| `n` | Estado B | Cria nova sessão para o paciente selecionado |
| `e` | Estado B | Entra em `clinicalModeEditEvolution` (editor Markdown; `Ctrl+S`/`F2` salva) |
| `v` | Estado B | Alterna comparecimento (`Presente` / `Falta`) da sessão atual |
| `Ctrl+L` | Estado B | Tranca cofre imediatamente (`Lock()`), zera RAM e publica `EvtVaultLocked` |
| `Tab`/`Down`, `Shift+Tab`/`Up` | Saúde Pessoal (`personalView`) | Navega entre `SleepHours`, `SleepQuality`, `EnergyLevel`, `MoodScore`, `Medication`, `Notes`, `Save` |
| `+`/`-`/setas ou texto | Saúde Pessoal (`SleepHours`) | Ajusta horas de sono |
| `Left`/`Right`/`h`/`l`/`+`/`-`/`1..5` | Saúde Pessoal (escalas 1..5) | Ajusta qualidade do sono, energia e humor |
| `s`/`y`/`1`/`n`/`0`/`Space`/setas | Saúde Pessoal (`Medication`) | Alterna adesão à medicação |
| `Ctrl+S` / `Enter` | Saúde Pessoal (`Save` ou salvar) | Grava em `PersonalHealthStore` e publica `EvtHealthEnergyLogged` |
| `Esc` | Saúde Pessoal / Submodos | Retorna à tela anterior / cancela edição zerando buffers temporários |

---

### 2.5 `[Alt+5]` Docência e Planejamento Acadêmico (`internal/modules/teaching`)

* **Painéis e sub-abas**: `paneSidebar` (`HIERARQUIA ACADEMICA` + `ASSISTENTE OLLAMA`) e `paneMain`, com 4 sub-abas navegáveis por `1..4` (quando `!IsCapturingText()`):
  1. `subTabPlanos` (`[1]Planos`)
  2. `subTabDiario` (`[2]Diario`, com modo visualização e `diaryEditing`)
  3. `subTabNotas` (`[3]Notas`, planilha com média ponderada automática e alerta `StateWarn` `!X.Y` para média `< 6.0`)
  4. `subTabMateriais` (`[4]Materiais`)
* **8 Modais**: `modalAddNode`, `modalLessonForm`, `modalGradeCell`, `modalAddGrade`, `modalAddMaterial`, `modalAIGenerate` (cicla `Plano de Aula`, `Rubrica`, `Questoes`), `modalRAGQuery`, `modalAIResult`.
* **`IsCapturingText()`**: retorna `true` durante qualquer modal de entrada (exceto `modalAIResult`) e durante `diaryEditing`, impedindo que `?` ou `1..4` interrompam digitação.

| Tecla | Escopo | Ação |
| :--- | :--- | :--- |
| `Tab` | Global no módulo (sem modal) | Alterna `paneSidebar` <-> `paneMain` |
| `1` / `2` / `3` / `4` | `!IsCapturingText()` | Troca entre `[1]Planos`, `[2]Diario`, `[3]Notas`, `[4]Materiais` |
| `g` / `r` / `M` | `!IsCapturingText()` | `g`: abre `modalAIGenerate`; `r`: abre `modalRAGQuery` (híbrido/lexical); `M`: cicla modelos Ollama |
| `j`/`k`/Setas | `paneSidebar` | Navega na árvore acadêmica e carrega turma/disciplina |
| `Space` / `h` / `Left` / `l` / `Right` / `Enter` | `paneSidebar` | Expande/recolhe nós (`INST`->`COURSE`->`SUBJECT`->`CLASS`), sobe ao pai ou entra no painel principal |
| `a` | `paneSidebar` (ou árvore vazia) | Abre `modalAddNode` para criar nó filho (ou outra `CLASS` se já estiver em `CLASS`) |
| `j`/`k`/Setas | `[1]Planos` | Seleciona plano de aula da turma |
| `J`/`K`/`PgUp`/`PgDn`/`Ctrl+U`/`Ctrl+D` | `[1]Planos` | Rola resumo no `ZenView` (78 cols) |
| `n` / `e` / `m` | `[1]Planos` | `n`: novo plano; `e`: editar; `m`: marca `Ministrada`, publica `EvtLessonCompleted` e abre `[2]Diario` |
| `j`/`k`/Setas / `[`/`]`/`h`/`l` | `[2]Diario` (leitura) | Seleciona campo / troca aula; `Enter`/`e` edita; `s` salva; `n` cria plano se vazio |
| `Tab`/`Shift+Tab` / `Enter`/`Ctrl+S` / `Esc` | `[2]Diario` (`diaryEditing`) | Navega `DeliveredNotes` / `StopPoint` / `NextPending`, salva ou cancela |
| `h`/`j`/`k`/`l`/Setas / `Enter` / `n` | `[3]Notas` | Move célula (incluindo `Falt`), `Enter` edita célula (`modalGradeCell`), `n` lança novo aluno/avaliação |
| `j`/`k`/Setas / `n` | `[4]Materiais` | Navega materiais da disciplina; `n` cadastra e indexa no `SearchRegistry` |
| `Tab` / `Enter` / `j`/`k` / `a` / `Esc`/`q` | Modais Ollama/RAG | `Tab` cicla tipo de rascunho; `j`/`k` rolam `modalAIResult`; `a` converte rascunho de plano em `modalLessonForm` |

---

### 2.6 `[Alt+6]` Programação e Base Técnica (`internal/modules/coding`)

* **3 sub-abas (`1..3` quando `!IsCapturingText()`)**:
  1. `subTabBoard` (`[1]Board`): Kanban (`BACKLOG`, `EM FOCO`, `REVIEW / TESTES`, `CONCLUIDO`, responsivo em janela deslizante de 1..4 colunas), cartão **Context Snapshot** (com detecção automática de branch Git) e **Consulta Rápida TLDR/MAN** (`quickSearchActive`).
  2. `subTabManuals` (`[2]Manuais/TLDR`): alterna com `Tab` entre **5 Cheat Sheets embutidos + saída `tldr`/`man`** (`manualsModeSheets`: Git, Linux/Bash, SQL/SQLite, Go, Python) e **Cofre de Snippets** (`manualsModeSnippets`) em `ZenView` (78 cols ou `zenFullWidth`).
  3. `subTabRepos` (`[3]Repos`): scanner recursivo até profundidade 2 para `.git` com parsing de `git status --porcelain=v1 --branch` (`ahead`/`behind`, `[gone]`, staged/modified/untracked).
* **4 Modais**: `modalNewCard`, `modalSnapshot`, `modalConfirmDelete`, `modalNewSnippet`.

| Tecla | Sub-aba / Estado | Ação |
| :--- | :--- | :--- |
| `1` / `2` / `3` | `!IsCapturingText()` | Alterna `[1]Board`, `[2]Manuais/TLDR`, `[3]Repos` |
| `h`/`l`/Left/Right / `j`/`k`/Up/Down | `[1]Board` | Navega colunas e cards do Kanban (atualiza links do `LinkGraph`) |
| `H`/`L` / `Shift+Left`/`Shift+Right` | `[1]Board` | Move card selecionado entre colunas e persiste em `CodingStore` + `SearchRegistry` |
| `n` / `D` / `s` / `o` | `[1]Board` | `n`: novo card; `D`: excluir (`y`/`Enter`); `s`: Context Snapshot; `o`: abre arquivo/linha no `$EDITOR` (`tea.ExecProcess` com fallback headless) |
| `/` / `Ctrl+O` | `[1]Board` | `/`: ativa consulta rápida inline (`Enter` busca `man`/`tldr`, `Esc` sai); `Ctrl+O`: envia consulta para `[2]Manuais/TLDR` |
| `Tab` | `[2]Manuais/TLDR` | Alterna entre Manuais/Cheat Sheets e Cofre de Snippets |
| `/` | `[2]Manuais/TLDR` | Ativa filtro em tempo real (`Enter` consulta `tldr`/`man` ou recarrega snippets; `Esc` fecha filtro) |
| `j`/`k`/Up/Down / `J`/`K`/`PgUp`/`PgDn`/`Ctrl+U`/`Ctrl+D` | `[2]Manuais/TLDR` | Seleciona manual/snippet / rola `ZenView` |
| `z` / `Enter` / `a` / `y` / `Esc` | `[2]Manuais/TLDR` | `z`: leitor full-width; `Enter`: consulta `tldr`/`man`; `a`: novo snippet; `y`: copia (`wl-copy` -> `xclip` -> OSC 52); `Esc`: limpa filtro |
| `j`/`k`/Up/Down / `g`/`Home` / `G`/`End` | `[3]Repos` | Navega na lista de repositórios |
| `r` / `o` / `n` | `[3]Repos` | `r`: re-escaneia raízes; `o`: abre repo no `$EDITOR`; `n`: cria card Kanban pré-preenchido com `RepoPath` e `Branch` |

---

### 2.7 `[Alt+7]` Organização Diária e Suporte ao TDAH (`internal/modules/tdah`)

* **3 Painéis (`Tab` / `Shift+Tab`)**: `panelFocus` (máximo estrito de **3 Focos do Dia**), `panelRoutines` (checklists com reset automático na virada do dia), `panelZombies` (tarefas com `postpone_count >= 3`).
* **Submodos (`uiMode`)**: `modeNormal`, `modeFocusPicker` (`v`, passos `pickerStepCandidate` e `pickerStepReplace`), `modeInboxTriage` (`i`), `modeRitual` (`r`, 3 passos: `ritualStepReviewDone` -> `ritualStepTriageInbox` -> `ritualStepTomorrowFocus`), `modeAddSubtask` (`a`), `modeNewTask` (`n`), `modeAddRoutine` (`n`/`a` em Rotinas), além de `tunnelMode` (`F11` / `Ctrl+F`).
* **Regra de ouro (`RF-TDAH-02`)**: o picker impede promover um 4o foco sem escolher qual dos 3 atuais será substituído.

| Tecla | Painel / Modo | Ação |
| :--- | :--- | :--- |
| `Tab` / `Shift+Tab` | `modeNormal` | Cicla entre `panelFocus`, `panelRoutines` e `panelZombies` |
| `j`/`k`/Setas | Qualquer painel | Move cursor dentro do painel ativo |
| `Space` / `s` | `panelFocus` | Conclui tarefa ou alterna subtarefa |
| `t` / `Enter` | `panelFocus` | Inicia/pausa Pomodoro (publica `EvtPomodoroUpdated`; emite `\a` BEL ao concluir) |
| `c` | `panelFocus` ou Túnel | Alterna ciclo Pomodoro (`25/5` min vs `50/10` min) |
| `a` / `n` / `b` / `p` / `v` | `panelFocus` | `a`: subtarefa; `n`: nova tarefa; `b`: decompor em 3 micro-passos (Ollama ou fallback local); `p`: adiar (`>=3` -> `ZOMBIE`); `v`: trocar/escolher um dos 3 focos |
| `Space` / `Enter` / `n` / `a` | `panelRoutines` | Marca rotina concluída (reset diário) ou adiciona novo item |
| `k` / `x` | `panelZombies` | `k`: quebra em 3 micro-passos e reativa; `x`: arquiva sem penalidade |
| `i` / `r` | `modeNormal` | `i`: triagem da Inbox Rápida; `r`: inicia Ritual Guiado de Encerramento (3 passos) |
| `Space`/`t`/`Enter`, `x`/`s`, `c`, `F11`/`Ctrl+F` | Modo Túnel (`tunnelMode`) | Controla timer, conclui tarefa em foco, alterna ciclo ou sai do Modo Túnel |

---

## 3. Fluxos Inter-Módulos End-to-End

1. **Captura Rápida Universal (`Ctrl+Space`) -> TDAH / Calendário / Programação**:
   * O usuário pode estar editando qualquer tela (por exemplo, célula de nota em `[Alt+5]` `teaching`).
   * `core.App` captura `Ctrl+Space`, interpreta tags com `ParseQuickCapture` (`#psi`, `#doc`, `#dev`, `#tdah`, `#pessoal`, `#arq`, `@hoje`/`@today`), salva em `tasks` (`INBOX`), indexa no `SearchRegistry` e publica `EvtQuickCaptureCreated`.
   * Se houver `@hoje`, também cria evento de 30 min em `calendar_events` e publica `EvtTaskScheduled`.
   * Se o contexto for `DEV`, `coding.Module` transforma automaticamente o payload em card `BACKLOG` no Kanban.
2. **Conclusão de Aula (`[Alt+2]` `calendar`) -> Diário de Classe (`[Alt+5]` `teaching`)**:
   * Pressionar `x` em um evento `[DOC]` no Calendário publica `EvtLessonCompleted`.
   * `wireGlobalAutomations` (`cmd/workspace/main.go`) recebe o evento de `ModCalendar` e publica `EvtNavigateModule` (`Target: ModTeaching, SubAction: "diary"`).
   * `core.App` alterna automaticamente para `[Alt+5]` e `teaching.OnFocus()` consome `pendingLessonEvts`, abrindo a sub-aba `[2]Diario` já posicionada na aula concluída.
3. **Saúde Pessoal (`[Alt+4]` `health_psi`) -> Ajuste Cognitivo (`[Alt+7]` `tdah`)**:
   * Salvar o formulário de Saúde Pessoal publica `EvtHealthEnergyLogged`.
   * `tdah.Module` monitora `EnergyLevel <= 2 || SleepHours < 6` e exibe alerta `[!] Baixa energia` para moderar a carga do dia.
4. **Auto-Lock / Bloqueio Clínico (`[Alt+4]` / `Ctrl+K` / `MountGuard`) -> Dashboard & Segurança (`EvtVaultLocked`)**:
   * Acionar `Ctrl+L` em `health_psi`, comando `"Trancar Cofre Clinico"` em `Ctrl+K`, expirar 5 min de inatividade ou perder a montagem publica `EvtVaultLocked`.
   * `health_psi` executa `wipeClinicalDataLocked()` retornando ao Estado A e o `dashboard` atualiza os indicadores do sistema.
5. **Atalhos Contextuais do Dashboard (`[Alt+1]`) -> Módulos Alvo (`EvtNavigateModule`)**:
   * Pressionar `Enter` (ou `Space` no quadrante Foco) no Dashboard publica `EvtNavigateModule` levando diretamente para Calendário (`select_event`), TDAH (`toggle_timer` / `triage`) ou Saúde & Psicologia.
6. **Busca Global (`Ctrl+K`) e Grafo Cruzado (`LinkGraph`)**:
   * `tdah`, `calendar`, `files` (excluindo `VaultMountPoint`), `teaching` (planos/materiais) e `coding` (cards/snippets) indexam registros em `search_index` (`SQLiteStore`).
   * Selecionar um item na paleta `Ctrl+K` alterna diretamente para o módulo proprietário, enquanto `coding` consulta `LinkGraph.GetLinks("devcard", id)` para exibir vínculos no Context Snapshot.
