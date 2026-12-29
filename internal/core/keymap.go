package core

import tea "github.com/charmbracelet/bubbletea"

// GlobalAction representa uma ação global de nível superior tratada pelo
// roteador App antes de encaminhar teclas ao módulo ativo (RF-CORE-01, RNF-03).
type GlobalAction int

const (
	// ActionNone indica que a tecla não corresponde a nenhum atalho global e deve ir para o módulo ativo.
	ActionNone GlobalAction = iota
	// ActionQuit solicita o encerramento da aplicação (Ctrl+C ou Ctrl+Q).
	ActionQuit
	// ActionSwitchTab solicita troca direta para um índice específico de aba (Alt+1..7 ou Esc+1..7, RF-CORE-01).
	ActionSwitchTab
	// ActionPrevTab navega para a aba anterior com wrap-around (F9, RNF-01).
	ActionPrevTab
	// ActionNextTab navega para a próxima aba com wrap-around (F10, RNF-01).
	ActionNextTab
	// ActionLastTab retorna à última aba visitada (Alt+0 ou F12, RF-CORE-01, RNF-01).
	ActionLastTab
	// ActionQuickCapture abre o modal flutuante de Captura Rápida TDAH (Ctrl+Space, RF-TDAH-01).
	ActionQuickCapture
	// ActionPalette abre a Paleta de Comandos e Busca Global (Ctrl+K, RF-CORE-02).
	ActionPalette
	// ActionToggleTunnel alterna o Modo Túnel livre de distrações (F11 ou Ctrl+F, RF-TDAH-05).
	ActionToggleTunnel
	// ActionHelp abre o modal de Ajuda Global com lista de atalhos (?).
	ActionHelp
)

// Constantes com as representações textuais dos atalhos globais reconhecidas
// pelo Bubble Tea nos diferentes emuladores de terminal, SSH e TTYs Linux
// (RNF-01, RNF-03, RNF-07).
const (
	// KeyQuitCtrlC representa Ctrl+C para encerramento padrão.
	KeyQuitCtrlC = "ctrl+c"
	// KeyQuitCtrlQ representa Ctrl+Q como alternativa ergonômica para sair.
	KeyQuitCtrlQ = "ctrl+q"
	// KeyPrevTab representa F9 para voltar uma aba em TTYs onde Alt+número seja interceptado.
	KeyPrevTab = "f9"
	// KeyNextTab representa F10 para avançar uma aba em TTYs onde Alt+número seja interceptado.
	KeyNextTab = "f10"
	// KeyLastTabAlt0 representa Alt+0 (ou Esc+0) para retornar à última aba visitada (RF-CORE-01).
	KeyLastTabAlt0 = "alt+0"
	// KeyLastTabF12 representa F12 como fallback em TTYs para retornar à última aba visitada (RF-CORE-01, RNF-01).
	KeyLastTabF12 = "f12"
	// KeyQuickCaptureAt representa "ctrl+@", sequência ASCII NUL emitida por Ctrl+Space na maioria dos terminais/TTYs.
	KeyQuickCaptureAt = "ctrl+@"
	// KeyQuickCaptureSpace representa "ctrl+space" emitido por terminais modernos com protocolo estendido.
	KeyQuickCaptureSpace = "ctrl+space"
	// KeyQuickCaptureBlank representa a variação "ctrl+ " enviada por alguns multiplexadores/emuladores.
	KeyQuickCaptureBlank = "ctrl+ "
	// KeyPalette representa Ctrl+K para acionar a Paleta de Comandos e Busca Global (RF-CORE-02).
	KeyPalette = "ctrl+k"
	// KeyTunnelF11 representa F11 para alternar o Modo Túnel (RF-TDAH-05).
	KeyTunnelF11 = "f11"
	// KeyTunnelCtrlF representa Ctrl+F como fallback do Modo Túnel quando F11 for capturado pelo terminal/WM.
	KeyTunnelCtrlF = "ctrl+f"
	// KeyHelp representa '?' para abrir a ajuda global quando o módulo não estiver capturando texto.
	KeyHelp = "?"
)

// ParseAltTabIndex extrai o índice base-0 do módulo (0..6) a partir de
// Alt+1..Alt+7 (RF-CORE-01). Também cobre terminais e conexões SSH que enviam
// a sequência Esc seguida de dígito ('1'..'7'), pois o parser de entrada do
// Bubble Tea decodifica ESC+dígito como tecla modificada alt+1..alt+7.
func ParseAltTabIndex(msg tea.KeyMsg) (int, bool) {
	if msg.Alt && msg.Type == tea.KeyRunes && len(msg.Runes) == 1 {
		r := msg.Runes[0]
		if r >= '1' && r <= '7' {
			return int(r - '1'), true
		}
	}
	s := msg.String()
	if len(s) == 5 && s[:4] == "alt+" && s[4] >= '1' && s[4] <= '7' {
		return int(s[4] - '1'), true
	}
	return 0, false
}

