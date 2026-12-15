package db

import (
	"bytes"
	"database/sql"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"tui-workspace/internal/contracts"
	"tui-workspace/internal/infra/vault"
)

// testBus é um dublê de teste thread-safe para contracts.EventBus que registra
// todos os eventos publicados e entrega notificações aos inscritos.
type testBus struct {
	mu       sync.Mutex
	handlers map[contracts.EventTopic][]contracts.EventHandler
	events   []contracts.DomainEvent
}

// newTestBus instancia um barramento de eventos em memória para os testes do pacote db.
func newTestBus() *testBus {
	return &testBus{
		handlers: make(map[contracts.EventTopic][]contracts.EventHandler),
	}
}

// Subscribe registra um handler para receber eventos de topic.
func (b *testBus) Subscribe(topic contracts.EventTopic, handler contracts.EventHandler) {
	b.mu.Lock()
	b.handlers[topic] = append(b.handlers[topic], handler)
	b.mu.Unlock()
}

// Publish armazena event no histórico e dispara os handlers inscritos fora do mutex.
func (b *testBus) Publish(event contracts.DomainEvent) {
	b.mu.Lock()
	b.events = append(b.events, event)
	hs := append([]contracts.EventHandler(nil), b.handlers[event.Topic]...)
	b.mu.Unlock()
	for _, h := range hs {
		h(event)
	}
}

// countTopic retorna quantos eventos de um tópico específico já foram publicados.
func (b *testBus) countTopic(topic contracts.EventTopic) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := 0
	for _, ev := range b.events {
		if ev.Topic == topic {
			n++
		}
	}
	return n
}

// assertASCIIOnly valida que s contém exclusivamente bytes ASCII imprimíveis (0x20..0x7E) conforme RNF-02.
func assertASCIIOnly(t *testing.T, s string) {
	t.Helper()
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] > 0x7E {
			t.Fatalf("string %q contains non-ASCII byte 0x%02X at index %d", s, s[i], i)
		}
	}
}

