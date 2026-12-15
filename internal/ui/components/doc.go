// Package components implementa os widgets visuais reutilizáveis e sem estado do
// Design System do tui-workspace (Seção 4 da especificação, RNF-01, RNF-02, RNF-04
// e RNF-06).
//
// Dependências permitidas: internal/ui (Theme, Styles, StripANSI, ValidateRNF02),
// internal/contracts (KeyHint, VaultStatus), biblioteca padrão Go, charmbracelet/lipgloss
// e charmbracelet/x/ansi. Este pacote NÃO importa internal/modules/* nem
// internal/infra/*, preservando o isolamento modular.
//
// # Compatibilidade TTY, TrueColor vs ANSI16 e RNF-02
//
// Todos os widgets recebem *ui.Styles (ou acionam ensureStyles(nil) como fallback
// seguro via ui.NewStyles(nil) e configs.DefaultThemeTOML) e utilizam apenas os
// tokens semânticos de ui.Palette (ctx_psi, ctx_doc, ctx_dev, ctx_tdah, ctx_files
// e state_ok, state_warn, state_err, state_ai). Com isso, herdam automaticamente a
// detecção TrueColor vs ANSI16 (TERM=linux) feita em internal/ui (RNF-01, RNF-06).
//
// Toda string renderizada obedece estritamente ao RNF-02 (validada por
// ui.ValidateRNF02): apenas ASCII imprimível, Box-Drawing (U+2500..U+257F) e
// Block Elements (U+2580..U+259F). Emojis, Nerd Fonts e spinners Braille são
// substituídos por alternativas portáveis (ex.: bordas ╭─╮ / ╔═╗, blocos █░ e
// ▁▂▃▄▅▆▇█, spinner ASCII | / - \).
//
// # Responsividade e ergonomia cognitiva (RNF-04 e Seção 4.1)
//
// Cada componente aceita dimensões explícitas (width, height) e garante saída
// retangular com largura visual exata por linha, usando truncamento e quebra de
// linha seguros quanto a escapes ANSI (Truncate, ansi.Wrap, ansi.Cut), permitindo
// recálculo imediato em eventos SIGWINCH (tea.WindowSizeMsg).
//
// # Catálogo de widgets
//
//   - RenderCard (card.go): contêiner com borda arredondada (inativo) ou dupla
//     (focado), acento opcional por token semântico, título embutido e padding 0 1.
//   - OverlayModal (modal.go): caixa modal flutuante com borda dupla centralizada
//     sobre fundo esmaecido (Ctrl+K em RF-CORE-02 e Ctrl+Space em RF-TDAH-01).
//   - RenderProgress (progress.go): barra de progresso em blocos █░ (Pomodoro
//     em RF-TDAH-04 e uso de disco/fila em RF-ARQ-03 e RF-ARQ-05).
//   - RenderSparkline (sparkline.go): micro-gráfico em blocos ▁▂▃▄▅▆▇█ para
//     séries de saúde pessoal como sono, humor e energia (RF-PSI-05).
//   - RenderHeader e RenderFooter (statusbar.go): barra superior fixa (módulo ativo
//     RF-CORE-01, Pomodoro RF-TDAH-04, Cofre Clínico RF-PSI-01/RF-PSI-03, Ollama
//     RNF-06 e relógio) e rodapé dinâmico estilo which-key (RNF-03).
//   - RenderZen (zenview.go): leitor centralizado limitado a 78 colunas editoriais
//     com rolagem vertical (Seção 4.1, RF-PSI-04, RF-DOC-02 e RF-DEV-03).
//   - SpinnerFrame e Truncate (helpers.go): utilitários RNF-02 e RNF-04 compartilhados.
package components
