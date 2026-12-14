# Wireframes em ASCII — TUI All-in-One Workspace

> **Especificação Visual de Referência para Agentes de UI e Domínio.**
> **Grid Base:** Projetado para caber confortavelmente a partir de `100x30` colunas/linhas (com degradação responsiva até `80x24` nos TTYs `1-7`).
> **Regras de Renderização:** Exclusivamente caracteres ASCII e Unicode *Box-Drawing* / *Block Elements* (sem emojis ou *Nerd Fonts*).

---

## 0. Dashboard Inicial (`Alt+1` / Home)

Visão geral em grade 2x2 para redução de carga cognitiva, reunindo o dia atual, o foco único TDAH, a captura rápida e o estado dos cofres/serviços.

```text
WORKSPACE // [1. INICIO]                     │ Cofre PSI: 🔒 │ Ollama: ● │ 19:25
╭─ [ AGENDA DE HOJE ] ───────────────────╮ ╔═ [ FOCO ATUAL (TDAH) ] ═══════════════╗
│ ▸ ● 09:00 [PSI] Atendimento - Pct. A   │ ║ [▶] Refatorar parser SQLite          ║
│   ○ 10:00 [---] Margem de transição    │ ║                                      ║
│   ○ 14:00 [DOC] Aula: Estrut. de Dados │ ║ ████████████░░░░░░░░ 60% (15m/25m)   ║
│   ○ 19:00 [DEV] Revisar PR #14         │ ║ Próximo passo: Testar migration v2   ║
│                                        │ ║                                      ║
│ Carga do dia: 6.5h / 8.0h [OK]         │ ║ [Space] Pausar  [F11] Modo Tunel     ║
╰────────────────────────────────────────╯ ╚══════════════════════════════════════╝
╭─ [ INBOX RAPIDA (3) ] ─────────────────╮ ╭─ [ SAUDE & SISTEMA ] ────────────────╮
│ • Corrigir prova Turma B #doc          │ │ Sono (7d): ▆▇▅▆▇█▆  Energia: 4/5    │
│ • Comprar filtro de cafe               │ │                                      │
│ • Ler man page do sqlite3 #dev         │ │ Disco Raiz (/):    █████░░░░░ 48%    │
│                                        │ │ Cofre Clinico:     [🔒 DESMONTADO]   │
│ [Enter] Triar itens                    │ │ Ollama Local:      [● llama3:8b]    │
╰────────────────────────────────────────╯ ╰──────────────────────────────────────╯
 Tab Alternar Painel • Ctrl+Space Captura • Ctrl+K Busca • Alt+1..7 Modulos • ? Ajuda
```

---

## 1. Módulo Calendário e Gestão de Tempo (`Alt+2` — `RF-CAL`)

Visualização diária/semanal com codificação semântica por contexto (`[PSI]`, `[DOC]`, `[DEV]`) e blocos automáticos de transição entre papéis distintos.

```text
WORKSPACE // [2. CALENDARIO]  [D]iario  [S]emanal  [M]ensal   │ Ollama: ● │ 19:25
╔═ [ SEGUNDA, 14 DEZ 2026 ] ═══════════════════╗ ╭─ [ DETALHES & TIME-BLOCKING ] ──╮
║ 08:00 ┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄ ║ │ Evento Selecionado:             │
║ 09:00 █ [PSI] Atendimento Clinico - Pct. A   ║ │ Atend. Clinico - Paciente A     │
║ 10:00 ░ [---] Margem de Transicao (15m)      ║ │ Contexto: [PSI] (Verde Salvia)  │
║ 10:15 ┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄ ║ │                                 │
║ 12:00 ░ [PESSOAL] Almoco e Descompressao     ║ │ Vinculos (Cross-Links):         │
║ 14:00 █ [DOC] Aula: Estrutura de Dados (T-B) ║ │ -> Plano Aula #12               │
║ 16:00 ░ [---] Margem de Transicao (15m)      ║ │                                 │
║ 16:15 ┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄ ║ │ Alerta Cognitivo:              │
║ 19:00 █ [DEV] Sprint TUI Workspace           ║ │ 6.5h alocadas (Dentro do teto)  │
╚══════════════════════════════════════════════╝ ╰─────────────────────────────────╯
 ↑↓ Hora • ←→ Dia • n Novo Evento • t Inserir Transicao • e Exportar .ics • ? Ajuda
```

