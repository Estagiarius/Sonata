package db

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"tui-workspace/internal/contracts"
)

const (
	defaultVaultMountPoint = "/mnt/cofre_clinico"
	timeStorageLayout      = "2006-01-02T15:04:05.000000000Z"
)

var (
	_ contracts.TaskStore           = (*SQLiteStore)(nil)
	_ contracts.CalendarStore       = (*SQLiteStore)(nil)
	_ contracts.BookmarkStore       = (*SQLiteStore)(nil)
	_ contracts.PersonalHealthStore = (*SQLiteStore)(nil)
	_ contracts.TeachingStore       = (*SQLiteStore)(nil)
	_ contracts.CodingStore         = (*SQLiteStore)(nil)
	_ contracts.SearchRegistry      = (*SQLiteStore)(nil)
	_ contracts.LinkGraph           = (*SQLiteStore)(nil)
)

// SQLiteStore wraps core.db using pure-Go modernc.org/sqlite.
type SQLiteStore struct {
	db              *sql.DB
	vaultMountPoint string
}

// OpenSQLiteStore opens (creating parent directories if needed) core.db,
// configures SQLite PRAGMAs, and executes idempotent schema migrations.
func OpenSQLiteStore(dbPath string, vaultMountPoint string) (*SQLiteStore, error) {
	resolvedPath, err := resolveCoreDBPath(dbPath)
	if err != nil {
		return nil, err
	}

	if err := ensureParentDir(resolvedPath); err != nil {
		return nil, err
	}

	mp := strings.TrimSpace(vaultMountPoint)
	if mp == "" {
		mp = defaultVaultMountPoint
	} else {
		mp = filepath.Clean(mp)
	}

	db, err := sql.Open("sqlite", resolvedPath)
	if err != nil {
		return nil, fmt.Errorf("open sqlite %s: %w", resolvedPath, err)
	}
	db.SetMaxOpenConns(1)

	if err := configureSQLitePragmas(db); err != nil {
		_ = db.Close()
		return nil, err
	}
	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("ping sqlite %s: %w", resolvedPath, err)
	}

	store := &SQLiteStore{
		db:              db,
		vaultMountPoint: mp,
	}
	if err := store.migrate(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return store, nil
}

// Close closes the underlying SQLite database handle.
func (s *SQLiteStore) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

