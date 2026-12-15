package files

import (
	"context"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"tui-workspace/internal/contracts"
	"tui-workspace/internal/ui"
)

// defaultVaultMountPoint é o caminho padrão do ponto de montagem isolado do Cofre Clínico (RF-PSI-01).
const defaultVaultMountPoint = "/mnt/cofre_clinico"

// defaultMountsFile é a tabela de montagens do kernel Linux usada como fallback para detecção de discos (RF-ARQ-03).
const defaultMountsFile = "/proc/mounts"

// Config agrupa as dependências, diretórios iniciais e opções de isolamento do módulo Arquivos & Discos (RF-ARQ-01 a RF-ARQ-05, RF-PSI-06).
type Config struct {
	// Styles define a paleta e os estilos compartilhados da interface TUI (fallback para ui.NewStyles(false) se nil).
	Styles *ui.Styles
	// Bus disponibiliza o barramento de eventos do workspace para integração desacoplada (RF-CORE-04).
	Bus contracts.EventBus
	// Bookmarks persiste e lista os atalhos virtuais de diretórios favoritos (RF-ARQ-04).
	Bookmarks contracts.BookmarkStore
	// Search indexa favoritos fora do cofre clínico no índice de busca global (RF-PSI-06).
	Search contracts.SearchRegistry
	// StartDir define o diretório inicial aberto em ambos os painéis (padrão os.UserHomeDir).
	StartDir string
	// VaultMountPoint define o ponto de montagem isolado do Cofre Clínico (padrão "/mnt/cofre_clinico").
	VaultMountPoint string
	// MountsFile indica o arquivo de montagens usado no fallback quando lsblk falha (padrão "/proc/mounts").
	MountsFile string
}

// focusZone indica qual região da interface recebe foco de teclado no módulo (RF-ARQ-01, RF-ARQ-03).
type focusZone int

// Zonas navegáveis por Tab e Shift+Tab no módulo de arquivos.
const (
	// focusLeft foca o painel navegador esquerdo.
	focusLeft focusZone = iota
	// focusRight foca o painel direito (navegador ou preview).
	focusRight
	// focusDisks foca o cartão superior de discos e pontos de montagem.
	focusDisks
)

// rightPaneMode define o modo de exibição do painel direito (diretório ou pré-visualização, RF-ARQ-02).
type rightPaneMode int

// Modos suportados pelo painel direito.
const (
	// rightModeDir exibe o navegador de diretórios no painel direito.
	rightModeDir rightPaneMode = iota
	// rightModePreview exibe a pré-visualização assíncrona do item selecionado no painel esquerdo.
	rightModePreview
)

// modalMode identifica o modal flutuante atualmente sobreposto à tela do módulo (RNF-03).
type modalMode int

// Modais disponíveis no módulo de arquivos.
const (
	// modalNone indica ausência de modal ativo.
	modalNone modalMode = iota
	// modalConfirmDelete solicita confirmação explícita antes de apagar arquivos/diretórios (RF-ARQ-01).
	modalConfirmDelete
	// modalDisks lista dispositivos detectados e permite montar/desmontar via udisksctl (RF-ARQ-03).
	modalDisks
	// modalBookmarks exibe favoritos virtuais salvos e permite saltar ou remover atalhos (RF-ARQ-04).
	modalBookmarks
)

// fileEntry representa um item de diretório (arquivo, subdiretório ou entrada "..") exibido nos painéis (RF-ARQ-01).
type fileEntry struct {
	Name     string
	Path     string
	IsDir    bool
	IsParent bool
	Size     int64
	ModTime  time.Time
	Ext      string
	Badge    string
}

// paneState armazena o diretório atual, entradas carregadas, cursor, seleção múltipla e sequência assíncrona de um painel (RF-ARQ-01, RF-CORE-01).
type paneState struct {
	dir          string
	entries      []fileEntry
	cursor       int
	scrollOffset int
	selected     map[string]bool
	loaded       bool
	loading      bool
	err          string
	reqSeq       uint64
	pendingFocus string
}

// diskEntry descreve um dispositivo de bloco ou ponto de montagem detectado via lsblk ou /proc/mounts (RF-ARQ-03, RF-PSI-01).
type diskEntry struct {
	Name       string
	Device     string
	Mountpoint string
	Size       string
	FSSize     string
	FSUsed     string
	UsePercent float64
	UseText    string
	Mounted    bool
	IsVault    bool
	Source     string
}

// previewKind classifica o formato renderizado no painel de pré-visualização assíncrona (RF-ARQ-02).
type previewKind int

// Tipos de pré-visualização suportados no terminal.
const (
	// previewText exibe texto plano numerado.
	previewText previewKind = iota
	// previewMarkdown exibe Markdown com realce de cabeçalhos, listas e blocos de código.
	previewMarkdown
	// previewCode exibe código-fonte com realce léxico leve e numeração de linhas.
	previewCode
	// previewCSV exibe tabela ASCII com colunas alinhadas.
	previewCSV
	// previewPDF exibe texto extraído via pdftotext ou aviso de degradação graciosa (RNF-06).
	previewPDF
	// previewDir lista resumidamente o conteúdo de um subdiretório.
	previewDir
	// previewBinary informa que o arquivo é binário e evita despejo na tela.
	previewBinary
	// previewError exibe falha amigável de leitura do arquivo.
	previewError
)

// previewState mantém o buffer sanitizado, rolagem e sequência de requisição da pré-visualização (RF-ARQ-02, RNF-05).
type previewState struct {
	path         string
	title        string
	kind         previewKind
	lines        []string
	notice       string
	scrollOffset int
	loading      bool
	reqSeq       uint64
}