---

## 2. Módulo Gestão de Arquivos e Armazenamento (`Alt+3` — `RF-ARQ`)

Navegador *Dual-Pane* com visualização de discos/partições (`lsblk`) no topo e pré-visualização instantânea (Markdown, código, CSV, PDF) no painel direito.

```text
WORKSPACE // [3. ARQUIVOS & DISCOS]                           │ Ollama: ● │ 19:25
╭─ [ DISCOS & MONTAGENS (lsblk) ] ────────────────────────────────────────────────╮
│ /dev/nvme0n1p2 (/)     █████████░░░░░░░░░░░ 48% (230G/480G) [MONTADO]           │
│ /dev/sda1 (/mnt/cofre) ████░░░░░░░░░░░░░░░░ 18% (90G/500G)  [🔒 ISOLADO]        │
╰─────────────────────────────────────────────────────────────────────────────────╯
╔═ [ ~/documentos/aulas/algoritmos/ ] ═════════╗ ╭─ [ PREVIEW: plano_aula_04.md ] ──╮
║ ▸ ..                                         ║ │ # Aula 04: Arvores Binarias   │
║   [DIR] slides/                              ║ │                                 │
║   [DIR] listas_exercicios/                   ║ │ ## Objetivos                    │
║ ▸ [MD]  plano_aula_04.md             4.2 KB  ║ │ - Compreender percursos em      │
║   [PDF] bibliografia_cormen.pdf     12.4 MB  ║ │   pre-ordem, in-ordem e pos.    │
║   [CSV] notas_turma_b.csv            1.8 KB  ║ │                                 │
║   [GO]  exemplo_bst.go               2.1 KB  ║ │ ## Metodologia                  │
║                                              ║ │ Exposicao dialogada + live code │
╚══════════════════════════════════════════════╝ ╰─────────────────────────────────╯
 Tab Trocar Painel • Space Selecionar • p Preview • m Montar Disco • b Favorito • ?
```

---

## 3. Módulo Saúde e Psicologia (`Alt+4` — `RF-PSI`)

Apresenta dois estados estritos: **Estado A (Cofre Bloqueado/Desmontado)** para proteção do sigilo clínico e **Estado B (Cofre Aberto + Saúde Pessoal)** com leitor editorial em Modo Zen (máx. 78 colunas) e auto-lock visível.

### Estado A: Tela de Bloqueio do Cofre Clínico
```text
WORKSPACE // [4. SAUDE & PSICOLOGIA]           │ Cofre PSI: 🔒 │ Ollama: ● │ 19:25
╔═ [ COFRE CLINICO ISOLADO — ACESSO RESTRITO ] ═══════════════════════════════════╗
║                                                                                 ║
║             [ 🔒 ] VOLUME DE DADOS CLINICOS BLOQUEADO                           ║
║                                                                                 ║
║   Status do Disco (/mnt/cofre_clinico):  ● MONTADO (/dev/sda1)                  ║
║   Criptografia (SQLCipher AES-256):      ■ TRANCADO                             ║
║   Barreira IA / Busca Global:            ✓ ISOLAMENTO ATIVO                     ║
║                                                                                 ║
║   Senha Mestre: [ ••••••••••••••••             ]  [Enter] Destrancar            ║
║                                                                                 ║
║   Nota: O cofre tranca automaticamente apos 5 minutos de inatividade.           ║
╚═════════════════════════════════════════════════════════════════════════════════╝
 Enter Destrancar Cofre • s Abrir Apenas Saude Pessoal • Alt+1..7 Sair • ? Ajuda
```

