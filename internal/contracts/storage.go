package contracts

import "time"

// VaultStatus representa o estado atual de disponibilidade e bloqueio do
// Cofre Clínico externo (RF-PSI-01, RF-PSI-02).
type VaultStatus int

const (
	// VaultDiskMissing indica que o disco externo do cofre não está montado em dispositivo distinto de "/" (RF-PSI-01).
	VaultDiskMissing VaultStatus = iota // External disk not mounted on separate device
	// VaultLocked indica que o disco está montado, mas aguarda a senha mestre para descriptografia (RF-PSI-02).
	VaultLocked // Disk mounted, waiting for master passphrase
	// VaultUnlocked indica que o cofre está aberto e pronto para leitura/escrita clínica (RF-PSI-02).
	VaultUnlocked // Open and ready for clinical reads/writes
)

// Constantes de contexto semântico compartilhadas entre tarefas, eventos e
// captura rápida (RF-CAL-02, Seção 4.2.B).
const (
	// CtxPSI identifica o domínio de Saúde e Psicologia.
	CtxPSI = "PSI"
	// CtxDOC identifica o domínio de Docência e Aulas.
	CtxDOC = "DOC"
	// CtxDEV identifica o domínio de Programação e Código.
	CtxDEV = "DEV"
	// CtxTDAH identifica o domínio de Organização Diária e TDAH.
	CtxTDAH = "TDAH"
	// CtxPESSOAL identifica compromissos e tarefas de âmbito pessoal.
	CtxPESSOAL = "PESSOAL"
)

// Constantes de ciclo de vida das tarefas utilizadas pelo módulo TDAH e pela
// Captura Rápida (RF-TDAH-01 a RF-TDAH-08).
const (
	// TaskStatusInbox marca tarefas recém-capturadas aguardando triagem (RF-TDAH-01).
	TaskStatusInbox = "INBOX"
	// TaskStatusFocus marca até 3 tarefas prioritárias em foco no dia (RF-TDAH-02).
	TaskStatusFocus = "FOCUS"
	// TaskStatusTodo marca tarefas planejadas no backlog ativo.
	TaskStatusTodo = "TODO"
	// TaskStatusDoing marca tarefas atualmente em execução.
	TaskStatusDoing = "DOING"
	// TaskStatusDone marca tarefas concluídas.
	TaskStatusDone = "DONE"
	// TaskStatusZombie marca tarefas adiadas 3 ou mais vezes (RF-TDAH-07).
	TaskStatusZombie = "ZOMBIE"
	// TaskStatusArchived marca tarefas arquivadas sem penalidade (RF-TDAH-07).
	TaskStatusArchived = "ARCHIVED"
)

// Patient representa um paciente cadastrado no Cofre Clínico isolado usando
// apenas código identificador/iniciais para minimizar exposição (RF-PSI-04).
type Patient struct {
	// ID é a chave primária do paciente no clinica.db.
	ID int64
	// CodeAlias armazena iniciais ou código identificador do paciente.
	CodeAlias string
	// Status informa a situação clínica do acompanhamento ("Ativo", "Pausa", "Alta").
	Status string // "Ativo", "Pausa", "Alta"
	// CreatedAt registra a data de criação do cadastro.
	CreatedAt time.Time
}

// ClinicalSession representa uma sessão e respectiva evolução clínica em
// Markdown armazenada exclusivamente no banco criptografado (RF-PSI-02, RF-PSI-04).
type ClinicalSession struct {
	// ID é a chave primária da sessão clínica.
	ID int64
	// PatientID referencia o paciente dono do prontuário.
	PatientID int64
	// SessionDate guarda a data da sessão (YYYY-MM-DD).
	SessionDate string
	// Attendance indica comparecimento (true) ou falta (false).
	Attendance bool
	// EncryptedEvolutionMD armazena o texto da evolução clínica em Markdown no cofre criptografado.
	EncryptedEvolutionMD string
	// UpdatedAt registra o instante da última alteração da evolução.
	UpdatedAt time.Time
}

