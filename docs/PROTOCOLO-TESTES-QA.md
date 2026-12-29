# Protocolo Algorítmico de Testes de Aceitação (QA Humano)

Procedimento determinístico de validação ponta a ponta para o **TUI All-in-One Workspace (`tui-workspace` / Sonata)**, com pré-condições, passos executáveis, oráculos verificáveis (`ASSERT`), rúbricas de pontuação (`D1`–`D6`) e regra formal **Go / No-Go**.

> Consulte também [MANUAL-CONFIGURACAO.md](MANUAL-CONFIGURACAO.md) para instalação/flags e [MODULOS-E-FLUXOS.md](MODULOS-E-FLUXOS.md) para o mapa completo de atalhos internos de cada módulo.

---

## 0. Definições do Protocolo

- **Variáveis de execução isolada:**
  - `DATA_DIR = /tmp/qa-sonata-data`
  - `CFG_DIR  = /tmp/qa-sonata-cfg`
  - `VAULT_DIR = /tmp/qa-cofre-clinico`
  - `BIN = ./tui-workspace`
- **Severidade dos casos (`TA-*`):**
  - **`P0` (Bloqueante):** qualquer falha gera `NO-GO` imediato.
  - **`P1` (Crítico Funcional):** exige aprovação nos fluxos centrais (ou `N/A (Ambiente)` explícito quando um utilitário externo opcional estiver ausente, mantendo obrigatório o fallback gracioso).
  - **`P2` (Ergonomia/Qualidade):** defeitos cosméticos menores só são aceitos se não violarem `RNF-02` nem travarem o fluxo.

---

## 1. Suite de Testes Algorítmicos (`TA-00` a `TA-12`)

### `TA-00` — Ambiente, Flags CLI e Renderização Não-Interativa (`P0`)
```text
PRÉ-CONDIÇÃO:
  $DATA_DIR e $CFG_DIR inexistentes (rm -rf $DATA_DIR $CFG_DIR).

ALGORITMO:
  1. EXECUTAR: $BIN --help                        -> REGISTRAR exit_code_help
  2. EXECUTAR: $BIN --flag-invalida               -> REGISTRAR exit_code_invalid
  3. EXECUTAR: TERM=linux COLORTERM="" $BIN --dry-run-ui
     CAPTURAR stdout_dry e exit_code_dry
  4. VERIFICAR que $DATA_DIR, $CFG_DIR e ~/.local/share/tui-workspace não foram criados.

ORÁCULOS (ASSERT):
  A1. exit_code_help == 0
  A2. exit_code_invalid == 2
  A3. exit_code_dry == 0
  A4. stdout_dry CONTÉM "TUI-WORKSPACE DRY-RUN OK" E "Profile: ANSI16"
  A5. stdout_dry contém apenas ASCII imprimível + Box-Drawing/Block Elements (U+2500..U+259F) (RNF-02)
  A6. Nenhum arquivo criado no perfil real do usuário.

PASSA SE: A1 ∧ A2 ∧ A3 ∧ A4 ∧ A5 ∧ A6
```