### Estado B: Prontuários (Modo Zen) & Saúde Pessoal
```text
WORKSPACE // [4. SAUDE & PSICOLOGIA]     │ Auto-Lock: 04:12 │ Cofre: 🔓 │ 19:25
╭─ [ PACIENTES (CODIGOS) ] ──╮ ╔═ [ EVOLUCAO CLINICA — PCT-014 (MODO ZEN) ] ══════╗
│ ▸ PCT-014 (Ativo)          │ ║ Sessao #18 — 14/12/2026 | Comparecimento: [✓]   ║
│   PCT-019 (Ativo)          │ ║ ┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄ ║
│   PCT-022 (Ativo)          │ ║ Queixa/Foco: Manejo de ansiedade frente a       ║
│   PCT-008 (Pausa)          │ ║ mudancas de rotina profissional.                ║
│                            │ ║                                                 ║
├─ [ MINHA SAUDE (HOJE) ] ───┤ ║ Intervencoes: Reestruturacao cognitiva e        ║
│ Sono: 7.5h (▆▇▅▆▇█▆)       │ ║ mapeamento de gatilhos somaticos.               ║
│ Energia: [■■■■□] 4/5       │ ║                                                 ║
│ Medicacao: [✓] Tomada      │ ║ [n] Nova Evolucao  [e] Editar Markdown          ║
╰────────────────────────────╯ ╚═════════════════════════════════════════════════╝
 Tab Painel • n Nova Evolucao • h Registrar Minha Saude • Ctrl+L Trancar Cofre • ?
```

---

## 4. Módulo Docência e Planejamento Acadêmico (`Alt+5` — `RF-DOC`)

Árvore hierárquica à esquerda, abas internas (`Planos`, `Diario`, `Notas`) e assistente local via **Ollama** para geração de planos/rubricas e consulta RAG sobre aulas passadas.

```text
WORKSPACE // [5. DOCENCIA]  [1]Planos  [2]Diario  [3]Notas     │ Ollama: ● │ 19:25
╭─ [ HIERARQUIA ACADEMICA ] ─╮ ╔═ [ PLANILHA DE NOTAS — TURMA B (2026/2) ] ═══════╗
│ ▼ Instituicao Federal      │ ║ Aluno         │ P1 (3) │ P2 (3) │ Trab(4) │ Media ║
│   ▼ Comp. / Sistemas       │ ║ ┄┄┄┄┄┄┄┄┄┄┄┄┄─┼────────┼────────┼─────────┼────── ║
│     ▸ Estrut. Dados (T-B)  │ ║ ▸ Ana Silva   │   8.5  │   9.0  │   9.5   │  9.1  ║
│       Banco Dados (T-A)    │ ║   Bruno Costa │   5.0  │   4.5  │   6.0   │ !5.3  ║
│                            │ ║   Carla Dias  │   7.5  │   8.0  │   8.5   │  8.1  ║
├─ [ ASSISTENTE OLLAMA ] ────┤ ╚═════════════════════════════════════════════════╝
│ Modelo: llama3:8b          │ ╭─ [ DIARIO DE CONTEUDO MINISTRADO ] ─────────────╮
│ ✦ [g] Gerar Plano/Questoes │ │ Aula #12 (14/12): Implementacao de Fila Circular │
│ ✦ [r] Buscar em Aulas(RAG) │ │ Ponto de parada: Exercicio 3 da lista.         │
╰────────────────────────────╯ ╰──────────────────────────────────────────────────╯
 Tab Painel • Enter Editar Celula • g Gerar com Ollama • r Consulta RAG • ? Ajuda
```

---

## 5. Módulo Programação e Base Técnica (`Alt+6` — `RF-DEV`)

Quadro Kanban compacto, cartão de *Context Snapshot* (para retomar exatamente onde parou após uma interrupção) e consulta rápida offline a `man`, `tldr` e *cheat sheets*.

