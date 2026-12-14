package db

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/argon2"
	_ "modernc.org/sqlite"

	"tui-workspace/internal/contracts"
	"tui-workspace/internal/infra/vault"
)

const (
	vaultDBFilename    = "clinica.db"
	vaultVerifierPlain = "TUI_CLINICAL_VAULT_V1"
	argonTime          = 3
	argonMemoryKiB     = 64 * 1024
	argonThreads       = 4
	argonKeyLen        = 32
	vaultSaltLen       = 16
)

var (
	_ contracts.ClinicalVault = (*EncryptedVault)(nil)

	ErrVaultDiskMissing = errors.New("clinical vault disk is not mounted on a separate device")
	ErrVaultLocked      = errors.New("clinical vault is locked")
	ErrInvalidVaultPass = errors.New("invalid clinical vault passphrase")
)

// EncryptedVault implements contracts.ClinicalVault over an isolated SQLite database
// located at <mountPoint>/clinica.db, encrypting all clinical fields in-app with
// AES-256-GCM and a key derived via Argon2id.
type EncryptedVault struct {
	mu    sync.Mutex
	guard *vault.MountGuard
	bus   contracts.EventBus

	db  *sql.DB
	key []byte
}

// NewEncryptedVault creates an EncryptedVault backed by guard and optional EventBus.
func NewEncryptedVault(guard *vault.MountGuard, bus contracts.EventBus) *EncryptedVault {
	if guard == nil {
		guard = vault.NewMountGuard("", 0, "")
	}
	return &EncryptedVault{
		guard: guard,
		bus:   bus,
	}
}

// MountPoint returns the isolated vault mountpoint configured on the MountGuard.
func (v *EncryptedVault) MountPoint() string {
	return v.guard.MountPoint()
}

// DeviceStatus returns a human-readable ASCII summary of the vault block device state.
func (v *EncryptedVault) DeviceStatus() string {
	mounted, dev, err := v.guard.IsMountedOnSeparateDevice()
	if err != nil {
		return fmt.Sprintf("ERROR: %v", err)
	}
	if !mounted {
		if dev != "" {
			return fmt.Sprintf("SAME_DEVICE (%s)", dev)
		}
		return "DISK_MISSING"
	}
	if dev != "" {
		return fmt.Sprintf("MOUNTED (%s)", dev)
	}
	return "MOUNTED"
}

// RemainingLockSeconds returns remaining seconds before auto-lock, or 0 when not unlocked.
func (v *EncryptedVault) RemainingLockSeconds() int {
	if v.Status() != contracts.VaultUnlocked {
		return 0
	}
	return v.guard.RemainingLockSeconds()
}

// Status verifies physical isolation, key presence, and inactivity auto-lock state.
func (v *EncryptedVault) Status() contracts.VaultStatus {
	mounted, _, err := v.guard.IsMountedOnSeparateDevice()

	v.mu.Lock()
	hasKey := len(v.key) == argonKeyLen && v.db != nil

	if err != nil || !mounted {
		if hasKey {
			v.lockLocked()
			v.mu.Unlock()
			v.publishLocked()
			return contracts.VaultDiskMissing
		}
		v.guard.MarkLocked()
		v.mu.Unlock()
		return contracts.VaultDiskMissing
	}

	if !hasKey {
		v.lockLocked()
		v.mu.Unlock()
		return contracts.VaultLocked
	}

	if v.guard.IsAutoLockExpired() {
		v.lockLocked()
		v.mu.Unlock()
		v.publishLocked()
		return contracts.VaultLocked
	}

	v.mu.Unlock()
	return contracts.VaultUnlocked
}