// TestSQLiteStoreOpenPragmasSeedAndAllInterfaces valida a abertura do core.db,
// os PRAGMAs WAL/foreign_keys/busy_timeout, a carga inicial idempotente em ASCII
// seguro (RNF-02) e o CRUD completo das interfaces TaskStore, CalendarStore,
// BookmarkStore, PersonalHealthStore, TeachingStore, CodingStore e LinkGraph.
func TestSQLiteStoreOpenPragmasSeedAndAllInterfaces(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "nested", "data", "core.db")
	store, err := OpenSQLiteStore(dbPath, "/mnt/cofre_clinico")
	if err != nil {
		t.Fatalf("OpenSQLiteStore failed: %v", err)
	}
	defer func() {
		if err := store.Close(); err != nil {
			t.Fatalf("Close failed: %v", err)
		}
	}()

	// Verifica os PRAGMAs obrigatórios (WAL, integridade referencial e timeout de contenção).
	var jm string
	if err := store.db.QueryRow(`PRAGMA journal_mode;`).Scan(&jm); err != nil {
		t.Fatalf("query journal_mode: %v", err)
	}
	if !strings.EqualFold(jm, "wal") {
		t.Fatalf("expected journal_mode=wal, got %q", jm)
	}
	var fk int
	if err := store.db.QueryRow(`PRAGMA foreign_keys;`).Scan(&fk); err != nil || fk != 1 {
		t.Fatalf("expected foreign_keys=1, got %d err=%v", fk, err)
	}
	var bt int
	if err := store.db.QueryRow(`PRAGMA busy_timeout;`).Scan(&bt); err != nil || bt != 5000 {
		t.Fatalf("expected busy_timeout=5000, got %d err=%v", bt, err)
	}

	// Verifica carga inicial idempotente e literais compatíveis com ASCII puro (RNF-02).
	if err := store.SeedDefaultsIfEmpty("2026-12-14"); err != nil {
		t.Fatalf("SeedDefaultsIfEmpty #1 failed: %v", err)
	}
	if err := store.SeedDefaultsIfEmpty("2026-12-14"); err != nil {
		t.Fatalf("SeedDefaultsIfEmpty #2 failed: %v", err)
	}

	routines, err := store.ListRoutines("2026-12-14")
	if err != nil || len(routines) == 0 {
		t.Fatalf("expected seeded routines, got len=%d err=%v", len(routines), err)
	}
	for _, r := range routines {
		assertASCIIOnly(t, r.Title)
	}

	nodes, err := store.ListAcademicNodes()
	if err != nil || len(nodes) < 4 {
		t.Fatalf("expected seeded academic hierarchy, got len=%d err=%v", len(nodes), err)
	}
	for _, n := range nodes {
		assertASCIIOnly(t, n.Name)
	}

	// CRUD de TaskStore, subtarefas em cascata e rotinas diárias (RF-TDAH-01 a RF-TDAH-07).
	due := time.Date(2026, 12, 14, 18, 0, 0, 0, time.UTC)
	parent, err := store.CreateTask(contracts.Task{
		Title:       "Implementar SQLite",
		Description: "Camada infra",
		Context:     contracts.CtxDEV,
		Status:      contracts.TaskStatusFocus,
		Priority:    3,
		DueDate:     &due,
	})
	if err != nil || parent.ID == 0 {
		t.Fatalf("CreateTask parent failed: %+v err=%v", parent, err)
	}
	sub, err := store.CreateTask(contracts.Task{
		Title:        "Escrever migrations",
		Context:      contracts.CtxDEV,
		Status:       contracts.TaskStatusTodo,
		ParentTaskID: &parent.ID,
	})
	if err != nil || sub.ID == 0 {
		t.Fatalf("CreateTask subtask failed: %v", err)
	}
	subtasks, err := store.ListSubtasks(parent.ID)
	if err != nil || len(subtasks) != 1 || subtasks[0].ID != sub.ID {
		t.Fatalf("ListSubtasks unexpected: %+v err=%v", subtasks, err)
	}
	updatedParent, err := store.IncrementPostpone(parent.ID)
	if err != nil || updatedParent.PostponeCount != 1 {
		t.Fatalf("IncrementPostpone failed: %+v err=%v", updatedParent, err)
	}
	updatedParent.Status = contracts.TaskStatusDone
	if err := store.UpdateTask(updatedParent); err != nil {
		t.Fatalf("UpdateTask failed: %v", err)
	}
	activeTasks, err := store.ListTasks(contracts.TaskFilter{Context: contracts.CtxDEV})
	if err != nil || len(activeTasks) != 1 || activeTasks[0].ID != sub.ID {
		t.Fatalf("ListTasks excluding DONE unexpected: %+v err=%v", activeTasks, err)
	}
	allTasks, err := store.ListTasks(contracts.TaskFilter{Context: contracts.CtxDEV, IncludeDone: true})
	if err != nil || len(allTasks) != 2 {
		t.Fatalf("ListTasks IncludeDone unexpected: %+v err=%v", allTasks, err)
	}
	fetched, err := store.GetTask(parent.ID)
	if err != nil || fetched.Status != contracts.TaskStatusDone {
		t.Fatalf("GetTask failed: %+v err=%v", fetched, err)
	}
	if err := store.DeleteTask(parent.ID); err != nil {
		t.Fatalf("DeleteTask failed: %v", err)
	}
	if _, err := store.GetTask(sub.ID); err == nil {
		t.Fatalf("expected cascade delete of subtask when parent deleted")
	}

	createdRoutine, err := store.CreateRoutine("Beber agua", "2026-12-14")
	if err != nil {
		t.Fatalf("CreateRoutine failed: %v", err)
	}
	if err := store.ToggleRoutine(createdRoutine.ID, "2026-12-14"); err != nil {
		t.Fatalf("ToggleRoutine failed: %v", err)
	}
	routines, _ = store.ListRoutines("2026-12-14")
	var foundDone bool
	for _, r := range routines {
		if r.ID == createdRoutine.ID && r.Done {
			foundDone = true
		}
	}
	if !foundDone {
		t.Fatalf("expected routine %d to be Done=true", createdRoutine.ID)
	}
	if err := store.ResetRoutinesIfNewDay("2026-12-15"); err != nil {
		t.Fatalf("ResetRoutinesIfNewDay failed: %v", err)
	}
	routines, _ = store.ListRoutines("2026-12-15")
	for _, r := range routines {
		if r.Done || r.ResetDate != "2026-12-15" {
			t.Fatalf("expected routine reset for new day, got %+v", r)
		}
	}

	// CRUD de CalendarStore e busca por intervalo / ICS UID (RF-CAL-01 a RF-CAL-05).
	evStart := time.Date(2026, 12, 14, 14, 0, 0, 0, time.UTC)
	evEnd := time.Date(2026, 12, 14, 15, 0, 0, 0, time.UTC)
	ev, err := store.CreateEvent(contracts.CalendarEvent{
		Title:     "Aula Algoritmos",
		Context:   contracts.CtxDOC,
		StartTime: evStart,
		EndTime:   evEnd,
		ICSUID:    "uid-alg-001",
	})
	if err != nil || ev.ID == 0 {
		t.Fatalf("CreateEvent failed: %v", err)
	}
	ev.Title = "Aula Algoritmos II"
	if err := store.UpdateEvent(ev); err != nil {
		t.Fatalf("UpdateEvent failed: %v", err)
	}
	byUID, err := store.FindByICSUID("uid-alg-001")
	if err != nil || byUID == nil || byUID.Title != "Aula Algoritmos II" {
		t.Fatalf("FindByICSUID failed: %+v err=%v", byUID, err)
	}
	events, err := store.ListEventsBetween(evStart.Add(-30*time.Minute), evEnd.Add(-30*time.Minute))
	if err != nil || len(events) != 1 {
		t.Fatalf("ListEventsBetween overlap failed: %+v err=%v", events, err)
	}
	if err := store.DeleteEvent(ev.ID); err != nil {
		t.Fatalf("DeleteEvent failed: %v", err)
	}

	// CRUD de BookmarkStore (RF-ARQ-04).
	bm, err := store.AddBookmark(contracts.FileBookmark{
		Path:  "/home/user/docs",
		Alias: "Documentos",
		Tags:  []string{"doc", "ref"},
	})
	if err != nil || bm.ID == 0 {
		t.Fatalf("AddBookmark failed: %v", err)
	}
	bms, err := store.ListBookmarks()
	if err != nil || len(bms) != 1 || len(bms[0].Tags) != 2 {
		t.Fatalf("ListBookmarks failed: %+v err=%v", bms, err)
	}
	if err := store.RemoveBookmark(bm.ID); err != nil {
		t.Fatalf("RemoveBookmark failed: %v", err)
	}

	// CRUD de PersonalHealthStore com upsert diário em core.db (RF-PSI-05).
	if _, err := store.UpsertHealthLog(contracts.HealthPersonalLog{
		Date:            "2026-12-14",
		SleepHours:      7.5,
		SleepQuality:    4,
		EnergyLevel:     4,
		MoodScore:       5,
		MedicationTaken: true,
		Notes:           "Bom foco",
	}); err != nil {
		t.Fatalf("UpsertHealthLog #1 failed: %v", err)
	}
	if _, err := store.UpsertHealthLog(contracts.HealthPersonalLog{
		Date:            "2026-12-14",
		SleepHours:      6.0,
		SleepQuality:    3,
		EnergyLevel:     3,
		MoodScore:       4,
		MedicationTaken: true,
		Notes:           "Atualizado",
	}); err != nil {
		t.Fatalf("UpsertHealthLog #2 failed: %v", err)
	}
	hlog, err := store.GetHealthLogByDate("2026-12-14")
	if err != nil || hlog == nil || hlog.SleepHours != 6.0 || hlog.Notes != "Atualizado" {
		t.Fatalf("GetHealthLogByDate failed: %+v err=%v", hlog, err)
	}
	recentLogs, err := store.ListRecentHealthLogs(7)
	if err != nil || len(recentLogs) != 1 {
		t.Fatalf("ListRecentHealthLogs failed: %+v err=%v", recentLogs, err)
	}

	// CRUD de TeachingStore usando os IDs de SUBJECT e CLASS gerados no seed (RF-DOC-01 a RF-DOC-05).
	var subjectID, classID int64
	for _, n := range nodes {
		if n.Level == "SUBJECT" {
			subjectID = n.ID
		}
		if n.Level == "CLASS" {
			classID = n.ID
		}
	}
	plan, err := store.SaveLessonPlan(contracts.LessonPlan{
		ClassID:    classID,
		Date:       "2026-12-14",
		Topic:      "Arvores Balanceadas",
		Objectives: "Entender rotacoes AVL",
		Status:     "Planejada",
	})
	if err != nil || plan.ID == 0 {
		t.Fatalf("SaveLessonPlan insert failed: %v", err)
	}
	plan.Status = "Ministrada"
	plan.StopPoint = "Rotacao dupla"
	if _, err := store.SaveLessonPlan(plan); err != nil {
		t.Fatalf("SaveLessonPlan update failed: %v", err)
	}
	plans, err := store.ListLessonPlans(classID)
	if err != nil || len(plans) != 1 || plans[0].Status != "Ministrada" {
		t.Fatalf("ListLessonPlans failed: %+v err=%v", plans, err)
	}

	grade, err := store.SaveStudentGrade(contracts.StudentGrade{
		ClassID:           classID,
		StudentIdentifier: "2026001",
		EvaluationName:    "P1",
		Score:             8.5,
		Weight:            1.0,
		Absences:          1,
	})
	if err != nil || grade.ID == 0 {
		t.Fatalf("SaveStudentGrade failed: %v", err)
	}
	grades, err := store.ListStudentGrades(classID)
	if err != nil || len(grades) != 1 || grades[0].Score != 8.5 {
		t.Fatalf("ListStudentGrades failed: %+v err=%v", grades, err)
	}

	mat, err := store.SaveMaterial(contracts.TeachingMaterial{
		SubjectID: subjectID,
		Title:     "Slides AVL",
		FilePath:  "/home/user/slides/avl.pdf",
		Tags:      []string{"avl", "arvores"},
	})
	if err != nil || mat.ID == 0 {
		t.Fatalf("SaveMaterial failed: %v", err)
	}
	mats, err := store.ListMaterials(subjectID)
	if err != nil || len(mats) != 1 || len(mats[0].Tags) != 2 {
		t.Fatalf("ListMaterials failed: %+v err=%v", mats, err)
	}

	// CRUD de CodingStore: cards Kanban e snippets técnicos (RF-DEV-01, RF-DEV-04).
	card, err := store.SaveDevCard(contracts.DevCard{
		RepoPath: "/repo/tui",
		Title:    "Otimizar render",
		Column:   "FOCUS",
		Priority: 2,
		Branch:   "feat/render",
	})
	if err != nil || card.ID == 0 {
		t.Fatalf("SaveDevCard failed: %v", err)
	}
	cards, err := store.ListDevCards()
	if err != nil || len(cards) != 1 {
		t.Fatalf("ListDevCards failed: %+v err=%v", cards, err)
	}
	if err := store.DeleteDevCard(card.ID); err != nil {
		t.Fatalf("DeleteDevCard failed: %v", err)
	}

	snip, err := store.SaveSnippet(contracts.CodeSnippet{
		Title:    "SQLite WAL",
		Language: "sql",
		Tags:     []string{"sqlite", "wal"},
		Code:     "PRAGMA journal_mode=WAL;",
		Summary:  "Enable WAL mode",
	})
	if err != nil || snip.ID == 0 {
		t.Fatalf("SaveSnippet failed: %v", err)
	}
	snips, err := store.ListSnippets("wal")
	if err != nil || len(snips) != 1 {
		t.Fatalf("ListSnippets failed: %+v err=%v", snips, err)
	}
	if err := store.DeleteSnippet(snip.ID); err != nil {
		t.Fatalf("DeleteSnippet failed: %v", err)
	}

	// Grafo de vínculos cruzados LinkGraph (RF-CORE-03).
	if err := store.Upsert(contracts.SearchItem{
		ID:         "lesson:1",
		Module:     contracts.ModTeaching,
		EntityType: "lesson",
		Title:      "Arvores Balanceadas",
		Snippet:    "Aula AVL",
	}); err != nil {
		t.Fatalf("Upsert for link failed: %v", err)
	}
	taskForLink, err := store.CreateTask(contracts.Task{
		Title:   "Preparar slides AVL",
		Context: contracts.CtxDOC,
		Status:  contracts.TaskStatusTodo,
	})
	if err != nil {
		t.Fatalf("CreateTask for link failed: %v", err)
	}
	if err := store.LinkWithRelation("task", "1", "lesson", "1", "prepares"); err != nil {
		t.Fatalf("LinkWithRelation failed: %v", err)
	}
	links, err := store.GetLinks("task", "1")
	if err != nil || len(links) != 1 || links[0].Title != "Arvores Balanceadas" {
		t.Fatalf("GetLinks failed: %+v err=%v", links, err)
	}
	_ = taskForLink
}