```text
WORKSPACE // [6. PROGRAMACAO]  [1]Board  [2]Manuais/TLDR  [3]Repos  │ Ollama: ●
╔═ [ KANBAN TECNICO ] ════════════════════════════════════════════════════════════╗
║ BACKLOG (2)          │ EM FOCO (1)             │ REVIEW / TESTES (1)            ║
║ ┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄ │ ┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄ │ ┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄ ║
║ [ ] Suporte .ics     │ ▸ [▶] Parser SQLite     │ [ ] Testes race condition bus  ║
║ [ ] Exportar PDF     │   Repo: tui-workspace   │     Branch: feat/event-bus     ║
╚══════════════════════╧═════════════════════════╧════════════════════════════════╝
╭─ [ CONTEXT SNAPSHOT (RETOMADA RAPIDA) ] ──╮ ╭─ [ CONSULTA RAPIDA: TLDR / MAN ] ─╮
│ Projeto: ~/code/tui-workspace (main*)     │ │ Busca: [ sqlite3 wal mode       ] │
│ Arquivo: internal/infra/db/sqlite.go:84   │ │ ┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄┄ │
│ Proximo passo: Adicionar PRAGMA busy_to   │ │ PRAGMA journal_mode=WAL;         │
│ [s] Salvar Estado  [o] Abrir no $EDITOR   │ │ Permite leitura concorrente sem  │
│                                           │ │ bloquear escritas no banco.      │
╰───────────────────────────────────────────╯ ╰──────────────────────────────────╯
 H/L Mover Card • s Salvar Contexto • / Buscar Manual • o Abrir Editor • ? Ajuda
```

---

## 6. Módulo Organização Diária e Suporte ao TDAH (`Alt+7` — `RF-TDAH`)

Foco extremo na redução de sobrecarga: limita a execução ativa à **Regra dos 3 Focos**, destaca "Tarefas Zumbis" (`[!]`) adiadas mais de 3 vezes e oferece o **Modo Túnel (`F11`)**.

### Visão Padrão do Módulo TDAH
```text
WORKSPACE // [7. ORGANIZACAO & TDAH]                          │ Ollama: ● │ 19:25
╔═ [ OS 3 FOCOS DE HOJE (MAX. 3) ] ════════════╗ ╭─ [ ROTINAS DIARIAS (RESET) ] ──╮
║ 1. [▸] Refatorar parser SQLite        [DEV]  ║ │ [✓] Hidratacao e cafe          │
║    └─ [✓] Criar schema inicial               ║ │ [✓] Revisar os 3 focos do dia  │
║    └─ [▸] Escrever testes de migracao        ║ │ [ ] Preparar sala/cofre clinico│
║ 2. [ ] Corrigir 5 provas Turma B      [DOC]  ║ │ [ ] Ritual de encerramento     │
║ 3. [ ] Agendar exame de rotina        [PSI]  ║ │                                │
║                                              ║ ├─ [ TAREFAS ZUMBIS (ADIADAS) ] ─┤
║ Timer Foco: ████████████░░░░░░░░ 15m/25m     ║ │ [!] Organizar cabos mesa (4x)  │
║ [b] Quebrar tarefa em micro-passos (Ollama)  ║ │     [k] Quebrar  [x] Arquivar  │
╚══════════════════════════════════════════════╝ ╰────────────────────────────────╯
 Space Concluir • Enter Iniciar Timer • b Micro-passos IA • F11 Modo Tunel • r Ritual
```

### Visão Modo Túnel (`F11` — Zero Distrações)
```text
┌─────────────────────────────────────────────────────────────────────────────────┐
│                                                                                 │
│                                                                                 │
│                                                                                 │
│                         [ MODO TUNEL — FOCO UNICO ]                             │
│                                                                                 │
│                   ▸ Escrever testes de migracao (SQLite)                        │
│                                                                                 │
│                     ████████████████░░░░░░░░  18:42 / 25:00                     │
│                                                                                 │
│                                                                                 │
│             [Space] Pausar/Retomar   [✓] Concluir   [F11] Sair do Tunel         │
│                                                                                 │
│                                                                                 │
└─────────────────────────────────────────────────────────────────────────────────┘
```

---

*This is for informational purposes only. For medical advice or diagnosis, consult a professional. AI responses may include mistakes.*
