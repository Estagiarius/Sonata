package healthpsi

import (
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"tui-workspace/internal/contracts"
	"tui-workspace/internal/ui"
	"tui-workspace/internal/ui/components"
)

var (
	// Garantias em tempo de compilação de que Module implementa os contratos exigidos.
	_ contracts.WorkspaceModule     = (*Module)(nil)
	_ contracts.InputCaptureChecker = (*Module)(nil)
)

// patientStatuses lista os estados válidos de acompanhamento cadastral dos pacientes (RF-PSI-04).
var patientStatuses = []string{"Ativo", "Pausa", "Alta"}

// clinicalPaneFocus identifica qual painel está focado no Estado B (cofre destrancado).
type clinicalPaneFocus int

// Painéis navegáveis por Tab no Estado B clínico.
const (
	// focusPatients foca a lista de pacientes por código/iniciais à esquerda.
	focusPatients clinicalPaneFocus = iota
	// focusEvolution foca o leitor/editor de evolução clínica em Modo Zen à direita.
	focusEvolution
)

// clinicalMode indica o modo operacional atual dentro do Estado B clínico.
type clinicalMode int

// Modos operacionais disponíveis com o cofre destrancado.
const (
	// clinicalModeBrowse navega por pacientes e evoluções em modo leitura.
	clinicalModeBrowse clinicalMode = iota
	// clinicalModeNewPatient exibe o modal para cadastrar um novo código de paciente.
	clinicalModeNewPatient
	// clinicalModeEditEvolution ativa a edição multi-linha em Markdown da sessão selecionada.
	clinicalModeEditEvolution
)

// healthField identifica os campos navegáveis do formulário Minha Saúde Pessoal (RF-PSI-05).
type healthField int

// Ordem de navegação por Tab/Setas no formulário de saúde pessoal.
const (
	// healthFieldSleepHours seleciona o campo numérico de horas de sono.
	healthFieldSleepHours healthField = iota
	// healthFieldSleepQuality seleciona a escala 1-5 de qualidade do sono.
	healthFieldSleepQuality
	// healthFieldEnergyLevel seleciona a escala 1-5 de energia diária (usada pelo módulo TDAH).
	healthFieldEnergyLevel
	// healthFieldMoodScore seleciona a escala 1-5 de humor percebido.
	healthFieldMoodScore
	// healthFieldMedication seleciona a alternância de adesão à medicação.
	healthFieldMedication
	// healthFieldNotes seleciona o campo livre de sintomas e observações.
	healthFieldNotes
	// healthFieldSave seleciona o botão de confirmação e envio ao PersonalHealthStore.
	healthFieldSave
	// healthFieldCount marca o total de campos do formulário para navegação circular.
	healthFieldCount
)

// Config agrupa as dependências injetadas no módulo Saúde & Psicologia (Alt+4).
// Barreira de privacidade clínica (RF-PSI-06): omite deliberadamente
// SearchRegistry e AIService para impedir por construção que dados clínicos do
// cofre sejam indexados na busca global (Ctrl+K) ou enviados ao Ollama local.
type Config struct {
	// Styles define a paleta e os estilos compartilhados da TUI (fallback para ui.NewStyles(nil) se nil).
	Styles *ui.Styles
	// Bus permite assinar EvtVaultLocked e publicar eventos de bloqueio ou saúde pessoal (RF-CORE-04).
	Bus contracts.EventBus
	// Vault provê acesso fail-closed ao Cofre Clínico isolado em /mnt/cofre_clinico (RF-PSI-01 a RF-PSI-04).
	Vault contracts.ClinicalVault
	// Health persiste o rastreador de saúde pessoal separadamente em core.db (RF-PSI-05).
	Health contracts.PersonalHealthStore
}

// Module implementa contracts.WorkspaceModule e contracts.InputCaptureChecker
// para o módulo Saúde & Psicologia (RF-PSI-01 a RF-PSI-06). Mantém separação
// estrita entre o estado do cofre clínico (zerado em RAM ao trancar, expirar
// auto-lock de 5 minutos ou desmontar o disco) e o submódulo de saúde pessoal.
type Module struct {
	styles       *ui.Styles
	bus          contracts.EventBus
	vault        contracts.ClinicalVault
	health       contracts.PersonalHealthStore
	nowFn        func() time.Time
	tickInterval time.Duration

	mu sync.Mutex

	// Estado A: estado de desbloqueio e bloqueio do cofre clínico (fail-closed).
	passwordInput   secretInput
	passwordFocused bool
	unlocking       bool
	unlockErr       string
	lockedByEvent   bool
	lockNotified    bool
	tickArmed       bool

	// Estado B: cache clínico mantido apenas em RAM com cofre aberto e zerado ao trancar (RF-PSI-03).
	patients           []contracts.Patient
	selectedPatientIdx int
	sessions           []contracts.ClinicalSession
	selectedSessionIdx int
	zenScrollOffset    int
	paneFocus          clinicalPaneFocus
	mode               clinicalMode
	clinicalLoaded     bool
	clinicalStatusMsg  string
	clinicalErrMsg     string
	editingSessionID   int64
	savingSession      bool
	sessionsReqSeq     uint64
	patientCodeInput   lineBuffer
	patientStatusIdx   int
	evolutionEditor    markdownEditor

	// Submódulo Minha Saúde Pessoal (persistido fora do cofre clínico, em core.db, RF-PSI-05).
	personalView         bool
	personalFromUnlocked bool
	recentHealthLogs     []contracts.HealthPersonalLog
	todayHealthLog       *contracts.HealthPersonalLog
	healthLoaded         bool
	healthFormDirty      bool
	healthReqSeq         uint64
	healthFocusField     healthField
	sleepHoursInput      lineBuffer
	sleepQuality         int
	energyLevel          int
	moodScore            int
	medicationTaken      bool
	healthNotesInput     lineBuffer
	healthStatusMsg      string
	healthErrMsg         string
}

// vaultTickMsg sinaliza o pulso periódico de 1s para detectar auto-lock do cofre mesmo sem teclas (RF-PSI-03).
type vaultTickMsg time.Time

// vaultUnlockResultMsg transporta o resultado assíncrono do desbloqueio do cofre
// via Argon2id e a carga inicial de pacientes/sessões (RF-PSI-02, RNF-05).
type vaultUnlockResultMsg struct {
	err          error
	patients     []contracts.Patient
	sessions     []contracts.ClinicalSession
	recentHealth []contracts.HealthPersonalLog
	todayHealth  *contracts.HealthPersonalLog
}

// clinicalDataLoadedMsg entrega a lista de pacientes e sessões do primeiro paciente
// carregadas assincronamente quando o cofre já está aberto (RNF-05).
type clinicalDataLoadedMsg struct {
	patients []contracts.Patient
	sessions []contracts.ClinicalSession
	err      error
}

// sessionsLoadedMsg entrega as sessões clínicas do paciente selecionado (RF-PSI-04, RNF-05).
type sessionsLoadedMsg struct {
	seq       uint64
	patientID int64
	sessions  []contracts.ClinicalSession
	err       error
}

// patientCreatedMsg confirma a criação assíncrona de um novo código de paciente no cofre (RF-PSI-04).
type patientCreatedMsg struct {
	patient  contracts.Patient
	patients []contracts.Patient
	err      error
}

// sessionSavedMsg confirma a criação ou atualização assíncrona de uma sessão/evolução clínica (RF-PSI-04).
type sessionSavedMsg struct {
	saved    contracts.ClinicalSession
	sessions []contracts.ClinicalSession
	isNew    bool
	err      error
}

// healthLoadedMsg entrega o histórico recente (7 dias) e o registro de hoje da saúde pessoal (RF-PSI-05).
type healthLoadedMsg struct {
	seq    uint64
	recent []contracts.HealthPersonalLog
	today  *contracts.HealthPersonalLog
	err    error
}

// healthSavedMsg confirma o salvamento do registro de saúde pessoal após emissão de EvtHealthEnergyLogged (RF-PSI-05).
type healthSavedMsg struct {
	saved  contracts.HealthPersonalLog
	recent []contracts.HealthPersonalLog
	err    error
}

