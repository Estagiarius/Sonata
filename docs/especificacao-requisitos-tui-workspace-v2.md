# Especificação de Requisitos de Software (SRS), Arquitetura & Design System: TUI All-in-One Workspace

> **Documento otimizado para execução por Equipe de Agentes de IA (Orquestrador + Subagentes de Desenvolvimento).**
> **Versão:** 1.1.0
> **Alvo de Execução:** Linux Shell (TTYs virtuais `tty1`–`tty7` e sessões remotas via SSH).

---

## 1. Visão Geral do Projeto e Contexto Operacional

### 1.1 Propósito
Desenvolver uma aplicação **TUI (Terminal User Interface) Tudo-em-Um**, *local-first* e orientada a teclado, projetada para gerenciar a rotina diária, o trabalho e os estudos de um profissional que atua simultaneamente em três frentes: **Psicologia/Saúde**, **Docência (Ensino)** e **Programação**, incorporando ferramentas nativas de acessibilidade cognitiva e suporte para **TDAH**.

### 1.2 Stack Tecnológica Recomendada (Referência de Implementação)
* **Linguagem Principal:** Go (`golang`) para compilação em binário único estático sem dependências externas no servidor SSH, **OU** Python 3.11+ com `Textual` (empacotado via PyInstaller/uv). *Nota: Go com `Bubble Tea` + `Lipgloss` + `Bubbles` é a referência primária deste documento devido ao suporte automático de degradação de cores (TrueColor -> ANSI 16) e baixo footprint de memória.*
* **Persistência Geral:** SQLite 3 (`modernc.org/sqlite` ou `mattn/go-sqlite3`) + arquivos Markdown (`.md`) planos em `~/.local/share/tui-workspace/`.
* **Persistência Clínica (Sigilo):** SQLCipher (AES-256) + arquivos criptografados em volume externo obrigatório (`/mnt/cofre_clinico/`).
* **Motor de IA Local:** API REST local do **Ollama** (`http://localhost:11434/api/generate` e `/api/embeddings`).

---

## 2. Requisitos Funcionais (RF)

### 2.1 Núcleo, Navegação e Integração Global (`RF-CORE`)
* **RF-CORE-01 (Navegação Unificada sem Perda de Estado):** O sistema deve permitir alternar instantaneamente entre os 6 módulos principais via atalhos globais (`Alt+1` a `Alt+6`) mantendo em memória o estado de rolagem, filtros e inputs não finalizados de cada aba.
* **RF-CORE-02 (Paleta de Comandos e Busca Global):** O atalho `Ctrl+K` (ou `/`) deve abrir um modal centralizado capaz de executar comandos do sistema e realizar busca lexical/semântica unificada em notas de aula, tarefas de código, eventos de calendário e arquivos indexados.
* **RF-CORE-03 (Grafo de Vínculos Cruzados - Cross-Linking):** O banco de dados deve possuir uma tabela polimórfica `entity_links` (`source_type`, `source_id`, `target_type`, `target_id`, `relation`) permitindo vincular qualquer entidade entre módulos (ex.: vincular uma tarefa `DEV` a um bloco de horário no `CAL`, ou um plano de aula `DOC` a um arquivo no `ARQ`).
* **RF-CORE-04 (Barramento de Eventos e Automação - Event Bus):** O sistema deve implementar um pub/sub interno para disparar gatilhos entre módulos:
  * Criar uma tarefa com data/hora deve gerar automaticamente um bloqueio no módulo Calendário.
  * Marcar uma aula como "Ministrada" no Calendário deve abrir o prompt de registro no Diário de Classe (`DOC`).
  * Registrar baixa energia/sono ruim no módulo `PSI` (Saúde Pessoal) deve ajustar a sugestão de carga de tarefas no módulo `TDAH`.
* **RF-CORE-05 (Dashboard Contextual de Início):** A tela inicial (`Alt+1` ou Home) deve renderizar uma grade 2x2 exibindo: (1) Compromissos do dia, (2) Foco Atual + Timer TDAH, (3) Inbox de Captura Rápida e (4) Status de Discos, Cofre Clínico e Ollama.