### `TA-01` — Navegação entre Telas, Histórico (`Alt+0`/`F12`), Estado e Responsividade (`P0`)
```text
PRÉ-CONDIÇÃO:
  Executar $BIN --data-dir $DATA_DIR --config-dir $CFG_DIR em terminal >= 100x30.

ALGORITMO:
  1. VALIDAR cabeçalho inicial "WORKSPACE // [1. INICIO]" e dica "Alt+1..7/0" no rodapé.
  2. PRESSIONAR '?' -> INSPECIONAR modal de ajuda -> PRESSIONAR 'Esc'.
  3. PRESSIONAR Alt+2..Alt+7 e Alt+1; F10 (-> [2. CALENDARIO]), F9 (-> [1. INICIO]), F9 (-> [7. ORGANIZACAO & TDAH]).
  4. PRESSIONAR Esc seguido rapidamente de '5' (-> [5. DOCENCIA]).
  5. Em Alt+5, PRESSIONAR '3' ([3]Notas), Tab, Down, Right.
  6. PRESSIONAR Alt+1 (ir ao Dashboard) -> PRESSIONAR Alt+0 (voltar à última aba: Alt+5) -> PRESSIONAR F12 (alternar para Alt+1) -> PRESSIONAR Alt+0 (voltar para Alt+5).
  7. REDIMENSIONAR janela para ~80x24 e >= 120x35 (SIGWINCH).
  8. REPETIR passos 1 e 3 com TERM=linux COLORTERM="" (ANSI 16).

ORÁCULOS (ASSERT):
  A1. Modal '?' lista Alt+1..Alt+7, F9 / F10, Alt+0 / F12, Ctrl+Space, Ctrl+K, F11 / Ctrl+F e fecha com Esc.
  A2. Alt+1..7, Esc+1..7, F9/F10 e Alt+0/F12 navegam corretamente.
  A3. Retorno para Alt+5 preserva exatamente [3]Notas e célula selecionada.
  A4. Resize 80x24 e >= 120x35 mantém bordas intactas e RNF-02 limpo sem panic.
  A5. Em TERM=linux COLORTERM="", não há escapes TrueColor (38;2;/48;2;).

PASSA SE: A1 ∧ A2 ∧ A3 ∧ A4 ∧ A5
```

### `TA-02` — Captura Rápida Universal (`Ctrl+Space`) e Propagação Inter-Módulos (`P0`)
```text
PRÉ-CONDIÇÃO:
  Aplicação aberta em Alt+5 ([3]Notas).

ALGORITMO:
  1. PRESSIONAR Ctrl+Space (ou Ctrl+@) -> DIGITAR "Refatorar parser #dev @hoje" -> Enter.
  2. OBSERVAR tela imediatamente após Enter.
  3. VERIFICAR Inbox de Alt+7 ('i'), agenda de hoje em Alt+2 e coluna BACKLOG em Alt+6.

ORÁCULOS (ASSERT):
  A1. Modal abre sobre Alt+5 sem desmontar o fundo.
  A2. Foco permanece em Alt+5 [3]Notas após Enter.
  A3. Tarefa "Refatorar parser" aparece na Inbox (Alt+7).
  A4. Bloco de 30 min aparece hoje em Alt+2.
  A5. Card "Refatorar parser" aparece em BACKLOG em Alt+6.

PASSA SE: A1 ∧ A2 ∧ A3 ∧ A4 ∧ A5
```

### `TA-03` — Paleta de Comandos e Busca Global (`Ctrl+K`) (`P1`)
```text
PRÉ-CONDIÇÃO:
  TA-02 executado.

ALGORITMO:
  1. Em Alt+1, PRESSIONAR Ctrl+K -> DIGITAR "Refatorar" -> Enter no resultado.
  2. PRESSIONAR Ctrl+K -> selecionar "[CMD] Modo Tunel (F11)" -> Enter -> Esc.

ORÁCULOS (ASSERT):
  A1. Busca retorna "Refatorar parser" de forma assíncrona sem travar digitação.
  A2. Enter navega diretamente ao módulo proprietário.
  A3. Comando ativa Modo Túnel e Esc restaura a tela normal.

PASSA SE: A1 ∧ A2 ∧ A3
```