func resolveCoreDBPath(dbPath string) (string, error) {
	p := strings.TrimSpace(dbPath)
	if p != "" {
		return p, nil
	}
	if xdg := strings.TrimSpace(os.Getenv("XDG_DATA_HOME")); xdg != "" {
		return filepath.Join(xdg, "tui-workspace", "core.db"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve user home dir: %w", err)
	}
	return filepath.Join(home, ".local", "share", "tui-workspace", "core.db"), nil
}

func ensureParentDir(dbPath string) error {
	if dbPath == ":memory:" || strings.HasPrefix(dbPath, "file::memory:") || strings.Contains(dbPath, "mode=memory") {
		return nil
	}
	fsPath := dbPath
	if strings.HasPrefix(fsPath, "file:") {
		fsPath = strings.TrimPrefix(fsPath, "file:")
		if idx := strings.IndexByte(fsPath, '?'); idx >= 0 {
			fsPath = fsPath[:idx]
		}
	}
	dir := filepath.Dir(fsPath)
	if dir == "" || dir == "." {
		return nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create sqlite parent dir %s: %w", dir, err)
	}
	return nil
}

func configureSQLitePragmas(db *sql.DB) error {
	pragmas := []string{
		"PRAGMA journal_mode=WAL;",
		"PRAGMA busy_timeout=5000;",
		"PRAGMA foreign_keys=ON;",
	}
	for _, p := range pragmas {
		if _, err := db.Exec(p); err != nil {
			return fmt.Errorf("execute %s: %w", p, err)
		}
	}
	return nil
}

func (s *SQLiteStore) migrate() error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS tasks (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			title TEXT NOT NULL,
			description TEXT NOT NULL DEFAULT '',
			context TEXT NOT NULL DEFAULT 'TDAH',
			status TEXT NOT NULL DEFAULT 'INBOX',
			priority INTEGER NOT NULL DEFAULT 0,
			due_date TEXT,
			postpone_count INTEGER NOT NULL DEFAULT 0,
			parent_task_id INTEGER REFERENCES tasks(id) ON DELETE CASCADE,
			created_at TEXT NOT NULL
		);`,
		`CREATE INDEX IF NOT EXISTS idx_tasks_status_context ON tasks(status, context);`,
		`CREATE INDEX IF NOT EXISTS idx_tasks_parent ON tasks(parent_task_id);`,

		`CREATE TABLE IF NOT EXISTS routine_items (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			title TEXT NOT NULL,
			done INTEGER NOT NULL DEFAULT 0,
			reset_date TEXT NOT NULL DEFAULT '',
			sort_order INTEGER NOT NULL DEFAULT 0
		);`,

		`CREATE TABLE IF NOT EXISTS calendar_events (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			title TEXT NOT NULL,
			context TEXT NOT NULL DEFAULT 'PESSOAL',
			start_time TEXT NOT NULL,
			end_time TEXT NOT NULL,
			is_transition_buffer INTEGER NOT NULL DEFAULT 0,
			linked_task_id INTEGER REFERENCES tasks(id) ON DELETE SET NULL,
			ics_uid TEXT NOT NULL DEFAULT ''
		);`,
		`CREATE INDEX IF NOT EXISTS idx_calendar_events_range ON calendar_events(start_time, end_time);`,
		`CREATE INDEX IF NOT EXISTS idx_calendar_events_ics_uid ON calendar_events(ics_uid);`,

		`CREATE TABLE IF NOT EXISTS academic_hierarchy (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			parent_id INTEGER REFERENCES academic_hierarchy(id) ON DELETE CASCADE,
			level TEXT NOT NULL,
			name TEXT NOT NULL,
			semester TEXT NOT NULL DEFAULT ''
		);`,

		`CREATE TABLE IF NOT EXISTS lesson_plans (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			class_id INTEGER NOT NULL REFERENCES academic_hierarchy(id) ON DELETE CASCADE,
			date TEXT NOT NULL DEFAULT '',
			topic TEXT NOT NULL,
			objectives TEXT NOT NULL DEFAULT '',
			methodology TEXT NOT NULL DEFAULT '',
			resources TEXT NOT NULL DEFAULT '',
			delivered_notes TEXT NOT NULL DEFAULT '',
			stop_point TEXT NOT NULL DEFAULT '',
			next_pending TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL DEFAULT 'Planejada'
		);`,
		`CREATE INDEX IF NOT EXISTS idx_lesson_plans_class ON lesson_plans(class_id);`,

		`CREATE TABLE IF NOT EXISTS student_grades (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			class_id INTEGER NOT NULL REFERENCES academic_hierarchy(id) ON DELETE CASCADE,
			student_identifier TEXT NOT NULL,
			evaluation_name TEXT NOT NULL,
			score REAL NOT NULL DEFAULT 0,
			weight REAL NOT NULL DEFAULT 1,
			absences INTEGER NOT NULL DEFAULT 0
		);`,
		`CREATE INDEX IF NOT EXISTS idx_student_grades_class ON student_grades(class_id);`,

		`CREATE TABLE IF NOT EXISTS teaching_materials (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			subject_id INTEGER NOT NULL REFERENCES academic_hierarchy(id) ON DELETE CASCADE,
			title TEXT NOT NULL,
			file_path TEXT NOT NULL,
			tags TEXT NOT NULL DEFAULT '[]',
			created_at TEXT NOT NULL
		);`,
		`CREATE INDEX IF NOT EXISTS idx_teaching_materials_subject ON teaching_materials(subject_id);`,

		`CREATE TABLE IF NOT EXISTS dev_cards (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			repo_path TEXT NOT NULL DEFAULT '',
			title TEXT NOT NULL,
			"column" TEXT NOT NULL DEFAULT 'BACKLOG',
			priority INTEGER NOT NULL DEFAULT 0,
			branch TEXT NOT NULL DEFAULT '',
			context_snapshot_json TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL
		);`,

		`CREATE TABLE IF NOT EXISTS code_snippets (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			title TEXT NOT NULL,
			language TEXT NOT NULL DEFAULT '',
			tags TEXT NOT NULL DEFAULT '[]',
			code TEXT NOT NULL DEFAULT '',
			summary TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL
		);`,

		`CREATE TABLE IF NOT EXISTS health_personal_logs (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			date TEXT NOT NULL UNIQUE,
			sleep_hours REAL NOT NULL DEFAULT 0,
			sleep_quality INTEGER NOT NULL DEFAULT 0,
			energy_level INTEGER NOT NULL DEFAULT 0,
			mood_score INTEGER NOT NULL DEFAULT 0,
			medication_taken INTEGER NOT NULL DEFAULT 0,
			notes TEXT NOT NULL DEFAULT ''
		);`,

		`CREATE TABLE IF NOT EXISTS entity_links (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			source_type TEXT NOT NULL,
			source_id TEXT NOT NULL,
			target_type TEXT NOT NULL,
			target_id TEXT NOT NULL,
			relation TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL,
			UNIQUE(source_type, source_id, target_type, target_id, relation)
		);`,
		`CREATE INDEX IF NOT EXISTS idx_entity_links_src ON entity_links(source_type, source_id);`,
		`CREATE INDEX IF NOT EXISTS idx_entity_links_tgt ON entity_links(target_type, target_id);`,

		`CREATE TABLE IF NOT EXISTS file_bookmarks (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			path TEXT NOT NULL,
			alias TEXT NOT NULL DEFAULT '',
			tags TEXT NOT NULL DEFAULT '[]',
			created_at TEXT NOT NULL
		);`,

		`CREATE TABLE IF NOT EXISTS search_index (
			id TEXT PRIMARY KEY,
			module TEXT NOT NULL,
			entity_type TEXT NOT NULL,
			title TEXT NOT NULL,
			snippet TEXT NOT NULL DEFAULT '',
			tags TEXT NOT NULL DEFAULT '[]',
			updated_at TEXT NOT NULL
		);`,
	}

	for _, stmt := range stmts {
		if _, err := s.db.Exec(stmt); err != nil {
			return fmt.Errorf("migrate sqlite schema: %w", err)
		}
	}
	return nil
}

// SeedDefaultsIfEmpty inserts minimal ASCII-safe default routines and example
// academic hierarchy nodes when those tables are empty.
func (s *SQLiteStore) SeedDefaultsIfEmpty(today string) error {
	dateStr := strings.TrimSpace(today)
	if dateStr == "" {
		dateStr = time.Now().Format("2006-01-02")
	}

	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("begin seed tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var routineCount int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM routine_items`).Scan(&routineCount); err != nil {
		return fmt.Errorf("count routine_items: %w", err)
	}
	if routineCount == 0 {
		defaults := []string{
			"Revisao matinal e hidratacao",
			"Definir 3 focos do dia",
			"Checar agenda e buffers de transicao",
			"Ritual de encerramento do expediente",
		}
		for i, title := range defaults {
			if _, err := tx.Exec(
				`INSERT INTO routine_items (title, done, reset_date, sort_order) VALUES (?, 0, ?, ?)`,
				title, dateStr, i+1,
			); err != nil {
				return fmt.Errorf("seed routine item: %w", err)
			}
		}
	}

	var academicCount int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM academic_hierarchy`).Scan(&academicCount); err != nil {
		return fmt.Errorf("count academic_hierarchy: %w", err)
	}
	if academicCount == 0 {
		res, err := tx.Exec(
			`INSERT INTO academic_hierarchy (parent_id, level, name, semester) VALUES (NULL, 'INST', 'Universidade Exemplo', '')`,
		)
		if err != nil {
			return fmt.Errorf("seed INST node: %w", err)
		}
		instID, err := res.LastInsertId()
		if err != nil {
			return err
		}

		res, err = tx.Exec(
			`INSERT INTO academic_hierarchy (parent_id, level, name, semester) VALUES (?, 'COURSE', 'Graduacao em Computacao', '')`,
			instID,
		)
		if err != nil {
			return fmt.Errorf("seed COURSE node: %w", err)
		}
		courseID, err := res.LastInsertId()
		if err != nil {
			return err
		}

		res, err = tx.Exec(
			`INSERT INTO academic_hierarchy (parent_id, level, name, semester) VALUES (?, 'SUBJECT', 'Algoritmos e Estruturas de Dados', '')`,
			courseID,
		)
		if err != nil {
			return fmt.Errorf("seed SUBJECT node: %w", err)
		}
		subjectID, err := res.LastInsertId()
		if err != nil {
			return err
		}

		if _, err := tx.Exec(
			`INSERT INTO academic_hierarchy (parent_id, level, name, semester) VALUES (?, 'CLASS', 'Turma A - Noturno', '2026.2')`,
			subjectID,
		); err != nil {
			return fmt.Errorf("seed CLASS node: %w", err)
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit seed tx: %w", err)
	}
	return nil
}

// --- TaskStore implementation ---

func (s *SQLiteStore) CreateTask(t contracts.Task) (contracts.Task, error) {
	if strings.TrimSpace(t.Context) == "" {
		t.Context = contracts.CtxTDAH
	}
	if strings.TrimSpace(t.Status) == "" {
		t.Status = contracts.TaskStatusInbox
	}
	if t.CreatedAt.IsZero() {
		t.CreatedAt = time.Now().UTC()
	} else {
		t.CreatedAt = t.CreatedAt.UTC()
	}

	var dueVal sql.NullString
	if t.DueDate != nil && !t.DueDate.IsZero() {
		dueVal = sql.NullString{String: formatTime(*t.DueDate), Valid: true}
	}
	var parentVal sql.NullInt64
	if t.ParentTaskID != nil && *t.ParentTaskID > 0 {
		parentVal = sql.NullInt64{Int64: *t.ParentTaskID, Valid: true}
	}

	res, err := s.db.Exec(
		`INSERT INTO tasks (title, description, context, status, priority, due_date, postpone_count, parent_task_id, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		t.Title, t.Description, t.Context, t.Status, t.Priority, dueVal, t.PostponeCount, parentVal, formatTime(t.CreatedAt),
	)
	if err != nil {
		return contracts.Task{}, fmt.Errorf("create task: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return contracts.Task{}, fmt.Errorf("task last insert id: %w", err)
	}
	t.ID = id
	return t, nil
}

func (s *SQLiteStore) UpdateTask(t contracts.Task) error {
	var dueVal sql.NullString
	if t.DueDate != nil && !t.DueDate.IsZero() {
		dueVal = sql.NullString{String: formatTime(*t.DueDate), Valid: true}
	}
	var parentVal sql.NullInt64
	if t.ParentTaskID != nil && *t.ParentTaskID > 0 {
		parentVal = sql.NullInt64{Int64: *t.ParentTaskID, Valid: true}
	}

	res, err := s.db.Exec(
		`UPDATE tasks
		 SET title = ?, description = ?, context = ?, status = ?, priority = ?, due_date = ?, postpone_count = ?, parent_task_id = ?
		 WHERE id = ?`,
		t.Title, t.Description, t.Context, t.Status, t.Priority, dueVal, t.PostponeCount, parentVal, t.ID,
	)
	if err != nil {
		return fmt.Errorf("update task %d: %w", t.ID, err)
	}
	affected, err := res.RowsAffected()
	if err == nil && affected == 0 {
		return fmt.Errorf("task %d: %w", t.ID, sql.ErrNoRows)
	}
	return nil
}

