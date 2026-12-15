// Package ui implementa o Design System, o carregador de temas e os estilos
// Lipgloss pré-compilados do tui-workspace (Seção 4 da especificação, RNF-01,
// RNF-02, RNF-05, RNF-06 e RNF-08).
//
// Dependências permitidas: biblioteca padrão Go, configs (exclusivamente para
// configs.DefaultThemeTOML), BurntSushi/toml, charmbracelet/lipgloss e
// muesli/termenv. Este pacote NÃO importa módulos de domínio nem pacotes de
// infraestrutura, mantendo a camada visual desacoplada.
//
// # Detecção TrueColor vs ANSI16 (RNF-01 e RNF-06)
//
// A função DetectANSI16 inspeciona as variáveis de ambiente TERM e COLORTERM
// para determinar se o terminal suporta TrueColor (24 bits) ou deve degradar
// para a paleta ANSI de 16 cores utilizada em consoles virtuais puros do Linux
// (tty1–tty7):
//   - TERM igual a "linux", "dumb" ou vazio força modo ANSI16, mesmo que
//     COLORTERM esteja definido (cobre o cenário TERM=linux em TTYs reais).
//   - Qualquer outro TERM exige COLORTERM igual a "truecolor" ou "24bit"
//     (sem distinção de maiúsculas/minúsculas); caso contrário, ativa ANSI16.
//
// Quando ThemeMeta.Fallback16Colors está habilitado no theme.toml e DetectANSI16
// retorna true, finalizeTheme define Theme.IsANSI16 = true e seleciona
// Theme.ANSI16 como Theme.ActivePalette. Em seguida, Theme.ConfigureLipgloss
// configura o perfil global do lipgloss para termenv.ANSI ou termenv.TrueColor.
// Se Fallback16Colors for false, o tema força TrueColor mesmo sob TERM=linux.
//
// # Fallback de tema via configs.DefaultThemeTOML (RNF-05, RNF-06 e RNF-08)
//
// LoadTheme resolve o diretório de configuração na seguinte ordem: argumento
// explícito configDir, $XDG_CONFIG_HOME/tui-workspace ou ~/.config/tui-workspace.
// Se o arquivo theme.toml ainda não existir, o diretório é criado e o conteúdo
// embutido de configs.DefaultThemeTOML (tema padrão "Calm Focus", Seção 4.4) é
// gravado automaticamente em disco, garantindo cold-start sem configuração manual.
//
// Caso o usuário forneça um theme.toml parcial, LoadTheme parte dos valores
// decodificados de configs.DefaultThemeTOML, preenche metadados e bordas vazios
// e aplica mergePalette em [palette.truecolor] e [palette.ansi16], evitando
// tokens sem cor. Adicionalmente, NewStyles(nil) utiliza defaultThemeInMemory,
// que carrega configs.DefaultThemeTOML apenas em memória (sem E/S em disco) e
// mantém um fallback codificado em Go caso a decodificação TOML falhe.
//
// # Tokens semânticos e estilos pré-compilados (Seção 4.2, RF-CAL-02 e RNF-05)
//
// Os módulos e widgets nunca usam códigos Hex literais: toda cor deriva dos
// tokens semânticos de Palette compilados uma única vez por NewStyles em Styles:
//   - Superfícies, bordas e tipografia: bg_base, bg_surface, border_muted,
//     border_focus, text_primary, text_secondary e text_muted.
//   - Contextos de domínio (RF-CAL-02): ctx_psi (Saúde/Psicologia -> [PSI]),
//     ctx_doc (Docência -> [DOC]), ctx_dev (Programação -> [DEV]),
//     ctx_tdah (Organização/TDAH -> [FOCO]) e ctx_files (Arquivos -> [ARQ]).
//     Styles.ContextStyle resolve o estilo Lipgloss e Styles.ContextBadge gera
//     o selo ASCII correspondente para que a informação não dependa só de cor.
//   - Estados do sistema: state_ok (sucesso/online), state_warn (alerta de
//     sobrecarga ou tarefa zumbi, RF-CAL-04, RF-DOC-04, RF-TDAH-07), state_err
//     (erro/cofre bloqueado) e state_ai (processamento/resposta do Ollama).
//
// # Conformidade visual com RNF-02 e ValidateRNF02
//
// Para impedir caracteres quebrados ("□") em TTYs Linux e sessões SSH sem
// Nerd Fonts, toda saída renderizada na TUI deve respeitar o RNF-02.
// StripANSI remove apenas escapes ANSI bem-formados e devidamente terminados
// (CSI, OSC, DCS/SOS/PM/APC e sequências ESC padrão), preservando escapes
// truncados/malformados para que ValidateRNF02 os rejeite com posição exata e
// garantindo medição fiel de largura visual; em seguida, ValidateRNF02 valida
// byte a byte/rune a rune que o texto visível contém estritamente ASCII
// imprimível (0x20..0x7E), '\n', '\t', Box-Drawing (U+2500..U+257F) e Block
// Elements (U+2580..U+259F), retornando erro detalhado para qualquer violação.
//
// # Escrita sincronizada em TTY e streams (RNF-05, RNF-07)
//
// SyncTTYOutput envolve *os.File preservando Fd() (interface term.File do
// Bubble Tea para detecção de TTY e SIGWINCH) e serializa Write/WriteString com
// mutex; SyncWriter oferece proteção análoga para qualquer io.Writer genérico.
package ui