### 2.2 Módulo 1: Calendário e Gestão de Tempo (`RF-CAL`)
* **RF-CAL-01 (Visualizações Múltiplas em ASCII):** Renderizar agenda em três modos alternáveis (`d` Diário em blocos de 30/60min, `w` Semanal em 7 colunas, `m` Mensal em grade compacta).
* **RF-CAL-02 (Codificação Semântica por Contexto):** Todo evento deve pertencer a um contexto (`PSI`, `DOC`, `DEV`, `TDAH`, `PESSOAL`) e ser renderizado com sua respectiva cor semântica e badge.
* **RF-CAL-03 (Time-Blocking e Margem de Transição):** Ao agendar eventos de contextos distintos em sequência (ex.: atendimento `PSI` seguido de aula `DOC`), o sistema deve sugerir/inserir automaticamente um bloco de descompressão/transição configurável (padrão: 15 minutos).
* **RF-CAL-04 (Detector de Conflitos e Sobrecarga Cognitiva):** Calcular o total de horas alocadas no dia e exibir alerta visual (`state.warn`) caso exceda o teto diário configurado pelo usuário (ex.: > 8h).
* **RF-CAL-05 (Interoperabilidade iCalendar):** Suportar importação e exportação de arquivos padrão `.ics` (RFC 5545) para sincronização externa com dispositivos móveis.

### 2.3 Módulo 2: Gestão de Arquivos e Armazenamento (`RF-ARQ`)
* **RF-ARQ-01 (Navegador Dual-Pane):** Implementar visualização em dois painéis lado a lado (estilo *Midnight Commander* / *Ranger*) com operações via teclado (`Tab` troca painel, `Space` seleciona múltiplos, `F5`/`c` copia, `F6`/`m` move, `F8`/`d` remove com confirmação).
* **RF-ARQ-02 (Pré-visualização Assíncrona no Terminal):** Renderizar no painel oposto (modo *Preview*) o conteúdo de arquivos `.md`, código-fonte (com *syntax highlighting* via `chroma` ou equivalente), tabelas `.csv` e extração de texto bruto de `.pdf` (via `pdftotext`).
* **RF-ARQ-03 (Gerenciador de Discos e Pontos de Montagem):** Consultar dispositivos de bloco do Linux (`lsblk -J` / `/proc/mounts`) para listar partições, exibir barras de uso de espaço e executar montagem/desmontagem (`udisksctl` ou `mount`) de discos externos diretamente pela TUI.
* **RF-ARQ-04 (Tags e Bookmarks Virtuais):** Permitir atribuir tags e atalhos rápidos a diretórios e arquivos sem modificar o sistema de arquivos subjacente (armazenado no SQLite).
* **RF-ARQ-05 (Fila de Operações em Background):** Executar operações de E/S pesadas em goroutines/threads separadas exibindo progresso percentual na barra inferior sem bloquear a navegação.

### 2.4 Módulo 3: Saúde e Psicologia (`RF-PSI`)
* **RF-PSI-01 (Isolamento Físico Obrigatório em Disco Secundário):** O módulo clínico deve verificar na inicialização e a cada acesso se o ponto de montagem dedicado (ex.: `/mnt/cofre_clinico`) está montado em um dispositivo distinto do disco raiz (`/`). Caso ausente, a aba clínica deve permanecer bloqueada exibindo instruções para conectar o disco.
* **RF-PSI-02 (Criptografia em Repouso - Zero-Knowledge):** Todos os registros de pacientes, evoluções e anotações clínicas devem ser armazenados exclusivamente em banco SQLCipher (AES-256) ou arquivos criptografados com Age/GPG no disco secundário, exigindo senha mestre dedicada ao abrir a aba.
* **RF-PSI-03 (Auto-Lock por Inatividade e Limpeza de Memória):** Após *N* minutos (padrão: 5 min) sem eventos de teclado, o módulo deve trancar a sessão clínica, zerar as variáveis sensíveis na RAM e retornar à tela de bloqueio.
* **RF-PSI-04 (Gestão de Prontuários e Evoluções):** Permitir cadastro de pacientes (iniciais/código identificador), histórico de sessões, registro de evoluções clínicas estruturadas em Markdown e controle de comparecimento/faltas.
* **RF-PSI-05 (Rastreador de Saúde Pessoal do Usuário):** Submódulo separado (armazenado localmente) para registro diário de horas de sono, qualidade do sono, nível de energia (1–5), humor, sintomas físicos/mentais e adesão a medicações, exibindo gráficos *sparkline* semanais.
* **RF-PSI-06 (Barreira Arquitetural de Privacidade IA):** É estritamente proibido que o serviço de indexação global (`RF-CORE-02`) ou o cliente Ollama (`RF-DOC-06`) leiam, indexem ou enviem qualquer dado proveniente do ponto de montagem `/mnt/cofre_clinico`.