// New constrói uma instância do módulo Saúde & Psicologia com estilos padrão se nil
// e assina contracts.EvtVaultLocked no EventBus para limpeza imediata da memória
// clínica em caso de auto-lock externo ou comando global de bloqueio (RF-PSI-03, RF-CORE-04).
func New(cfg Config) *Module {
	styles := cfg.Styles
	if styles == nil {
		styles = ui.NewStyles(nil)
	}

	m := &Module{
		styles:       styles,
		bus:          cfg.Bus,
		vault:        cfg.Vault,
		health:       cfg.Health,
		nowFn:        time.Now,
		tickInterval: time.Second,
		sleepQuality: 3,
		energyLevel:  3,
		moodScore:    3,
	}
	m.sleepHoursInput.SetValue("7.0")

	if m.bus != nil {
		m.bus.Subscribe(contracts.EvtVaultLocked, func(ev contracts.DomainEvent) {
			m.handleVaultLockedEvent()
		})
	}

	return m
}

// ID retorna o identificador único do módulo Saúde & Psicologia (contracts.ModHealthPsi).
func (m *Module) ID() contracts.ModuleID {
	return contracts.ModHealthPsi
}

// Title retorna o título exibido na barra superior em ASCII compatível com RNF-02.
func (m *Module) Title() string {
	return "SAUDE & PSICOLOGIA"
}

// ContextColorToken retorna o token semântico de cor deste domínio ("ctx_psi").
func (m *Module) ContextColorToken() string {
	return "ctx_psi"
}

// Init sincroniza o estado do cofre em modo fail-closed e dispara a carga assíncrona
// de saúde pessoal (e dos dados clínicos apenas se VaultUnlocked) conforme RNF-05.
func (m *Module) Init() tea.Cmd {
	_, open := m.syncVaultState()
	cmds := []tea.Cmd{m.loadPersonalHealthCmd()}
	if open {
		cmds = append(cmds, m.loadClinicalDataCmd())
		if tickCmd := m.vaultTickCmd(); tickCmd != nil {
			cmds = append(cmds, tickCmd)
		}
	}
	return tea.Batch(cmds...)
}

// OnFocus revalida o estado do cofre ao entrar na aba e recarrega saúde pessoal
// (e prontuários apenas se o cofre continuar destrancado) mantendo RF-CORE-01 e RF-PSI-01.
func (m *Module) OnFocus() tea.Cmd {
	_, open := m.syncVaultState()
	cmds := []tea.Cmd{m.loadPersonalHealthCmd()}
	if open {
		cmds = append(cmds, m.loadClinicalDataCmd())
	}
	return tea.Batch(cmds...)
}

// OnBlur zera e desfoca o buffer de senha mestre ao sair da aba para nunca
// deixar caracteres digitados expostos em memória durante troca de contexto (RF-PSI-03).
func (m *Module) OnBlur() tea.Cmd {
	m.mu.Lock()
	m.passwordInput.ZeroAndClear()
	m.passwordFocused = false
	m.mu.Unlock()
	return nil
}

// IsCapturingText informa ao roteador global quando atalhos de tecla simples (como '?')
// devem ser encaminhados ao campo de senha, cadastro de código, editor Markdown ou
// formulário de saúde pessoal (RNF-03).
func (m *Module) IsCapturingText() bool {
	status, open := m.syncVaultState()
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.personalView {
		return m.healthFocusField == healthFieldNotes || m.healthFocusField == healthFieldSleepHours
	}
	if !open {
		return status == contracts.VaultLocked && m.passwordFocused
	}
	return m.mode == clinicalModeNewPatient || m.mode == clinicalModeEditEvolution
}

// ContextualHints retorna de 4 a 5 atalhos principais adequados ao estado atual
// (Minha Saúde Pessoal, disco ausente, senha mestre ou modo clínico aberto) para o rodapé (RNF-03).
func (m *Module) ContextualHints() []contracts.KeyHint {
	status, open := m.syncVaultState()
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.personalView {
		return []contracts.KeyHint{
			{Key: "Tab/Up/Down", Desc: "Campo"},
			{Key: "Left/Right", Desc: "Ajustar"},
			{Key: "Ctrl+S", Desc: "Salvar"},
			{Key: "Esc", Desc: "Voltar"},
		}
	}

	if !open {
		if status == contracts.VaultDiskMissing {
			return []contracts.KeyHint{
				{Key: "s/h", Desc: "Minha Saude"},
				{Key: "r", Desc: "Verificar Disco"},
				{Key: "Alt+1..7", Desc: "Modulos"},
				{Key: "?", Desc: "Ajuda"},
			}
		}
		if m.passwordFocused {
			return []contracts.KeyHint{
				{Key: "Enter", Desc: "Destrancar"},
				{Key: "Esc", Desc: "Cancelar"},
				{Key: "Alt+1..7", Desc: "Modulos"},
				{Key: "?", Desc: "Modo Atalhos (Esc)"},
			}
		}
		return []contracts.KeyHint{
			{Key: "Enter/i", Desc: "Digitar Senha"},
			{Key: "s/h", Desc: "Minha Saude"},
			{Key: "Alt+1..7", Desc: "Modulos"},
			{Key: "?", Desc: "Ajuda"},
		}
	}

	switch m.mode {
	case clinicalModeNewPatient:
		return []contracts.KeyHint{
			{Key: "Enter", Desc: "Salvar Codigo"},
			{Key: "Tab", Desc: "Status"},
			{Key: "Esc", Desc: "Cancelar"},
			{Key: "Ctrl+L", Desc: "Trancar"},
		}
	case clinicalModeEditEvolution:
		return []contracts.KeyHint{
			{Key: "Ctrl+S", Desc: "Salvar Evolucao"},
			{Key: "Enter", Desc: "Nova Linha"},
			{Key: "Esc", Desc: "Cancelar"},
			{Key: "Ctrl+L", Desc: "Trancar"},
		}
	default:
		return []contracts.KeyHint{
			{Key: "Tab", Desc: "Painel"},
			{Key: "a/n/e", Desc: "Pct/Sessao/Edit"},
			{Key: "v", Desc: "Presenca"},
			{Key: "h", Desc: "Minha Saude"},
			{Key: "Ctrl+L", Desc: "Trancar"},
		}
	}
}

// Update sincroniza o estado fail-closed do cofre antes de processar mensagens TEA,
// encaminha atalho Ctrl+L para bloqueio imediato, renova TouchActivity a cada tecla
// no Estado B (auto-lock de 5 minutos, RF-PSI-03) e trata retornos assíncronos.
func (m *Module) Update(msg tea.Msg) (contracts.WorkspaceModule, tea.Cmd) {
	status, open := m.syncVaultState()

	switch msg := msg.(type) {
	case vaultTickMsg:
		m.mu.Lock()
		m.tickArmed = false
		m.mu.Unlock()
		if open {
			return m, m.vaultTickCmd()
		}
		return m, nil

	case vaultUnlockResultMsg:
		return m, m.handleUnlockResult(msg)

	case clinicalDataLoadedMsg:
		return m, m.handleClinicalDataLoaded(msg)

	case sessionsLoadedMsg:
		return m, m.handleSessionsLoaded(msg)

	case patientCreatedMsg:
		return m, m.handlePatientCreated(msg)

	case sessionSavedMsg:
		return m, m.handleSessionSaved(msg)

	case healthLoadedMsg:
		m.handleHealthLoaded(msg)
		return m, nil

	case healthSavedMsg:
		m.handleHealthSaved(msg)
		return m, nil

	case tea.KeyMsg:
		if open && m.vault != nil {
			if msg.Type == tea.KeyCtrlL || msg.String() == "ctrl+l" {
				m.lockVaultNow()
				return m, nil
			}
			m.vault.TouchActivity()
		}
		return m, m.handleKeyMsg(msg, status, open)
	}

	return m, nil
}

// handleKeyMsg roteia eventos de teclado para Minha Saúde Pessoal, Estado A (cofre
// bloqueado/desmontado) ou Estado B (cofre destrancado).
func (m *Module) handleKeyMsg(msg tea.KeyMsg, status contracts.VaultStatus, open bool) tea.Cmd {
	m.mu.Lock()
	inPersonal := m.personalView
	m.mu.Unlock()

	if inPersonal {
		return m.handlePersonalHealthKey(msg)
	}

	if !open {
		return m.handleLockedKey(msg, status)
	}

	return m.handleUnlockedKey(msg)
}

