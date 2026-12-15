// Package coding implementa o módulo de Programação e Base Técnica (Alt+6)
// do TUI Workspace.
//
// # Responsabilidades e Requisitos Atendidos
//
//   - Board Kanban no terminal (RF-DEV-01): organiza tarefas técnicas em quatro
//     colunas navegáveis (BACKLOG, EM FOCO, REVIEW / TESTES e CONCLUIDO) com
//     movimentação via H/L ou Shift+Setas, criação (n), remoção confirmada (D),
//     prioridades e janela deslizante responsiva em terminais estreitos (80x24,
//     RNF-04).
//   - Snapshot de Contexto / Context Switching (RF-DEV-02): captura e exibe no
//     painel inferior o último estado de trabalho do cartão selecionado (diretório
//     do projeto, branch Git detectada assincronamente, arquivo/linha em edição e
//     próximo passo lógico em ContextSnapshotJSON), permitindo reabrir o contexto
//     no $EDITOR externo com a tecla o via tea.ExecProcess.
//   - Consulta offline de manuais e cheat sheets (RF-DEV-03): oferece filtro
//     rápido no próprio Board (/) e aba dedicada ([2]Manuais/TLDR) reunindo
//     cinco cheat sheets embutidos (Git, Linux/Bash, SQL/SQLite, Go e Python) e
//     consulta assíncrona aos utilitários locais tldr e man com limpeza de
//     sequências groff/ANSI e degradação graciosa quando ausentes (RNF-06).
//   - Realce de sintaxe e Cofre de Snippets (RF-DEV-04): renderiza manuais e
//     trechos de código na coluna editorial ZenView (78 colunas, components.RenderZen)
//     com realce de sintaxe léxico próprio equivalente ao Chroma (highlightCode),
//     mapeando palavras-chave, strings, comentários, números e flags para tokens
//     do tema Lipgloss (compatível com TrueColor e ANSI 16, RNF-01/RNF-02). Permite
//     criar snippets (a), filtrar por tags/linguagem e copiar com y via wl-copy,
//     xclip ou fallback OSC 52 para sessões SSH remotas.
//   - Painel de Repositórios Git Locais (RF-DEV-05): escaneia diretórios raiz
//     configurados até 2 níveis de profundidade, executa git status --porcelain=v1
//     --branch com timeout, extrai branch, upstream, ahead/behind/gone e contagens
//     staged/modified/untracked, além de criar cards Kanban pré-preenchidos (n) ou
//     abrir o repositório no $EDITOR (o).
//
// # Isolamento Estrito e Execução Assíncrona de Comandos
//
// Este pacote não importa outros módulos de internal/modules/*, interagindo
// apenas com internal/contracts, internal/ui, internal/ui/components, Bubble Tea,
// Lipgloss e biblioteca padrão. Toda persistência (CodingStore), indexação no
// SearchRegistry, consulta ao LinkGraph, invocação de subprocessos (git, man,
// tldr, wl-copy, xclip, $EDITOR) e escaneamento de disco é encapsulada em
// comandos tea.Cmd assíncronos em commands.go (RNF-05). Capturas rápidas
// (EvtQuickCaptureCreated no contexto DEV) e pedidos de navegação
// (EvtNavigateModule) chegam pelo EventBus com fila protegida por mutex e são
// drenados de forma segura no loop TEA.
//
// # Operação por Teclado e Conformidade Visual
//
// Todos os fluxos são operáveis 100% pelo teclado (RNF-03), preservam estado
// entre trocas de aba (RF-CORE-01), ajustam layouts em SIGWINCH (RNF-04) e
// sanitizam textos dinâmicos e saídas externas via sanitizeRNF02 para obedecer
// estritamente a RNF-01 e RNF-02 (ASCII + Box-Drawing + Block Elements).
package coding