### 2.5 Módulo 4: Docência e Planejamento Acadêmico (`RF-DOC`)
* **RF-DOC-01 (Hierarquia Acadêmica):** Estruturar dados na árvore: `Instituição -> Curso -> Disciplina -> Turma -> Semestre`.
* **RF-DOC-02 (Planejamento de Aulas):** Criar planos de aula vinculados a datas do calendário contendo: Tema, Objetivos de Aprendizagem, Metodologia, Recursos e Status (`Planejada`, `Ministrada`, `Reagendada`).
* **RF-DOC-03 (Diário de Conteúdos Ministrados):** Interface rápida pós-aula para registrar o conteúdo efetivamente coberto, ponto de parada, pendências para a aula seguinte e observações pedagógicas da turma.
* **RF-DOC-04 (Planilha TUI de Notas e Frequência):** Tabela interativa navegável por células para lançamento de notas de avaliações, cálculo automático de médias ponderadas configuráveis, porcentagem de faltas e destaque visual (`state.warn`) para alunos abaixo da média.
* **RF-DOC-05 (Repositório de Materiais):** Indexar caminhos de slides, listas de exercícios e provas anteriores por tags de assunto para reutilização entre semestres.
* **RF-DOC-06 (Assistente Pedagógico via Ollama Local):**
  * Conectar via HTTP à instância local do Ollama (`localhost:11434`) com seleção de modelo disponível (`/api/tags`).
  * Gerar rascunhos de planos de aula, rubricas de correção e questões de avaliação a partir de prompts estruturados.
  * Realizar busca RAG local sobre planos de aula e materiais anteriores para responder consultas sobre onde e quando um tópico foi ministrado.

### 2.6 Módulo 5: Programação e Base Técnica (`RF-DEV`)
* **RF-DEV-01 (Board Kanban no Terminal):** Quadro com colunas navegáveis (`Backlog`, `Em Foco`, `Review/Testes`, `Concluído`), movimentação de cards via teclas (`H`/`L` ou `Shift+Setas`), prioridades e vínculo com repositórios.
* **RF-DEV-02 (Snapshot de Contexto - Context Switching):** Ao pausar uma tarefa de código, permitir salvar um registro rápido de estado contendo: diretório do projeto, branch Git atual, arquivo/linha em edição e uma frase sobre o próximo passo lógico.
* **RF-DEV-03 (Consulta Offline de Manuais e Cheat Sheets):** Embutir visualizador paginado para `man` pages do sistema, páginas `tldr` locais e arquivos Markdown de *cheat sheets* técnicos (Git, Linux, SQL, Go, Python) com filtro instantâneo.
* **RF-DEV-04 (Cofre de Snippets e Conceitos):** Banco pesquisável de trechos de código reutilizáveis e resumos de conceitos de arquitetura/algoritmos com *syntax highlighting* e cópia rápida para clipboard (`xclip`/`wl-copy`/OSC 52 via SSH).
* **RF-DEV-05 (Painel de Repositórios Locais):** Escanear diretórios de projetos configurados exibindo status Git resumido (branch, arquivos *dirty*, commits à frente/atrás) e atalho para abrir o diretório em subshell ou editor (`$EDITOR`).

### 2.7 Módulo 6: Organização Diária e Suporte ao TDAH (`RF-TDAH`)
* **RF-TDAH-01 (Inbox / Captura Rápida Universal):** O atalho global `Ctrl+Space` deve abrir instantaneamente um campo de texto flutuante sobre qualquer tela do sistema para capturar ideias, tarefas ou lembretes (*Brain Dump*) em menos de 2 segundos, suportando tags inline (`#psi`, `#doc`, `#dev`, `@hoje`) e retornando o foco imediatamente à tela anterior ao pressionar `Enter`.
* **RF-TDAH-02 (Regra dos 3 Focos Diários):** A lista de execução ativa do dia deve restringir visualmente a seleção principal a no máximo **3 tarefas prioritárias**, ocultando o restante do backlog para prevenir paralisia decisória por sobrecarga de informação.
* **RF-TDAH-03 (Decomposição de Tarefas - Micro-Passos):** Permitir quebrar qualquer tarefa em sub-tarefas sequenciais pequenas, com botão opcional para solicitar ao Ollama local a sugestão automática dos primeiros passos acionáveis.
* **RF-TDAH-04 (Timer Pomodoro / Foco Visual):** Cronômetro integrado à barra superior com barra de progresso em blocos, ciclos configuráveis (ex.: 25/5 ou 50/10 min) e emissão de sinal sonoro padrão de terminal (`\a` - BEL) ao finalizar.
* **RF-TDAH-05 (Modo Túnel / Foco Extremo):** Atalho dedicado (`F11` ou `Ctrl+F`) que oculta todas as barras, menus e painéis laterais, centralizando na tela apenas o título da tarefa única em execução e o cronômetro regressivo.
* **RF-TDAH-06 (Checklists de Rotina Recorrente):** Listas de verificação diárias automatizadas (ex.: *Rotina Matinal*, *Preparação Clínica*, *Fechamento do Dia*) cujos estados são resetados automaticamente na virada do dia.
* **RF-TDAH-07 (Detector de "Tarefas Zumbis"):** Monitorar o contador de reagendamentos (`postpone_count`) de cada tarefa; ao atingir `>= 3`, destacar com badge `[!]` e oferecer fluxo assistido para dividir a tarefa em micro-passos ou arquivá-la sem penalidade.
* **RF-TDAH-08 (Ritual Guiado de Encerramento):** Assistente passo-a-passo acionável no fim do expediente para: (1) revisar tarefas concluídas no dia, (2) triar os itens acumulados na Inbox Rápida e (3) definir os 3 focos de amanhã.