// handleLockedKey gerencia teclas no Estado A: entrada segura de senha mestre quando
// VaultLocked, limpeza imediata ao cancelar/enviar e abertura isolada de saúde pessoal via s/h (RF-PSI-01, RF-PSI-02).
func (m *Module) handleLockedKey(msg tea.KeyMsg, status contracts.VaultStatus) tea.Cmd {
	m.mu.Lock()
	if m.passwordFocused && status == contracts.VaultLocked {
		switch {
		case msg.Type == tea.KeyEsc:
			m.passwordInput.ZeroAndClear()
			m.passwordFocused = false
			m.unlockErr = ""
			m.mu.Unlock()
			return nil

		case msg.Type == tea.KeyTab:
			m.passwordInput.ZeroAndClear()
			m.passwordFocused = false
			m.mu.Unlock()
			return nil

		case msg.Type == tea.KeyEnter:
			if m.unlocking {
				m.mu.Unlock()
				return nil
			}
			if m.passwordInput.Len() == 0 {
				m.unlockErr = "Digite a senha mestre antes de pressionar Enter"
				m.mu.Unlock()
				return nil
			}
			passBytes := m.passwordInput.BytesAndZero()
			m.passwordFocused = false
			m.unlocking = true
			m.unlockErr = ""
			m.mu.Unlock()
			return m.unlockVaultCmd(passBytes)

		default:
			if m.passwordInput.HandleKey(msg) {
				m.unlockErr = ""
			}
			m.mu.Unlock()
			return nil
		}
	}

	key := msg.String()
	switch {
	case key == "s" || key == "h":
		m.openPersonalViewLocked(false)
		m.mu.Unlock()
		return m.loadPersonalHealthCmd()

	case key == "r":
		m.unlockErr = ""
		m.mu.Unlock()
		return nil

	case status == contracts.VaultLocked && (key == "i" || key == "p" || msg.Type == tea.KeyTab || msg.Type == tea.KeyEnter):
		m.passwordFocused = true
		m.unlockErr = ""
		m.mu.Unlock()
		return nil
	}

	m.mu.Unlock()
	return nil
}

// handleUnlockedKey delega teclas no Estado B conforme o modo ativo (cadastro de paciente,
// edição de evolução em Markdown ou navegação de prontuários).
func (m *Module) handleUnlockedKey(msg tea.KeyMsg) tea.Cmd {
	m.mu.Lock()
	mode := m.mode
	m.mu.Unlock()

	switch mode {
	case clinicalModeNewPatient:
		return m.handleNewPatientKey(msg)
	case clinicalModeEditEvolution:
		return m.handleEditEvolutionKey(msg)
	default:
		return m.handleBrowseKey(msg)
	}
}

// handleNewPatientKey processa a criação modal de novo código identificador de paciente
// (sem nome civil completo, RF-PSI-04), zerando o buffer ao cancelar ou confirmar.
func (m *Module) handleNewPatientKey(msg tea.KeyMsg) tea.Cmd {
	m.mu.Lock()
	switch {
	case msg.Type == tea.KeyEsc:
		m.patientCodeInput.ZeroAndClear()
		m.patientStatusIdx = 0
		m.mode = clinicalModeBrowse
		m.clinicalErrMsg = ""
		m.mu.Unlock()
		return nil

	case msg.Type == tea.KeyTab:
		m.patientStatusIdx = (m.patientStatusIdx + 1) % len(patientStatuses)
		m.mu.Unlock()
		return nil

	case msg.Type == tea.KeyEnter:
		code := strings.TrimSpace(m.patientCodeInput.Value())
		if code == "" {
			m.clinicalErrMsg = "Informe um codigo identificador (ex: PCT-025)"
			m.mu.Unlock()
			return nil
		}
		statusLabel := patientStatuses[m.patientStatusIdx]
		m.patientCodeInput.ZeroAndClear()
		m.patientStatusIdx = 0
		m.mode = clinicalModeBrowse
		m.clinicalErrMsg = ""
		m.clinicalStatusMsg = "Criando codigo de paciente..."
		m.mu.Unlock()
		return m.createPatientCmd(code, statusLabel)

	default:
		m.patientCodeInput.HandleKey(msg)
		m.mu.Unlock()
		return nil
	}
}

// handleEditEvolutionKey controla a edição Markdown multi-linha da sessão clínica,
// mantendo o conteúdo no editor até confirmação de saveSessionCmd (para não perder notas em erro)
// ou zerando o buffer em RAM ao cancelar (RF-PSI-03, RF-PSI-04).
func (m *Module) handleEditEvolutionKey(msg tea.KeyMsg) tea.Cmd {
	m.mu.Lock()
	switch {
	case msg.Type == tea.KeyEsc:
		if m.savingSession {
			m.mu.Unlock()
			return nil
		}
		m.evolutionEditor.ZeroAndClear()
		m.editingSessionID = 0
		m.mode = clinicalModeBrowse
		m.clinicalStatusMsg = "Edicao cancelada"
		m.mu.Unlock()
		return nil

	case msg.Type == tea.KeyCtrlS || msg.Type == tea.KeyF2 || msg.String() == "ctrl+s":
		if m.savingSession {
			m.mu.Unlock()
			return nil
		}
		var target contracts.ClinicalSession
		found := false
		for _, s := range m.sessions {
			if s.ID == m.editingSessionID {
				target = s
				found = true
				break
			}
		}
		if !found && len(m.sessions) > 0 && m.selectedSessionIdx >= 0 && m.selectedSessionIdx < len(m.sessions) {
			target = m.sessions[m.selectedSessionIdx]
			found = true
		}
		if !found {
			m.evolutionEditor.ZeroAndClear()
			m.editingSessionID = 0
			m.mode = clinicalModeBrowse
			m.clinicalErrMsg = "Nenhuma sessao selecionada para salvar"
			m.mu.Unlock()
			return nil
		}
		target.EncryptedEvolutionMD = m.evolutionEditor.Value()
		target.UpdatedAt = m.nowFn()
		m.savingSession = true
		m.clinicalErrMsg = ""
		m.clinicalStatusMsg = "Salvando evolucao..."
		m.mu.Unlock()
		return m.saveSessionCmd(target, false)

	default:
		if m.savingSession {
			m.mu.Unlock()
			return nil
		}
		m.evolutionEditor.HandleKey(msg)
		m.mu.Unlock()
		return nil
	}
}