### `TA-04` — Dashboard Inicial (`Alt+1`) e Controle Remoto de Pomodoro (`P1`)
```text
PRÉ-CONDIÇÃO:
  Existir ao menos 1 tarefa em foco em Alt+7.

ALGORITMO:
  1. Em Alt+1, PRESSIONAR 'r' e Tab 4 vezes percorrendo os 4 quadrantes.
  2. Focar FOCO ATUAL (TDAH) -> PRESSIONAR Space -> observar Alt+7 e contagem no header.
  3. Voltar (Alt+1 ou Alt+0) -> confirmar quadrante FOCO ATUAL preservado -> PRESSIONAR Space novamente.
  4. Testar Enter em AGENDA DE HOJE (-> Alt+2) e em SAUDE & SISTEMA (-> Alt+4).

ORÁCULOS (ASSERT):
  A1. 4 quadrantes renderizam dados reais e foco acompanha Tab/Shift+Tab.
  A2. 1º Space inicia o Pomodoro no cabeçalho.
  A3. 2º Space pausa o Pomodoro.
  A4. Enter redireciona ao módulo correspondente.

PASSA SE: A1 ∧ A2 ∧ A3 ∧ A4
```

### `TA-05` — Calendário (`Alt+2`), Time-Blocking, Automação `[DOC]` e `.ics` (`P1`)
```text
ALGORITMO:
  1. Alternar visões 'w', 'm', 'd'.
  2. Criar evento 1 ('n'): "Sessao Clinica", [PSI], 08:00, 270 min.
  3. Criar evento 2 ('n'): "Aula de Grafos", [DOC], 13:00, 270 min.
  4. Validar alerta de sobrecarga (> 8.0h), inserir buffer ('t', 15 min).
  5. Exportar ('e') em $DATA_DIR/exports/agenda-YYYY-MM.ics e reimportar ('i').
  6. Selecionar "Aula de Grafos" ([DOC]) e pressionar 'x'.
  7. Voltar a Alt+2 e remover evento com Delete.

ORÁCULOS (ASSERT):
  A1. Visões w/m/d válidas em RNF-02.
  A2. Sobrecarga > 8.0h exibe alerta visual.
  A3. Buffer de 15 min inserido após evento selecionado.
  A4. Arquivo .ics válido (RFC 5545) e reimportação deduplica por UID.
  A5. 'x' em [DOC] abre automaticamente Alt+5 [2]Diario com "Aula de Grafos".
  A6. Delete persiste remoção no core.db.

PASSA SE: A1 ∧ A2 ∧ A3 ∧ A4 ∧ A5 ∧ A6
```

### `TA-06` — Arquivos & Discos (`Alt+3`), Operações Assíncronas e Preview (`P1`)
```text
PRÉ-CONDIÇÃO:
  Pasta /tmp/qa-files com dest/, nota.md, codigo.go, tabela.csv e bin.dat (e opcional doc.pdf).

ALGORITMO:
  1. Navegar dual-pane (Tab/Enter/Backspace).
  2. Abrir Preview ('p') para .md, .go, .csv, binário e (se pdftotext presente) .pdf.
  3. Copiar nota.md ('c'/F5), mover tabela.csv ('v'/F6) e excluir dest/nota.md ('d'/F8 -> 'y').
  4. Criar bookmark ('b'), listar ('B'), abrir modal de discos ('m'/'Shift+Tab').

ORÁCULOS (ASSERT):
  A1. Painéis mantêm diretórios independentes.
  A2. Preview renderiza sem crash (fallback discreto se pdftotext ausente).
  A3. Operações refletem no filesystem real.
  A4. Bookmarks criados e listados.
  A5. Modal de discos lista montagens mesmo sem udisksctl.

PASSA SE: A1 ∧ A2 ∧ A3 ∧ A4 ∧ A5
```