---

## 3. Requisitos Não Funcionais (`RNF`)

* **RNF-01 (Compatibilidade TTY Linux e SSH):** O motor de renderização deve detectar automaticamente as capacidades do terminal (`$TERM`, `$COLORTERM`) e operar perfeitamente tanto em emuladores modernos via SSH (TrueColor 24-bit) quanto nos consoles virtuais puros do kernel Linux (`tty1`–`tty7`, limitados a 16 cores ANSI).
* **RNF-02 (Zero Dependência de Fontes Especiais):** Toda a interface deve utilizar exclusivamente caracteres ASCII padrão e símbolos Unicode da tabela *Box-Drawing* (`U+2500` a `U+257F`) e *Block Elements* (`U+2580` a `U+259F`). É estritamente proibido o uso de emojis ou ícones de *Nerd Fonts* que quebrem em TTYs.
* **RNF-03 (Operação 100% Orientada a Teclado):** Todas as funcionalidades, incluindo navegação em tabelas, redimensionamento de painéis e modais, devem ser operáveis sem mouse. O suporte a mouse via terminal (SGR) pode existir apenas como melhoria opcional não bloqueante.
* **RNF-04 (Responsividade a Redimensionamento):** A interface deve capturar o sinal `SIGWINCH` e recalcular layouts, truncamento de strings e largura de colunas em tempo real sem corromper o buffer da tela.
* **RNF-05 (Performance e Assincronicidade):** Tempo de cold-start inferior a `200ms`. Operações de rede (Ollama), E/S de disco e indexação devem rodar de forma assíncrona, mantendo a taxa de atualização da UI fluida mesmo em conexões SSH de alta latência.
* **RNF-06 (Degradação Graciosa):** A indisponibilidade do serviço Ollama, a ausência do disco secundário clínico ou a falta de utilitários externos (`pdftotext`, `tldr`) nunca devem causar crash na aplicação; o sistema deve apenas desabilitar o recurso específico e exibir indicador discreto.
* **RNF-07 (Compatibilidade com Multiplexadores):** Operação estável dentro de sessões `tmux` e `screen`, preservando timers e estado de interface após desconexões abruptas de SSH.
* **RNF-08 (Portabilidade e Backup):** Todos os dados não clínicos devem residir em diretório único configurável (`XDG_DATA_HOME`) em formatos abertos (SQLite + Markdown) compatíveis com versionamento via Git.

---

## 4. Design System & Especificação Visual (UI/UX)

### 4.1 Princípios Estéticos e Ergonomia Cognitiva
1. **Conforto Ocular (Baixo Contraste Agressivo):** Evitar branco puro (`#FFFFFF`) sobre preto puro (`#000000`). Utilizar superfícies escuras suaves com texto off-white para reduzir fadiga ocular em leitura prolongada.
2. **Assinatura Cromática por Contexto:** Cada domínio possui uma cor semântica fixa para permitir reconhecimento visual periférico instantâneo sem leitura de rótulos.
3. **Respiro Visual (Whitespace):** Todo card deve possuir margem interna horizontal mínima de `1` célula (`padding: 0 1`) e calha (`gutter`) de `1` célula entre painéis adjacentes.
4. **Largura Editorial (Modo Zen):** Textos longos (evoluções clínicas, planos de aula, documentação técnica) devem ser centralizados com largura máxima de **78 caracteres**.
5. **Divulgação Progressiva:** Exibir apenas informações essenciais na visualização principal; metadados secundários e atalhos completos aparecem sob demanda.

### 4.2 Paleta de Cores (Mapeamento TrueColor -> ANSI 16)

#### A. Superfícies e Tipografia Base
| Token | Aplicação | Hex (SSH TrueColor) | ANSI 16 (TTY 1–7) | Atributo ANSI |
| :--- | :--- | :--- | :--- | :--- |
| `bg.base` | Fundo principal da tela | `#181825` | `0` (Black) | Normal |
| `bg.surface` | Fundo de modais e linha selecionada | `#242436` | `8` (Bright Black) | Normal |
| `border.muted` | Bordas de painéis inativos e divisores | `#45475A` | `8` (Bright Black) | Dim (`\e[2m`) |
| `border.focus` | Borda do painel em foco ativo | `#B4BEFE` | `12` (Bright Blue) | Bold (`\e[1m`) |
| `text.primary` | Títulos e texto principal de leitura | `#CDD6F4` | `15` (Bright White) | Normal / Bold |
| `text.secondary` | Subtítulos, datas e rótulos | `#A6ADC8` | `7` (White) | Normal |
| `text.muted` | Placeholders, itens concluídos, dicas | `#6C7086` | `8` (Bright Black) | Dim / Italic |