// TestSQLiteStoreSearchRegistryClinicalBarrier garante que a barreira de privacidade
// clínica (RF-PSI-06) impede a indexação e a exposição na busca global de itens
// de ModHealthPsi, IDs "psi:" e referências ao ponto de montagem do cofre, mesmo
// diante de inserções diretas fora da API.
func TestSQLiteStoreSearchRegistryClinicalBarrier(t *testing.T) {
	vaultMP := "/mnt/cofre_clinico"
	store, err := OpenSQLiteStore(filepath.Join(t.TempDir(), "core.db"), vaultMP)
	if err != nil {
		t.Fatalf("OpenSQLiteStore failed: %v", err)
	}
	defer store.Close()

	// Itens legítimos não clínicos devem ser indexados normalmente.
	if err := store.Upsert(contracts.SearchItem{
		ID:         "doc:1",
		Module:     contracts.ModTeaching,
		EntityType: "lesson",
		Title:      "Plano de Aula Go",
		Snippet:    "Concorrencia com goroutines",
		Tags:       []string{"go", "doc"},
	}); err != nil {
		t.Fatalf("Upsert non-clinical failed: %v", err)
	}

	// Casos da barreira clínica que DEVEM ser ignorados silenciosamente e nunca gravados (RF-PSI-06).
	forbidden := []contracts.SearchItem{
		{
			ID:         "patient-10",
			Module:     contracts.ModHealthPsi,
			EntityType: "note",
			Title:      "Paciente Joao",
			Snippet:    "Evolucao clinica sigilosa",
		},
		{
			ID:         "psi:99",
			Module:     contracts.ModTDAH,
			EntityType: "task",
			Title:      "Atendimento sigiloso",
			Snippet:    "Sessao 14h",
		},
		{
			ID:         "file:12",
			Module:     contracts.ModFiles,
			EntityType: "file",
			Title:      "Arquivo externo",
			Snippet:    "Caminho /mnt/cofre_clinico/clinica.db",
		},
		{
			ID:         "file:13",
			Module:     contracts.ModFiles,
			EntityType: "file",
			Title:      "Mount /MNT/COFRE_CLINICO/prontuarios",
			Snippet:    "Acesso restrito",
		},
	}

	for _, item := range forbidden {
		if err := store.Upsert(item); err != nil {
			t.Fatalf("expected Upsert(%s) to ignore silently without crashing, got err=%v", item.ID, err)
		}
	}

	var count int
	if err := store.db.QueryRow(`SELECT COUNT(*) FROM search_index`).Scan(&count); err != nil {
		t.Fatalf("count search_index: %v", err)
	}
	if count != 1 {
		t.Fatalf("expected only 1 non-clinical item in search_index, got %d", count)
	}

	// Mesmo que linhas clínicas sejam inseridas manualmente em search_index, Query DEVE filtrá-las.
	if _, err := store.db.Exec(
		`INSERT INTO search_index (id, module, entity_type, title, snippet, tags, updated_at) VALUES (?, ?, ?, ?, ?, '[]', '2026-12-14T00:00:00Z')`,
		"rogue-1", string(contracts.ModHealthPsi), "note", "Rogue", "Secret",
	); err != nil {
		t.Fatalf("insert rogue row #1: %v", err)
	}
	if _, err := store.db.Exec(
		`INSERT INTO search_index (id, module, entity_type, title, snippet, tags, updated_at) VALUES (?, ?, ?, ?, ?, '[]', '2026-12-14T00:00:00Z')`,
		"rogue-2", string(contracts.ModFiles), "file", "Backup", "/mnt/cofre_clinico/clinica.db",
	); err != nil {
		t.Fatalf("insert rogue row #2: %v", err)
	}

	results, err := store.Query("", 50)
	if err != nil {
		t.Fatalf("Query failed: %v", err)
	}
	if len(results) != 1 || results[0].ID != "doc:1" {
		t.Fatalf("expected only doc:1 returned by Query, got %+v", results)
	}

	filtered, err := store.Query("goroutines", 10)
	if err != nil || len(filtered) != 1 || filtered[0].ID != "doc:1" {
		t.Fatalf("expected goroutines query to match doc:1, got %+v err=%v", filtered, err)
	}
}