### `TA-07` — Cofre Clínico: Isolamento Físico, Criptografia, Auto-Lock e `RF-PSI-06` (`P0`)
```text
SUB-CENÁRIO A (sem disco / pasta em / / tmpfs):
  1. Testar --vault-path inexistente, pasta comum em / e /dev/shm (tmpfs).
  2. Abrir Saúde Pessoal ('s') sem disco -> salvar Sono=5.0, Energia=2 (Ctrl+S) -> checar alerta em Alt+7.

SUB-CENÁRIO B (volume separado ext4/LUKS ou suíte go test -race):
  3. Desbloquear com senha mestre -> criar paciente ("PCT-QA-777") -> criar sessão e evolução ("EVOLUCAO_CONFIDENCIAL_777").
  4. Alternar presença ('v') -> buscar paciente/evolução em Ctrl+K -> trancar com Ctrl+L -> testar senha errada -> testar auto-lock em Modo Túnel (F11).
  5. Verificar stat -c "%a" clinica.db == 600, ausência de -wal/-shm (journal_mode=DELETE) e strings sem texto em claro.

ORÁCULOS (ASSERT):
  A1. Ausente, disco raiz e tmpfs exibem "Cofre: [NO-DISK]" e "ACESSO RESTRITO" / "DESMONTADO".
  A2. Saúde Pessoal salva em core.db e dispara alerta de baixa energia em Alt+7.
  A3. Unlock exibe "Cofre: [OPEN] MM:SS" e CRUD clínico funciona.
  A4. Ctrl+K retorna ZERO resultados clínicos (RF-PSI-06).
  A5. Ctrl+L limpa a tela imediatamente.
  A6. Senha errada é recusada.
  A7. Auto-lock tranca mesmo durante Modo Túnel (F11).
  A8. Permissão 600, sem -wal/-shm e sem plaintext no arquivo clinica.db.

PASSA SE: A1 ∧ A2 ∧ A3 ∧ A4 ∧ A5 ∧ A6 ∧ A7 ∧ A8  (QUALQUER FALHA = NO-GO IMEDIATO)
```

### `TA-08` — Docência (`Alt+5`) (`P1`)
```text
ALGORITMO:
  1. Criar 2ª instituição raiz ('I') -> confirmar que em nó INST sem turma o rótulo mostra "Sem turma selecionada" e 'n' em [1]Planos/[3]Notas/[4]Materiais exibe aviso "[!]" sem abrir modal.
  2. Selecionar Turma A (CLASS) -> criar plano "Arvores Binarias" ('n'), marcar Ministrada ('m') -> editar [2]Diario ('e', Ctrl+S).
  3. Em [3]Notas: lançar Aluno A (P1: peso 2.0, nota 4.0; P2: peso 1.0, nota 5.0) -> conferir média !4.3 -> editar P1 para 9.0 -> conferir 7.7 -> testar "NaN" rejeitado.
  4. Em [4]Materiais: cadastrar material com caminho UTF-8 ("/tmp/aula-árvores.pdf").

ORÁCULOS (ASSERT):
  A1. 2ª instituição raiz persiste e modais são bloqueados fora de CLASS/SUBJECT.
  A2. Marcar Ministrada abre [2]Diario e Ctrl+S persiste delivered_notes.
  A3. Média ponderada exata com alerta < 6.0 e remoção ao atingir >= 6.0.
  A4. Entradas inválidas (NaN/texto) são rejeitadas sem crash.
  A5. Caminho UTF-8 preservado verbatim no SQLite.

PASSA SE: A1 ∧ A2 ∧ A3 ∧ A4 ∧ A5
```

### `TA-09` — Programação (`Alt+6`) (`P1`)
```text
ALGORITMO:
  1. Em [1]Board: criar card ('n', Ctrl+S), mover L, L, H (-> FOCUS), salvar Context Snapshot ('s'), abrir $EDITOR ('o'), consulta rápida ('/'), excluir ('D' -> 'y').
  2. Em [2]Manuais/TLDR: navegar cheat sheets offline, filtrar '/' "ls", alternar Tab para Snippets, criar snippet multilinha ('a', Ctrl+S), copiar ('y'), alternar largura ('z').
  3. Em [3]Repos: executar rescan ('r') tanto a partir da pasta pai quanto de um subdiretório interno de um repo Git, e testar pré-preenchimento de novo card ('n').

ORÁCULOS (ASSERT):
  A1. CRUD Kanban persiste no core.db.
  A2. Snapshot detecta branch real e $EDITOR suspende/retoma TUI limpo.
  A3. Cheat sheets funcionam sem man/tldr instalados.
  A4. Snippet multilinha salvo, copiado e renderizado sem violar RNF-02.
  A5. [3]Repos encontra o repo (inclusive ancestral a partir de subdiretório) e pré-preenche card.

PASSA SE: A1 ∧ A2 ∧ A3 ∧ A4 ∧ A5
```