#### B. Codificação Semântica por Domínio
| Token | Domínio | Hex (SSH TrueColor) | ANSI 16 (TTY 1–7) | Badge |
| :--- | :--- | :--- | :--- | :--- |
| `ctx.psi` | Saúde & Psicologia | `#A6E3A1` (Verde Sálvia) | `10` (Bright Green) | `[PSI]` |
| `ctx.doc` | Docência & Aulas | `#89B4FA` (Azul Sereno) | `12` (Bright Blue) | `[DOC]` |
| `ctx.dev` | Programação & Código | `#FAB387` (Âmbar Suave) | `11` (Bright Yellow) | `[DEV]` |
| `ctx.tdah` | Organização & TDAH | `#CBA6F7` (Lavanda) | `13` (Bright Magenta) | `[FOCO]` |
| `ctx.files` | Arquivos & Sistema | `#94E2D5` (Teal Suave) | `14` (Bright Cyan) | `[ARQ]` |

#### C. Estados do Sistema
| Token | Estado | Hex (SSH TrueColor) | ANSI 16 (TTY 1–7) | Símbolo |
| :--- | :--- | :--- | :--- | :--- |
| `state.ok` | Sucesso / Concluído / Online | `#A6E3A1` | `2` (Green) | `✓` / `●` |
| `state.warn` | Sobrecarga / Tarefa Zumbi / Alerta | `#F9E2AF` | `3` (Yellow) | `!` / `▲` |
| `state.err` | Erro / Cofre Bloqueado / Conflito | `#F38BA8` | `1` (Red) | `✕` / `■` |
| `state.ai` | Processamento / Resposta Ollama | `#F5C2E7` | `13` (Bright Magenta) | `✦` / `*` |

### 4.3 Especificação de Componentes Visuais (ASCII / Box-Drawing)

1. **Contêineres (Cards):**
   * *Inativo:* Borda arredondada (`╭─╮`, `╰─╯`) em `border.muted` com título embutido: `╭─ [ TÍTULO ] ───╮`.
   * *Ativo (Foco):* Borda dupla (`╔═╗`, `╚═╝`) em `border.focus` com título em negrito: `╔═ [ TÍTULO ] ═══╗`.
2. **Indicadores de Lista e Checkboxes:**
   * Item selecionado: Fundo `bg.surface` + prefixo `▸ ` + `Bold`.
   * Estados de tarefa: `[ ]` Pendente | `[▸]` Em Foco | `[✓]` Concluída | `[!]` Tarefa Zumbi | `[🔒]` Bloqueado.
3. **Micro-visualizações (Barras e Sparklines):**
   * *Barra de Progresso (Pomodoro / Disco):* Caracteres `█` (preenchido) e `░` (vazio). Ex.: `████████████░░░░░░░░ 60%`.
   * *Sparklines (Sono / Humor / Energia):* Caracteres `▁▂▃▄▅▆▇█`. Ex.: `Sono (7d): ▆▇▅▆▇█▆`.
   * *Spinner de Loading (Ollama / E/S):* Sequência Braille `⠋ ⠙ ⠹ ⠸ ⠼ ⠴ ⠦ ⠧ ⠇ ⠏`.
4. **Modais Flutuantes (`Ctrl+K` e `Ctrl+Space`):**
   * Renderizados centralizados sobre a tela atual, aplicando atributo `Dim` em todo o fundo e usando borda dupla (`╔═╗╚═╝`).
5. **Barras Fixas (Header e Footer):**
   * *Header (Linha 1):* `WORKSPACE // [MÓDULO ATIVO]   │ Cofre PSI: 🔒 │ Ollama: ● │ HH:MM`
   * *Footer (Última Linha - Estilo `which-key`):* Exibe dinamicamente apenas os 4 a 5 atalhos principais do painel ativo.

### 4.4 Arquivo de Configuração Externa (`theme.toml`)
O sistema deve carregar suas definições visuais a partir de `~/.config/tui-workspace/theme.toml` (gerando o padrão abaixo caso inexistente):