func (s *SQLiteStore) GetTask(id int64) (contracts.Task, error) {
	row := s.db.QueryRow(
		`SELECT id, title, description, context, status, priority, due_date, postpone_count, parent_task_id, created_at
		 FROM tasks WHERE id = ?`,
		id,
	)
	t, err := scanTask(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return contracts.Task{}, fmt.Errorf("task %d: %w", id, sql.ErrNoRows)
		}
		return contracts.Task{}, fmt.Errorf("get task %d: %w", id, err)
	}
	return t, nil
}

func (s *SQLiteStore) ListTasks(filter contracts.TaskFilter) ([]contracts.Task, error) {
	var clauses []string
	var args []any

	if strings.TrimSpace(filter.Status) != "" {
		clauses = append(clauses, "status = ?")
		args = append(args, filter.Status)
	} else if !filter.IncludeDone {
		clauses = append(clauses, "status NOT IN (?, ?)")
		args = append(args, contracts.TaskStatusDone, contracts.TaskStatusArchived)
	}
	if strings.TrimSpace(filter.Context) != "" {
		clauses = append(clauses, "context = ?")
		args = append(args, filter.Context)
	}
	if filter.ParentTaskID != nil {
		clauses = append(clauses, "parent_task_id = ?")
		args = append(args, *filter.ParentTaskID)
	}

	query := `SELECT id, title, description, context, status, priority, due_date, postpone_count, parent_task_id, created_at FROM tasks`
	if len(clauses) > 0 {
		query += " WHERE " + strings.Join(clauses, " AND ")
	}
	query += " ORDER BY priority DESC, id ASC"

	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, fmt.Errorf("list tasks: %w", err)
	}
	defer rows.Close()

	var out []contracts.Task
	for rows.Next() {
		t, err := scanTask(rows)
		if err != nil {
			return nil, fmt.Errorf("scan task: %w", err)
		}
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate tasks: %w", err)
	}
	return out, nil
}

func (s *SQLiteStore) DeleteTask(id int64) error {
	if _, err := s.db.Exec(`DELETE FROM tasks WHERE id = ?`, id); err != nil {
		return fmt.Errorf("delete task %d: %w", id, err)
	}
	return nil
}

func (s *SQLiteStore) IncrementPostpone(id int64) (contracts.Task, error) {
	res, err := s.db.Exec(`UPDATE tasks SET postpone_count = postpone_count + 1 WHERE id = ?`, id)
	if err != nil {
		return contracts.Task{}, fmt.Errorf("increment postpone %d: %w", id, err)
	}
	affected, err := res.RowsAffected()
	if err == nil && affected == 0 {
		return contracts.Task{}, fmt.Errorf("task %d: %w", id, sql.ErrNoRows)
	}
	return s.GetTask(id)
}

func (s *SQLiteStore) ListSubtasks(parentID int64) ([]contracts.Task, error) {
	rows, err := s.db.Query(
		`SELECT id, title, description, context, status, priority, due_date, postpone_count, parent_task_id, created_at
		 FROM tasks WHERE parent_task_id = ? ORDER BY priority DESC, id ASC`,
		parentID,
	)
	if err != nil {
		return nil, fmt.Errorf("list subtasks for %d: %w", parentID, err)
	}
	defer rows.Close()

	var out []contracts.Task
	for rows.Next() {
		t, err := scanTask(rows)
		if err != nil {
			return nil, fmt.Errorf("scan subtask: %w", err)
		}
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate subtasks: %w", err)
	}
	return out, nil
}

func (s *SQLiteStore) ListRoutines(today string) ([]contracts.RoutineItem, error) {
	_ = today
	rows, err := s.db.Query(
		`SELECT id, title, done, reset_date, sort_order FROM routine_items ORDER BY sort_order ASC, id ASC`,
	)
	if err != nil {
		return nil, fmt.Errorf("list routines: %w", err)
	}
	defer rows.Close()

	var out []contracts.RoutineItem
	for rows.Next() {
		var item contracts.RoutineItem
		var doneInt int
		if err := rows.Scan(&item.ID, &item.Title, &doneInt, &item.ResetDate, &item.SortOrder); err != nil {
			return nil, fmt.Errorf("scan routine item: %w", err)
		}
		item.Done = doneInt != 0
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate routines: %w", err)
	}
	return out, nil
}

func (s *SQLiteStore) ToggleRoutine(id int64, today string) error {
	var res sql.Result
	var err error
	if strings.TrimSpace(today) != "" {
		res, err = s.db.Exec(
			`UPDATE routine_items SET done = CASE WHEN done = 0 THEN 1 ELSE 0 END, reset_date = ? WHERE id = ?`,
			today, id,
		)
	} else {
		res, err = s.db.Exec(
			`UPDATE routine_items SET done = CASE WHEN done = 0 THEN 1 ELSE 0 END WHERE id = ?`,
			id,
		)
	}
	if err != nil {
		return fmt.Errorf("toggle routine %d: %w", id, err)
	}
	affected, err := res.RowsAffected()
	if err == nil && affected == 0 {
		return fmt.Errorf("routine %d: %w", id, sql.ErrNoRows)
	}
	return nil
}

func (s *SQLiteStore) ResetRoutinesIfNewDay(today string) error {
	dateStr := strings.TrimSpace(today)
	if dateStr == "" {
		return nil
	}
	if _, err := s.db.Exec(
		`UPDATE routine_items SET done = 0, reset_date = ? WHERE reset_date != ?`,
		dateStr, dateStr,
	); err != nil {
		return fmt.Errorf("reset routines for %s: %w", dateStr, err)
	}
	return nil
}