// handleBrowseKey controla navegação por pacientes e sessões no Estado B, criação
// de paciente (a) e sessão (n), alternância de comparecimento (v), edição (e),
// rolagem em Modo Zen e abertura do submódulo pessoal (h/s) (RF-PSI-04, RF-PSI-05).
func (m *Module) handleBrowseKey(msg tea.KeyMsg) tea.Cmd {
	m.mu.Lock()
	key := msg.String()

	switch {
	case msg.Type == tea.KeyTab:
		if m.paneFocus == focusPatients {
			m.paneFocus = focusEvolution
		} else {
			m.paneFocus = focusPatients
		}
		m.mu.Unlock()
		return nil

	case key == "h" || key == "s":
		m.openPersonalViewLocked(true)
		m.mu.Unlock()
		return m.loadPersonalHealthCmd()

	case key == "a":
		m.patientCodeInput.ZeroAndClear()
		m.patientStatusIdx = 0
		m.clinicalErrMsg = ""
		m.mode = clinicalModeNewPatient
		m.mu.Unlock()
		return nil

	case key == "n":
		if len(m.patients) == 0 || m.selectedPatientIdx < 0 || m.selectedPatientIdx >= len(m.patients) {
			m.clinicalErrMsg = "Crie ou selecione um paciente antes [a]"
			m.mu.Unlock()
			return nil
		}
		p := m.patients[m.selectedPatientIdx]
		newSess := contracts.ClinicalSession{
			PatientID:            p.ID,
			SessionDate:          m.nowFn().Format("2006-01-02"),
			Attendance:           true,
			EncryptedEvolutionMD: "",
			UpdatedAt:            m.nowFn(),
		}
		m.clinicalErrMsg = ""
		m.clinicalStatusMsg = "Criando nova sessao..."
		m.mu.Unlock()
		return m.saveSessionCmd(newSess, true)

	case key == "e":
		if len(m.sessions) == 0 || m.selectedSessionIdx < 0 || m.selectedSessionIdx >= len(m.sessions) {
			m.clinicalErrMsg = "Nenhuma sessao disponivel. Pressione [n] para criar"
			m.mu.Unlock()
			return nil
		}
		sess := m.sessions[m.selectedSessionIdx]
		m.editingSessionID = sess.ID
		m.evolutionEditor.SetValue(sess.EncryptedEvolutionMD)
		m.clinicalErrMsg = ""
		m.mode = clinicalModeEditEvolution
		m.mu.Unlock()
		return nil

	case key == "v":
		if len(m.sessions) == 0 || m.selectedSessionIdx < 0 || m.selectedSessionIdx >= len(m.sessions) {
			m.clinicalErrMsg = "Nenhuma sessao disponivel para alternar comparecimento"
			m.mu.Unlock()
			return nil
		}
		sess := m.sessions[m.selectedSessionIdx]
		sess.Attendance = !sess.Attendance
		sess.UpdatedAt = m.nowFn()
		m.clinicalErrMsg = ""
		m.clinicalStatusMsg = "Atualizando comparecimento..."
		m.mu.Unlock()
		return m.saveSessionCmd(sess, false)

	case key == "[" || (m.paneFocus == focusEvolution && msg.Type == tea.KeyLeft):
		if len(m.sessions) > 0 && m.selectedSessionIdx > 0 {
			m.selectedSessionIdx--
			m.zenScrollOffset = 0
		}
		m.mu.Unlock()
		return nil

	case key == "]" || (m.paneFocus == focusEvolution && msg.Type == tea.KeyRight):
		if len(m.sessions) > 0 && m.selectedSessionIdx < len(m.sessions)-1 {
			m.selectedSessionIdx++
			m.zenScrollOffset = 0
		}
		m.mu.Unlock()
		return nil

	case key == "j" || (m.paneFocus == focusPatients && msg.Type == tea.KeyDown):
		if m.paneFocus == focusEvolution && key == "j" {
			m.zenScrollOffset++
			m.mu.Unlock()
			return nil
		}
		if len(m.patients) > 0 && m.selectedPatientIdx < len(m.patients)-1 {
			m.selectedPatientIdx++
			pid := m.patients[m.selectedPatientIdx].ID
			m.clearSessionsOnlyLocked()
			m.mu.Unlock()
			return m.loadSessionsCmd(pid)
		}
		m.mu.Unlock()
		return nil

	case key == "k" || (m.paneFocus == focusPatients && msg.Type == tea.KeyUp):
		if m.paneFocus == focusEvolution && key == "k" {
			if m.zenScrollOffset > 0 {
				m.zenScrollOffset--
			}
			m.mu.Unlock()
			return nil
		}
		if len(m.patients) > 0 && m.selectedPatientIdx > 0 {
			m.selectedPatientIdx--
			pid := m.patients[m.selectedPatientIdx].ID
			m.clearSessionsOnlyLocked()
			m.mu.Unlock()
			return m.loadSessionsCmd(pid)
		}
		m.mu.Unlock()
		return nil

	case msg.Type == tea.KeyDown:
		m.zenScrollOffset++
		m.mu.Unlock()
		return nil

	case msg.Type == tea.KeyUp:
		if m.zenScrollOffset > 0 {
			m.zenScrollOffset--
		}
		m.mu.Unlock()
		return nil

	case msg.Type == tea.KeyPgDown:
		m.zenScrollOffset += 5
		m.mu.Unlock()
		return nil

	case msg.Type == tea.KeyPgUp:
		m.zenScrollOffset -= 5
		if m.zenScrollOffset < 0 {
			m.zenScrollOffset = 0
		}
		m.mu.Unlock()
		return nil

	case msg.Type == tea.KeyEnter:
		if m.paneFocus == focusPatients && len(m.patients) > 0 {
			m.paneFocus = focusEvolution
		}
		m.mu.Unlock()
		return nil
	}

	m.mu.Unlock()
	return nil
}

// handlePersonalHealthKey controla o formulário 100% por teclado do rastreador
// Minha Saúde Pessoal (sono, qualidade, energia, humor, medicação e notas) com
// envio via Ctrl+S/Enter e retorno ao painel principal via Esc (RF-PSI-05, RNF-03).
func (m *Module) handlePersonalHealthKey(msg tea.KeyMsg) tea.Cmd {
	m.mu.Lock()
	key := msg.String()

	switch {
	case msg.Type == tea.KeyEsc:
		m.personalView = false
		m.personalFromUnlocked = false
		m.healthFormDirty = false
		m.healthErrMsg = ""
		m.healthStatusMsg = ""
		m.mu.Unlock()
		return nil

	case msg.Type == tea.KeyCtrlS || msg.String() == "ctrl+s":
		return m.submitPersonalHealthLocked()

	case msg.Type == tea.KeyTab || msg.Type == tea.KeyDown:
		m.healthFocusField = (m.healthFocusField + 1) % healthFieldCount
		m.mu.Unlock()
		return nil

	case msg.Type == tea.KeyShiftTab || msg.Type == tea.KeyUp:
		m.healthFocusField = (m.healthFocusField - 1 + healthFieldCount) % healthFieldCount
		m.mu.Unlock()
		return nil

	case msg.Type == tea.KeyEnter:
		if m.healthFocusField == healthFieldSave || m.healthFocusField == healthFieldNotes {
			return m.submitPersonalHealthLocked()
		}
		m.healthFocusField = (m.healthFocusField + 1) % healthFieldCount
		m.mu.Unlock()
		return nil
	}

	switch m.healthFocusField {
	case healthFieldSleepHours:
		switch {
		case msg.Type == tea.KeyLeft || key == "-":
			m.adjustSleepHoursLocked(-0.5)
		case msg.Type == tea.KeyRight || key == "+":
			m.adjustSleepHoursLocked(0.5)
		case msg.Type == tea.KeyBackspace || msg.Type == tea.KeyCtrlH || msg.Type == tea.KeyDelete || msg.Type == tea.KeyCtrlU:
			m.sleepHoursInput.HandleKey(msg)
			m.healthFormDirty = true
		case msg.Type == tea.KeyRunes && len(msg.Runes) == 1 && !msg.Alt:
			r := msg.Runes[0]
			if r == ',' {
				r = '.'
			}
			if (r >= '0' && r <= '9') || r == '.' {
				m.sleepHoursInput.HandleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
				m.healthFormDirty = true
			}
		}

	case healthFieldSleepQuality:
		m.handleScaleKeyLocked(&m.sleepQuality, msg)

	case healthFieldEnergyLevel:
		m.handleScaleKeyLocked(&m.energyLevel, msg)

	case healthFieldMoodScore:
		m.handleScaleKeyLocked(&m.moodScore, msg)

	case healthFieldMedication:
		switch {
		case key == "s" || key == "S" || key == "y" || key == "1":
			m.medicationTaken = true
			m.healthFormDirty = true
		case key == "n" || key == "N" || key == "0":
			m.medicationTaken = false
			m.healthFormDirty = true
		case msg.Type == tea.KeySpace || msg.Type == tea.KeyLeft || msg.Type == tea.KeyRight:
			m.medicationTaken = !m.medicationTaken
			m.healthFormDirty = true
		}

	case healthFieldNotes:
		if m.healthNotesInput.HandleKey(msg) {
			m.healthFormDirty = true
		}

	case healthFieldSave:
		if msg.Type == tea.KeySpace {
			return m.submitPersonalHealthLocked()
		}
	}

	m.mu.Unlock()
	return nil
}