```toml
[meta]
name = "Calm Focus"
fallback_16_colors = true
max_reading_width = 78

[palette.truecolor]
bg_base = "#181825"
bg_surface = "#242436"
border_muted = "#45475A"
border_focus = "#B4BEFE"
text_primary = "#CDD6F4"
text_secondary = "#A6ADC8"
text_muted = "#6C7086"
ctx_psi = "#A6E3A1"
ctx_doc = "#89B4FA"
ctx_dev = "#FAB387"
ctx_tdah = "#CBA6F7"
ctx_files = "#94E2D5"
state_ok = "#A6E3A1"
state_warn = "#F9E2AF"
state_err = "#F38BA8"
state_ai = "#F5C2E7"

[palette.ansi16]
border_muted = "8"
border_focus = "12"
text_primary = "15"
text_secondary = "7"
ctx_psi = "10"
ctx_doc = "12"
ctx_dev = "11"
ctx_tdah = "13"
ctx_files = "14"

[borders]
inactive = "rounded"
active = "double"
modal = "double"
```

---

## 5. Arquitetura de Diretórios e Contratos de Interface (APIs Internas)

Para permitir que uma equipe de agentes de IA (orquestrador + subagentes) trabalhe em paralelo sem conflitos de merge nem acoplamento indevido, o projeto segue o padrão **Clean Architecture Modular + Event-Driven (TEA)**.

### 5.1 Estrutura de Diretórios (Monorepo Modular)

```text
tui-workspace/
├── cmd/
│   └── workspace/
│       └── main.go                  # Ponto de entrada: injeta dependências e inicia o programa
├── internal/
│   ├── core/                        # [AGENTE CORE] Loop principal, roteador, EventBus e estado global
│   │   ├── app.go                   # Model raiz do Bubble Tea (gerencia abas e modais globais)
│   │   ├── bus.go                   # Barramento de eventos Pub/Sub assíncrono
│   │   ├── registry.go              # Registro dinâmico dos 6 módulos
│   │   └── keymap.go                # Atalhos globais (Alt+1..6, Ctrl+K, Ctrl+Space)
│   │
│   ├── contracts/                   # [CONTRATO COMPARTILHADO] Interfaces puras (Nenhuma dependência externa)
│   │   ├── module.go                # Interface que todo módulo (PSI, DOC, DEV, etc.) deve implementar
│   │   ├── events.go                # Definição tipada de todos os eventos do EventBus
│   │   ├── storage.go               # Interfaces de repositório de dados e Cofre Clínico
│   │   ├── ai.go                    # Interface do cliente Ollama local
│   │   └── search.go                # Interface de indexação e busca global
│   │
│   ├── ui/                          # [AGENTE UI] Design System e Widgets reutilizáveis
│   │   ├── theme.go                 # Loader do theme.toml + fallback automático TrueColor -> ANSI 16
│   │   ├── styles.go                # Estilos Lipgloss pré-compilados (ctx_psi, ctx_doc, etc.)
│   │   └── components/              # Widgets isolados
│   │       ├── card.go              # Contêiner com borda arredondada/dupla e título embutido
│   │       ├── modal.go             # Sobreposição centralizada com dim no fundo
│   │       ├── sparkline.go         # Gráficos em linha (▁▂▃▄▅▆▇█)
│   │       ├── progress.go          # Barras de progresso (█░)
│   │       ├── statusbar.go         # Header e Footer dinâmico (estilo which-key)
│   │       └── zenview.go           # Leitor centralizado com largura máx. 78 cols
│   │
│   ├── infra/                       # [AGENTE DADOS & SEGURANÇA] Persistência, Cofre e IA
│   │   ├── db/
│   │   │   ├── sqlite.go            # Conexão core.db + migrations automáticas
│   │   │   └── sqlcipher.go         # Conexão isolada clinica.db (exige mount + senha)
│   │   ├── vault/
│   │   │   └── guard.go             # Verifica mountpoint /mnt/cofre_clinico e timer de auto-lock
│   │   └── ollama/
│   │       └── client.go            # Cliente HTTP assíncrono para localhost:11434
│   │
│   └── modules/                     # [AGENTES DE DOMÍNIO] Cada pasta é 100% independente
│       ├── dashboard/               # Home (Grade 2x2: Agenda, Foco, Inbox, Sistema)
│       ├── calendar/                # Módulo 1: Calendário ASCII, Time-blocking e .ics
│       ├── files/                   # Módulo 2: Dual-Pane, Preview e Mounts (lsblk)
│       ├── health_psi/              # Módulo 3: Cofre Clínico (PSI) + Saúde Pessoal
│       ├── teaching/                # Módulo 4: Hierarquia, Planos, Notas e RAG Ollama
│       ├── coding/                  # Módulo 5: Kanban, Context Snapshot, Man/TLDR e Git
│       └── tdah/                    # Módulo 6: Captura Rápida, 3 Focos, Pomodoro e Modo Túnel
│
├── configs/
│   └── theme.default.toml           # Tema "Calm Focus" embutido via //go:embed
├── go.mod
└── README.md
```