// Unlock validates the mountpoint and passphrase, opens <mountPoint>/clinica.db,
// initializes vault_meta on first run or verifies the passphrase against the stored
// encrypted verifier on subsequent runs.
func (v *EncryptedVault) Unlock(passphrase string) error {
	if strings.TrimSpace(passphrase) == "" {
		return errors.New("passphrase cannot be empty")
	}

	mounted, dev, err := v.guard.IsMountedOnSeparateDevice()
	if err != nil {
		return fmt.Errorf("verify clinical mount: %w", err)
	}
	if !mounted {
		if dev != "" {
			return fmt.Errorf("%w: mountpoint %s shares device %s with '/'", ErrVaultDiskMissing, v.guard.MountPoint(), dev)
		}
		return fmt.Errorf("%w: %s", ErrVaultDiskMissing, v.guard.MountPoint())
	}

	dbPath := filepath.Join(v.guard.MountPoint(), vaultDBFilename)
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return fmt.Errorf("open clinical vault db %s: %w", dbPath, err)
	}
	db.SetMaxOpenConns(1)

	if err := configureSQLitePragmas(db); err != nil {
		_ = db.Close()
		return err
	}
	if err := db.Ping(); err != nil {
		_ = db.Close()
		return fmt.Errorf("ping clinical vault db: %w", err)
	}
	_ = os.Chmod(dbPath, 0o600)

	if err := migrateClinicalSchema(db); err != nil {
		_ = db.Close()
		return err
	}

	var salt []byte
	var verifierEnc string
	err = db.QueryRow(`SELECT salt, verifier FROM vault_meta WHERE id = 1`).Scan(&salt, &verifierEnc)
	var derivedKey []byte

	switch {
	case errors.Is(err, sql.ErrNoRows):
		salt = make([]byte, vaultSaltLen)
		if _, randErr := io.ReadFull(rand.Reader, salt); randErr != nil {
			_ = db.Close()
			return fmt.Errorf("generate vault salt: %w", randErr)
		}
		derivedKey = deriveVaultKey(passphrase, salt)
		verifierEnc, encErr := encryptWithKey(derivedKey, vaultVerifierPlain)
		if encErr != nil {
			zeroBytes(derivedKey)
			_ = db.Close()
			return fmt.Errorf("encrypt vault verifier: %w", encErr)
		}
		if _, insErr := db.Exec(
			`INSERT INTO vault_meta (id, salt, verifier) VALUES (1, ?, ?)`,
			salt, verifierEnc,
		); insErr != nil {
			zeroBytes(derivedKey)
			_ = db.Close()
			return fmt.Errorf("store vault metadata: %w", insErr)
		}

	case err != nil:
		_ = db.Close()
		return fmt.Errorf("read vault metadata: %w", err)

	default:
		if len(salt) == 0 {
			_ = db.Close()
			return errors.New("corrupt vault metadata: empty salt")
		}
		derivedKey = deriveVaultKey(passphrase, salt)
		plain, decErr := decryptWithKey(derivedKey, verifierEnc)
		if decErr != nil || subtle.ConstantTimeCompare([]byte(plain), []byte(vaultVerifierPlain)) != 1 {
			zeroBytes(derivedKey)
			_ = db.Close()
			v.mu.Lock()
			v.lockLocked()
			v.mu.Unlock()
			return ErrInvalidVaultPass
		}
	}

	v.mu.Lock()
	if v.db != nil || len(v.key) > 0 {
		v.lockLocked()
	}
	v.db = db
	v.key = derivedKey
	v.guard.MarkUnlocked()
	v.mu.Unlock()

	return nil
}

// Lock zeroes key material in memory, closes clinica.db, marks MountGuard locked,
// and publishes EvtVaultLocked when an EventBus is configured.
func (v *EncryptedVault) Lock() {
	v.mu.Lock()
	v.lockLocked()
	v.mu.Unlock()
	v.publishLocked()
}

func (v *EncryptedVault) lockLocked() {
	for i := range v.key {
		v.key[i] = 0
	}
	v.key = nil
	if v.db != nil {
		_, _ = v.db.Exec(`PRAGMA wal_checkpoint(TRUNCATE);`)
		_ = v.db.Close()
		v.db = nil
	}
	v.guard.MarkLocked()
}

func (v *EncryptedVault) publishLocked() {
	if v.bus == nil {
		return
	}
	v.bus.Publish(contracts.DomainEvent{
		Topic:     contracts.EvtVaultLocked,
		Source:    contracts.ModHealthPsi,
		Timestamp: time.Now(),
	})
}