// ClinicalVault define o contrato de acesso seguro e isolamento do banco
// clínico em /mnt/cofre_clinico/clinica.db (RF-PSI-01 a RF-PSI-04, RF-PSI-06).
type ClinicalVault interface {
	// Status retorna se o disco está ausente, trancado ou destrancado (RF-PSI-01).
	Status() VaultStatus
	// MountPoint retorna o caminho configurado do ponto de montagem clínico.
	MountPoint() string
	// DeviceStatus retorna uma descrição curta do estado do dispositivo montado para exibição na UI.
	DeviceStatus() string
	// RemainingLockSeconds retorna quantos segundos restam até o auto-lock por inatividade (RF-PSI-03).
	RemainingLockSeconds() int
	// Unlock valida a senha mestre e abre o banco clínico criptografado (RF-PSI-02).
	Unlock(passphrase string) error
	// Lock zera material de chave em memória e fecha o handle do banco clínico imediatamente (RF-PSI-03).
	Lock() // Zeroes key material in memory and closes DB handle
	// TouchActivity reinicia o temporizador de auto-lock após interação do usuário (RF-PSI-03).
	TouchActivity() // Reseta o cronômetro de auto-lock por inatividade
	// ListPatients lista os pacientes cadastrados quando o cofre está destrancado (RF-PSI-04).
	ListPatients() ([]Patient, error)
	// CreatePatient cadastra um novo paciente por código/iniciais no cofre (RF-PSI-04).
	CreatePatient(codeAlias, status string) (Patient, error)
	// ListSessions lista as evoluções clínicas de um paciente específico (RF-PSI-04).
	ListSessions(patientID int64) ([]ClinicalSession, error)
	// SaveSession cria ou atualiza uma sessão/evolução clínica no cofre criptografado (RF-PSI-04).
	SaveSession(s ClinicalSession) (ClinicalSession, error)
}

// Task representa uma tarefa ou micro-passo armazenado na tabela tasks do
// core.db, atendendo aos fluxos de Inbox, 3 Focos e Detector de Zumbis (RF-TDAH-01 a RF-TDAH-07).
type Task struct {
	// ID é a chave primária da tarefa.
	ID int64
	// Title é o resumo acionável da tarefa.
	Title string
	// Description traz detalhes adicionais da tarefa.
	Description string
	// Context define o domínio semântico (PSI|DOC|DEV|TDAH|PESSOAL).
	Context string // PSI|DOC|DEV|TDAH|PESSOAL
	// Status indica o estágio atual (INBOX|FOCUS|TODO|DOING|DONE|ZOMBIE|ARCHIVED).
	Status string // INBOX|FOCUS|TODO|DOING|DONE|ZOMBIE|ARCHIVED
	// Priority ordena a relevância da tarefa.
	Priority int
	// DueDate define o prazo opcional usado para integração com o Calendário.
	DueDate *time.Time
	// PostponeCount contabiliza quantas vezes a tarefa foi adiada (dispara badge [!] em >= 3, RF-TDAH-07).
	PostponeCount int
	// ParentTaskID vincula micro-passos à tarefa-pai quando decomposta (RF-TDAH-03).
	ParentTaskID *int64
	// CreatedAt registra o timestamp de criação.
	CreatedAt time.Time
}

// TaskFilter define os critérios opcionais de filtragem em TaskStore.ListTasks.
type TaskFilter struct {
	// Status filtra pelo estado exato da tarefa quando não vazio.
	Status string
	// Context filtra pelo domínio semântico quando não vazio.
	Context string
	// ParentTaskID filtra subtarefas de uma tarefa-pai específica.
	ParentTaskID *int64
	// IncludeDone controla se tarefas concluídas/arquivadas devem ser incluídas.
	IncludeDone bool
}

// RoutineItem representa um item de checklist de rotina recorrente com reset
// automático diário na virada da data (RF-TDAH-06).
type RoutineItem struct {
	// ID é a chave primária do item de rotina.
	ID int64
	// Title é o texto do item de verificação diária.
	Title string
	// Done indica se o item já foi marcado no dia corrente.
	Done bool
	// ResetDate guarda a data de referência (YYYY-MM-DD) do último reset.
	ResetDate string // YYYY-MM-DD
	// SortOrder define a ordem de apresentação na lista.
	SortOrder int
}