**Regra de Isolamento Estrito:** Nenhum pacote dentro de `internal/modules/*` pode importar outro pacote de `internal/modules/*`. Toda comunicação inter-modular ocorre exclusivamente via `internal/contracts` e pelo `EventBus`.

### 5.2 Contratos de Interface (`internal/contracts/`)

#### A. Contrato de Módulo (`contracts/module.go`)
```go
package contracts

import tea "github.com/charmbracelet/bubbletea"

type ModuleID string

const (
	ModDashboard ModuleID = "dashboard"
	ModCalendar  ModuleID = "calendar"
	ModFiles     ModuleID = "files"
	ModHealthPsi ModuleID = "health_psi"
	ModTeaching  ModuleID = "teaching"
	ModCoding    ModuleID = "coding"
	ModTDAH      ModuleID = "tdah"
)

// KeyHint representa um atalho exibido no rodapé dinâmico (which-key)
type KeyHint struct {
	Key  string
	Desc string
}

// WorkspaceModule é a interface obrigatória para todos os módulos da TUI
type WorkspaceModule interface {
	ID() ModuleID
	Title() string
	ContextColorToken() string // Ex: "ctx_psi", "ctx_doc", "ctx_dev"

	// Ciclo de vida TEA (The Elm Architecture)
	Init() tea.Cmd
	Update(msg tea.Msg) (WorkspaceModule, tea.Cmd)
	View(width, height int) string

	// Hooks de navegação e ergonomia
	OnFocus() tea.Cmd           // Chamado quando o usuário entra na aba
	OnBlur() tea.Cmd            // Chamado quando o usuário sai da aba
	ContextualHints() []KeyHint // Retorna os 4-5 atalhos principais do estado atual
}
```

#### B. Contrato do Barramento de Eventos (`contracts/events.go`)
```go
package contracts

import "time"

type EventTopic string

const (
	EvtQuickCaptureCreated EventTopic = "tdah.capture.created" // Nova ideia na Inbox
	EvtTaskScheduled       EventTopic = "task.scheduled"       // Tarefa ganhou data/hora -> vai pro Calendário
	EvtLessonCompleted     EventTopic = "doc.lesson.completed" // Aula concluída -> abre Diário de Classe
	EvtHealthEnergyLogged  EventTopic = "psi.health.energy"    // Energia/sono baixo -> ajusta carga TDAH
	EvtVaultLocked         EventTopic = "psi.vault.locked"     // Cofre clínico trancado -> limpa UI
	EvtEntityLinked        EventTopic = "core.entity.linked"   // Novo vínculo no grafo cruzado
)

type DomainEvent struct {
	Topic     EventTopic
	Source    ModuleID
	Timestamp time.Time
	Payload   any // Struct específica do evento
}

type EventHandler func(event DomainEvent)

type EventBus interface {
	Publish(event DomainEvent)
	Subscribe(topic EventTopic, handler EventHandler)
}
```

#### C. Contrato de Inteligência Artificial Local (`contracts/ai.go`)
```go
package contracts

import "context"

type AIRequest struct {
	CallerModule ModuleID // Bloqueia chamadas se CallerModule == ModHealthPsi (RF-PSI-06)
	Model        string   // Ex: "llama3", "mistral", "nomic-embed-text"
	SystemPrompt string
	UserPrompt   string
}

type AIService interface {
	IsAvailable(ctx context.Context) bool
	ListModels(ctx context.Context) ([]string, error)
	Generate(ctx context.Context, req AIRequest) (string, error)
	Embed(ctx context.Context, caller ModuleID, text string) ([]float32, error)
}
```

#### D. Contrato de Busca Global e Grafo de Vínculos (`contracts/search.go`)
```go
package contracts

type SearchItem struct {
	ID         string
	Module     ModuleID
	EntityType string // "task", "lesson", "note", "snippet", "file"
	Title      string
	Snippet    string
	Tags       []string
}

type SearchRegistry interface {
	// Indexa ou atualiza um item na busca global (ignora automaticamente ModHealthPsi clínico)
	Upsert(item SearchItem) error
	Delete(id string) error
	Query(text string, limit int) ([]SearchItem, error)
}

type LinkGraph interface {
	Link(sourceType, sourceID, targetType, targetID string) error
	GetLinks(entityType, entityID string) ([]SearchItem, error)
}
```