// IsQuickCaptureKey informa se msg aciona a Captura Rápida TDAH (Ctrl+Space,
// RF-TDAH-01). Aceita ctrl+@ (NUL padrão de TTY/SSH), ctrl+space e ctrl+ para
// garantir funcionamento uniforme entre TTY puro, tmux e SSH (RNF-01, RNF-07).
func IsQuickCaptureKey(msg tea.KeyMsg) bool {
	if msg.Type == tea.KeyCtrlAt {
		return true
	}
	switch msg.String() {
	case KeyQuickCaptureAt, KeyQuickCaptureSpace, KeyQuickCaptureBlank:
		return true
	default:
		return false
	}
}

// IsPaletteKey informa se msg aciona a Paleta de Comandos e Busca Global
// (Ctrl+K, RF-CORE-02).
func IsPaletteKey(msg tea.KeyMsg) bool {
	return msg.Type == tea.KeyCtrlK || msg.String() == KeyPalette
}

// IsTunnelPrimaryKey informa se msg corresponde ao atalho principal F11 para
// alternar o Modo Túnel, permanecendo global mesmo durante digitação textual
// (RF-TDAH-05, RNF-03).
func IsTunnelPrimaryKey(msg tea.KeyMsg) bool {
	return msg.Type == tea.KeyF11 || msg.String() == KeyTunnelF11
}

// IsTunnelCtrlFKey informa se msg corresponde ao atalho alternativo Ctrl+F do
// Modo Túnel, que deve respeitar InputCaptureChecker em campos de texto
// (RF-TDAH-05, RNF-03).
func IsTunnelCtrlFKey(msg tea.KeyMsg) bool {
	return msg.Type == tea.KeyCtrlF || msg.String() == KeyTunnelCtrlF
}

// IsTunnelKey informa se msg alterna o Modo Túnel livre de distrações
// (F11 ou Ctrl+F, RF-TDAH-05). Ctrl+F atua como alternativa em emuladores
// gráficos que reservam F11 para tela cheia.
func IsTunnelKey(msg tea.KeyMsg) bool {
	return IsTunnelPrimaryKey(msg) || IsTunnelCtrlFKey(msg)
}

// IsPrevTabKey informa se msg solicita retorno à aba anterior (F9, RNF-01, RNF-03).
func IsPrevTabKey(msg tea.KeyMsg) bool {
	return msg.Type == tea.KeyF9 || msg.String() == KeyPrevTab
}

// IsNextTabKey informa se msg solicita avanço para a próxima aba (F10, RNF-01, RNF-03).
func IsNextTabKey(msg tea.KeyMsg) bool {
	return msg.Type == tea.KeyF10 || msg.String() == KeyNextTab
}

// IsLastTabKey informa se msg solicita retorno à última aba visitada
// (Alt+0, Esc+0 ou F12, RF-CORE-01, RNF-01, RNF-03).
func IsLastTabKey(msg tea.KeyMsg) bool {
	if msg.Type == tea.KeyF12 || msg.String() == KeyLastTabF12 {
		return true
	}
	if msg.Alt && msg.Type == tea.KeyRunes && len(msg.Runes) == 1 && msg.Runes[0] == '0' {
		return true
	}
	return msg.String() == KeyLastTabAlt0
}

// IsQuitKey informa se msg solicita encerramento da aplicação (Ctrl+C ou Ctrl+Q).
func IsQuitKey(msg tea.KeyMsg) bool {
	if msg.Type == tea.KeyCtrlC || msg.Type == tea.KeyCtrlQ {
		return true
	}
	s := msg.String()
	return s == KeyQuitCtrlC || s == KeyQuitCtrlQ
}

// IsHelpKey informa se msg corresponde à tecla '?' de abertura da ajuda global
// (RNF-03). A verificação de captura de texto ativa fica a cargo de App.
func IsHelpKey(msg tea.KeyMsg) bool {
	if !msg.Alt && msg.Type == tea.KeyRunes && len(msg.Runes) == 1 && msg.Runes[0] == '?' {
		return true
	}
	return msg.String() == KeyHelp
}

// ClassifyGlobalKey classifica um tea.KeyMsg na respectiva GlobalAction e, no
// caso de ActionSwitchTab, retorna também o índice base-0 (0..6) da aba alvo;
// para as demais ações retorna índice -1.
func ClassifyGlobalKey(msg tea.KeyMsg) (GlobalAction, int) {
	if IsQuitKey(msg) {
		return ActionQuit, -1
	}
	if idx, ok := ParseAltTabIndex(msg); ok {
		return ActionSwitchTab, idx
	}
	if IsPrevTabKey(msg) {
		return ActionPrevTab, -1
	}
	if IsNextTabKey(msg) {
		return ActionNextTab, -1
	}
	if IsLastTabKey(msg) {
		return ActionLastTab, -1
	}
	if IsQuickCaptureKey(msg) {
		return ActionQuickCapture, -1
	}
	if IsPaletteKey(msg) {
		return ActionPalette, -1
	}
	if IsTunnelKey(msg) {
		return ActionToggleTunnel, -1
	}
	if IsHelpKey(msg) {
		return ActionHelp, -1
	}
	return ActionNone, -1
}