// TestEncryptedVaultLifecycleAndRawEncryption valida o ciclo completo de
// segurança do cofre clínico clinica.db (RF-PSI-01 a RF-PSI-06): bloqueio
// quando desmontado ou no mesmo dispositivo da raiz, derivação Argon2id,
// cifragem AES-256-GCM sem vazamento de texto claro em disco ou -wal,
// zeramento de chave em RAM no Lock(), emissão de EvtVaultLocked e auto-lock.
func TestEncryptedVaultLifecycleAndRawEncryption(t *testing.T) {
	tmpDir := t.TempDir()
	vaultDir := filepath.Join(tmpDir, "cofre_clinico")
	if err := os.MkdirAll(vaultDir, 0o700); err != nil {
		t.Fatalf("mkdir vaultDir: %v", err)
	}
	mountsPath := filepath.Join(tmpDir, "mounts")
	bus := newTestBus()

	writeMounts := func(content string) {
		if err := os.WriteFile(mountsPath, []byte(content), 0o600); err != nil {
			t.Fatalf("write mounts: %v", err)
		}
	}

	// 1. Disco desmontado -> VaultDiskMissing e falha em Unlock (RF-PSI-01).
	writeMounts("/dev/sda1 / ext4 rw 0 0\n")
	guard := vault.NewMountGuard(vaultDir, 5*time.Minute, mountsPath)
	v := NewEncryptedVault(guard, bus)

	if st := v.Status(); st != contracts.VaultDiskMissing {
		t.Fatalf("expected VaultDiskMissing when unmounted, got %v", st)
	}
	if err := v.Unlock("SenhaForte#2026"); !errors.Is(err, ErrVaultDiskMissing) {
		t.Fatalf("expected ErrVaultDiskMissing on Unlock while unmounted, got %v", err)
	}

	// 2. Montado no MESMO dispositivo da raiz "/" -> rejeitado como VaultDiskMissing (RF-PSI-01).
	writeMounts("/dev/sda1 / ext4 rw 0 0\n/dev/sda1 " + vaultDir + " ext4 rw 0 0\n")
	if st := v.Status(); st != contracts.VaultDiskMissing {
		t.Fatalf("expected VaultDiskMissing when sharing root device, got %v", st)
	}
	if err := v.Unlock("SenhaForte#2026"); !errors.Is(err, ErrVaultDiskMissing) {
		t.Fatalf("expected ErrVaultDiskMissing on same-device mount, got %v", err)
	}

	// 3. Montado em dispositivo SEPARADO -> VaultLocked, seguido de Unlock bem-sucedido (RF-PSI-01, RF-PSI-02).
	writeMounts("/dev/sda1 / ext4 rw 0 0\n/dev/mapper/usb_psi " + vaultDir + " ext4 rw 0 0\n")
	if st := v.Status(); st != contracts.VaultLocked {
		t.Fatalf("expected VaultLocked before Unlock, got %v", st)
	}
	if err := v.Unlock(""); err == nil {
		t.Fatalf("expected error on empty passphrase")
	}
	const passphrase = "SenhaClinicaSuperSecreta#2026"
	if err := v.Unlock(passphrase); err != nil {
		t.Fatalf("Unlock failed: %v", err)
	}
	if st := v.Status(); st != contracts.VaultUnlocked {
		t.Fatalf("expected VaultUnlocked after Unlock, got %v", st)
	}
	if secs := v.RemainingLockSeconds(); secs <= 0 {
		t.Fatalf("expected positive RemainingLockSeconds, got %d", secs)
	}

	// Mantém alias do slice para comprovar o zeramento in-place da chave em memória ao executar Lock() (RF-PSI-03).
	v.mu.Lock()
	keyRef := v.key
	v.mu.Unlock()
	if len(keyRef) != argonKeyLen {
		t.Fatalf("expected 32-byte key in memory, got %d", len(keyRef))
	}

	const patientCode = "PAC-SIGILO-9942"
	const evolutionText = "Evolucao confidencial: paciente relatou melhora significativa do sono."

	p, err := v.CreatePatient(patientCode, "Ativo")
	if err != nil || p.ID == 0 || p.CodeAlias != patientCode {
		t.Fatalf("CreatePatient failed: %+v err=%v", p, err)
	}
	sess, err := v.SaveSession(contracts.ClinicalSession{
		PatientID:            p.ID,
		SessionDate:          "2026-12-14",
		Attendance:           true,
		EncryptedEvolutionMD: evolutionText,
	})
	if err != nil || sess.ID == 0 {
		t.Fatalf("SaveSession failed: %+v err=%v", sess, err)
	}

	patients, err := v.ListPatients()
	if err != nil || len(patients) != 1 || patients[0].CodeAlias != patientCode {
		t.Fatalf("ListPatients failed: %+v err=%v", patients, err)
	}
	sessions, err := v.ListSessions(p.ID)
	if err != nil || len(sessions) != 1 || sessions[0].EncryptedEvolutionMD != evolutionText || !sessions[0].Attendance {
		t.Fatalf("ListSessions failed: %+v err=%v", sessions, err)
	}

	// Trancamento explícito -> verifica chave zerada, handle fechado e evento EvtVaultLocked emitido.
	v.Lock()
	if v.Status() != contracts.VaultLocked {
		t.Fatalf("expected VaultLocked after Lock()")
	}
	for i, b := range keyRef {
		if b != 0 {
			t.Fatalf("key byte %d not zeroed on Lock(): got 0x%02X", i, b)
		}
	}
	if bus.countTopic(contracts.EvtVaultLocked) < 1 {
		t.Fatalf("expected EvtVaultLocked published on Lock()")
	}
	if _, err := v.ListPatients(); !errors.Is(err, ErrVaultLocked) {
		t.Fatalf("expected ErrVaultLocked when reading locked vault, got %v", err)
	}

	// Verifica que os bytes brutos em disco (clinica.db e -wal) NÃO vazam código do paciente, evolução, verificador ou senha.
	dbFile := filepath.Join(vaultDir, vaultDBFilename)
	for _, candidate := range []string{dbFile, dbFile + "-wal"} {
		raw, readErr := os.ReadFile(candidate)
		if readErr != nil {
			if os.IsNotExist(readErr) && strings.HasSuffix(candidate, "-wal") {
				continue
			}
			t.Fatalf("read raw %s: %v", candidate, readErr)
		}
		for _, secret := range [][]byte{
			[]byte(patientCode),
			[]byte("Evolucao confidencial"),
			[]byte("melhora significativa"),
			[]byte(vaultVerifierPlain),
			[]byte(passphrase),
		} {
			if bytes.Contains(raw, secret) {
				t.Fatalf("raw file %s leaked plaintext secret %q", candidate, string(secret))
			}
		}
	}

	// 4. Senha incorreta DEVE falhar mantendo o cofre trancado; senha correta DEVE reabrir e decifrar.
	if err := v.Unlock("SenhaErrada"); !errors.Is(err, ErrInvalidVaultPass) {
		t.Fatalf("expected ErrInvalidVaultPass on wrong password, got %v", err)
	}
	if v.Status() != contracts.VaultLocked {
		t.Fatalf("expected VaultLocked after failed Unlock")
	}

	if err := v.Unlock(passphrase); err != nil {
		t.Fatalf("re-Unlock with right password failed: %v", err)
	}
	patients, err = v.ListPatients()
	if err != nil || len(patients) != 1 || patients[0].CodeAlias != patientCode {
		t.Fatalf("ListPatients after reopen failed: %+v err=%v", patients, err)
	}
	sessions, err = v.ListSessions(p.ID)
	if err != nil || len(sessions) != 1 || sessions[0].EncryptedEvolutionMD != evolutionText {
		t.Fatalf("ListSessions after reopen failed: %+v err=%v", sessions, err)
	}
	v.Lock()

	// 5. Auto-lock após timeout + zeramento de chave + renovação via TouchActivity (RF-PSI-03).
	shortGuard := vault.NewMountGuard(vaultDir, 90*time.Millisecond, mountsPath)
	shortBus := newTestBus()
	sv := NewEncryptedVault(shortGuard, shortBus)
	if err := sv.Unlock(passphrase); err != nil {
		t.Fatalf("shortGuard Unlock failed: %v", err)
	}
	sv.mu.Lock()
	shortKeyRef := sv.key
	sv.mu.Unlock()

	time.Sleep(50 * time.Millisecond)
	sv.TouchActivity()
	time.Sleep(50 * time.Millisecond)
	if st := sv.Status(); st != contracts.VaultUnlocked {
		t.Fatalf("expected VaultUnlocked after TouchActivity reset, got %v", st)
	}

	time.Sleep(110 * time.Millisecond)
	if st := sv.Status(); st != contracts.VaultLocked {
		t.Fatalf("expected VaultLocked after auto-lock timeout, got %v", st)
	}
	for i, b := range shortKeyRef {
		if b != 0 {
			t.Fatalf("shortKey byte %d not zeroed on auto-lock: got 0x%02X", i, b)
		}
	}
	if shortBus.countTopic(contracts.EvtVaultLocked) != 1 {
		t.Fatalf("expected 1 EvtVaultLocked on auto-lock, got %d", shortBus.countTopic(contracts.EvtVaultLocked))
	}
}