// TaskStore define o repositório de tarefas, micro-passos e rotinas diárias no
// banco core.db (RF-TDAH-01 a RF-TDAH-08).
type TaskStore interface {
	// CreateTask persiste uma nova tarefa e retorna o registro com ID preenchido.
	CreateTask(t Task) (Task, error)
	// UpdateTask atualiza os campos de uma tarefa existente.
	UpdateTask(t Task) error
	// GetTask busca uma tarefa específica pelo identificador.
	GetTask(id int64) (Task, error)
	// ListTasks retorna tarefas filtradas pelos critérios de TaskFilter.
	ListTasks(filter TaskFilter) ([]Task, error)
	// DeleteTask remove permanentemente uma tarefa pelo ID.
	DeleteTask(id int64) error
	// IncrementPostpone incrementa o contador de adiamentos e marca como ZOMBIE ao atingir o limiar (RF-TDAH-07).
	IncrementPostpone(id int64) (Task, error)
	// ListSubtasks lista os micro-passos vinculados a uma tarefa-pai (RF-TDAH-03).
	ListSubtasks(parentID int64) ([]Task, error)
	// ListRoutines retorna os itens da rotina recorrente válidos para a data today (RF-TDAH-06).
	ListRoutines(today string) ([]RoutineItem, error)
	// ToggleRoutine alterna o estado concluído de um item de rotina para a data today (RF-TDAH-06).
	ToggleRoutine(id int64, today string) error
	// ResetRoutinesIfNewDay reinicia a marcação das rotinas quando a data corrente muda (RF-TDAH-06).
	ResetRoutinesIfNewDay(today string) error
	// CreateRoutine adiciona um novo item de rotina recorrente (RF-TDAH-06).
	CreateRoutine(title string, today string) (RoutineItem, error)
}

// CalendarEvent representa um compromisso ou bloco de tempo agendado na tabela
// calendar_events, incluindo buffers de transição e vínculo opcional com tarefas (RF-CAL-01 a RF-CAL-05).
type CalendarEvent struct {
	// ID é a chave primária do evento.
	ID int64
	// Title é o título do compromisso.
	Title string
	// Context define a cor e o domínio semântico (PSI|DOC|DEV|TDAH|PESSOAL).
	Context string // PSI|DOC|DEV|TDAH|PESSOAL
	// StartTime é o início do bloco no calendário.
	StartTime time.Time
	// EndTime é o término do bloco no calendário.
	EndTime time.Time
	// IsTransitionBuffer indica se o bloco foi criado como margem de descompressão entre contextos (RF-CAL-03).
	IsTransitionBuffer bool
	// LinkedTaskID referencia opcionalmente a tarefa de origem em core.db.
	LinkedTaskID *int64
	// ICSUID guarda o UID iCalendar (RFC 5545) para deduplicação em importações/exportações .ics (RF-CAL-05).
	ICSUID string
}

// CalendarStore define a persistência de compromissos e blocos de tempo em
// core.db (RF-CAL-01 a RF-CAL-05).
type CalendarStore interface {
	// CreateEvent persiste um novo evento no calendário.
	CreateEvent(ev CalendarEvent) (CalendarEvent, error)
	// UpdateEvent atualiza horários, título ou contexto de um evento existente.
	UpdateEvent(ev CalendarEvent) error
	// DeleteEvent remove um evento pelo ID.
	DeleteEvent(id int64) error
	// ListEventsBetween consulta todos os eventos cujo intervalo intersecta [start, end].
	ListEventsBetween(start, end time.Time) ([]CalendarEvent, error)
	// FindByICSUID localiza um evento pelo UID RFC 5545 durante importação .ics (RF-CAL-05).
	FindByICSUID(uid string) (*CalendarEvent, error)
}

// FileBookmark representa um atalho virtual com tags para diretórios ou
// arquivos sem alterar o sistema de arquivos real (RF-ARQ-04).
type FileBookmark struct {
	// ID é a chave primária do bookmark.
	ID int64
	// Path é o caminho absoluto do arquivo ou diretório favoritado.
	Path string
	// Alias é o nome amigável exibido na lista de bookmarks.
	Alias string
	// Tags lista marcadores para organização e busca.
	Tags []string
	// CreatedAt registra a criação do bookmark.
	CreatedAt time.Time
}

// BookmarkStore define a persistência de tags e bookmarks virtuais do módulo
// de Arquivos (RF-ARQ-04).
type BookmarkStore interface {
	// AddBookmark salva um novo bookmark virtual no SQLite.
	AddBookmark(b FileBookmark) (FileBookmark, error)
	// RemoveBookmark exclui um bookmark pelo ID.
	RemoveBookmark(id int64) error
	// ListBookmarks retorna todos os bookmarks cadastrados.
	ListBookmarks() ([]FileBookmark, error)
}

// HealthPersonalLog representa um registro diário de saúde pessoal do próprio
// usuário (não clínico), armazenado localmente no core.db para gráficos
// sparkline e ajuste de carga TDAH (RF-PSI-05, RF-CORE-04).
type HealthPersonalLog struct {
	// ID é a chave primária do registro diário.
	ID int64
	// Date é a data do acompanhamento no formato YYYY-MM-DD.
	Date string // YYYY-MM-DD
	// SleepHours registra o total de horas dormidas.
	SleepHours float64
	// SleepQuality registra a qualidade subjetiva do sono (1 a 5).
	SleepQuality int // 1-5
	// EnergyLevel registra o nível de energia (1 a 5).
	EnergyLevel int // 1-5
	// MoodScore registra o humor percebido (1 a 5).
	MoodScore int // 1-5
	// MedicationTaken indica adesão à medicação no dia.
	MedicationTaken bool
	// Notes guarda observações livres de sintomas físicos/mentais.
	Notes string
}