#### E. Contrato de Segurança do Cofre Clínico (`contracts/storage.go`)
```go
package contracts

type VaultStatus int

const (
	VaultDiskMissing VaultStatus = iota // Disco externo não está montado
	VaultLocked                         // Disco montado, mas aguardando senha mestre
	VaultUnlocked                       // Aberto e pronto para leitura/escrita clínica
)

type ClinicalVault interface {
	Status() VaultStatus
	MountPoint() string
	Unlock(passphrase string) error
	Lock()          // Zera chaves na memória e fecha conexão SQLCipher
	TouchActivity() // Reseta o cronômetro de auto-lock por inatividade
}
```

### 5.3 Plano de Execução Paralela para Agentes de IA
1. **Onda 1 (Fundação - 2 Agentes em paralelo):**
   * *Agente Core:* Implementa `internal/contracts/*` e `internal/core/*` (`EventBus`, `AppRouter`, `Keymap`).
   * *Agente UI:* Implementa `internal/ui/*` (Loader do `theme.toml` + Widgets `Card`, `Modal`, `Sparkline`, `Progress`, `StatusBar`, `ZenView`).
2. **Onda 2 (Infraestrutura + 7 Módulos - 8 Agentes em paralelo):**
   * *Agente Infra:* Implementa `sqlite.go`, `sqlcipher.go`, `vault/guard.go` e `ollama/client.go`.
   * *Agentes de Domínio (Dashboard, Calendar, Files, HealthPsi, Teaching, Coding, TDAH):* Desenvolvem cada diretório dentro de `internal/modules/*` consumindo apenas `internal/contracts` e `internal/ui/components`.
3. **Onda 3 (Integração e QA):**
   * *Agente Integrador:* Conecta todas as dependências em `cmd/workspace/main.go` e valida os critérios de aceitação da Seção 7.

---

## 6. Modelo de Dados Conceitual (Esquema SQLite)

### 6.1 Banco Principal (`core.db`)
* `tasks`: `id`, `title`, `description`, `context` (`PSI|DOC|DEV|TDAH|PESSOAL`), `status` (`INBOX|FOCUS|TODO|DOING|DONE|ZOMBIE`), `priority`, `due_date`, `postpone_count`, `parent_task_id`, `created_at`.
* `calendar_events`: `id`, `title`, `context`, `start_time`, `end_time`, `is_transition_buffer`, `linked_task_id`, `ics_uid`.
* `academic_hierarchy`: `id`, `parent_id`, `level` (`INST|COURSE|SUBJECT|CLASS`), `name`, `semester`.
* `lesson_plans`: `id`, `class_id`, `date`, `topic`, `objectives`, `methodology`, `delivered_notes`, `status`.
* `student_grades`: `id`, `class_id`, `student_identifier`, `evaluation_name`, `score`, `weight`, `absences`.
* `dev_cards`: `id`, `repo_path`, `title`, `column` (`BACKLOG|FOCUS|REVIEW|DONE`), `context_snapshot_json`.
* `health_personal_logs`: `id`, `date`, `sleep_hours`, `sleep_quality`, `energy_level`, `mood_score`, `medication_taken`, `notes`.
* `entity_links`: `id`, `source_type`, `source_id`, `target_type`, `target_id`, `created_at`.
* `file_bookmarks`: `id`, `path`, `alias`, `tags`.

### 6.2 Banco Clínico Isolado (`/mnt/cofre_clinico/clinica.db` - SQLCipher)
* `patients`: `id`, `code_alias`, `status`, `created_at`.
* `clinical_sessions`: `id`, `patient_id`, `session_date`, `attendance`, `encrypted_evolution_md`.

---

## 7. Critérios de Aceitação para Validação (QA)

1. **Teste de TTY Puro:** Executar o binário em `/dev/tty2` (sem servidor X/Wayland) e verificar legibilidade completa, ausência de caracteres `□` quebrados e funcionamento integral das cores ANSI 16.
2. **Teste de Isolamento Clínico:** Desmontar `/mnt/cofre_clinico` e tentar acessar o módulo `PSI` e realizar buscas globais (`Ctrl+K`); o sistema deve bloquear o acesso clínico sem travar e não vazar nenhum dado de paciente.
3. **Teste de Fluxo TDAH:** Estando dentro de uma planilha de notas (`DOC`), pressionar `Ctrl+Space`, digitar uma tarefa com `#dev @hoje`, pressionar `Enter` e verificar se o foco retornou exatamente à célula anterior da planilha enquanto a tarefa foi roteada para a Inbox/Calendário.
4. **Teste de Degradação Ollama:** Parar o serviço `ollama` (`systemctl stop ollama`) e utilizar os módulos `DOC` e `TDAH`; a interface deve permanecer responsiva e exibir status offline discreto.

---

*This is for informational purposes only. For medical advice or diagnosis, consult a professional. AI responses may include mistakes.*