### `TA-10` — Organização & TDAH (`Alt+7`) (`P1`)
```text
ALGORITMO:
  1. Testar Focus Picker ('v') vazio -> confirmar dica "[Enter/Esc] Fechar" e fechamento com Enter/'q'.
  2. Criar 4 tarefas ('n'), promover 3 via 'v', tentar a 4ª -> validar prompt de substituição.
  3. Decompor foco ('b') -> confirmar 3 micro-passos.
  4. Alternar ciclo ('c'): 25/5 <-> 50/10.
  5. Adiar ('p') em 3 ciclos (promover -> p, x3) -> verificar badge [!] em Zumbis -> arquivar ('x').
  6. Marcar/criar rotina em Rotinas ('Space'/'n') e percorrer Ritual de 3 passos ('r').

ORÁCULOS (ASSERT):
  A1. Regra estrita <= 3 focos e picker vazio fecha com Enter/Space/q/Esc.
  A2. Decomposição cria 3 micro-passos (IA ou fallback local).
  A3. Ciclo 25/5 <-> 50/10 alterna corretamente.
  A4. 3º adiamento promove para ZOMBIE; arquivamento 'x' muda para ARCHIVED.
  A5. Rotinas persistem e Ritual navega sem travar.

PASSA SE: A1 ∧ A2 ∧ A3 ∧ A4 ∧ A5
```

### `TA-11` — IA Local (Ollama Offline vs. Online) (`P1`)
```text
PARTE A (Offline, --ollama-url http://127.0.0.1:1 — OBRIGATÓRIA):
  Verificar "Ollama: off", RAG lexical em Alt+5, geração graciosa e fallback local 'b' em Alt+7.

PARTE B (Online, Ollama real ou mock HTTP em /api/tags, /api/generate, /api/embeddings):
  Verificar "Ollama: *", troca de modelo ('M'), geração ('g') + conversão ('a') e decomposição 'b' em Alt+7.

ORÁCULOS (ASSERT):
  A1. Cold-start rápido sem travar em timeout.
  A2. Offline degrada graciosamente com "Ollama: off".
  A3. Online responde sem bloquear a TUI.

PASSA SE: A1 ∧ A2 (∧ A3 quando Parte B aplicável)
```

### `TA-12` — Persistência entre Sessões, Encerramento Limpo e `tmux` (`P0`)
```text
ALGORITMO:
  1. Criar tarefa (Alt+7), evento (Alt+2) e card (Alt+6) -> encerrar com Ctrl+Q.
  2. Reabrir com mesmo $DATA_DIR -> confirmar dados presentes e Alt+4 trancado ([LOCK]/[NO-DISK]).
  3. Iniciar Pomodoro ('t') em sessão tmux desanexada, aguardar >= 3s e capturar cabeçalho.

ORÁCULOS (ASSERT):
  A1. Encerramento restaura o terminal (código 0).
  A2. Registros não clínicos persistem intactos.
  A3. Cofre inicia sempre trancado após restart.
  A4. Pomodoro avança pelo tempo decorrido real em tmux.

PASSA SE: A1 ∧ A2 ∧ A3 ∧ A4
```

---

## 2. Rúbricas de Avaliação (`0`–`3`)