// PersonalHealthStore define a persistência do rastreador de saúde pessoal em
// core.db, separada do Cofre Clínico (RF-PSI-05).
type PersonalHealthStore interface {
	// UpsertHealthLog cria ou atualiza o registro da data informada.
	UpsertHealthLog(log HealthPersonalLog) (HealthPersonalLog, error)
	// ListRecentHealthLogs retorna os registros mais recentes até limit dias para renderização de sparklines.
	ListRecentHealthLogs(limit int) ([]HealthPersonalLog, error)
	// GetHealthLogByDate busca o registro exato de uma data YYYY-MM-DD.
	GetHealthLogByDate(date string) (*HealthPersonalLog, error)
}

// AcademicNode representa um nó da árvore hierárquica acadêmica:
// Instituição -> Curso -> Disciplina -> Turma (RF-DOC-01).
type AcademicNode struct {
	// ID é a chave primária do nó acadêmico.
	ID int64
	// ParentID aponta para o nó superior na hierarquia (nil na raiz INST).
	ParentID *int64
	// Level define o nível hierárquico ("INST", "COURSE", "SUBJECT" ou "CLASS").
	Level string // INST|COURSE|SUBJECT|CLASS
	// Name é o nome da instituição, curso, disciplina ou turma.
	Name string
	// Semester identifica o período letivo (aplicável principalmente em turmas).
	Semester string
}

// LessonPlan representa um plano de aula e o registro pós-aula do Diário de
// Classe vinculados a uma turma (RF-DOC-02, RF-DOC-03).
type LessonPlan struct {
	// ID é a chave primária do plano de aula.
	ID int64
	// ClassID referencia a turma na tabela academic_hierarchy.
	ClassID int64
	// Date é a data prevista ou ministrada (YYYY-MM-DD).
	Date string // YYYY-MM-DD
	// Topic descreve o tema central da aula.
	Topic string
	// Objectives lista os objetivos de aprendizagem.
	Objectives string
	// Methodology descreve a abordagem didática prevista.
	Methodology string
	// Resources lista slides, exercícios e materiais necessários.
	Resources string
	// DeliveredNotes registra o conteúdo efetivamente ministrado no Diário (RF-DOC-03).
	DeliveredNotes string
	// StopPoint registra onde a explicação parou na aula (RF-DOC-03).
	StopPoint string
	// NextPending registra pendências para a aula seguinte (RF-DOC-03).
	NextPending string
	// Status informa a situação da aula ("Planejada", "Ministrada" ou "Reagendada").
	Status string // Planejada|Ministrada|Reagendada
}

// StudentGrade representa um lançamento na planilha TUI de notas e faltas de
// uma turma, usada para médias ponderadas e alertas (RF-DOC-04).
type StudentGrade struct {
	// ID é a chave primária do lançamento de nota.
	ID int64
	// ClassID referencia a turma associada.
	ClassID int64
	// StudentIdentifier identifica o estudante na turma.
	StudentIdentifier string
	// EvaluationName nomeia a avaliação (ex.: "P1", "P2", "Trabalho").
	EvaluationName string
	// Score guarda a nota obtida na avaliação.
	Score float64
	// Weight guarda o peso da avaliação para cálculo da média ponderada.
	Weight float64
	// Absences registra o número de faltas acumuladas.
	Absences int
}

// TeachingMaterial representa um material didático indexado por disciplina e
// tags para reutilização entre semestres (RF-DOC-05).
type TeachingMaterial struct {
	// ID é a chave primária do material indexado.
	ID int64
	// SubjectID referencia a disciplina dona do material.
	SubjectID int64
	// Title é o título descritivo do material.
	Title string
	// FilePath é o caminho local para o slide, lista ou prova.
	FilePath string
	// Tags lista assuntos para busca e filtragem.
	Tags []string
	// CreatedAt registra quando o material foi catalogado.
	CreatedAt time.Time
}

