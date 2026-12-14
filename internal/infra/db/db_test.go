package db

import (
	"bytes"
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

type testBus struct {
	mu       sync.Mutex
	handlers map[contracts.EventTopic][]contracts.EventHandler
	events   []contracts.DomainEvent
}

func newTestBus() *testBus {
	return &testBus{
		handlers: make(map[contracts.EventTopic][]contracts.EventHandler),
	}
}

func (b *testBus) Subscribe(topic contracts.EventTopic, handler contracts.EventHandler) {
	b.mu.Lock()
	b.handlers[topic] = append(b.handlers[topic], handler)
	b.mu.Unlock()
}

func (b *testBus) Publish(event contracts.DomainEvent) {
	b.mu.Lock()
	b.events = append(b.events, event)
	hs := append([]contracts.EventHandler(nil), b.handlers[event.Topic]...)
	b.mu.Unlock()
	for _, h := range hs {
		h(event)
	}
}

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

func assertASCIIOnly(t *testing.T, s string) {
	t.Helper()
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] > 0x7E {
			t.Fatalf("string %q contains non-ASCII byte 0x%02X at index %d", s, s[i], i)
		}
	}
}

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

	// Verify PRAGMAs.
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

	// Verify idempotent seeding + ASCII-safe defaults (RNF-02).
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

	// TaskStore CRUD + subtasks + routines.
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

	// CalendarStore CRUD.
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

	// BookmarkStore CRUD.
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

	// PersonalHealthStore CRUD.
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

	// TeachingStore CRUD (using seeded SUBJECT and CLASS IDs).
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

	// CodingStore CRUD.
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

	// LinkGraph.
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

func TestSQLiteStoreSearchRegistryClinicalBarrier(t *testing.T) {
	vaultMP := "/mnt/cofre_clinico"
	store, err := OpenSQLiteStore(filepath.Join(t.TempDir(), "core.db"), vaultMP)
	if err != nil {
		t.Fatalf("OpenSQLiteStore failed: %v", err)
	}
	defer store.Close()

	// Legitimate non-clinical items.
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

	// Clinical barrier cases that MUST be ignored and never stored.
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

	// Even if clinical rows were inserted manually into search_index, Query MUST filter them out.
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

	// 1. Disk unmounted -> VaultDiskMissing & Unlock fails.
	writeMounts("/dev/sda1 / ext4 rw 0 0\n")
	guard := vault.NewMountGuard(vaultDir, 5*time.Minute, mountsPath)
	v := NewEncryptedVault(guard, bus)

	if st := v.Status(); st != contracts.VaultDiskMissing {
		t.Fatalf("expected VaultDiskMissing when unmounted, got %v", st)
	}
	if err := v.Unlock("SenhaForte#2026"); !errors.Is(err, ErrVaultDiskMissing) {
		t.Fatalf("expected ErrVaultDiskMissing on Unlock while unmounted, got %v", err)
	}

	// 2. Mounted on SAME device as '/' -> rejected as VaultDiskMissing.
	writeMounts("/dev/sda1 / ext4 rw 0 0\n/dev/sda1 " + vaultDir + " ext4 rw 0 0\n")
	if st := v.Status(); st != contracts.VaultDiskMissing {
		t.Fatalf("expected VaultDiskMissing when sharing root device, got %v", st)
	}
	if err := v.Unlock("SenhaForte#2026"); !errors.Is(err, ErrVaultDiskMissing) {
		t.Fatalf("expected ErrVaultDiskMissing on same-device mount, got %v", err)
	}

	// 3. Mounted on SEPARATE device -> VaultLocked, then Unlock succeeds.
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

	// Keep slice header alias to verify in-memory zeroing on Lock().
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

	// Lock explicitly -> verify key zeroed, handle closed, event emitted.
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

	// Verify raw bytes on disk do NOT contain plaintext patient code or evolution notes.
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

	// 4. Wrong passphrase MUST fail and keep vault locked; right passphrase MUST reopen and decrypt.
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

	// 5. Auto-lock after timeout + key zeroing + TouchActivity reset.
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
