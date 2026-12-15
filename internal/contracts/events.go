package contracts

import "time"

// EventTopic identifica semanticamente o canal de um evento publicado no
// barramento intermodular (RF-CORE-04).
type EventTopic string

const (
	// EvtQuickCaptureCreated sinaliza que uma nova tarefa/ideia foi capturada na Inbox TDAH (RF-TDAH-01, RF-CORE-04).
	EvtQuickCaptureCreated EventTopic = "tdah.capture.created"
	// EvtTaskScheduled sinaliza que uma tarefa recebeu data/hora para criação de bloco no Calendário (RF-CORE-04).
	EvtTaskScheduled EventTopic = "task.scheduled"
	// EvtLessonCompleted sinaliza que uma aula foi marcada como ministrada para abrir o Diário de Classe (RF-CORE-04, RF-DOC-03).
	EvtLessonCompleted EventTopic = "doc.lesson.completed"
	// EvtHealthEnergyLogged sinaliza o registro diário de sono/energia em PSI para ajustar a carga sugerida no TDAH (RF-CORE-04, RF-PSI-05).
	EvtHealthEnergyLogged EventTopic = "psi.health.energy"
	// EvtVaultLocked sinaliza que o Cofre Clínico foi trancado manualmente ou por inatividade, exigindo limpeza da UI (RF-PSI-03).
	EvtVaultLocked EventTopic = "psi.vault.locked"
	// EvtEntityLinked sinaliza a criação de um novo vínculo cruzado no grafo de entidades (RF-CORE-03, RF-CORE-04).
	EvtEntityLinked EventTopic = "core.entity.linked"
	// EvtPomodoroUpdated transporta atualizações do cronômetro Pomodoro para exibição no header global (RF-TDAH-04).
	EvtPomodoroUpdated EventTopic = "tdah.pomodoro.updated"
	// EvtNavigateModule solicita ao núcleo a troca programática da aba ativa e eventual sub-ação contextual (RF-CORE-04).
	EvtNavigateModule EventTopic = "core.navigate.module"
)

// DomainEvent representa um evento de domínio trafegado pelo EventBus entre os
// módulos sem criar acoplamento direto de importação (RF-CORE-04).
type DomainEvent struct {
	// Topic define o tópico de roteamento do evento.
	Topic EventTopic
	// Source identifica o módulo que originou o evento.
	Source ModuleID
	// Timestamp registra o instante de ocorrência (preenchido pelo barramento caso zero).
	Timestamp time.Time
	// Payload carrega a estrutura tipada específica do tópico emitido.
	Payload any
}

// EventHandler define a assinatura das funções inscritas para reagir a eventos
// de um EventTopic no barramento (RF-CORE-04).
type EventHandler func(event DomainEvent)

// EventBus define o barramento pub/sub desacoplado usado para automações e
// sincronização de estado entre os módulos da TUI (RF-CORE-04).
type EventBus interface {
	// Publish publica event para todos os assinantes registrados em event.Topic.
	Publish(event DomainEvent)
	// Subscribe registra handler para receber eventos publicados no tópico informado.
	Subscribe(topic EventTopic, handler EventHandler)
}

// QuickCapturePayload transporta os dados extraídos da Captura Rápida TDAH
// (Ctrl+Space) ao emitir EvtQuickCaptureCreated (RF-TDAH-01).
type QuickCapturePayload struct {
	// TaskID é o identificador persistido da tarefa no TaskStore.
	TaskID int64
	// Title é o título limpo da tarefa após remoção das tags inline.
	Title string
	// Context indica o contexto inferido (#psi, #doc, #dev, #tdah, etc.).
	Context string
	// Today indica se o marcador @hoje/@today foi informado para agendamento imediato.
	Today bool
	// Tags lista as hashtags preservadas da captura.
	Tags []string
}

// TaskScheduledPayload transporta os dados do evento EvtTaskScheduled para
// sincronização de blocos de tempo entre TDAH e Calendário (RF-CORE-04).
type TaskScheduledPayload struct {
	// TaskID referencia a tarefa vinculada no TaskStore.
	TaskID int64
	// Title é o título exibido no bloco de agenda.
	Title string
	// Context define o contexto semântico (PSI, DOC, DEV, TDAH, PESSOAL).
	Context string
	// StartTime é o início do bloco agendado.
	StartTime time.Time
	// EndTime é o término do bloco agendado.
	EndTime time.Time
}

// LessonCompletedPayload transporta os metadados do evento EvtLessonCompleted
// quando uma aula é concluída no Calendário ou no módulo de Docência (RF-CORE-04, RF-DOC-03).
type LessonCompletedPayload struct {
	// PlanID identifica o plano de aula correspondente (0 quando desconhecido).
	PlanID int64
	// ClassID identifica a turma da disciplina associada.
	ClassID int64
	// Date registra a data/hora da aula ministrada.
	Date time.Time
	// Topic traz o tema da aula para abertura contextual no Diário de Classe.
	Topic string
}

// HealthEnergyPayload transporta o registro diário de saúde pessoal no evento
// EvtHealthEnergyLogged para adaptar metas no módulo TDAH (RF-CORE-04, RF-PSI-05).
type HealthEnergyPayload struct {
	// Date é a data do registro no formato YYYY-MM-DD.
	Date string
	// SleepHours registra a quantidade de horas dormidas.
	SleepHours float64
	// SleepQuality avalia a qualidade do sono na escala de 1 a 5.
	SleepQuality int
	// EnergyLevel indica o nível de energia percebida de 1 a 5.
	EnergyLevel int
	// MoodScore indica a pontuação de humor de 1 a 5.
	MoodScore int
	// MedicationTaken indica se a medicação diária foi registrada como tomada.
	MedicationTaken bool
}

// EntityLinkedPayload descreve uma nova aresta criada no grafo de vínculos
// cruzados e publicada via EvtEntityLinked (RF-CORE-03).
type EntityLinkedPayload struct {
	// SourceType identifica o tipo da entidade de origem (ex.: "task", "lesson").
	SourceType string
	// SourceID é o identificador textual da entidade de origem.
	SourceID string
	// TargetType identifica o tipo da entidade de destino (ex.: "event", "file").
	TargetType string
	// TargetID é o identificador textual da entidade de destino.
	TargetID string
	// Relation nomeia o relacionamento semântico entre origem e destino.
	Relation string
}

// PomodoroStatusPayload informa o estado atual do timer Pomodoro no evento
// EvtPomodoroUpdated para exibição contínua no cabeçalho e no Modo Túnel (RF-TDAH-04, RF-TDAH-05).
type PomodoroStatusPayload struct {
	// Running indica se a contagem regressiva está em andamento.
	Running bool
	// ActiveTitle exibe o título da tarefa atualmente em foco.
	ActiveTitle string
	// RemainingSecs informa os segundos restantes do ciclo atual.
	RemainingSecs int
	// TotalSecs informa a duração total configurada para o ciclo atual.
	TotalSecs int
	// Phase indica a fase corrente do ciclo ("FOCUS" ou "BREAK").
	Phase string // "FOCUS" or "BREAK"
}

// NavigateModulePayload define o destino de uma solicitação de troca de aba
// via EvtNavigateModule, permitindo automações como abrir o Diário após aula (RF-CORE-04).
type NavigateModulePayload struct {
	// Target é o ModuleID da aba de destino.
	Target ModuleID
	// SubAction informa uma sub-visão ou ação opcional ao focar o módulo (ex.: "diary").
	SubAction string
	// EntityID referencia opcionalmente o registro específico a selecionar no módulo alvo.
	EntityID string
}