// handleScaleKeyLocked ajusta campos de escala 1 a 5 (qualidade do sono, energia e humor) via setas, +/-, h/l ou dígitos 1..5.
func (m *Module) handleScaleKeyLocked(target *int, msg tea.KeyMsg) {
	key := msg.String()
	switch {
	case msg.Type == tea.KeyLeft || key == "-" || key == "h":
		if *target > 1 {
			*target--
			m.healthFormDirty = true
		}
	case msg.Type == tea.KeyRight || key == "+" || key == "l":
		if *target < 5 {
			*target++
			m.healthFormDirty = true
		}
	case len(key) == 1 && key[0] >= '1' && key[0] <= '5':
		*target = int(key[0] - '0')
		m.healthFormDirty = true
	}
}

// adjustSleepHoursLocked incrementa ou decrementa o campo de horas de sono dentro do intervalo [0, 24].
func (m *Module) adjustSleepHoursLocked(delta float64) {
	raw := strings.ReplaceAll(strings.TrimSpace(m.sleepHoursInput.Value()), ",", ".")
	val, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		val = 7.0
	}
	val += delta
	if val < 0 {
		val = 0
	}
	if val > 24 {
		val = 24
	}
	m.sleepHoursInput.SetValue(fmt.Sprintf("%.1f", val))
	m.healthFormDirty = true
}

// submitPersonalHealthLocked valida o formulário de saúde pessoal (com m.mu mantido),
// libera o mutex e retorna savePersonalHealthCmd para persistência fora do cofre clínico (RF-PSI-05).
func (m *Module) submitPersonalHealthLocked() tea.Cmd {
	rawSleep := strings.ReplaceAll(strings.TrimSpace(m.sleepHoursInput.Value()), ",", ".")
	sleepHours, err := strconv.ParseFloat(rawSleep, 64)
	if err != nil || sleepHours < 0 || sleepHours > 24 {
		m.healthErrMsg = "Horas de sono invalidas (use 0.0 a 24.0)"
		m.mu.Unlock()
		return nil
	}

	entry := contracts.HealthPersonalLog{
		Date:            m.nowFn().Format("2006-01-02"),
		SleepHours:      sleepHours,
		SleepQuality:    clampInt(m.sleepQuality, 1, 5),
		EnergyLevel:     clampInt(m.energyLevel, 1, 5),
		MoodScore:       clampInt(m.moodScore, 1, 5),
		MedicationTaken: m.medicationTaken,
		Notes:           strings.TrimSpace(m.healthNotesInput.Value()),
	}
	m.healthErrMsg = ""
	m.healthStatusMsg = "Salvando registro de saude..."
	m.mu.Unlock()
	return m.savePersonalHealthCmd(entry)
}

// openPersonalViewLocked abre o submódulo Minha Saúde Pessoal preservando edições não salvas (RF-PSI-05).
func (m *Module) openPersonalViewLocked(fromUnlocked bool) {
	m.personalView = true
	m.personalFromUnlocked = fromUnlocked
	m.healthFocusField = healthFieldSleepHours
	m.healthErrMsg = ""
	m.healthStatusMsg = ""
	if !m.healthFormDirty {
		m.populateHealthFormFromLogLocked(m.todayHealthLog)
	}
}

// populateHealthFormFromLogLocked preenche o formulário pessoal com o registro de hoje ou valores padrão.
func (m *Module) populateHealthFormFromLogLocked(log *contracts.HealthPersonalLog) {
	if log == nil {
		m.sleepHoursInput.SetValue("7.0")
		m.sleepQuality = 3
		m.energyLevel = 3
		m.moodScore = 3
		m.medicationTaken = false
		m.healthNotesInput.ZeroAndClear()
		return
	}
	m.sleepHoursInput.SetValue(fmt.Sprintf("%.1f", log.SleepHours))
	m.sleepQuality = clampInt(log.SleepQuality, 1, 5)
	m.energyLevel = clampInt(log.EnergyLevel, 1, 5)
	m.moodScore = clampInt(log.MoodScore, 1, 5)
	m.medicationTaken = log.MedicationTaken
	m.healthNotesInput.SetValue(log.Notes)
}

// --- Gerenciamento do Cofre Clínico e Estado de Privacidade ---

// checkVaultStatus consulta o estado atual do cofre em modo fail-closed:
// quando m.vault é nil, retorna VaultDiskMissing impedindo qualquer acesso clínico (RF-PSI-01).
func (m *Module) checkVaultStatus() contracts.VaultStatus {
	if m.vault == nil {
		return contracts.VaultDiskMissing
	}
	return m.vault.Status()
}

// syncVaultState reconcilia a interface com o estado real do cofre (incluindo auto-lock
// de 5 minutos em Vault.Status() ou desmontagem de /mnt/cofre_clinico), zerando
// imediatamente os dados clínicos (e senha se o disco sumir) sempre que não estiver VaultUnlocked (RF-PSI-01, RF-PSI-03).
func (m *Module) syncVaultState() (contracts.VaultStatus, bool) {
	status := m.checkVaultStatus()
	m.mu.Lock()
	defer m.mu.Unlock()

	if status != contracts.VaultUnlocked {
		if status == contracts.VaultDiskMissing {
			m.wipeClinicalStateLocked()
		} else {
			m.wipeClinicalDataLocked()
		}
		m.savingSession = false
		m.tickArmed = false
		m.lockedByEvent = false
		return status, false
	}
	if m.lockedByEvent {
		m.wipeClinicalDataLocked()
		m.savingSession = false
		m.tickArmed = false
		return status, false
	}
	return status, true
}

// vaultTickCmd agenda uma verificação periódica de status do cofre (1s padrão)
// enquanto estiver VaultUnlocked para disparar auto-lock mesmo sem interação (RF-PSI-03).
func (m *Module) vaultTickCmd() tea.Cmd {
	if m.vault == nil {
		return nil
	}
	m.mu.Lock()
	if m.tickArmed {
		m.mu.Unlock()
		return nil
	}
	m.tickArmed = true
	interval := m.tickInterval
	if interval <= 0 {
		interval = time.Second
	}
	m.mu.Unlock()

	return tea.Tick(interval, func(t time.Time) tea.Msg {
		return vaultTickMsg(t)
	})
}

// handleVaultLockedEvent reage ao evento contracts.EvtVaultLocked zerando toda a
// memória clínica imediatamente e preservando o formulário pessoal não clínico aberto (RF-PSI-03, RF-PSI-05, RF-CORE-04).
func (m *Module) handleVaultLockedEvent() {
	m.mu.Lock()
	m.wipeClinicalStateLocked()
	m.lockedByEvent = true
	m.lockNotified = true
	m.savingSession = false
	m.tickArmed = false
	m.personalFromUnlocked = false
	m.mu.Unlock()
}

// lockVaultNow executa o bloqueio manual imediato (Ctrl+L): zera buffers em RAM,
// fecha o cofre via Vault.Lock() e só publica contracts.EvtVaultLocked se o próprio
// cofre ainda não tiver emitido o evento ao EventBus (RF-PSI-03).
func (m *Module) lockVaultNow() {
	m.mu.Lock()
	m.wipeClinicalStateLocked()
	m.personalView = false
	m.personalFromUnlocked = false
	m.unlockErr = ""
	m.savingSession = false
	m.tickArmed = false
	m.lockNotified = false
	m.mu.Unlock()

	if m.vault != nil {
		m.vault.Lock()
	}

	m.mu.Lock()
	alreadyNotified := m.lockNotified
	m.mu.Unlock()

	if !alreadyNotified && m.bus != nil {
		m.bus.Publish(contracts.DomainEvent{
			Topic:     contracts.EvtVaultLocked,
			Source:    contracts.ModHealthPsi,
			Timestamp: m.nowFn(),
		})
	}
}

// wipeClinicalState zera toda a memória clínica e o estado de senha sob proteção de mutex (RF-PSI-03).
func (m *Module) wipeClinicalState() {
	m.mu.Lock()
	m.wipeClinicalStateLocked()
	m.mu.Unlock()
}

// wipeClinicalStateLocked limpa dados clínicos e zera buffers/flags de senha (exige m.mu mantido).
func (m *Module) wipeClinicalStateLocked() {
	m.wipeClinicalDataLocked()
	m.passwordInput.ZeroAndClear()
	m.passwordFocused = false
	m.unlocking = false
}

