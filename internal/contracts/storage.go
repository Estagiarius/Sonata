package contracts

import "time"

type VaultStatus int

const (
	VaultDiskMissing VaultStatus = iota // External disk not mounted on separate device
	VaultLocked                         // Disk mounted, waiting for master passphrase
	VaultUnlocked                       // Open and ready for clinical reads/writes
)

const (
	CtxPSI     = "PSI"
	CtxDOC     = "DOC"
	CtxDEV     = "DEV"
	CtxTDAH    = "TDAH"
	CtxPESSOAL = "PESSOAL"
)

const (
	TaskStatusInbox    = "INBOX"
	TaskStatusFocus    = "FOCUS"
	TaskStatusTodo     = "TODO"
	TaskStatusDoing    = "DOING"
	TaskStatusDone     = "DONE"
	TaskStatusZombie   = "ZOMBIE"
	TaskStatusArchived = "ARCHIVED"
)

type Patient struct {
	ID        int64
	CodeAlias string
	Status    string // "Ativo", "Pausa", "Alta"
	CreatedAt time.Time
}

type ClinicalSession struct {
	ID                   int64
	PatientID            int64
	SessionDate          string
	Attendance           bool
	EncryptedEvolutionMD string
	UpdatedAt            time.Time
}

type ClinicalVault interface {
	Status() VaultStatus
	MountPoint() string
	DeviceStatus() string
	RemainingLockSeconds() int
	Unlock(passphrase string) error
	Lock()          // Zeroes key material in memory and closes DB handle
	TouchActivity() // Resets inactivity auto-lock timer
	ListPatients() ([]Patient, error)
	CreatePatient(codeAlias, status string) (Patient, error)
	ListSessions(patientID int64) ([]ClinicalSession, error)
	SaveSession(s ClinicalSession) (ClinicalSession, error)
}

type Task struct {
	ID            int64
	Title         string
	Description   string
	Context       string // PSI|DOC|DEV|TDAH|PESSOAL
	Status        string // INBOX|FOCUS|TODO|DOING|DONE|ZOMBIE|ARCHIVED
	Priority      int
	DueDate       *time.Time
	PostponeCount int
	ParentTaskID  *int64
	CreatedAt     time.Time
}

type TaskFilter struct {
	Status       string
	Context      string
	ParentTaskID *int64
	IncludeDone  bool
}

type RoutineItem struct {
	ID        int64
	Title     string
	Done      bool
	ResetDate string // YYYY-MM-DD
	SortOrder int
}

type TaskStore interface {
	CreateTask(t Task) (Task, error)
	UpdateTask(t Task) error
	GetTask(id int64) (Task, error)
	ListTasks(filter TaskFilter) ([]Task, error)
	DeleteTask(id int64) error
	IncrementPostpone(id int64) (Task, error)
	ListSubtasks(parentID int64) ([]Task, error)
	ListRoutines(today string) ([]RoutineItem, error)
	ToggleRoutine(id int64, today string) error
	ResetRoutinesIfNewDay(today string) error
	CreateRoutine(title string, today string) (RoutineItem, error)
}

type CalendarEvent struct {
	ID                 int64
	Title              string
	Context            string // PSI|DOC|DEV|TDAH|PESSOAL
	StartTime          time.Time
	EndTime            time.Time
	IsTransitionBuffer bool
	LinkedTaskID       *int64
	ICSUID             string
}

type CalendarStore interface {
	CreateEvent(ev CalendarEvent) (CalendarEvent, error)
	UpdateEvent(ev CalendarEvent) error
	DeleteEvent(id int64) error
	ListEventsBetween(start, end time.Time) ([]CalendarEvent, error)
	FindByICSUID(uid string) (*CalendarEvent, error)
}

type FileBookmark struct {
	ID        int64
	Path      string
	Alias     string
	Tags      []string
	CreatedAt time.Time
}

type BookmarkStore interface {
	AddBookmark(b FileBookmark) (FileBookmark, error)
	RemoveBookmark(id int64) error
	ListBookmarks() ([]FileBookmark, error)
}

type HealthPersonalLog struct {
	ID              int64
	Date            string // YYYY-MM-DD
	SleepHours      float64
	SleepQuality    int // 1-5
	EnergyLevel     int // 1-5
	MoodScore       int // 1-5
	MedicationTaken bool
	Notes           string
}

type PersonalHealthStore interface {
	UpsertHealthLog(log HealthPersonalLog) (HealthPersonalLog, error)
	ListRecentHealthLogs(limit int) ([]HealthPersonalLog, error)
	GetHealthLogByDate(date string) (*HealthPersonalLog, error)
}

type AcademicNode struct {
	ID       int64
	ParentID *int64
	Level    string // INST|COURSE|SUBJECT|CLASS
	Name     string
	Semester string
}

type LessonPlan struct {
	ID             int64
	ClassID        int64
	Date           string // YYYY-MM-DD
	Topic          string
	Objectives     string
	Methodology    string
	Resources      string
	DeliveredNotes string
	StopPoint      string
	NextPending    string
	Status         string // Planejada|Ministrada|Reagendada
}

type StudentGrade struct {
	ID                int64
	ClassID           int64
	StudentIdentifier string
	EvaluationName    string
	Score             float64
	Weight            float64
	Absences          int
}

type TeachingMaterial struct {
	ID        int64
	SubjectID int64
	Title     string
	FilePath  string
	Tags      []string
	CreatedAt time.Time
}

type TeachingStore interface {
	ListAcademicNodes() ([]AcademicNode, error)
	CreateAcademicNode(node AcademicNode) (AcademicNode, error)
	ListLessonPlans(classID int64) ([]LessonPlan, error)
	SaveLessonPlan(plan LessonPlan) (LessonPlan, error)
	ListStudentGrades(classID int64) ([]StudentGrade, error)
	SaveStudentGrade(grade StudentGrade) (StudentGrade, error)
	ListMaterials(subjectID int64) ([]TeachingMaterial, error)
	SaveMaterial(mat TeachingMaterial) (TeachingMaterial, error)
}

type ContextSnapshot struct {
	ProjectDir string    `json:"project_dir"`
	Branch     string    `json:"branch"`
	FilePath   string    `json:"file_path"`
	Line       int       `json:"line"`
	NextStep   string    `json:"next_step"`
	SavedAt    time.Time `json:"saved_at"`
}

type DevCard struct {
	ID                  int64
	RepoPath            string
	Title               string
	Column              string // BACKLOG|FOCUS|REVIEW|DONE
	Priority            int
	Branch              string
	ContextSnapshotJSON string
	CreatedAt           time.Time
}

type CodeSnippet struct {
	ID        int64
	Title     string
	Language  string
	Tags      []string
	Code      string
	Summary   string
	CreatedAt time.Time
}

type CodingStore interface {
	ListDevCards() ([]DevCard, error)
	SaveDevCard(card DevCard) (DevCard, error)
	DeleteDevCard(id int64) error
	ListSnippets(query string) ([]CodeSnippet, error)
	SaveSnippet(s CodeSnippet) (CodeSnippet, error)
	DeleteSnippet(id int64) error
}
