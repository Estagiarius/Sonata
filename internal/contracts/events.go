package contracts

import "time"

type EventTopic string

const (
	EvtQuickCaptureCreated EventTopic = "tdah.capture.created"
	EvtTaskScheduled       EventTopic = "task.scheduled"
	EvtLessonCompleted     EventTopic = "doc.lesson.completed"
	EvtHealthEnergyLogged  EventTopic = "psi.health.energy"
	EvtVaultLocked         EventTopic = "psi.vault.locked"
	EvtEntityLinked        EventTopic = "core.entity.linked"
	EvtPomodoroUpdated     EventTopic = "tdah.pomodoro.updated"
	EvtNavigateModule      EventTopic = "core.navigate.module"
)

type DomainEvent struct {
	Topic     EventTopic
	Source    ModuleID
	Timestamp time.Time
	Payload   any
}

type EventHandler func(event DomainEvent)

type EventBus interface {
	Publish(event DomainEvent)
	Subscribe(topic EventTopic, handler EventHandler)
}

type QuickCapturePayload struct {
	TaskID  int64
	Title   string
	Context string
	Today   bool
	Tags    []string
}

type TaskScheduledPayload struct {
	TaskID    int64
	Title     string
	Context   string
	StartTime time.Time
	EndTime   time.Time
}

type LessonCompletedPayload struct {
	PlanID  int64
	ClassID int64
	Date    time.Time
	Topic   string
}

type HealthEnergyPayload struct {
	Date            string
	SleepHours      float64
	SleepQuality    int
	EnergyLevel     int
	MoodScore       int
	MedicationTaken bool
}

type EntityLinkedPayload struct {
	SourceType string
	SourceID   string
	TargetType string
	TargetID   string
	Relation   string
}

type PomodoroStatusPayload struct {
	Running       bool
	ActiveTitle   string
	RemainingSecs int
	TotalSecs     int
	Phase         string // "FOCUS" or "BREAK"
}

type NavigateModulePayload struct {
	Target    ModuleID
	SubAction string
	EntityID  string
}