// wipeClinicalDataLocked sobrescreve slices de pacientes e sessões, zera inputs/editores
// sensíveis e redefine o estado do Estado B para valores vazios (RF-PSI-03).
func (m *Module) wipeClinicalDataLocked() {
	for i := range m.patients {
		m.patients[i] = contracts.Patient{}
	}
	m.patients = nil
	m.selectedPatientIdx = 0

	m.clearSessionsOnlyLocked()

	m.editingSessionID = 0
	m.savingSession = false
	m.patientCodeInput.ZeroAndClear()
	m.patientStatusIdx = 0
	m.evolutionEditor.ZeroAndClear()
	m.mode = clinicalModeBrowse
	m.paneFocus = focusPatients
	m.clinicalLoaded = false
	m.clinicalStatusMsg = ""
	m.clinicalErrMsg = ""
}

// clearSessionsOnlyLocked sobrescreve o histórico de sessões carregado em RAM ao trocar de paciente ou trancar (RF-PSI-03).
func (m *Module) clearSessionsOnlyLocked() {
	for i := range m.sessions {
		m.sessions[i] = contracts.ClinicalSession{}
	}
	m.sessions = nil
	m.selectedSessionIdx = 0
	m.zenScrollOffset = 0
}

// --- Comandos Assíncronos e Handlers TEA ---

// unlockVaultCmd executa o desbloqueio assíncrono via Argon2id e carrega os
// pacientes/sessões iniciais e saúde pessoal, zerando passBytes no defer e trancando
// o cofre de volta em modo fail-closed se ListPatients falhar (RF-PSI-01, RF-PSI-02, RF-PSI-03, RNF-05).
func (m *Module) unlockVaultCmd(passBytes []byte) tea.Cmd {
	vault := m.vault
	health := m.health
	todayStr := m.nowFn().Format("2006-01-02")

	return func() tea.Msg {
		defer func() {
			for i := range passBytes {
				passBytes[i] = 0
			}
		}()

		if vault == nil {
			return vaultUnlockResultMsg{err: errors.New("cofre clinico nao configurado")}
		}
		if err := vault.Unlock(string(passBytes)); err != nil {
			return vaultUnlockResultMsg{err: err}
		}

		vault.TouchActivity()
		patients, err := vault.ListPatients()
		if err != nil {
			vault.Lock()
			return vaultUnlockResultMsg{err: err}
		}

		var sessions []contracts.ClinicalSession
		if len(patients) > 0 {
			sessions, _ = vault.ListSessions(patients[0].ID)
		}

		var recent []contracts.HealthPersonalLog
		var today *contracts.HealthPersonalLog
		if health != nil {
			recent, _ = health.ListRecentHealthLogs(7)
			today, _ = health.GetHealthLogByDate(todayStr)
		}

		return vaultUnlockResultMsg{
			patients:     patients,
			sessions:     sessions,
			recentHealth: recent,
			todayHealth:  today,
		}
	}
}

// handleUnlockResult processa o resultado do desbloqueio, revalidando fail-closed
// se o cofre continua VaultUnlocked antes de popular pacientes e sessões em RAM (RF-PSI-01, RF-PSI-03).
func (m *Module) handleUnlockResult(msg vaultUnlockResultMsg) tea.Cmd {
	if msg.err != nil {
		for i := range msg.patients {
			msg.patients[i] = contracts.Patient{}
		}
		for i := range msg.sessions {
			msg.sessions[i] = contracts.ClinicalSession{}
		}
		status := m.checkVaultStatus()
		m.mu.Lock()
		m.unlocking = false
		m.passwordInput.ZeroAndClear()
		m.passwordFocused = status == contracts.VaultLocked
		m.unlockErr = sanitizeRNF02(msg.err.Error())
		m.mu.Unlock()
		return nil
	}

	// Revalida se o cofre permanece destrancado antes de preencher a memória clínica.
	if m.checkVaultStatus() != contracts.VaultUnlocked {
		for i := range msg.patients {
			msg.patients[i] = contracts.Patient{}
		}
		for i := range msg.sessions {
			msg.sessions[i] = contracts.ClinicalSession{}
		}
		m.wipeClinicalState()
		return nil
	}

	m.mu.Lock()
	m.unlocking = false
	m.unlockErr = ""
	m.lockedByEvent = false
	m.passwordInput.ZeroAndClear()
	m.passwordFocused = false
	m.patients = append([]contracts.Patient(nil), msg.patients...)
	m.selectedPatientIdx = 0
	m.sessions = append([]contracts.ClinicalSession(nil), msg.sessions...)
	m.selectedSessionIdx = 0
	m.zenScrollOffset = 0
	m.clinicalLoaded = true
	m.clinicalErrMsg = ""
	m.clinicalStatusMsg = "Cofre aberto"
	if msg.recentHealth != nil {
		m.recentHealthLogs = append([]contracts.HealthPersonalLog(nil), msg.recentHealth...)
	}
	if msg.todayHealth != nil {
		cp := *msg.todayHealth
		m.todayHealthLog = &cp
	}
	m.healthLoaded = true
	m.mu.Unlock()
	return m.vaultTickCmd()
}

// loadClinicalDataCmd consulta pacientes e sessões iniciais em background apenas
// quando o cofre está estritamente VaultUnlocked (RF-PSI-01, RNF-05).
func (m *Module) loadClinicalDataCmd() tea.Cmd {
	vault := m.vault
	return func() tea.Msg {
		if vault == nil || vault.Status() != contracts.VaultUnlocked {
			return clinicalDataLoadedMsg{}
		}
		patients, err := vault.ListPatients()
		if err != nil {
			return clinicalDataLoadedMsg{err: err}
		}
		var sessions []contracts.ClinicalSession
		if len(patients) > 0 {
			sessions, err = vault.ListSessions(patients[0].ID)
			if err != nil {
				return clinicalDataLoadedMsg{patients: patients, err: err}
			}
		}
		return clinicalDataLoadedMsg{patients: patients, sessions: sessions}
	}
}

// zeroPatients sobrescreve todos os registros de pacientes antes de descartar a slice (RF-PSI-03).
func zeroPatients(patients []contracts.Patient) {
	for i := range patients {
		patients[i] = contracts.Patient{}
	}
}

// zeroSessions sobrescreve todas as sessões e evoluções clínicas antes de descartar a slice (RF-PSI-03).
func zeroSessions(sessions []contracts.ClinicalSession) {
	for i := range sessions {
		sessions[i] = contracts.ClinicalSession{}
	}
}