// opKind identifica o tipo de operação em fila executada em background (RF-ARQ-05).
type opKind string

// Operações em background suportadas pelo módulo.
const (
	// opCopy representa cópia recursiva entre painéis (c / F5).
	opCopy opKind = "COPIANDO"
	// opMove representa movimentação entre painéis (v / F6).
	opMove opKind = "MOVENDO"
	// opDelete representa remoção confirmada de itens (d / F8).
	opDelete opKind = "REMOVENDO"
)

// fileOpTarget descreve um arquivo ou diretório alvo de cópia, movimentação ou remoção (RF-ARQ-01, RF-ARQ-05).
type fileOpTarget struct {
	Path  string
	Name  string
	IsDir bool
}

// fileOpJob representa uma fila incremental de alvos processada item a item via tea.Cmd (RF-ARQ-05).
type fileOpJob struct {
	id      uint64
	kind    opKind
	targets []fileOpTarget
	srcDir  string
	destDir string
	srcPane focusZone
	dstPane focusZone
	nextIdx int
}

// bgOpState armazena o progresso exibido na barra inferior durante operações em background (RF-ARQ-05).
type bgOpState struct {
	active  bool
	jobID   uint64
	kind    opKind
	done    int
	total   int
	percent float64
	current string
}

// Mensagens TEA assíncronas emitidas pelos comandos de E/S, discos, preview, fila e favoritos (RNF-05).

// disksLoadedMsg entrega a lista atualizada de discos/montagens consultada por loadDisksCmd (RF-ARQ-03).
type disksLoadedMsg struct {
	seq   uint64
	disks []diskEntry
	err   string
}

// dirLoadedMsg entrega a listagem de diretório ordenada para o painel solicitante (RF-ARQ-01).
type dirLoadedMsg struct {
	pane         focusZone
	seq          uint64
	dir          string
	entries      []fileEntry
	err          string
	pendingFocus string
}

// previewLoadedMsg entrega o conteúdo já sanitizado e formatado da pré-visualização assíncrona (RF-ARQ-02).
type previewLoadedMsg struct {
	seq    uint64
	path   string
	title  string
	kind   previewKind
	lines  []string
	notice string
}

// fileOpProgressMsg reporta a conclusão parcial de um item e agenda o próximo passo do job em background (RF-ARQ-05).
type fileOpProgressMsg struct {
	job     fileOpJob
	done    int
	total   int
	percent float64
	current string
}

// fileOpDoneMsg sinaliza o término (com sucesso ou erro) da operação em background e dispara recarga dos painéis (RF-ARQ-05).
type fileOpDoneMsg struct {
	jobID   uint64
	kind    opKind
	srcDir  string
	destDir string
	srcPane focusZone
	dstPane focusZone
	count   int
	err     string
}

// udisksResultMsg reporta o resultado assíncrono da montagem ou desmontagem via udisksctl (RF-ARQ-03).
type udisksResultMsg struct {
	device string
	mount  bool
	output string
	err    string
}

// bookmarksLoadedMsg entrega os favoritos carregados do BookmarkStore (RF-ARQ-04).
type bookmarksLoadedMsg struct {
	items []contracts.FileBookmark
	err   string
}

// bookmarkAddedMsg confirma a gravação do favorito e informa se houve indexação ou bloqueio pelo Cofre Clínico (RF-ARQ-04, RF-PSI-06).
type bookmarkAddedMsg struct {
	item    contracts.FileBookmark
	indexed bool
	vaulted bool
	err     string
}

// bookmarkRemovedMsg confirma a remoção de um favorito do store e do índice de busca global (RF-ARQ-04).
type bookmarkRemovedMsg struct {
	id   int64
	path string
	err  string
}

// bookmarkJumpMsg entrega o resultado assíncrono do stat para navegação até um favorito (RF-ARQ-04, RNF-05).
type bookmarkJumpMsg struct {
	targetPath string
	isDir      bool
	err        string
}

// Module implementa contracts.WorkspaceModule e contracts.InputCaptureChecker para
// gerenciamento de arquivos dual-pane, inspeção de discos/montagens, favoritos e
// pré-visualização assíncrona (RF-ARQ-01 a RF-ARQ-05, RF-PSI-06).
type Module struct {
	cfg    Config
	styles *ui.Styles

	width  int
	height int

	focus     focusZone
	rightMode rightPaneMode
	modal     modalMode

	left  paneState
	right paneState

	disks        []diskEntry
	diskCursor   int
	diskScroll   int
	disksLoading bool
	disksErr     string
	disksReqSeq  uint64

	preview previewState

	bgOp      bgOpState
	nextJobID uint64

	pendingDelete []fileOpTarget
	deletePane    focusZone

	bookmarks      []contracts.FileBookmark
	bookmarkCursor int
	bookmarkScroll int
	nextLocalBmID  int64

	statusMsg string
	statusErr bool

	// Executores de comandos externos injetáveis para testes unitários determinísticos.
	lsblkRunner     func(ctx context.Context) ([]byte, error)
	pdftotextRunner func(ctx context.Context, path string) ([]byte, error)
	udisksRunner    func(ctx context.Context, mount bool, dev string) (string, error)
}

// Garantias em tempo de compilação dos contratos implementados por Module.
var (
	_ contracts.WorkspaceModule     = (*Module)(nil)
	_ contracts.InputCaptureChecker = (*Module)(nil)
)

// Verificação em tempo de compilação de que tea.Cmd está referenciado.
var _ tea.Cmd