func (s *SQLiteStore) CreateRoutine(title string, today string) (contracts.RoutineItem, error) {
	var nextOrder int
	if err := s.db.QueryRow(`SELECT COALESCE(MAX(sort_order), 0) + 1 FROM routine_items`).Scan(&nextOrder); err != nil {
		return contracts.RoutineItem{}, fmt.Errorf("next routine sort_order: %w", err)
	}
	res, err := s.db.Exec(
		`INSERT INTO routine_items (title, done, reset_date, sort_order) VALUES (?, 0, ?, ?)`,
		title, today, nextOrder,
	)
	if err != nil {
		return contracts.RoutineItem{}, fmt.Errorf("create routine: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return contracts.RoutineItem{}, err
	}
	return contracts.RoutineItem{
		ID:        id,
		Title:     title,
		Done:      false,
		ResetDate: today,
		SortOrder: nextOrder,
	}, nil
}

// --- CalendarStore implementation ---

func (s *SQLiteStore) CreateEvent(ev contracts.CalendarEvent) (contracts.CalendarEvent, error) {
	if strings.TrimSpace(ev.Context) == "" {
		ev.Context = contracts.CtxPESSOAL
	}
	if ev.EndTime.IsZero() {
		ev.EndTime = ev.StartTime
	}

	var linkedVal sql.NullInt64
	if ev.LinkedTaskID != nil && *ev.LinkedTaskID > 0 {
		linkedVal = sql.NullInt64{Int64: *ev.LinkedTaskID, Valid: true}
	}

	res, err := s.db.Exec(
		`INSERT INTO calendar_events (title, context, start_time, end_time, is_transition_buffer, linked_task_id, ics_uid)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		ev.Title, ev.Context, formatTime(ev.StartTime), formatTime(ev.EndTime), boolToInt(ev.IsTransitionBuffer), linkedVal, ev.ICSUID,
	)
	if err != nil {
		return contracts.CalendarEvent{}, fmt.Errorf("create calendar event: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return contracts.CalendarEvent{}, err
	}
	ev.ID = id
	return ev, nil
}

func (s *SQLiteStore) UpdateEvent(ev contracts.CalendarEvent) error {
	var linkedVal sql.NullInt64
	if ev.LinkedTaskID != nil && *ev.LinkedTaskID > 0 {
		linkedVal = sql.NullInt64{Int64: *ev.LinkedTaskID, Valid: true}
	}

	res, err := s.db.Exec(
		`UPDATE calendar_events
		 SET title = ?, context = ?, start_time = ?, end_time = ?, is_transition_buffer = ?, linked_task_id = ?, ics_uid = ?
		 WHERE id = ?`,
		ev.Title, ev.Context, formatTime(ev.StartTime), formatTime(ev.EndTime), boolToInt(ev.IsTransitionBuffer), linkedVal, ev.ICSUID, ev.ID,
	)
	if err != nil {
		return fmt.Errorf("update calendar event %d: %w", ev.ID, err)
	}
	affected, err := res.RowsAffected()
	if err == nil && affected == 0 {
		return fmt.Errorf("calendar event %d: %w", ev.ID, sql.ErrNoRows)
	}
	return nil
}

func (s *SQLiteStore) DeleteEvent(id int64) error {
	if _, err := s.db.Exec(`DELETE FROM calendar_events WHERE id = ?`, id); err != nil {
		return fmt.Errorf("delete calendar event %d: %w", id, err)
	}
	return nil
}

func (s *SQLiteStore) ListEventsBetween(start, end time.Time) ([]contracts.CalendarEvent, error) {
	if end.Before(start) {
		return nil, nil
	}
	startStr := formatTime(start)
	endStr := formatTime(end)

	var query string
	var args []any
	if start.Equal(end) {
		query = `SELECT id, title, context, start_time, end_time, is_transition_buffer, linked_task_id, ics_uid
			FROM calendar_events
			WHERE start_time <= ? AND end_time >= ?
			ORDER BY start_time ASC, id ASC`
		args = []any{startStr, startStr}
	} else {
		query = `SELECT id, title, context, start_time, end_time, is_transition_buffer, linked_task_id, ics_uid
			FROM calendar_events
			WHERE (end_time > ? AND start_time < ?) OR (start_time = end_time AND start_time >= ? AND start_time <= ?)
			ORDER BY start_time ASC, id ASC`
		args = []any{startStr, endStr, startStr, endStr}
	}

	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, fmt.Errorf("list calendar events: %w", err)
	}
	defer rows.Close()

	var out []contracts.CalendarEvent
	for rows.Next() {
		ev, err := scanCalendarEvent(rows)
		if err != nil {
			return nil, fmt.Errorf("scan calendar event: %w", err)
		}
		out = append(out, ev)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate calendar events: %w", err)
	}
	return out, nil
}

func (s *SQLiteStore) FindByICSUID(uid string) (*contracts.CalendarEvent, error) {
	if strings.TrimSpace(uid) == "" {
		return nil, nil
	}
	row := s.db.QueryRow(
		`SELECT id, title, context, start_time, end_time, is_transition_buffer, linked_task_id, ics_uid
		 FROM calendar_events WHERE ics_uid = ? LIMIT 1`,
		uid,
	)
	ev, err := scanCalendarEvent(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("find event by ics uid %s: %w", uid, err)
	}
	return &ev, nil
}

// --- BookmarkStore implementation ---

func (s *SQLiteStore) AddBookmark(b contracts.FileBookmark) (contracts.FileBookmark, error) {
	if b.CreatedAt.IsZero() {
		b.CreatedAt = time.Now().UTC()
	} else {
		b.CreatedAt = b.CreatedAt.UTC()
	}
	tagsJSON := encodeStringSlice(b.Tags)

	res, err := s.db.Exec(
		`INSERT INTO file_bookmarks (path, alias, tags, created_at) VALUES (?, ?, ?, ?)`,
		b.Path, b.Alias, tagsJSON, formatTime(b.CreatedAt),
	)
	if err != nil {
		return contracts.FileBookmark{}, fmt.Errorf("add bookmark: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return contracts.FileBookmark{}, err
	}
	b.ID = id
	return b, nil
}

func (s *SQLiteStore) RemoveBookmark(id int64) error {
	if _, err := s.db.Exec(`DELETE FROM file_bookmarks WHERE id = ?`, id); err != nil {
		return fmt.Errorf("remove bookmark %d: %w", id, err)
	}
	return nil
}

func (s *SQLiteStore) ListBookmarks() ([]contracts.FileBookmark, error) {
	rows, err := s.db.Query(`SELECT id, path, alias, tags, created_at FROM file_bookmarks ORDER BY id ASC`)
	if err != nil {
		return nil, fmt.Errorf("list bookmarks: %w", err)
	}
	defer rows.Close()

	var out []contracts.FileBookmark
	for rows.Next() {
		var b contracts.FileBookmark
		var tagsRaw, createdRaw string
		if err := rows.Scan(&b.ID, &b.Path, &b.Alias, &tagsRaw, &createdRaw); err != nil {
			return nil, fmt.Errorf("scan bookmark: %w", err)
		}
		b.Tags = decodeStringSlice(tagsRaw)
		if t, err := parseTime(createdRaw); err == nil {
			b.CreatedAt = t
		}
		out = append(out, b)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate bookmarks: %w", err)
	}
	return out, nil
}

// --- PersonalHealthStore implementation ---

func (s *SQLiteStore) UpsertHealthLog(log contracts.HealthPersonalLog) (contracts.HealthPersonalLog, error) {
	if strings.TrimSpace(log.Date) == "" {
		log.Date = time.Now().Format("2006-01-02")
	}
	_, err := s.db.Exec(
		`INSERT INTO health_personal_logs (date, sleep_hours, sleep_quality, energy_level, mood_score, medication_taken, notes)
		 VALUES (?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(date) DO UPDATE SET
			sleep_hours = excluded.sleep_hours,
			sleep_quality = excluded.sleep_quality,
			energy_level = excluded.energy_level,
			mood_score = excluded.mood_score,
			medication_taken = excluded.medication_taken,
			notes = excluded.notes`,
		log.Date, log.SleepHours, log.SleepQuality, log.EnergyLevel, log.MoodScore, boolToInt(log.MedicationTaken), log.Notes,
	)
	if err != nil {
		return contracts.HealthPersonalLog{}, fmt.Errorf("upsert health log: %w", err)
	}
	if err := s.db.QueryRow(`SELECT id FROM health_personal_logs WHERE date = ?`, log.Date).Scan(&log.ID); err != nil {
		return contracts.HealthPersonalLog{}, fmt.Errorf("fetch health log id: %w", err)
	}
	return log, nil
}

func (s *SQLiteStore) ListRecentHealthLogs(limit int) ([]contracts.HealthPersonalLog, error) {
	query := `SELECT id, date, sleep_hours, sleep_quality, energy_level, mood_score, medication_taken, notes
		FROM health_personal_logs ORDER BY date DESC, id DESC`
	var args []any
	if limit > 0 {
		query += " LIMIT ?"
		args = append(args, limit)
	}
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, fmt.Errorf("list health logs: %w", err)
	}
	defer rows.Close()

	var out []contracts.HealthPersonalLog
	for rows.Next() {
		item, err := scanHealthLog(rows)
		if err != nil {
			return nil, fmt.Errorf("scan health log: %w", err)
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate health logs: %w", err)
	}
	return out, nil
}

func (s *SQLiteStore) GetHealthLogByDate(date string) (*contracts.HealthPersonalLog, error) {
	row := s.db.QueryRow(
		`SELECT id, date, sleep_hours, sleep_quality, energy_level, mood_score, medication_taken, notes
		 FROM health_personal_logs WHERE date = ?`,
		date,
	)
	item, err := scanHealthLog(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("get health log %s: %w", date, err)
	}
	return &item, nil
}

// --- TeachingStore implementation ---

func (s *SQLiteStore) ListAcademicNodes() ([]contracts.AcademicNode, error) {
	rows, err := s.db.Query(`SELECT id, parent_id, level, name, semester FROM academic_hierarchy ORDER BY id ASC`)
	if err != nil {
		return nil, fmt.Errorf("list academic nodes: %w", err)
	}
	defer rows.Close()

	var out []contracts.AcademicNode
	for rows.Next() {
		var n contracts.AcademicNode
		var parent sql.NullInt64
		if err := rows.Scan(&n.ID, &parent, &n.Level, &n.Name, &n.Semester); err != nil {
			return nil, fmt.Errorf("scan academic node: %w", err)
		}
		if parent.Valid {
			v := parent.Int64
			n.ParentID = &v
		}
		out = append(out, n)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate academic nodes: %w", err)
	}
	return out, nil
}

func (s *SQLiteStore) CreateAcademicNode(node contracts.AcademicNode) (contracts.AcademicNode, error) {
	var parent sql.NullInt64
	if node.ParentID != nil && *node.ParentID > 0 {
		parent = sql.NullInt64{Int64: *node.ParentID, Valid: true}
	}
	res, err := s.db.Exec(
		`INSERT INTO academic_hierarchy (parent_id, level, name, semester) VALUES (?, ?, ?, ?)`,
		parent, node.Level, node.Name, node.Semester,
	)
	if err != nil {
		return contracts.AcademicNode{}, fmt.Errorf("create academic node: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return contracts.AcademicNode{}, err
	}
	node.ID = id
	return node, nil
}

func (s *SQLiteStore) ListLessonPlans(classID int64) ([]contracts.LessonPlan, error) {
	query := `SELECT id, class_id, date, topic, objectives, methodology, resources, delivered_notes, stop_point, next_pending, status FROM lesson_plans`
	var args []any
	if classID > 0 {
		query += ` WHERE class_id = ?`
		args = append(args, classID)
	}
	query += ` ORDER BY date ASC, id ASC`

	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, fmt.Errorf("list lesson plans: %w", err)
	}
	defer rows.Close()

	var out []contracts.LessonPlan
	for rows.Next() {
		var p contracts.LessonPlan
		if err := rows.Scan(
			&p.ID, &p.ClassID, &p.Date, &p.Topic, &p.Objectives, &p.Methodology,
			&p.Resources, &p.DeliveredNotes, &p.StopPoint, &p.NextPending, &p.Status,
		); err != nil {
			return nil, fmt.Errorf("scan lesson plan: %w", err)
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate lesson plans: %w", err)
	}
	return out, nil
}

func (s *SQLiteStore) SaveLessonPlan(plan contracts.LessonPlan) (contracts.LessonPlan, error) {
	if strings.TrimSpace(plan.Status) == "" {
		plan.Status = "Planejada"
	}
	if plan.ID > 0 {
		res, err := s.db.Exec(
			`UPDATE lesson_plans
			 SET class_id = ?, date = ?, topic = ?, objectives = ?, methodology = ?, resources = ?, delivered_notes = ?, stop_point = ?, next_pending = ?, status = ?
			 WHERE id = ?`,
			plan.ClassID, plan.Date, plan.Topic, plan.Objectives, plan.Methodology, plan.Resources,
			plan.DeliveredNotes, plan.StopPoint, plan.NextPending, plan.Status, plan.ID,
		)
		if err != nil {
			return contracts.LessonPlan{}, fmt.Errorf("update lesson plan %d: %w", plan.ID, err)
		}
		affected, err := res.RowsAffected()
		if err == nil && affected == 0 {
			return contracts.LessonPlan{}, fmt.Errorf("lesson plan %d: %w", plan.ID, sql.ErrNoRows)
		}
		return plan, nil
	}

	res, err := s.db.Exec(
		`INSERT INTO lesson_plans (class_id, date, topic, objectives, methodology, resources, delivered_notes, stop_point, next_pending, status)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		plan.ClassID, plan.Date, plan.Topic, plan.Objectives, plan.Methodology, plan.Resources,
		plan.DeliveredNotes, plan.StopPoint, plan.NextPending, plan.Status,
	)
	if err != nil {
		return contracts.LessonPlan{}, fmt.Errorf("insert lesson plan: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return contracts.LessonPlan{}, err
	}
	plan.ID = id
	return plan, nil
}

func (s *SQLiteStore) ListStudentGrades(classID int64) ([]contracts.StudentGrade, error) {
	query := `SELECT id, class_id, student_identifier, evaluation_name, score, weight, absences FROM student_grades`
	var args []any
	if classID > 0 {
		query += ` WHERE class_id = ?`
		args = append(args, classID)
	}
	query += ` ORDER BY student_identifier ASC, evaluation_name ASC, id ASC`

	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, fmt.Errorf("list student grades: %w", err)
	}
	defer rows.Close()

	var out []contracts.StudentGrade
	for rows.Next() {
		var g contracts.StudentGrade
		if err := rows.Scan(&g.ID, &g.ClassID, &g.StudentIdentifier, &g.EvaluationName, &g.Score, &g.Weight, &g.Absences); err != nil {
			return nil, fmt.Errorf("scan student grade: %w", err)
		}
		out = append(out, g)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate student grades: %w", err)
	}
	return out, nil
}

func (s *SQLiteStore) SaveStudentGrade(grade contracts.StudentGrade) (contracts.StudentGrade, error) {
	if grade.ID > 0 {
		res, err := s.db.Exec(
			`UPDATE student_grades
			 SET class_id = ?, student_identifier = ?, evaluation_name = ?, score = ?, weight = ?, absences = ?
			 WHERE id = ?`,
			grade.ClassID, grade.StudentIdentifier, grade.EvaluationName, grade.Score, grade.Weight, grade.Absences, grade.ID,
		)
		if err != nil {
			return contracts.StudentGrade{}, fmt.Errorf("update student grade %d: %w", grade.ID, err)
		}
		affected, err := res.RowsAffected()
		if err == nil && affected == 0 {
			return contracts.StudentGrade{}, fmt.Errorf("student grade %d: %w", grade.ID, sql.ErrNoRows)
		}
		return grade, nil
	}

	res, err := s.db.Exec(
		`INSERT INTO student_grades (class_id, student_identifier, evaluation_name, score, weight, absences)
		 VALUES (?, ?, ?, ?, ?, ?)`,
		grade.ClassID, grade.StudentIdentifier, grade.EvaluationName, grade.Score, grade.Weight, grade.Absences,
	)
	if err != nil {
		return contracts.StudentGrade{}, fmt.Errorf("insert student grade: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return contracts.StudentGrade{}, err
	}
	grade.ID = id
	return grade, nil
}

func (s *SQLiteStore) ListMaterials(subjectID int64) ([]contracts.TeachingMaterial, error) {
	query := `SELECT id, subject_id, title, file_path, tags, created_at FROM teaching_materials`
	var args []any
	if subjectID > 0 {
		query += ` WHERE subject_id = ?`
		args = append(args, subjectID)
	}
	query += ` ORDER BY id ASC`

	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, fmt.Errorf("list teaching materials: %w", err)
	}
	defer rows.Close()

	var out []contracts.TeachingMaterial
	for rows.Next() {
		var m contracts.TeachingMaterial
		var tagsRaw, createdRaw string
		if err := rows.Scan(&m.ID, &m.SubjectID, &m.Title, &m.FilePath, &tagsRaw, &createdRaw); err != nil {
			return nil, fmt.Errorf("scan teaching material: %w", err)
		}
		m.Tags = decodeStringSlice(tagsRaw)
		if t, err := parseTime(createdRaw); err == nil {
			m.CreatedAt = t
		}
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate teaching materials: %w", err)
	}
	return out, nil
}

func (s *SQLiteStore) SaveMaterial(mat contracts.TeachingMaterial) (contracts.TeachingMaterial, error) {
	if mat.CreatedAt.IsZero() {
		mat.CreatedAt = time.Now().UTC()
	} else {
		mat.CreatedAt = mat.CreatedAt.UTC()
	}
	tagsJSON := encodeStringSlice(mat.Tags)

	if mat.ID > 0 {
		res, err := s.db.Exec(
			`UPDATE teaching_materials SET subject_id = ?, title = ?, file_path = ?, tags = ? WHERE id = ?`,
			mat.SubjectID, mat.Title, mat.FilePath, tagsJSON, mat.ID,
		)
		if err != nil {
			return contracts.TeachingMaterial{}, fmt.Errorf("update teaching material %d: %w", mat.ID, err)
		}
		affected, err := res.RowsAffected()
		if err == nil && affected == 0 {
			return contracts.TeachingMaterial{}, fmt.Errorf("teaching material %d: %w", mat.ID, sql.ErrNoRows)
		}
		return mat, nil
	}

	res, err := s.db.Exec(
		`INSERT INTO teaching_materials (subject_id, title, file_path, tags, created_at) VALUES (?, ?, ?, ?, ?)`,
		mat.SubjectID, mat.Title, mat.FilePath, tagsJSON, formatTime(mat.CreatedAt),
	)
	if err != nil {
		return contracts.TeachingMaterial{}, fmt.Errorf("insert teaching material: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return contracts.TeachingMaterial{}, err
	}
	mat.ID = id
	return mat, nil
}

// --- CodingStore implementation ---

func (s *SQLiteStore) ListDevCards() ([]contracts.DevCard, error) {
	rows, err := s.db.Query(
		`SELECT id, repo_path, title, "column", priority, branch, context_snapshot_json, created_at
		 FROM dev_cards ORDER BY priority DESC, id ASC`,
	)
	if err != nil {
		return nil, fmt.Errorf("list dev cards: %w", err)
	}
	defer rows.Close()

	var out []contracts.DevCard
	for rows.Next() {
		var c contracts.DevCard
		var createdRaw string
		if err := rows.Scan(&c.ID, &c.RepoPath, &c.Title, &c.Column, &c.Priority, &c.Branch, &c.ContextSnapshotJSON, &createdRaw); err != nil {
			return nil, fmt.Errorf("scan dev card: %w", err)
		}
		if t, err := parseTime(createdRaw); err == nil {
			c.CreatedAt = t
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate dev cards: %w", err)
	}
	return out, nil
}

func (s *SQLiteStore) SaveDevCard(card contracts.DevCard) (contracts.DevCard, error) {
	if strings.TrimSpace(card.Column) == "" {
		card.Column = "BACKLOG"
	}
	if card.CreatedAt.IsZero() {
		card.CreatedAt = time.Now().UTC()
	} else {
		card.CreatedAt = card.CreatedAt.UTC()
	}

	if card.ID > 0 {
		res, err := s.db.Exec(
			`UPDATE dev_cards SET repo_path = ?, title = ?, "column" = ?, priority = ?, branch = ?, context_snapshot_json = ? WHERE id = ?`,
			card.RepoPath, card.Title, card.Column, card.Priority, card.Branch, card.ContextSnapshotJSON, card.ID,
		)
		if err != nil {
			return contracts.DevCard{}, fmt.Errorf("update dev card %d: %w", card.ID, err)
		}
		affected, err := res.RowsAffected()
		if err == nil && affected == 0 {
			return contracts.DevCard{}, fmt.Errorf("dev card %d: %w", card.ID, sql.ErrNoRows)
		}
		return card, nil
	}

	res, err := s.db.Exec(
		`INSERT INTO dev_cards (repo_path, title, "column", priority, branch, context_snapshot_json, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		card.RepoPath, card.Title, card.Column, card.Priority, card.Branch, card.ContextSnapshotJSON, formatTime(card.CreatedAt),
	)
	if err != nil {
		return contracts.DevCard{}, fmt.Errorf("insert dev card: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return contracts.DevCard{}, err
	}
	card.ID = id
	return card, nil
}

func (s *SQLiteStore) DeleteDevCard(id int64) error {
	if _, err := s.db.Exec(`DELETE FROM dev_cards WHERE id = ?`, id); err != nil {
		return fmt.Errorf("delete dev card %d: %w", id, err)
	}
	return nil
}

func (s *SQLiteStore) ListSnippets(query string) ([]contracts.CodeSnippet, error) {
	rows, err := s.db.Query(
		`SELECT id, title, language, tags, code, summary, created_at FROM code_snippets ORDER BY id ASC`,
	)
	if err != nil {
		return nil, fmt.Errorf("list snippets: %w", err)
	}
	defer rows.Close()

	q := strings.ToLower(strings.TrimSpace(query))
	var out []contracts.CodeSnippet
	for rows.Next() {
		var sn contracts.CodeSnippet
		var tagsRaw, createdRaw string
		if err := rows.Scan(&sn.ID, &sn.Title, &sn.Language, &tagsRaw, &sn.Code, &sn.Summary, &createdRaw); err != nil {
			return nil, fmt.Errorf("scan snippet: %w", err)
		}
		sn.Tags = decodeStringSlice(tagsRaw)
		if t, err := parseTime(createdRaw); err == nil {
			sn.CreatedAt = t
		}
		if q != "" {
			haystack := strings.ToLower(sn.Title + " " + sn.Language + " " + strings.Join(sn.Tags, " ") + " " + sn.Summary + " " + sn.Code)
			if !strings.Contains(haystack, q) {
				continue
			}
		}
		out = append(out, sn)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate snippets: %w", err)
	}
	return out, nil
}

func (s *SQLiteStore) SaveSnippet(sn contracts.CodeSnippet) (contracts.CodeSnippet, error) {
	if sn.CreatedAt.IsZero() {
		sn.CreatedAt = time.Now().UTC()
	} else {
		sn.CreatedAt = sn.CreatedAt.UTC()
	}
	tagsJSON := encodeStringSlice(sn.Tags)

	if sn.ID > 0 {
		res, err := s.db.Exec(
			`UPDATE code_snippets SET title = ?, language = ?, tags = ?, code = ?, summary = ? WHERE id = ?`,
			sn.Title, sn.Language, tagsJSON, sn.Code, sn.Summary, sn.ID,
		)
		if err != nil {
			return contracts.CodeSnippet{}, fmt.Errorf("update snippet %d: %w", sn.ID, err)
		}
		affected, err := res.RowsAffected()
		if err == nil && affected == 0 {
			return contracts.CodeSnippet{}, fmt.Errorf("snippet %d: %w", sn.ID, sql.ErrNoRows)
		}
		return sn, nil
	}

	res, err := s.db.Exec(
		`INSERT INTO code_snippets (title, language, tags, code, summary, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
		sn.Title, sn.Language, tagsJSON, sn.Code, sn.Summary, formatTime(sn.CreatedAt),
	)
	if err != nil {
		return contracts.CodeSnippet{}, fmt.Errorf("insert snippet: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return contracts.CodeSnippet{}, err
	}
	sn.ID = id
	return sn, nil
}

func (s *SQLiteStore) DeleteSnippet(id int64) error {
	if _, err := s.db.Exec(`DELETE FROM code_snippets WHERE id = ?`, id); err != nil {
		return fmt.Errorf("delete snippet %d: %w", id, err)
	}
	return nil
}

// --- SearchRegistry implementation with strict Clinical Privacy Barrier ---

func (s *SQLiteStore) isClinicalSearchItem(item contracts.SearchItem) bool {
	if item.Module == contracts.ModHealthPsi ||
		strings.EqualFold(strings.TrimSpace(string(item.Module)), string(contracts.ModHealthPsi)) {
		return true
	}
	idLower := strings.ToLower(strings.TrimSpace(item.ID))
	if strings.HasPrefix(idLower, "psi:") {
		return true
	}
	etLower := strings.ToLower(strings.TrimSpace(item.EntityType))
	if etLower == "patient" || etLower == "clinical_session" {
		return true
	}
	if s.vaultMountPoint != "" {
		mpLower := strings.ToLower(s.vaultMountPoint)
		if strings.Contains(strings.ToLower(item.Snippet), mpLower) ||
			strings.Contains(strings.ToLower(item.Title), mpLower) ||
			strings.Contains(idLower, mpLower) {
			return true
		}
	}
	return false
}

// Upsert indexes or updates an item globally. Clinical items (ModHealthPsi,
// psi: IDs, or references to vaultMountPoint) are silently ignored and never stored.
func (s *SQLiteStore) Upsert(item contracts.SearchItem) error {
	if s.isClinicalSearchItem(item) {
		if strings.TrimSpace(item.ID) != "" {
			_, _ = s.db.Exec(`DELETE FROM search_index WHERE id = ?`, item.ID)
		}
		return nil
	}
	if strings.TrimSpace(item.ID) == "" {
		return errors.New("search item id cannot be empty")
	}

	tagsJSON := encodeStringSlice(item.Tags)
	_, err := s.db.Exec(
		`INSERT INTO search_index (id, module, entity_type, title, snippet, tags, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(id) DO UPDATE SET
			module = excluded.module,
			entity_type = excluded.entity_type,
			title = excluded.title,
			snippet = excluded.snippet,
			tags = excluded.tags,
			updated_at = excluded.updated_at`,
		item.ID, string(item.Module), item.EntityType, item.Title, item.Snippet, tagsJSON, formatTime(time.Now().UTC()),
	)
	if err != nil {
		return fmt.Errorf("upsert search item %s: %w", item.ID, err)
	}
	return nil
}

func (s *SQLiteStore) Delete(id string) error {
	if _, err := s.db.Exec(`DELETE FROM search_index WHERE id = ?`, id); err != nil {
		return fmt.Errorf("delete search item %s: %w", id, err)
	}
	return nil
}

func (s *SQLiteStore) Query(text string, limit int) ([]contracts.SearchItem, error) {
	rows, err := s.db.Query(
		`SELECT id, module, entity_type, title, snippet, tags
		 FROM search_index
		 WHERE lower(trim(module)) != ?
		   AND lower(trim(id)) NOT LIKE 'psi:%'
		 ORDER BY updated_at DESC, id ASC`,
		string(contracts.ModHealthPsi),
	)
	if err != nil {
		return nil, fmt.Errorf("query search_index: %w", err)
	}
	defer rows.Close()

	tokens := strings.Fields(strings.ToLower(strings.TrimSpace(text)))
	var out []contracts.SearchItem

	for rows.Next() {
		var item contracts.SearchItem
		var modStr, tagsRaw string
		if err := rows.Scan(&item.ID, &modStr, &item.EntityType, &item.Title, &item.Snippet, &tagsRaw); err != nil {
			return nil, fmt.Errorf("scan search item: %w", err)
		}
		item.Module = contracts.ModuleID(modStr)
		item.Tags = decodeStringSlice(tagsRaw)

		if s.isClinicalSearchItem(item) {
			continue
		}

		if len(tokens) > 0 {
			haystack := strings.ToLower(
				item.Title + " " + item.Snippet + " " + item.EntityType + " " + string(item.Module) + " " + strings.Join(item.Tags, " "),
			)
			matched := true
			for _, tok := range tokens {
				if !strings.Contains(haystack, tok) {
					matched = false
					break
				}
			}
			if !matched {
				continue
			}
		}

		out = append(out, item)
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate search_index: %w", err)
	}
	return out, nil
}

// --- LinkGraph implementation ---

func (s *SQLiteStore) Link(sourceType, sourceID, targetType, targetID string) error {
	return s.LinkWithRelation(sourceType, sourceID, targetType, targetID, "")
}

func (s *SQLiteStore) LinkWithRelation(sourceType, sourceID, targetType, targetID, relation string) error {
	st := strings.TrimSpace(sourceType)
	sid := strings.TrimSpace(sourceID)
	tt := strings.TrimSpace(targetType)
	tid := strings.TrimSpace(targetID)
	rel := strings.TrimSpace(relation)

	if st == "" || sid == "" || tt == "" || tid == "" {
		return errors.New("link source and target types/IDs must be non-empty")
	}
	if isClinicalLinkRef(st, sid) || isClinicalLinkRef(tt, tid) {
		return contracts.ErrClinicalPrivacyViolation
	}

	_, err := s.db.Exec(
		`INSERT OR IGNORE INTO entity_links (source_type, source_id, target_type, target_id, relation, created_at)
		 VALUES (?, ?, ?, ?, ?, ?)`,
		st, sid, tt, tid, rel, formatTime(time.Now().UTC()),
	)
	if err != nil {
		return fmt.Errorf("link entities: %w", err)
	}
	return nil
}

func (s *SQLiteStore) GetLinks(entityType, entityID string) ([]contracts.SearchItem, error) {
	et := strings.TrimSpace(entityType)
	eid := strings.TrimSpace(entityID)
	if et == "" || eid == "" {
		return nil, nil
	}
	if isClinicalLinkRef(et, eid) {
		return nil, nil
	}

	type linkPeer struct {
		peerType string
		peerID   string
		relation string
	}

	rows, err := s.db.Query(
		`SELECT source_type, source_id, target_type, target_id, relation
		 FROM entity_links
		 WHERE (source_type = ? AND source_id = ?) OR (target_type = ? AND target_id = ?)
		 ORDER BY id ASC`,
		et, eid, et, eid,
	)
	if err != nil {
		return nil, fmt.Errorf("get links for %s:%s: %w", et, eid, err)
	}

	var peers []linkPeer
	for rows.Next() {
		var st, sid, tt, tid, rel string
		if err := rows.Scan(&st, &sid, &tt, &tid, &rel); err != nil {
			_ = rows.Close()
			return nil, fmt.Errorf("scan link: %w", err)
		}
		if st == et && sid == eid {
			peers = append(peers, linkPeer{peerType: tt, peerID: tid, relation: rel})
		} else {
			peers = append(peers, linkPeer{peerType: st, peerID: sid, relation: rel})
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, fmt.Errorf("iterate links: %w", err)
	}
	_ = rows.Close()

	seen := make(map[string]bool, len(peers))
	var out []contracts.SearchItem
	for _, p := range peers {
		if isClinicalLinkRef(p.peerType, p.peerID) {
			continue
		}
		key := p.peerType + ":" + p.peerID
		if seen[key] {
			continue
		}
		seen[key] = true

		item := s.resolveLinkedItem(p.peerType, p.peerID, p.relation)
		if s.isClinicalSearchItem(item) {
			continue
		}
		out = append(out, item)
	}
	return out, nil
}

func (s *SQLiteStore) resolveLinkedItem(entityType, entityID, relation string) contracts.SearchItem {
	candidates := []string{entityType + ":" + entityID, entityID}
	for _, cand := range candidates {
		var item contracts.SearchItem
		var modStr, tagsRaw string
		err := s.db.QueryRow(
			`SELECT id, module, entity_type, title, snippet, tags FROM search_index WHERE id = ? LIMIT 1`,
			cand,
		).Scan(&item.ID, &modStr, &item.EntityType, &item.Title, &item.Snippet, &tagsRaw)
		if err == nil {
			item.Module = contracts.ModuleID(modStr)
			item.Tags = decodeStringSlice(tagsRaw)
			if item.Snippet == "" && relation != "" {
				item.Snippet = relation
			}
			return item
		}
	}

	// Best-effort lookup in domain tables if not indexed in search_index yet.
	switch strings.ToLower(entityType) {
	case "task":
		var title, ctx string
		if err := s.db.QueryRow(`SELECT title, context FROM tasks WHERE id = ?`, entityID).Scan(&title, &ctx); err == nil {
			return contracts.SearchItem{
				ID:         "task:" + entityID,
				Module:     moduleFromContext(ctx, contracts.ModTDAH),
				EntityType: "task",
				Title:      title,
				Snippet:    relation,
			}
		}
	case "event":
		var title, ctx string
		if err := s.db.QueryRow(`SELECT title, context FROM calendar_events WHERE id = ?`, entityID).Scan(&title, &ctx); err == nil {
			return contracts.SearchItem{
				ID:         "event:" + entityID,
				Module:     contracts.ModCalendar,
				EntityType: "event",
				Title:      title,
				Snippet:    relation,
			}
		}
	case "lesson":
		var topic, date string
		if err := s.db.QueryRow(`SELECT topic, date FROM lesson_plans WHERE id = ?`, entityID).Scan(&topic, &date); err == nil {
			return contracts.SearchItem{
				ID:         "lesson:" + entityID,
				Module:     contracts.ModTeaching,
				EntityType: "lesson",
				Title:      topic,
				Snippet:    date,
			}
		}
	case "file":
		var path, alias string
		if err := s.db.QueryRow(`SELECT path, alias FROM file_bookmarks WHERE id = ?`, entityID).Scan(&path, &alias); err == nil {
			title := alias
			if title == "" {
				title = path
			}
			return contracts.SearchItem{
				ID:         "file:" + entityID,
				Module:     contracts.ModFiles,
				EntityType: "file",
				Title:      title,
				Snippet:    path,
			}
		}
	case "snippet":
		var title, lang string
		if err := s.db.QueryRow(`SELECT title, language FROM code_snippets WHERE id = ?`, entityID).Scan(&title, &lang); err == nil {
			return contracts.SearchItem{
				ID:         "snippet:" + entityID,
				Module:     contracts.ModCoding,
				EntityType: "snippet",
				Title:      title,
				Snippet:    lang,
			}
		}
	case "card", "dev_card":
		var title, col string
		if err := s.db.QueryRow(`SELECT title, "column" FROM dev_cards WHERE id = ?`, entityID).Scan(&title, &col); err == nil {
			return contracts.SearchItem{
				ID:         "card:" + entityID,
				Module:     contracts.ModCoding,
				EntityType: entityType,
				Title:      title,
				Snippet:    col,
			}
		}
	}

	return contracts.SearchItem{
		ID:         entityType + ":" + entityID,
		EntityType: entityType,
		Title:      entityType + ":" + entityID,
		Snippet:    relation,
	}
}

func isClinicalLinkRef(entityType, entityID string) bool {
	et := strings.ToLower(strings.TrimSpace(entityType))
	eid := strings.ToLower(strings.TrimSpace(entityID))
	if et == "patient" || et == "clinical_session" || et == string(contracts.ModHealthPsi) || et == "psi" {
		return true
	}
	return strings.HasPrefix(eid, "psi:")
}

func moduleFromContext(ctx string, fallback contracts.ModuleID) contracts.ModuleID {
	switch strings.ToUpper(strings.TrimSpace(ctx)) {
	case contracts.CtxDOC:
		return contracts.ModTeaching
	case contracts.CtxDEV:
		return contracts.ModCoding
	case contracts.CtxTDAH:
		return contracts.ModTDAH
	default:
		return fallback
	}
}

// --- Scanning & encoding helpers ---

type rowScanner interface {
	Scan(dest ...any) error
}

func scanTask(sc rowScanner) (contracts.Task, error) {
	var t contracts.Task
	var dueNull sql.NullString
	var parentNull sql.NullInt64
	var createdRaw string

	if err := sc.Scan(
		&t.ID, &t.Title, &t.Description, &t.Context, &t.Status, &t.Priority,
		&dueNull, &t.PostponeCount, &parentNull, &createdRaw,
	); err != nil {
		return contracts.Task{}, err
	}
	if dueNull.Valid && strings.TrimSpace(dueNull.String) != "" {
		if dt, err := parseTime(dueNull.String); err == nil {
			t.DueDate = &dt
		}
	}
	if parentNull.Valid {
		v := parentNull.Int64
		t.ParentTaskID = &v
	}
	if ct, err := parseTime(createdRaw); err == nil {
		t.CreatedAt = ct
	}
	return t, nil
}

func scanCalendarEvent(sc rowScanner) (contracts.CalendarEvent, error) {
	var ev contracts.CalendarEvent
	var startRaw, endRaw string
	var bufInt int
	var linkedNull sql.NullInt64

	if err := sc.Scan(
		&ev.ID, &ev.Title, &ev.Context, &startRaw, &endRaw, &bufInt, &linkedNull, &ev.ICSUID,
	); err != nil {
		return contracts.CalendarEvent{}, err
	}
	ev.IsTransitionBuffer = bufInt != 0
	if linkedNull.Valid {
		v := linkedNull.Int64
		ev.LinkedTaskID = &v
	}
	if st, err := parseTime(startRaw); err == nil {
		ev.StartTime = st
	}
	if et, err := parseTime(endRaw); err == nil {
		ev.EndTime = et
	}
	return ev, nil
}

func scanHealthLog(sc rowScanner) (contracts.HealthPersonalLog, error) {
	var h contracts.HealthPersonalLog
	var medInt int
	if err := sc.Scan(
		&h.ID, &h.Date, &h.SleepHours, &h.SleepQuality, &h.EnergyLevel, &h.MoodScore, &medInt, &h.Notes,
	); err != nil {
		return contracts.HealthPersonalLog{}, err
	}
	h.MedicationTaken = medInt != 0
	return h, nil
}

func formatTime(t time.Time) string {
	return t.UTC().Format(timeStorageLayout)
}

func parseTime(s string) (time.Time, error) {
	if t, err := time.Parse(timeStorageLayout, s); err == nil {
		return t, nil
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t, nil
	}
	return time.Parse(time.RFC3339, s)
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func encodeStringSlice(items []string) string {
	if len(items) == 0 {
		return "[]"
	}
	raw, err := json.Marshal(items)
	if err != nil {
		return "[]"
	}
	return string(raw)
}

func decodeStringSlice(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var out []string
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