// handleClinicalDataLoaded atualiza a lista de pacientes somente se o cofre seguir
// aberto, zerando a mensagem em caso de bloqueio/auto-lock ocorrido durante a carga (RF-PSI-03).
func (m *Module) handleClinicalDataLoaded(msg clinicalDataLoadedMsg) tea.Cmd {
	status, open := m.syncVaultState()
	_ = status
	if !open {
		zeroPatients(msg.patients)
		zeroSessions(msg.sessions)
		return nil
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	if msg.err != nil {
		zeroPatients(msg.patients)
		zeroSessions(msg.sessions)
		m.clinicalErrMsg = sanitizeRNF02(msg.err.Error())
		return nil
	}

	var prevPID int64
	if m.selectedPatientIdx >= 0 && m.selectedPatientIdx < len(m.patients) {
		prevPID = m.patients[m.selectedPatientIdx].ID
	}

	m.patients = append([]contracts.Patient(nil), msg.patients...)
	m.clinicalLoaded = true
	m.clinicalErrMsg = ""

	if len(m.patients) == 0 {
		zeroSessions(msg.sessions)
		m.selectedPatientIdx = 0
		m.clearSessionsOnlyLocked()
		return nil
	}

	newIdx := 0
	if prevPID > 0 {
		for i, p := range m.patients {
			if p.ID == prevPID {
				newIdx = i
				break
			}
		}
	}
	m.selectedPatientIdx = newIdx
	if newIdx == 0 {
		m.sessions = append([]contracts.ClinicalSession(nil), msg.sessions...)
		if m.selectedSessionIdx >= len(m.sessions) {
			m.selectedSessionIdx = 0
		}
		return nil
	}

	zeroSessions(msg.sessions)
	targetPID := m.patients[newIdx].ID
	m.sessionsReqSeq++
	seq := m.sessionsReqSeq
	return m.loadSessionsWithSeqCmd(targetPID, seq)
}

// loadSessionsCmd carrega assincronamente as sessões clínicas de patientID quando VaultUnlocked (RF-PSI-04, RNF-05).
func (m *Module) loadSessionsCmd(patientID int64) tea.Cmd {
	m.mu.Lock()
	m.sessionsReqSeq++
	seq := m.sessionsReqSeq
	m.mu.Unlock()
	return m.loadSessionsWithSeqCmd(patientID, seq)
}

// loadSessionsWithSeqCmd executa vault.ListSessions etiquetando a resposta com seq para descarte de respostas antigas (RNF-05).
func (m *Module) loadSessionsWithSeqCmd(patientID int64, seq uint64) tea.Cmd {
	vault := m.vault
	return func() tea.Msg {
		if vault == nil || vault.Status() != contracts.VaultUnlocked {
			return sessionsLoadedMsg{seq: seq, patientID: patientID}
		}
		sessions, err := vault.ListSessions(patientID)
		return sessionsLoadedMsg{
			seq:       seq,
			patientID: patientID,
			sessions:  sessions,
			err:       err,
		}
	}
}

// handleSessionsLoaded aplica as sessões carregadas apenas se o cofre permanecer
// aberto, a requisição for a mais recente (seq) e o paciente ainda estiver selecionado (RF-PSI-03, RF-PSI-04, RNF-05).
func (m *Module) handleSessionsLoaded(msg sessionsLoadedMsg) tea.Cmd {
	_, open := m.syncVaultState()
	if !open {
		zeroSessions(msg.sessions)
		return nil
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	if (msg.seq != 0 && msg.seq != m.sessionsReqSeq) ||
		m.selectedPatientIdx < 0 || m.selectedPatientIdx >= len(m.patients) ||
		m.patients[m.selectedPatientIdx].ID != msg.patientID {
		zeroSessions(msg.sessions)
		return nil
	}

	if msg.err != nil {
		zeroSessions(msg.sessions)
		m.clinicalErrMsg = sanitizeRNF02(msg.err.Error())
		return nil
	}

	m.sessions = append([]contracts.ClinicalSession(nil), msg.sessions...)
	m.selectedSessionIdx = 0
	m.zenScrollOffset = 0
	return nil
}

// createPatientCmd cadastra assincronamente um novo paciente por código identificador no cofre (RF-PSI-04, RNF-05).
func (m *Module) createPatientCmd(codeAlias, status string) tea.Cmd {
	vault := m.vault
	return func() tea.Msg {
		if vault == nil || vault.Status() != contracts.VaultUnlocked {
			return patientCreatedMsg{err: errors.New("cofre trancado")}
		}
		created, err := vault.CreatePatient(codeAlias, status)
		if err != nil {
			return patientCreatedMsg{err: err}
		}
		patients, listErr := vault.ListPatients()
		if listErr != nil {
			patients = []contracts.Patient{created}
		}
		return patientCreatedMsg{
			patient:  created,
			patients: patients,
		}
	}
}

// handlePatientCreated atualiza a lista em memória após criação do paciente,
// preservando eventual edição de evolução clínica em andamento sem perder sessão/editor (RF-PSI-04).
func (m *Module) handlePatientCreated(msg patientCreatedMsg) tea.Cmd {
	_, open := m.syncVaultState()
	if !open {
		msg.patient = contracts.Patient{}
		zeroPatients(msg.patients)
		return nil
	}

	m.mu.Lock()
	if msg.err != nil {
		msg.patient = contracts.Patient{}
		zeroPatients(msg.patients)
		m.clinicalErrMsg = sanitizeRNF02(msg.err.Error())
		m.clinicalStatusMsg = ""
		m.mu.Unlock()
		return nil
	}

	if m.mode == clinicalModeEditEvolution {
		var editingPID int64
		if m.selectedPatientIdx >= 0 && m.selectedPatientIdx < len(m.patients) {
			editingPID = m.patients[m.selectedPatientIdx].ID
		}
		m.patients = append([]contracts.Patient(nil), msg.patients...)
		if editingPID != 0 {
			for i, p := range m.patients {
				if p.ID == editingPID {
					m.selectedPatientIdx = i
					break
				}
			}
		}
		m.clinicalStatusMsg = fmt.Sprintf("Paciente %s criado", sanitizeRNF02(msg.patient.CodeAlias))
		msg.patient = contracts.Patient{}
		m.mu.Unlock()
		return nil
	}

	m.patients = append([]contracts.Patient(nil), msg.patients...)
	m.selectedPatientIdx = 0
	for i, p := range m.patients {
		if p.ID == msg.patient.ID || (msg.patient.ID == 0 && p.CodeAlias == msg.patient.CodeAlias) {
			m.selectedPatientIdx = i
			break
		}
	}
	m.clearSessionsOnlyLocked()
	m.clinicalErrMsg = ""
	m.clinicalStatusMsg = fmt.Sprintf("Paciente %s criado", sanitizeRNF02(msg.patient.CodeAlias))
	pid := msg.patient.ID
	m.mu.Unlock()

	return m.loadSessionsCmd(pid)
}

// saveSessionCmd persiste ou atualiza assincronamente uma sessão clínica no cofre
// criptografado apenas quando VaultUnlocked, recarregando o histórico do paciente (RF-PSI-04, RNF-05).
func (m *Module) saveSessionCmd(sess contracts.ClinicalSession, isNew bool) tea.Cmd {
	vault := m.vault
	return func() tea.Msg {
		if vault == nil || vault.Status() != contracts.VaultUnlocked {
			return sessionSavedMsg{err: errors.New("cofre trancado")}
		}
		saved, err := vault.SaveSession(sess)
		if err != nil {
			return sessionSavedMsg{err: err}
		}
		sessions, listErr := vault.ListSessions(saved.PatientID)
		if listErr != nil {
			sessions = []contracts.ClinicalSession{saved}
		}
		return sessionSavedMsg{
			saved:    saved,
			sessions: sessions,
			isNew:    isNew,
		}
	}
}

// handleSessionSaved atualiza a sessão selecionada e o status após persistência,
// zerando e fechando o editor apenas quando SaveSession concluir sem erro, ou mantendo
// o rascunho aberto em caso de falha para evitar perda de notas (RF-PSI-03, RF-PSI-04).
func (m *Module) handleSessionSaved(msg sessionSavedMsg) tea.Cmd {
	_, open := m.syncVaultState()
	if !open {
		msg.saved = contracts.ClinicalSession{}
		zeroSessions(msg.sessions)
		return nil
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	m.savingSession = false

	if msg.err != nil {
		msg.saved = contracts.ClinicalSession{}
		zeroSessions(msg.sessions)
		m.clinicalErrMsg = sanitizeRNF02(msg.err.Error())
		m.clinicalStatusMsg = ""
		return nil
	}

	if m.selectedPatientIdx < 0 || m.selectedPatientIdx >= len(m.patients) ||
		m.patients[m.selectedPatientIdx].ID != msg.saved.PatientID {
		msg.saved = contracts.ClinicalSession{}
		zeroSessions(msg.sessions)
		if !msg.isNew && m.mode == clinicalModeEditEvolution {
			m.evolutionEditor.ZeroAndClear()
			m.editingSessionID = 0
			m.mode = clinicalModeBrowse
		}
		return nil
	}

	if !msg.isNew && m.mode == clinicalModeEditEvolution {
		m.evolutionEditor.ZeroAndClear()
		m.editingSessionID = 0
		m.mode = clinicalModeBrowse
	}

	m.sessions = append([]contracts.ClinicalSession(nil), msg.sessions...)
	for i, s := range m.sessions {
		if s.ID == msg.saved.ID {
			m.selectedSessionIdx = i
			break
		}
	}
	if msg.isNew {
		m.zenScrollOffset = 0
		m.clinicalStatusMsg = fmt.Sprintf("Nova sessao registrada (%s)", sanitizeRNF02(msg.saved.SessionDate))
	} else {
		m.clinicalStatusMsg = "Sessao clinica salva"
	}
	m.clinicalErrMsg = ""
	return nil
}

// loadPersonalHealthCmd busca em background os últimos 7 dias e o registro de hoje
// do PersonalHealthStore em core.db com número de sequência contra respostas atrasadas (RF-PSI-05, RNF-05).
func (m *Module) loadPersonalHealthCmd() tea.Cmd {
	m.mu.Lock()
	m.healthReqSeq++
	seq := m.healthReqSeq
	m.mu.Unlock()

	health := m.health
	todayStr := m.nowFn().Format("2006-01-02")
	return func() tea.Msg {
		if health == nil {
			return healthLoadedMsg{seq: seq}
		}
		recent, err := health.ListRecentHealthLogs(7)
		if err != nil {
			return healthLoadedMsg{seq: seq, err: err}
		}
		today, err := health.GetHealthLogByDate(todayStr)
		if err != nil {
			return healthLoadedMsg{seq: seq, recent: recent, err: err}
		}
		return healthLoadedMsg{seq: seq, recent: recent, today: today}
	}
}

// handleHealthLoaded atualiza o cache dos últimos 7 dias ignorando respostas fora de ordem
// e preenche o formulário pessoal caso o usuário ainda não tenha iniciado edições locais (RF-PSI-05, RNF-05).
func (m *Module) handleHealthLoaded(msg healthLoadedMsg) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if msg.seq != 0 && msg.seq != m.healthReqSeq {
		return
	}

	if msg.err != nil {
		m.healthErrMsg = sanitizeRNF02(msg.err.Error())
		return
	}

	m.recentHealthLogs = append([]contracts.HealthPersonalLog(nil), msg.recent...)
	if msg.today != nil {
		cp := *msg.today
		m.todayHealthLog = &cp
	} else {
		m.todayHealthLog = nil
		todayStr := m.nowFn().Format("2006-01-02")
		for i := range m.recentHealthLogs {
			if m.recentHealthLogs[i].Date == todayStr {
				cp := m.recentHealthLogs[i]
				m.todayHealthLog = &cp
				break
			}
		}
	}
	m.healthLoaded = true
	if !m.healthFormDirty {
		m.populateHealthFormFromLogLocked(m.todayHealthLog)
	}
}

// savePersonalHealthCmd grava assincronamente o registro pessoal no PersonalHealthStore
// e publica contracts.EvtHealthEnergyLogged no EventBus para ajustar a carga TDAH (RF-PSI-05, RF-CORE-04, RNF-05).
func (m *Module) savePersonalHealthCmd(entry contracts.HealthPersonalLog) tea.Cmd {
	health := m.health
	bus := m.bus
	now := m.nowFn()
	return func() tea.Msg {
		if health == nil {
			return healthSavedMsg{err: errors.New("armazenamento de saude pessoal nao configurado")}
		}
		saved, err := health.UpsertHealthLog(entry)
		if err != nil {
			return healthSavedMsg{err: err}
		}

		if bus != nil {
			bus.Publish(contracts.DomainEvent{
				Topic:     contracts.EvtHealthEnergyLogged,
				Source:    contracts.ModHealthPsi,
				Timestamp: now,
				Payload: contracts.HealthEnergyPayload{
					Date:            saved.Date,
					SleepHours:      saved.SleepHours,
					SleepQuality:    saved.SleepQuality,
					EnergyLevel:     saved.EnergyLevel,
					MoodScore:       saved.MoodScore,
					MedicationTaken: saved.MedicationTaken,
				},
			})
		}

		recent, _ := health.ListRecentHealthLogs(7)
		return healthSavedMsg{
			saved:  saved,
			recent: recent,
		}
	}
}

// handleHealthSaved atualiza o registro do dia, o histórico semanal e a mensagem de confirmação do formulário pessoal (RF-PSI-05).
func (m *Module) handleHealthSaved(msg healthSavedMsg) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if msg.err != nil {
		m.healthErrMsg = sanitizeRNF02(msg.err.Error())
		m.healthStatusMsg = ""
		return
	}

	cp := msg.saved
	m.todayHealthLog = &cp
	if len(msg.recent) > 0 {
		m.recentHealthLogs = append([]contracts.HealthPersonalLog(nil), msg.recent...)
	} else {
		m.recentHealthLogs = upsertLocalRecentLog(m.recentHealthLogs, msg.saved)
	}
	m.healthLoaded = true
	m.healthFormDirty = false
	m.healthErrMsg = ""
	m.healthStatusMsg = "Saude pessoal registrada (notificado ao foco TDAH)"
	m.populateHealthFormFromLogLocked(m.todayHealthLog)
}

// upsertLocalRecentLog atualiza ou insere um registro diário mantendo ordenação por data e limite de 7 dias.
func upsertLocalRecentLog(logs []contracts.HealthPersonalLog, entry contracts.HealthPersonalLog) []contracts.HealthPersonalLog {
	out := append([]contracts.HealthPersonalLog(nil), logs...)
	for i := range out {
		if out[i].Date == entry.Date {
			out[i] = entry
			return out
		}
	}
	out = append(out, entry)
	sort.Slice(out, func(i, j int) bool {
		return out[i].Date < out[j].Date
	})
	if len(out) > 7 {
		out = out[len(out)-7:]
	}
	return out
}

// sortedHealthLogsAsc devolve cópia ordenada cronologicamente limitada aos 7 registros mais recentes.
func sortedHealthLogsAsc(logs []contracts.HealthPersonalLog) []contracts.HealthPersonalLog {
	out := append([]contracts.HealthPersonalLog(nil), logs...)
	sort.Slice(out, func(i, j int) bool {
		return out[i].Date < out[j].Date
	})
	if len(out) > 7 {
		out = out[len(out)-7:]
	}
	return out
}

// clampInt restringe v ao intervalo fechado [minVal, maxVal].
func clampInt(v, minVal, maxVal int) int {
	if v < minVal {
		return minVal
	}
	if v > maxVal {
		return maxVal
	}
	return v
}

// renderSleepSparklineAndStats gera o sparkline semanal de sono e extrai horas,
// energia e status de medicação do dia para o cartão compacto de saúde (RF-PSI-05).
func (m *Module) renderSleepSparklineAndStats(logs []contracts.HealthPersonalLog, today *contracts.HealthPersonalLog) (hoursText string, spark string, energy int, medTaken bool) {
	ordered := sortedHealthLogsAsc(logs)
	if len(ordered) > 0 {
		vals := make([]float64, 0, len(ordered))
		maxSleep := 10.0
		for _, l := range ordered {
			vals = append(vals, l.SleepHours)
			if l.SleepHours > maxSleep {
				maxSleep = l.SleepHours
			}
		}
		spark = components.RenderSparkline(vals, 0, maxSleep)
	}

	ref := today
	if ref == nil && len(ordered) > 0 {
		last := ordered[len(ordered)-1]
		if last.Date == m.nowFn().Format("2006-01-02") {
			ref = &last
		}
	}

	if ref != nil {
		hoursText = fmt.Sprintf("%.1fh", ref.SleepHours)
		energy = clampInt(ref.EnergyLevel, 0, 5)
		medTaken = ref.MedicationTaken
	} else {
		hoursText = "--"
		energy = 0
		medTaken = false
	}
	return hoursText, spark, energy, medTaken
}

// fitExactHeight normaliza a saída final da View para possuir exatamente height
// linhas e no máximo width colunas por linha sem corromper o layout (RNF-04).
func fitExactHeight(s string, width, height int) string {
	if width <= 0 || height <= 0 {
		return ""
	}
	lines := strings.Split(strings.TrimSuffix(s, "\n"), "\n")
	if len(lines) > height {
		lines = lines[:height]
	}
	for i := range lines {
		w := lipgloss.Width(lines[i])
		if w > width {
			lines[i] = components.Truncate(lines[i], width)
			w = lipgloss.Width(lines[i])
		}
		if w < width {
			lines[i] += strings.Repeat(" ", width-w)
		}
	}
	for len(lines) < height {
		lines = append(lines, strings.Repeat(" ", width))
	}
	return strings.Join(lines, "\n")
}