// TouchActivity resets the auto-lock inactivity timer when the vault is currently unlocked.
func (v *EncryptedVault) TouchActivity() {
	v.mu.Lock()
	unlocked := len(v.key) == argonKeyLen && v.db != nil && !v.guard.IsAutoLockExpired()
	if unlocked {
		v.guard.TouchActivity()
	}
	v.mu.Unlock()
}

func (v *EncryptedVault) requireUnlockedLocked() (justLocked bool, err error) {
	mounted, _, mountErr := v.guard.IsMountedOnSeparateDevice()
	wasUnlocked := len(v.key) > 0 || v.db != nil

	if mountErr != nil {
		v.lockLocked()
		return wasUnlocked, fmt.Errorf("%w: %v", ErrVaultDiskMissing, mountErr)
	}
	if !mounted {
		v.lockLocked()
		return wasUnlocked, ErrVaultDiskMissing
	}
	if len(v.key) != argonKeyLen || v.db == nil {
		v.lockLocked()
		return false, ErrVaultLocked
	}
	if v.guard.IsAutoLockExpired() {
		v.lockLocked()
		return true, ErrVaultLocked
	}
	v.guard.TouchActivity()
	return false, nil
}

// ListPatients decrypts and returns all patient records from clinica.db.
func (v *EncryptedVault) ListPatients() ([]contracts.Patient, error) {
	v.mu.Lock()
	justLocked, err := v.requireUnlockedLocked()
	if err != nil {
		v.mu.Unlock()
		if justLocked {
			v.publishLocked()
		}
		return nil, err
	}

	rows, err := v.db.Query(`SELECT id, code_alias_enc, status_enc, created_at FROM patients ORDER BY id ASC`)
	if err != nil {
		v.mu.Unlock()
		return nil, fmt.Errorf("list patients: %w", err)
	}

	var out []contracts.Patient
	for rows.Next() {
		var p contracts.Patient
		var aliasEnc, statusEnc, createdRaw string
		if err := rows.Scan(&p.ID, &aliasEnc, &statusEnc, &createdRaw); err != nil {
			_ = rows.Close()
			v.mu.Unlock()
			return nil, fmt.Errorf("scan patient: %w", err)
		}
		alias, err := decryptWithKey(v.key, aliasEnc)
		if err != nil {
			_ = rows.Close()
			v.mu.Unlock()
			return nil, fmt.Errorf("decrypt patient alias %d: %w", p.ID, err)
		}
		status, err := decryptWithKey(v.key, statusEnc)
		if err != nil {
			_ = rows.Close()
			v.mu.Unlock()
			return nil, fmt.Errorf("decrypt patient status %d: %w", p.ID, err)
		}
		p.CodeAlias = alias
		p.Status = status
		if ct, err := parseTime(createdRaw); err == nil {
			p.CreatedAt = ct
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		v.mu.Unlock()
		return nil, fmt.Errorf("iterate patients: %w", err)
	}
	_ = rows.Close()
	v.mu.Unlock()
	return out, nil
}

// CreatePatient encrypts codeAlias and status and inserts a new patient in clinica.db.
func (v *EncryptedVault) CreatePatient(codeAlias, status string) (contracts.Patient, error) {
	alias := strings.TrimSpace(codeAlias)
	if alias == "" {
		return contracts.Patient{}, errors.New("patient codeAlias cannot be empty")
	}
	st := strings.TrimSpace(status)
	if st == "" {
		st = "Ativo"
	}

	v.mu.Lock()
	justLocked, err := v.requireUnlockedLocked()
	if err != nil {
		v.mu.Unlock()
		if justLocked {
			v.publishLocked()
		}
		return contracts.Patient{}, err
	}

	aliasEnc, err := encryptWithKey(v.key, alias)
	if err != nil {
		v.mu.Unlock()
		return contracts.Patient{}, fmt.Errorf("encrypt patient alias: %w", err)
	}
	statusEnc, err := encryptWithKey(v.key, st)
	if err != nil {
		v.mu.Unlock()
		return contracts.Patient{}, fmt.Errorf("encrypt patient status: %w", err)
	}

	createdAt := time.Now().UTC()
	res, err := v.db.Exec(
		`INSERT INTO patients (code_alias_enc, status_enc, created_at) VALUES (?, ?, ?)`,
		aliasEnc, statusEnc, formatTime(createdAt),
	)
	if err != nil {
		v.mu.Unlock()
		return contracts.Patient{}, fmt.Errorf("create patient: %w", err)
	}
	id, err := res.LastInsertId()
	v.mu.Unlock()
	if err != nil {
		return contracts.Patient{}, err
	}

	return contracts.Patient{
		ID:        id,
		CodeAlias: alias,
		Status:    st,
		CreatedAt: createdAt,
	}, nil
}

// ListSessions decrypts and returns all clinical sessions for patientID.
func (v *EncryptedVault) ListSessions(patientID int64) ([]contracts.ClinicalSession, error) {
	v.mu.Lock()
	justLocked, err := v.requireUnlockedLocked()
	if err != nil {
		v.mu.Unlock()
		if justLocked {
			v.publishLocked()
		}
		return nil, err
	}

	rows, err := v.db.Query(
		`SELECT id, patient_id, session_date_enc, attendance_enc, encrypted_evolution_md, updated_at
		 FROM clinical_sessions WHERE patient_id = ? ORDER BY id DESC`,
		patientID,
	)
	if err != nil {
		v.mu.Unlock()
		return nil, fmt.Errorf("list clinical sessions: %w", err)
	}

	var out []contracts.ClinicalSession
	for rows.Next() {
		var s contracts.ClinicalSession
		var dateEnc, attEnc, evoEnc, updatedRaw string
		if err := rows.Scan(&s.ID, &s.PatientID, &dateEnc, &attEnc, &evoEnc, &updatedRaw); err != nil {
			_ = rows.Close()
			v.mu.Unlock()
			return nil, fmt.Errorf("scan clinical session: %w", err)
		}
		datePlain, err := decryptWithKey(v.key, dateEnc)
		if err != nil {
			_ = rows.Close()
			v.mu.Unlock()
			return nil, fmt.Errorf("decrypt session date %d: %w", s.ID, err)
		}
		attPlain, err := decryptWithKey(v.key, attEnc)
		if err != nil {
			_ = rows.Close()
			v.mu.Unlock()
			return nil, fmt.Errorf("decrypt session attendance %d: %w", s.ID, err)
		}
		evoPlain, err := decryptWithKey(v.key, evoEnc)
		if err != nil {
			_ = rows.Close()
			v.mu.Unlock()
			return nil, fmt.Errorf("decrypt session evolution %d: %w", s.ID, err)
		}
		attBool, _ := strconv.ParseBool(attPlain)

		s.SessionDate = datePlain
		s.Attendance = attBool
		s.EncryptedEvolutionMD = evoPlain
		if ut, err := parseTime(updatedRaw); err == nil {
			s.UpdatedAt = ut
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		v.mu.Unlock()
		return nil, fmt.Errorf("iterate clinical sessions: %w", err)
	}
	_ = rows.Close()
	v.mu.Unlock()
	return out, nil
}

// SaveSession encrypts all clinical session fields and inserts or updates the record in clinica.db.
func (v *EncryptedVault) SaveSession(s contracts.ClinicalSession) (contracts.ClinicalSession, error) {
	if s.PatientID <= 0 {
		return contracts.ClinicalSession{}, errors.New("clinical session patientID must be positive")
	}

	v.mu.Lock()
	justLocked, err := v.requireUnlockedLocked()
	if err != nil {
		v.mu.Unlock()
		if justLocked {
			v.publishLocked()
		}
		return contracts.ClinicalSession{}, err
	}

	dateEnc, err := encryptWithKey(v.key, s.SessionDate)
	if err != nil {
		v.mu.Unlock()
		return contracts.ClinicalSession{}, fmt.Errorf("encrypt session date: %w", err)
	}
	attEnc, err := encryptWithKey(v.key, strconv.FormatBool(s.Attendance))
	if err != nil {
		v.mu.Unlock()
		return contracts.ClinicalSession{}, fmt.Errorf("encrypt session attendance: %w", err)
	}
	evoEnc, err := encryptWithKey(v.key, s.EncryptedEvolutionMD)
	if err != nil {
		v.mu.Unlock()
		return contracts.ClinicalSession{}, fmt.Errorf("encrypt session evolution: %w", err)
	}

	s.UpdatedAt = time.Now().UTC()

	if s.ID > 0 {
		res, err := v.db.Exec(
			`UPDATE clinical_sessions
			 SET patient_id = ?, session_date_enc = ?, attendance_enc = ?, encrypted_evolution_md = ?, updated_at = ?
			 WHERE id = ?`,
			s.PatientID, dateEnc, attEnc, evoEnc, formatTime(s.UpdatedAt), s.ID,
		)
		if err != nil {
			v.mu.Unlock()
			return contracts.ClinicalSession{}, fmt.Errorf("update clinical session %d: %w", s.ID, err)
		}
		affected, err := res.RowsAffected()
		v.mu.Unlock()
		if err == nil && affected == 0 {
			return contracts.ClinicalSession{}, fmt.Errorf("clinical session %d: %w", s.ID, sql.ErrNoRows)
		}
		return s, nil
	}

	res, err := v.db.Exec(
		`INSERT INTO clinical_sessions (patient_id, session_date_enc, attendance_enc, encrypted_evolution_md, updated_at)
		 VALUES (?, ?, ?, ?, ?)`,
		s.PatientID, dateEnc, attEnc, evoEnc, formatTime(s.UpdatedAt),
	)
	if err != nil {
		v.mu.Unlock()
		return contracts.ClinicalSession{}, fmt.Errorf("insert clinical session: %w", err)
	}
	id, err := res.LastInsertId()
	v.mu.Unlock()
	if err != nil {
		return contracts.ClinicalSession{}, err
	}
	s.ID = id
	return s, nil
}

func migrateClinicalSchema(db *sql.DB) error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS vault_meta (
			id INTEGER PRIMARY KEY CHECK (id = 1),
			salt BLOB NOT NULL,
			verifier TEXT NOT NULL
		);`,
		`CREATE TABLE IF NOT EXISTS patients (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			code_alias_enc TEXT NOT NULL,
			status_enc TEXT NOT NULL,
			created_at TEXT NOT NULL
		);`,
		`CREATE TABLE IF NOT EXISTS clinical_sessions (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			patient_id INTEGER NOT NULL REFERENCES patients(id) ON DELETE CASCADE,
			session_date_enc TEXT NOT NULL,
			attendance_enc TEXT NOT NULL,
			encrypted_evolution_md TEXT NOT NULL,
			updated_at TEXT NOT NULL
		);`,
		`CREATE INDEX IF NOT EXISTS idx_clinical_sessions_patient ON clinical_sessions(patient_id);`,
	}
	for _, stmt := range stmts {
		if _, err := db.Exec(stmt); err != nil {
			return fmt.Errorf("migrate clinical vault schema: %w", err)
		}
	}
	return nil
}

func deriveVaultKey(passphrase string, salt []byte) []byte {
	return argon2.IDKey([]byte(passphrase), salt, argonTime, argonMemoryKiB, argonThreads, argonKeyLen)
}

func encryptWithKey(key []byte, plaintext string) (string, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}
	sealed := gcm.Seal(nonce, nonce, []byte(plaintext), nil)
	return base64.StdEncoding.EncodeToString(sealed), nil
}

func decryptWithKey(key []byte, encoded string) (string, error) {
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	if len(raw) < gcm.NonceSize() {
		return "", errors.New("ciphertext shorter than nonce")
	}
	nonce, ciphertext := raw[:gcm.NonceSize()], raw[gcm.NonceSize():]
	plain, err := gcm.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		return "", err
	}
	return string(plain), nil
}

func zeroBytes(b []byte) {
	for i := range b {
		b[i] = 0
	}
}