// TestEncryptedVaultSymlinkPermissionsDeleteJournalAndTOCTOU valida a rejeição
// de symlink em clinica.db, permissão 0600, PRAGMA journal_mode=DELETE sem
// arquivos -wal/-shm, publicação de EvtVaultLocked em Unlock inválido sobre
// cofre aberto, expiração via TouchActivity e segurança TOCTOU concorrente (RF-PSI-01 a RF-PSI-03).
func TestEncryptedVaultSymlinkPermissionsDeleteJournalAndTOCTOU(t *testing.T) {
	tmpDir := t.TempDir()
	vaultDir := filepath.Join(tmpDir, "cofre_clinico")
	if err := os.MkdirAll(vaultDir, 0o700); err != nil {
		t.Fatalf("mkdir vaultDir: %v", err)
	}
	mountsPath := filepath.Join(tmpDir, "mounts")
	mountedSpec := "/dev/sda1 / ext4 rw 0 0\n/dev/mapper/usb_psi " + vaultDir + " ext4 rw 0 0\n"
	if err := os.WriteFile(mountsPath, []byte(mountedSpec), 0o600); err != nil {
		t.Fatalf("write mounts: %v", err)
	}

	// 1. Symlink em clinica.db DEVE ser rejeitado antes de abrir o SQLite.
	dbFile := filepath.Join(vaultDir, vaultDBFilename)
	decoyFile := filepath.Join(tmpDir, "decoy.db")
	if err := os.WriteFile(decoyFile, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(decoyFile, dbFile); err != nil {
		t.Fatal(err)
	}
	guard := vault.NewMountGuard(vaultDir, 5*time.Minute, mountsPath)
	bus := newTestBus()
	v := NewEncryptedVault(guard, bus)
	if err := v.Unlock("SenhaForte#2026"); err == nil {
		t.Fatalf("expected symlink clinica.db to be rejected on Unlock")
	}
	if err := os.Remove(dbFile); err != nil {
		t.Fatal(err)
	}

	// 2. Pré-criação 0600, journal_mode=DELETE, foreign_keys=1, busy_timeout=5000 e ausência de -wal/-shm.
	const pass = "SenhaForte#2026"
	if err := v.Unlock(pass); err != nil {
		t.Fatalf("Unlock failed: %v", err)
	}
	info, err := os.Stat(dbFile)
	if err != nil {
		t.Fatalf("stat clinica.db: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("expected clinica.db permissions 0600, got %04o", perm)
	}

	v.mu.Lock()
	var jm string
	var fk, bt int
	if err := v.db.QueryRow(`PRAGMA journal_mode;`).Scan(&jm); err != nil || !strings.EqualFold(jm, "delete") {
		v.mu.Unlock()
		t.Fatalf("expected journal_mode=delete, got %q err=%v", jm, err)
	}
	if err := v.db.QueryRow(`PRAGMA foreign_keys;`).Scan(&fk); err != nil || fk != 1 {
		v.mu.Unlock()
		t.Fatalf("expected foreign_keys=1, got %d err=%v", fk, err)
	}
	if err := v.db.QueryRow(`PRAGMA busy_timeout;`).Scan(&bt); err != nil || bt != 5000 {
		v.mu.Unlock()
		t.Fatalf("expected busy_timeout=5000, got %d err=%v", bt, err)
	}
	v.mu.Unlock()

	if _, err := v.CreatePatient("PAC-DEL-1", "Ativo"); err != nil {
		t.Fatalf("CreatePatient failed: %v", err)
	}
	for _, suffix := range []string{"-wal", "-shm"} {
		if _, err := os.Stat(dbFile + suffix); !os.IsNotExist(err) {
			t.Fatalf("expected no %s file in DELETE journal mode, stat err=%v", suffix, err)
		}
	}

	// 3. Unlock com senha incorreta sobre cofre já aberto DEVE trancar e publicar EvtVaultLocked.
	v.mu.Lock()
	openedKeyRef := v.key
	v.mu.Unlock()
	prevLockedEvents := bus.countTopic(contracts.EvtVaultLocked)

	if err := v.Unlock("SenhaIncorreta"); !errors.Is(err, ErrInvalidVaultPass) {
		t.Fatalf("expected ErrInvalidVaultPass on wrong pass over open vault, got %v", err)
	}
	if v.Status() != contracts.VaultLocked {
		t.Fatalf("expected VaultLocked after wrong pass over open vault, got %v", v.Status())
	}
	if bus.countTopic(contracts.EvtVaultLocked) <= prevLockedEvents {
		t.Fatalf("expected EvtVaultLocked published when wrong Unlock locks open vault")
	}
	for i, b := range openedKeyRef {
		if b != 0 {
			t.Fatalf("openedKeyRef byte %d not zeroed on failed Unlock: 0x%02X", i, b)
		}
	}

	// 4. TouchActivity após expiração de auto-lock DEVE executar lockLocked e publicar EvtVaultLocked.
	shortGuard := vault.NewMountGuard(vaultDir, 50*time.Millisecond, mountsPath)
	shortBus := newTestBus()
	sv := NewEncryptedVault(shortGuard, shortBus)
	if err := sv.Unlock(pass); err != nil {
		t.Fatalf("shortGuard Unlock failed: %v", err)
	}
	sv.mu.Lock()
	shortKeyRef := sv.key
	sv.mu.Unlock()

	time.Sleep(80 * time.Millisecond)
	sv.TouchActivity()

	sv.mu.Lock()
	stillHasState := sv.db != nil || len(sv.key) > 0
	sv.mu.Unlock()
	if stillHasState {
		t.Fatalf("expected TouchActivity on expired session to lock and clear db/key immediately")
	}
	for i, b := range shortKeyRef {
		if b != 0 {
			t.Fatalf("shortKeyRef byte %d not zeroed by expired TouchActivity: 0x%02X", i, b)
		}
	}
	if shortBus.countTopic(contracts.EvtVaultLocked) != 1 {
		t.Fatalf("expected 1 EvtVaultLocked from expired TouchActivity, got %d", shortBus.countTopic(contracts.EvtVaultLocked))
	}

	// 5. Corrida TOCTOU: desmontagem durante Unlock (Argon2id) + acesso concorrente sob -race.
	if err := os.WriteFile(mountsPath, []byte(mountedSpec), 0o600); err != nil {
		t.Fatal(err)
	}
	raceVault := NewEncryptedVault(vault.NewMountGuard(vaultDir, 5*time.Minute, mountsPath), newTestBus())
	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		time.Sleep(5 * time.Millisecond)
		_ = os.WriteFile(mountsPath, []byte("/dev/sda1 / ext4 rw 0 0\n"), 0o600)
	}()
	go func() {
		defer wg.Done()
		_ = raceVault.Unlock(pass)
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 10; i++ {
			_ = raceVault.Status()
			raceVault.TouchActivity()
			time.Sleep(2 * time.Millisecond)
		}
	}()
	wg.Wait()
	if st := raceVault.Status(); st != contracts.VaultDiskMissing {
		t.Fatalf("expected VaultDiskMissing after unmount race, got %v", st)
	}
	raceVault.mu.Lock()
	leakedAfterUnmount := raceVault.db != nil || len(raceVault.key) > 0
	raceVault.mu.Unlock()
	if leakedAfterUnmount {
		t.Fatalf("expected no active db or key left after unmount race")
	}
}

// TestEncryptedVaultAADTamperCheckAndAttendancePadding valida a vinculação
// criptográfica por AAD no AES-256-GCM (vault_meta, patients e clinical_sessions),
// o tamanho fixo de 1 byte de Attendance sem vazamento de comprimento e o erro
// de integridade quando o texto decifrado de Attendance é inválido (RF-PSI-02, RF-PSI-04).
func TestEncryptedVaultAADTamperCheckAndAttendancePadding(t *testing.T) {
	tmpDir := t.TempDir()
	vaultDir := filepath.Join(tmpDir, "cofre_clinico")
	if err := os.MkdirAll(vaultDir, 0o700); err != nil {
		t.Fatal(err)
	}
	mountsPath := filepath.Join(tmpDir, "mounts")
	if err := os.WriteFile(mountsPath, []byte("/dev/sda1 / ext4 rw 0 0\n/dev/sdb1 "+vaultDir+" ext4 rw 0 0\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	const pass = "SenhaAAD#2026"
	v := NewEncryptedVault(vault.NewMountGuard(vaultDir, 5*time.Minute, mountsPath), newTestBus())
	if err := v.Unlock(pass); err != nil {
		t.Fatalf("Unlock failed: %v", err)
	}
	defer v.Lock()

	p1, err := v.CreatePatient("PAC-001", "Ativo")
	if err != nil {
		t.Fatalf("CreatePatient p1: %v", err)
	}
	p2, err := v.CreatePatient("PAC-002", "Pausa")
	if err != nil {
		t.Fatalf("CreatePatient p2: %v", err)
	}

	s1, err := v.SaveSession(contracts.ClinicalSession{
		PatientID:            p1.ID,
		SessionDate:          "2026-12-14",
		Attendance:           true,
		EncryptedEvolutionMD: "Evolucao sessao 1",
	})
	if err != nil {
		t.Fatalf("SaveSession s1: %v", err)
	}
	s2, err := v.SaveSession(contracts.ClinicalSession{
		PatientID:            p1.ID,
		SessionDate:          "2026-12-15",
		Attendance:           false,
		EncryptedEvolutionMD: "Evolucao sessao 2",
	})
	if err != nil {
		t.Fatalf("SaveSession s2: %v", err)
	}

	// Atualiza s2 (caminho s.ID > 0) e confirma decifragem com AAD preservada.
	s2.EncryptedEvolutionMD = "Evolucao sessao 2 atualizada"
	if _, err := v.SaveSession(s2); err != nil {
		t.Fatalf("SaveSession update s2: %v", err)
	}
	sessions, err := v.ListSessions(p1.ID)
	if err != nil || len(sessions) != 2 {
		t.Fatalf("ListSessions failed: %+v err=%v", sessions, err)
	}
	if sessions[0].Attendance || sessions[0].EncryptedEvolutionMD != "Evolucao sessao 2 atualizada" {
		t.Fatalf("unexpected updated session: %+v", sessions[0])
	}
	if !sessions[1].Attendance {
		t.Fatalf("expected s1 Attendance=true")
	}

	// Verifica ausência de vazamento de tamanho em Attendance: true e false têm exatamente 29 bytes (12 nonce + 1 byte + 16 tag).
	v.mu.Lock()
	var attEnc1, attEnc2 string
	if err := v.db.QueryRow(`SELECT attendance_enc FROM clinical_sessions WHERE id = ?`, s1.ID).Scan(&attEnc1); err != nil {
		v.mu.Unlock()
		t.Fatal(err)
	}
	if err := v.db.QueryRow(`SELECT attendance_enc FROM clinical_sessions WHERE id = ?`, s2.ID).Scan(&attEnc2); err != nil {
		v.mu.Unlock()
		t.Fatal(err)
	}
	raw1, err := base64.StdEncoding.DecodeString(attEnc1)
	if err != nil {
		v.mu.Unlock()
		t.Fatal(err)
	}
	raw2, err := base64.StdEncoding.DecodeString(attEnc2)
	if err != nil {
		v.mu.Unlock()
		t.Fatal(err)
	}
	if len(raw1) != 29 || len(raw2) != 29 {
		v.mu.Unlock()
		t.Fatalf("expected fixed 29-byte ciphertext for 1-byte attendance, got len(true)=%d len(false)=%d", len(raw1), len(raw2))
	}

	// Copia chave para testes de adulteração e erro de integridade em attendance.
	keyCopy := append([]byte(nil), v.key...)

	// 1. Attendance com valor diferente de "1"/"0" (mesmo com AAD válida) deve falhar integridade.
	badAttEnc, err := encryptWithKey(keyCopy, sessionFieldAAD(s1.ID, p1.ID, "attendance"), "true")
	if err != nil {
		v.mu.Unlock()
		t.Fatal(err)
	}
	if _, err := v.db.Exec(`UPDATE clinical_sessions SET attendance_enc = ? WHERE id = ?`, badAttEnc, s1.ID); err != nil {
		v.mu.Unlock()
		t.Fatal(err)
	}
	v.mu.Unlock()

	if _, err := v.ListSessions(p1.ID); err == nil {
		t.Fatalf("expected integrity error when decrypted attendance is not '1' or '0'")
	}

	// Restaura attendance válida de s1.
	v.mu.Lock()
	if _, err := v.db.Exec(`UPDATE clinical_sessions SET attendance_enc = ? WHERE id = ?`, attEnc1, s1.ID); err != nil {
		v.mu.Unlock()
		t.Fatal(err)
	}

	// 2. Troca de ciphertext entre linhas de clinical_sessions deve falhar por AAD.
	var evo1, evo2, date1 string
	_ = v.db.QueryRow(`SELECT encrypted_evolution_md, session_date_enc FROM clinical_sessions WHERE id = ?`, s1.ID).Scan(&evo1, &date1)
	_ = v.db.QueryRow(`SELECT encrypted_evolution_md FROM clinical_sessions WHERE id = ?`, s2.ID).Scan(&evo2)

	if _, err := v.db.Exec(`UPDATE clinical_sessions SET encrypted_evolution_md = ? WHERE id = ?`, evo2, s1.ID); err != nil {
		v.mu.Unlock()
		t.Fatal(err)
	}
	v.mu.Unlock()
	if _, err := v.ListSessions(p1.ID); err == nil {
		t.Fatalf("expected AAD mismatch when swapping encrypted_evolution_md between sessions")
	}

	// 3. Troca de colunas na mesma sessão (session_date_enc -> encrypted_evolution_md) deve falhar por AAD.
	v.mu.Lock()
	_, _ = v.db.Exec(`UPDATE clinical_sessions SET encrypted_evolution_md = ? WHERE id = ?`, date1, s1.ID)
	v.mu.Unlock()
	if _, err := v.ListSessions(p1.ID); err == nil {
		t.Fatalf("expected AAD mismatch when swapping columns in clinical_sessions")
	}

	// 4. Troca entre linhas e entre colunas em patients deve falhar por AAD.
	v.mu.Lock()
	var alias1, status1, alias2 string
	_ = v.db.QueryRow(`SELECT code_alias_enc, status_enc FROM patients WHERE id = ?`, p1.ID).Scan(&alias1, &status1)
	_ = v.db.QueryRow(`SELECT code_alias_enc FROM patients WHERE id = ?`, p2.ID).Scan(&alias2)
	_, _ = v.db.Exec(`UPDATE patients SET code_alias_enc = ? WHERE id = ?`, alias2, p1.ID)
	v.mu.Unlock()
	if _, err := v.ListPatients(); err == nil {
		t.Fatalf("expected AAD mismatch when swapping code_alias_enc between patients")
	}

	v.mu.Lock()
	_, _ = v.db.Exec(`UPDATE patients SET code_alias_enc = ?, status_enc = ? WHERE id = ?`, alias1, alias1, p1.ID)
	v.mu.Unlock()
	if _, err := v.ListPatients(); err == nil {
		t.Fatalf("expected AAD mismatch when swapping code_alias_enc into status_enc")
	}

	// 5. vault_meta.verifier sem AAD esperada deve falhar no Unlock.
	v.mu.Lock()
	wrongVerifier, err := encryptWithKey(keyCopy, "vault_meta:wrong:1", vaultVerifierPlain)
	if err != nil {
		v.mu.Unlock()
		t.Fatal(err)
	}
	_, _ = v.db.Exec(`UPDATE vault_meta SET verifier = ? WHERE id = 1`, wrongVerifier)
	v.mu.Unlock()
	v.Lock()

	if err := v.Unlock(pass); !errors.Is(err, ErrInvalidVaultPass) {
		t.Fatalf("expected ErrInvalidVaultPass when vault_meta.verifier AAD is tampered, got %v", err)
	}
}

// TestSQLiteStoreClinicalBarrierAndNormalization valida a normalização de caminhos
// em containsVaultPath (//, /./, /../), a barreira RF-PSI-06 em Tags, Query,
// LinkWithRelation, GetLinks e AddBookmark, além da deduplicação na migração (RF-PSI-06, RF-ARQ-04, RF-CORE-02, RF-CORE-03).
func TestSQLiteStoreClinicalBarrierAndNormalization(t *testing.T) {
	const mp = "/mnt/cofre_clinico"

	// Testes unitários de containsVaultPath.
	for _, tc := range []struct {
		text string
		want bool
	}{
		{"/mnt/cofre_clinico", true},
		{"/mnt/cofre_clinico/clinica.db", true},
		{"/mnt//cofre_clinico/./clinica.db", true},
		{"/mnt/tmp/../cofre_clinico/clinica.db", true},
		{"file:///mnt/tmp/../cofre_clinico/prontuario.md", true},
		{"Backup em /MNT/A/../COFRE_CLINICO/nota.md hoje", true},
		{"/mnt/cofre_clinico/../outro/arquivo.txt", false},
		{"/mnt/cofre_clinico_backup/clinica.db", false},
		{"/home/user/docs", false},
	} {
		if got := containsVaultPath(tc.text, mp); got != tc.want {
			t.Fatalf("containsVaultPath(%q, %q) = %v, want %v", tc.text, mp, got, tc.want)
		}
	}

	dbPath := filepath.Join(t.TempDir(), "core.db")
	store, err := OpenSQLiteStore(dbPath, mp)
	if err != nil {
		t.Fatalf("OpenSQLiteStore failed: %v", err)
	}

	// Barreira em SearchRegistry.Upsert com path normalizado em item.Tags.
	if err := store.Upsert(contracts.SearchItem{
		ID:         "file:tag-leak",
		Module:     contracts.ModFiles,
		EntityType: "file",
		Title:      "Backup",
		Snippet:    "Nota normal",
		Tags:       []string{"arq", "/mnt/tmp/../cofre_clinico/clinica.db"},
	}); err != nil {
		t.Fatalf("Upsert with vault tag failed: %v", err)
	}
	var cnt int
	if err := store.db.QueryRow(`SELECT COUNT(*) FROM search_index WHERE id = 'file:tag-leak'`).Scan(&cnt); err != nil || cnt != 0 {
		t.Fatalf("expected item with vault tag not persisted, count=%d err=%v", cnt, err)
	}

	// Inserção direta em search_index com path do cofre em tags -> filtrada por Query.
	if _, err := store.db.Exec(
		`INSERT INTO search_index (id, module, entity_type, title, snippet, tags, updated_at) VALUES (?, ?, ?, ?, ?, ?, '2026-12-14T00:00:00Z')`,
		"rogue-tag", string(contracts.ModFiles), "file", "Public Title", "Public Snippet", `["/mnt//./cofre_clinico/clinica.db"]`,
	); err != nil {
		t.Fatal(err)
	}
	if err := store.Upsert(contracts.SearchItem{
		ID:         "doc:ok",
		Module:     contracts.ModTeaching,
		EntityType: "lesson",
		Title:      "Aula Publica",
		Snippet:    "Conteudo seguro",
	}); err != nil {
		t.Fatal(err)
	}
	res, err := store.Query("", 50)
	if err != nil || len(res) != 1 || res[0].ID != "doc:ok" {
		t.Fatalf("expected only doc:ok returned by Query, got %+v err=%v", res, err)
	}
	if blocked, err := store.Query("/mnt/tmp/../cofre_clinico", 10); err != nil || len(blocked) != 0 {
		t.Fatalf("expected Query with vault path to return empty, got %+v err=%v", blocked, err)
	}

	// Barreira em LinkWithRelation e GetLinks com tipos clínicos e caminhos no cofre.
	if err := store.LinkWithRelation("task", "1", "file", "/mnt/tmp/../cofre_clinico/clinica.db", "ref"); !errors.Is(err, contracts.ErrClinicalPrivacyViolation) {
		t.Fatalf("expected ErrClinicalPrivacyViolation on LinkWithRelation with vault path, got %v", err)
	}
	if _, err := store.GetLinks("patient", "1"); !errors.Is(err, contracts.ErrClinicalPrivacyViolation) {
		t.Fatalf("expected ErrClinicalPrivacyViolation on GetLinks(patient), got %v", err)
	}
	if _, err := store.GetLinks("file", "/mnt//cofre_clinico/clinica.db"); !errors.Is(err, contracts.ErrClinicalPrivacyViolation) {
		t.Fatalf("expected ErrClinicalPrivacyViolation on GetLinks(vault path), got %v", err)
	}

	// Barreira e deduplicação/upsert em BookmarkStore.AddBookmark.
	if _, err := store.AddBookmark(contracts.FileBookmark{
		Path:  "/mnt/tmp/../cofre_clinico/clinica.db",
		Alias: "Proibido",
	}); !errors.Is(err, contracts.ErrClinicalPrivacyViolation) {
		t.Fatalf("expected ErrClinicalPrivacyViolation on AddBookmark inside vault, got %v", err)
	}
	b1, err := store.AddBookmark(contracts.FileBookmark{
		Path:  "/home/user/docs/",
		Alias: "Docs v1",
		Tags:  []string{"a"},
	})
	if err != nil {
		t.Fatalf("AddBookmark #1: %v", err)
	}
	b2, err := store.AddBookmark(contracts.FileBookmark{
		Path:  "/home/user/./docs",
		Alias: "Docs v2",
		Tags:  []string{"a", "b"},
	})
	if err != nil {
		t.Fatalf("AddBookmark #2: %v", err)
	}
	if b1.ID != b2.ID {
		t.Fatalf("expected upsert to reuse bookmark ID %d, got %d", b1.ID, b2.ID)
	}
	bms, err := store.ListBookmarks()
	if err != nil || len(bms) != 1 || bms[0].Alias != "Docs v2" || bms[0].Path != "/home/user/docs" {
		t.Fatalf("expected single normalized bookmark, got %+v err=%v", bms, err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	// Verifica deduplicação automática de file_bookmarks e student_grades na migração de banco pré-existente.
	rawDB, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = rawDB.Exec(`DROP INDEX IF EXISTS idx_file_bookmarks_path;`)
	_, _ = rawDB.Exec(`DROP INDEX IF EXISTS idx_student_grades_unique;`)
	_, _ = rawDB.Exec(`INSERT INTO file_bookmarks (path, alias, tags, created_at) VALUES ('/home/user/docs/', 'Dup', '[]', '2026-12-14T00:00:00Z')`)
	_, _ = rawDB.Exec(`INSERT INTO academic_hierarchy (parent_id, level, name, semester) VALUES (NULL, 'CLASS', 'Turma Mig', '2026.2')`)
	var classID int64
	_ = rawDB.QueryRow(`SELECT id FROM academic_hierarchy WHERE name = 'Turma Mig'`).Scan(&classID)
	_, _ = rawDB.Exec(`INSERT INTO student_grades (class_id, student_identifier, evaluation_name, score, weight, absences) VALUES (?, 'ALU-1', 'P1', 5.0, 1, 0)`, classID)
	_, _ = rawDB.Exec(`INSERT INTO student_grades (class_id, student_identifier, evaluation_name, score, weight, absences) VALUES (?, 'ALU-1', 'P1', 9.0, 1, 2)`, classID)
	_ = rawDB.Close()

	reopened, err := OpenSQLiteStore(dbPath, mp)
	if err != nil {
		t.Fatalf("reopen OpenSQLiteStore after duplicate injection failed: %v", err)
	}
	defer reopened.Close()

	bmsAfter, err := reopened.ListBookmarks()
	if err != nil || len(bmsAfter) != 1 {
		t.Fatalf("expected 1 deduplicated bookmark after migrate, got %+v err=%v", bmsAfter, err)
	}
	gradesAfter, err := reopened.ListStudentGrades(classID)
	if err != nil || len(gradesAfter) != 1 || gradesAfter[0].Score != 9.0 {
		t.Fatalf("expected 1 deduplicated grade keeping latest score=9.0, got %+v err=%v", gradesAfter, err)
	}
}

// TestSQLiteStorePostponeRoutinesCalendarHealthAndGrades valida a promoção
// atômica para ZOMBIE em IncrementPostpone, o reset virtual em ListRoutines(today),
// o limite exclusivo start_time < end para eventos de duração zero em
// ListEventsBetween, a normalização de data em UpsertHealthLog e o upsert em
// SaveStudentGrade sem duplicatas (RF-TDAH-06, RF-TDAH-07, RF-CAL-01, RF-PSI-05, RF-DOC-04).
func TestSQLiteStorePostponeRoutinesCalendarHealthAndGrades(t *testing.T) {
	store, err := OpenSQLiteStore(filepath.Join(t.TempDir(), "core.db"), "/mnt/cofre_clinico")
	if err != nil {
		t.Fatalf("OpenSQLiteStore failed: %v", err)
	}
	defer store.Close()

	// Verifica PRAGMAs no core.db (WAL, foreign_keys=1 e busy_timeout=5000).
	var jm string
	var fk, bt int
	if err := store.db.QueryRow(`PRAGMA journal_mode;`).Scan(&jm); err != nil || !strings.EqualFold(jm, "wal") {
		t.Fatalf("expected journal_mode=wal, got %q err=%v", jm, err)
	}
	if err := store.db.QueryRow(`PRAGMA foreign_keys;`).Scan(&fk); err != nil || fk != 1 {
		t.Fatalf("expected foreign_keys=1, got %d err=%v", fk, err)
	}
	if err := store.db.QueryRow(`PRAGMA busy_timeout;`).Scan(&bt); err != nil || bt != 5000 {
		t.Fatalf("expected busy_timeout=5000, got %d err=%v", bt, err)
	}

	// 1. IncrementPostpone promove atomicamente para ZOMBIE ao atingir 3 adiamentos.
	tk, err := store.CreateTask(contracts.Task{
		Title:   "Tarefa adiada",
		Context: contracts.CtxTDAH,
		Status:  contracts.TaskStatusTodo,
	})
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 2; i++ {
		tk, err = store.IncrementPostpone(tk.ID)
		if err != nil || tk.PostponeCount != i || tk.Status != contracts.TaskStatusTodo {
			t.Fatalf("postpone #%d unexpected: %+v err=%v", i, tk, err)
		}
	}
	tk, err = store.IncrementPostpone(tk.ID)
	if err != nil || tk.PostponeCount != 3 || tk.Status != contracts.TaskStatusZombie {
		t.Fatalf("postpone #3 expected ZOMBIE, got %+v err=%v", tk, err)
	}

	// 2. ListRoutines(today) retorna Done=false quando today != "" e reset_date != today.
	rt, err := store.CreateRoutine("Alongar", "2026-12-14")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.ToggleRoutine(rt.ID, "2026-12-14"); err != nil {
		t.Fatal(err)
	}
	sameDay, err := store.ListRoutines("2026-12-14")
	if err != nil || len(sameDay) != 1 || !sameDay[0].Done {
		t.Fatalf("expected Done=true on same day, got %+v err=%v", sameDay, err)
	}
	nextDay, err := store.ListRoutines("2026-12-15")
	if err != nil || len(nextDay) != 1 || nextDay[0].Done {
		t.Fatalf("expected Done=false on different day without explicit reset, got %+v err=%v", nextDay, err)
	}

	// 3. ListEventsBetween exclui evento de duração zero no limite superior exato (start_time < end).
	rangeStart := time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC)
	rangeEnd := time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)
	if _, err := store.CreateEvent(contracts.CalendarEvent{
		Title:     "Inicio exato",
		Context:   contracts.CtxPESSOAL,
		StartTime: rangeStart,
		EndTime:   rangeStart,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateEvent(contracts.CalendarEvent{
		Title:     "Meia noite seguinte",
		Context:   contracts.CtxPESSOAL,
		StartTime: rangeEnd,
		EndTime:   rangeEnd,
	}); err != nil {
		t.Fatal(err)
	}
	evs, err := store.ListEventsBetween(rangeStart, rangeEnd)
	if err != nil || len(evs) != 1 || evs[0].Title != "Inicio exato" {
		t.Fatalf("expected only zero-duration event at rangeStart, got %+v err=%v", evs, err)
	}

	// 4. UpsertHealthLog normaliza espaços de log.Date.
	savedLog, err := store.UpsertHealthLog(contracts.HealthPersonalLog{
		Date:       "  2026-12-14  ",
		SleepHours: 7.0,
	})
	if err != nil || savedLog.Date != "2026-12-14" {
		t.Fatalf("expected trimmed Date='2026-12-14', got %+v err=%v", savedLog, err)
	}
	fetchedLog, err := store.GetHealthLogByDate("2026-12-14")
	if err != nil || fetchedLog == nil || fetchedLog.Date != "2026-12-14" {
		t.Fatalf("expected GetHealthLogByDate to find trimmed date, got %+v err=%v", fetchedLog, err)
	}

	// 5. SaveStudentGrade com ID==0 faz upsert sem duplicar (class_id, student_identifier, evaluation_name).
	cls, err := store.CreateAcademicNode(contracts.AcademicNode{
		Level:    "CLASS",
		Name:     "Turma Unica",
		Semester: "2026.2",
	})
	if err != nil {
		t.Fatal(err)
	}
	g1, err := store.SaveStudentGrade(contracts.StudentGrade{
		ClassID:           cls.ID,
		StudentIdentifier: "2026100",
		EvaluationName:    "P1",
		Score:             6.0,
		Weight:            1.0,
		Absences:          2,
	})
	if err != nil {
		t.Fatal(err)
	}
	g2, err := store.SaveStudentGrade(contracts.StudentGrade{
		ClassID:           cls.ID,
		StudentIdentifier: "2026100",
		EvaluationName:    "P1",
		Score:             8.5,
		Weight:            2.0,
		Absences:          1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if g1.ID != g2.ID {
		t.Fatalf("expected SaveStudentGrade upsert to preserve ID %d, got %d", g1.ID, g2.ID)
	}
	grades, err := store.ListStudentGrades(cls.ID)
	if err != nil || len(grades) != 1 || grades[0].Score != 8.5 || grades[0].Weight != 2.0 || grades[0].Absences != 1 {
		t.Fatalf("expected 1 updated student grade, got %+v err=%v", grades, err)
	}
}
