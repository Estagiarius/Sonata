package contracts

import tea "github.com/charmbracelet/bubbletea"

// ModuleID identifica univocamente cada uma das abas/módulos principais do
// workspace para registro no core.Registry e roteamento no EventBus (RF-CORE-01).
type ModuleID string

const (
	// ModDashboard identifica o painel inicial contextual 2x2 (Alt+1, RF-CORE-05).
	ModDashboard ModuleID = "dashboard"
	// ModCalendar identifica o módulo de calendário, time-blocking e .ics (Alt+2, RF-CAL).
	ModCalendar ModuleID = "calendar"
	// ModFiles identifica o navegador dual-pane e gerenciador de discos (Alt+3, RF-ARQ).
	ModFiles ModuleID = "files"
	// ModHealthPsi identifica o módulo de saúde pessoal e Cofre Clínico isolado (Alt+4, RF-PSI).
	ModHealthPsi ModuleID = "health_psi"
	// ModTeaching identifica o módulo de docência, planos, diário e notas (Alt+5, RF-DOC).
	ModTeaching ModuleID = "teaching"
	// ModCoding identifica o módulo de programação, Kanban, snapshots e manuais (Alt+6, RF-DEV).
	ModCoding ModuleID = "coding"
	// ModTDAH identifica o módulo de organização diária, 3 focos e Pomodoro (Alt+7, RF-TDAH).
	ModTDAH ModuleID = "tdah"
)

// KeyHint representa um atalho de teclado e sua descrição curta exibidos no
// rodapé dinâmico estilo which-key (RNF-03, Seção 4.3).
type KeyHint struct {
	// Key é o rótulo da tecla ou combinação (ex.: "Enter", "Tab", "Ctrl+K").
	Key string
	// Desc é a descrição concisa da ação vinculada ao atalho.
	Desc string
}

// WorkspaceModule é a interface obrigatória implementada por todos os módulos
// de domínio da TUI, unificando identidade visual, ciclo de vida TEA e hooks de
// foco para alternância de abas sem perda de estado (RF-CORE-01, RNF-03).
type WorkspaceModule interface {
	// ID devolve o identificador único do módulo.
	ID() ModuleID
	// Title devolve o título exibido nas abas e no cabeçalho do workspace.
	Title() string
	// ContextColorToken devolve o token de cor semântica do tema (ex.: "ctx_psi", "ctx_doc", "ctx_dev").
	ContextColorToken() string // Ex: "ctx_psi", "ctx_doc", "ctx_dev"

	// Ciclo de vida TEA (The Elm Architecture).
	// Init dispara os comandos assíncronos iniciais do módulo (RNF-05).
	Init() tea.Cmd
	// Update processa mensagens de entrada e retorna o módulo atualizado e eventuais comandos.
	Update(msg tea.Msg) (WorkspaceModule, tea.Cmd)
	// View renderiza a interface do módulo estritamente dentro das dimensões width x height (RNF-02, RNF-04).
	View(width, height int) string

	// Hooks de navegação ergonômica.
	// OnFocus é invocado ao entrar na aba do módulo, preservando o estado anterior (RF-CORE-01).
	OnFocus() tea.Cmd
	// OnBlur é invocado ao sair da aba do módulo sem descartar seleções ou inputs em andamento (RF-CORE-01).
	OnBlur() tea.Cmd
	// ContextualHints retorna os 4 a 5 atalhos principais do estado atual para o rodapé dinâmico.
	ContextualHints() []KeyHint
}

// TunnelCapable pode ser implementado por módulos que oferecem uma visualização
// própria sem distrações no Modo Túnel acionado por F11/Ctrl+F (RF-TDAH-05).
type TunnelCapable interface {
	// IsTunnelMode informa se o Modo Túnel está ativo no módulo.
	IsTunnelMode() bool
	// SetTunnelMode ativa ou desativa o Modo Túnel no módulo.
	SetTunnelMode(active bool)
	// RenderTunnelView renderiza a tela focada em tarefa única ocupando width x height.
	RenderTunnelView(width, height int) string
}

// SubTabsProvider pode ser implementado por módulos que expõem indicadores de
// sub-abas diretamente na barra de cabeçalho superior.
type SubTabsProvider interface {
	// SubTabsHeader devolve a string formatada com as sub-abas do módulo (ex.: "[1]Planos [2]Diario").
	SubTabsHeader() string
}

// InputCaptureChecker pode ser implementado por módulos com campos de texto
// ativos para que atalhos globais de tecla simples (como '?') não interceptem
// caracteres digitados pelo usuário (RNF-03).
type InputCaptureChecker interface {
	// IsCapturingText retorna true quando o foco está em um campo de entrada textual do módulo.
	IsCapturingText() bool
}