// TeachingStore define a persistência da hierarquia acadêmica, planos de aula,
// diário, planilha de notas e repositório de materiais (RF-DOC-01 a RF-DOC-05).
type TeachingStore interface {
	// ListAcademicNodes retorna todos os nós da hierarquia acadêmica.
	ListAcademicNodes() ([]AcademicNode, error)
	// CreateAcademicNode cria um novo nó na árvore acadêmica.
	CreateAcademicNode(node AcademicNode) (AcademicNode, error)
	// ListLessonPlans lista os planos de aula vinculados à turma classID.
	ListLessonPlans(classID int64) ([]LessonPlan, error)
	// SaveLessonPlan cria ou atualiza um plano de aula e seus dados de Diário.
	SaveLessonPlan(plan LessonPlan) (LessonPlan, error)
	// ListStudentGrades lista os lançamentos de notas e faltas da turma classID.
	ListStudentGrades(classID int64) ([]StudentGrade, error)
	// SaveStudentGrade cria ou atualiza a nota/frequência de um aluno na planilha.
	SaveStudentGrade(grade StudentGrade) (StudentGrade, error)
	// ListMaterials lista os materiais didáticos catalogados para a disciplina subjectID.
	ListMaterials(subjectID int64) ([]TeachingMaterial, error)
	// SaveMaterial cadastra ou atualiza um material didático no repositório.
	SaveMaterial(mat TeachingMaterial) (TeachingMaterial, error)
}

// ContextSnapshot registra o estado salvo de troca de contexto em uma tarefa
// de programação para retomada imediata sem custo cognitivo (RF-DEV-02).
type ContextSnapshot struct {
	// ProjectDir é o diretório raiz do repositório em edição.
	ProjectDir string `json:"project_dir"`
	// Branch é o nome do branch Git ativo no momento da pausa.
	Branch string `json:"branch"`
	// FilePath é o caminho do arquivo que estava em edição.
	FilePath string `json:"file_path"`
	// Line é o número da linha onde o cursor estava posicionado.
	Line int `json:"line"`
	// NextStep resume o próximo passo lógico ao retomar a tarefa.
	NextStep string `json:"next_step"`
	// SavedAt registra o instante em que o snapshot foi capturado.
	SavedAt time.Time `json:"saved_at"`
}

// DevCard representa um cartão do quadro Kanban técnico do módulo DEV
// (RF-DEV-01, RF-DEV-02).
type DevCard struct {
	// ID é a chave primária do cartão Kanban.
	ID int64
	// RepoPath vincula o cartão ao diretório do repositório Git.
	RepoPath string
	// Title é o título da tarefa técnica.
	Title string
	// Column identifica a coluna do Kanban ("BACKLOG", "FOCUS", "REVIEW" ou "DONE").
	Column string // BACKLOG|FOCUS|REVIEW|DONE
	// Priority ordena a prioridade relativa na coluna.
	Priority int
	// Branch armazena o branch Git associado ao cartão.
	Branch string
	// ContextSnapshotJSON serializa o último ContextSnapshot salvo para o cartão.
	ContextSnapshotJSON string
	// CreatedAt registra a criação do cartão.
	CreatedAt time.Time
}

// CodeSnippet representa um trecho de código ou resumo conceitual salvo no
// cofre de snippets do módulo DEV (RF-DEV-04).
type CodeSnippet struct {
	// ID é a chave primária do snippet.
	ID int64
	// Title é o título pesquisável do trecho ou conceito.
	Title string
	// Language identifica a linguagem ou tecnologia (ex.: "go", "sql", "bash").
	Language string
	// Tags lista palavras-chave para filtragem.
	Tags []string
	// Code contém o código-fonte ou comando reutilizável.
	Code string
	// Summary resume a finalidade ou conceito associado ao trecho.
	Summary string
	// CreatedAt registra quando o snippet foi salvo.
	CreatedAt time.Time
}

// CodingStore define a persistência dos cartões Kanban e do cofre de snippets
// técnicos em core.db (RF-DEV-01, RF-DEV-02, RF-DEV-04).
type CodingStore interface {
	// ListDevCards lista todos os cartões do quadro Kanban técnico.
	ListDevCards() ([]DevCard, error)
	// SaveDevCard cria ou atualiza um cartão Kanban e seu snapshot de contexto.
	SaveDevCard(card DevCard) (DevCard, error)
	// DeleteDevCard remove um cartão Kanban pelo ID.
	DeleteDevCard(id int64) error
	// ListSnippets busca snippets e conceitos no cofre técnico filtrando por query.
	ListSnippets(query string) ([]CodeSnippet, error)
	// SaveSnippet cria ou atualiza um snippet técnico no cofre.
	SaveSnippet(s CodeSnippet) (CodeSnippet, error)
	// DeleteSnippet remove um snippet técnico pelo ID.
	DeleteSnippet(id int64) error
}