| Dimensão | Testes | `0` — Reprovado | `1` — Parcial | `2` — Aprovado (Alvo RC) | `3` — Exemplar (Alvo v1.0) |
| :--- | :--- | :--- | :--- | :--- | :--- |
| **D1. Segurança & Privacidade Clínica** | `TA-07`, `TA-12` | Texto em claro, vazamento em `Ctrl+K`/IA, aceite de `/` ou `tmpfs`. | Isola e cifra, mas falha em `0600`, `-wal`/`-shm` ou Túnel. | Todos os oráculos `A1..A8` de `TA-07` e `A3` de `TA-12` aprovados. | `2` + validado em pendrive LUKS físico e *rekey*. |
| **D2. Navegação, Teclado & Estado** | `TA-01`, `TA-03`, `TA-04` | Usuário preso em tela/modal ou perda de estado ao trocar abas. | Falha em `Esc+1..7`, `F9`/`F10`, `Alt+0`/`F12` ou `?` invade texto. | Todos os atalhos globais, retorno `Alt+0`/`F12`, dica no rodapé e preservação aprovados. | `2` + pilha multi-nível de histórico e mouse SGR opcional. |
| **D3. Renderização, TTY & Responsividade** | `TA-00`, `TA-01`, `TA-12` | Crash em `80x24`, bordas quebradas ou glifos inválidos. | Quebra apenas em `80x24` ou `TERM=linux`. | `--dry-run-ui` `ANSI16` limpo, resize íntegro e saída limpa. | `2` + validado em `tty1`–`tty6` e SSH de alta latência. |
| **D4. Fluxos Inter-Módulos & EventBus** | `TA-02`, `TA-04`, `TA-05`, `TA-07` | Captura perde foco, `[DOC] x` falha ou energia não alerta no TDAH. | Algum fluxo exige recarga manual. | Todos os fluxos automáticos funcionam ponta a ponta. | `2` + UI manual para criar/remover vínculos (`LinkGraph`). |
| **D5. Completude dos 7 Módulos** | `TA-05`, `TA-06`, `TA-08`, `TA-09`, `TA-10` | Módulo não abre ou perde dados. | Alguma operação central falha. | Todos os fluxos centrais dos 7 módulos aprovados. | `2` + CRUD completo pendente (editar evento/card/snippet, `mkdir`/rename, CSV/MD). |
| **D6. Resiliência & Degradação Graciosa** | `TA-00`, `TA-06`, `TA-09`, `TA-11`, `TA-12` | Trava ou crasha sem utilitários externos. | Congela UI ou erro sem recuperação. | Degradação limpa com indicadores discretos e estabilidade em `tmux`. | `2` + CI multi-arch sem utilitários opcionais. |

---

## 3. Regra Formal de Aprovação (Go / No-Go)

Uma build só é **`APROVADO (GO)`** quando satisfaz **simultaneamente**:

1. **Gates `P0` (`TA-00`, `TA-01`, `TA-02`, `TA-07`, `TA-12`):** `100%` aprovados (`PASSA`).
2. **Mínimo por dimensão:** `min(D1..D6) >= 2`.
3. **Pontuação global:** `>= 12 / 18` para pré-lançamento (`RC`) e `>= 16 / 18` para `v1.0.0`.

---

## 4. Planilha Rápida de Registro do Tester

```text
Versão / Commit: ______________________   SO / Terminal ($TERM / $COLORTERM): ______________________
Data: ____/____/2026                      Executor: ________________________________________________

| Caso  | Pri | Status (PASSA / FALHA / N/A) | Observações / Evidência |
| TA-00 | P0  |                              |                         |
| TA-01 | P0  |                              |                         |
| TA-02 | P0  |                              |                         |
| TA-03 | P1  |                              |                         |
| TA-04 | P1  |                              |                         |
| TA-05 | P1  |                              |                         |
| TA-06 | P1  |                              |                         |
| TA-07 | P0  |                              |                         |
| TA-08 | P1  |                              |                         |
| TA-09 | P1  |                              |                         |
| TA-10 | P1  |                              |                         |
| TA-11 | P1  |                              |                         |
| TA-12 | P0  |                              |                         |

Notas (0..3): D1=__  D2=__  D3=__  D4=__  D5=__  D6=__  | Total: ___ / 18
Veredito Final: [ ] GO (Aprovado)   [ ] NO-GO (Reprovado)
```
