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

// Parâmetros criptográficos e de armazenamento do cofre clínico (RF-PSI-02).
const (
	// vaultDBFilename é o nome do arquivo SQLite isolado dentro do ponto de montagem do cofre.
	vaultDBFilename = "clinica.db"
	// vaultVerifierPlain é a constante conhecida cifrada em vault_meta para validar a senha mestre.
	vaultVerifierPlain = "TUI_CLINICAL_VAULT_V1"
	// argonTime define o custo de tempo (iterações) do Argon2id.
	argonTime = 3
	// argonMemoryKiB define o custo de memória do Argon2id (65536 KiB = 64 MiB).
	argonMemoryKiB = 64 * 1024
	// argonThreads define o grau de paralelismo (threads) do Argon2id.
	argonThreads = 4
	// argonKeyLen define o tamanho da chave derivada em bytes (32 bytes = 256 bits para AES-256-GCM).
	argonKeyLen = 32
	// vaultSaltLen define o tamanho do salt aleatório por cofre em bytes (16 bytes = 128 bits).
	vaultSaltLen = 16
)

var (
	// Garantia em tempo de compilação de que EncryptedVault implementa contracts.ClinicalVault.
	_ contracts.ClinicalVault = (*EncryptedVault)(nil)

	// ErrVaultDiskMissing indica que o disco do cofre clínico não está montado em dispositivo distinto de "/" (RF-PSI-01).
	ErrVaultDiskMissing = errors.New("clinical vault disk is not mounted on a separate device")
	// ErrVaultLocked indica que o cofre clínico está trancado e exige desbloqueio com senha mestre (RF-PSI-02, RF-PSI-03).
	ErrVaultLocked = errors.New("clinical vault is locked")
	// ErrInvalidVaultPass indica falha na autenticação da senha mestre contra o verificador cifrado (RF-PSI-02).
	ErrInvalidVaultPass = errors.New("invalid clinical vault passphrase")
)

// EncryptedVault implementa contracts.ClinicalVault sobre um banco SQLite Pure-Go
// isolado em <mountPoint>/clinica.db, cifrando na aplicação todos os campos clínicos
// sensíveis com AES-256-GCM e chave de 256 bits derivada via Argon2id (RF-PSI-01 a RF-PSI-06).
// Todos os métodos são seguros para uso concorrente via mutex mu.
type EncryptedVault struct {
	mu    sync.Mutex
	guard *vault.MountGuard
	bus   contracts.EventBus

	db  *sql.DB
	key []byte
}

// NewEncryptedVault cria um EncryptedVault apoiado por guard (ou MountGuard padrão
// em /mnt/cofre_clinico com 5 min de auto-lock quando nil) e EventBus opcional.
func NewEncryptedVault(guard *vault.MountGuard, bus contracts.EventBus) *EncryptedVault {
	if guard == nil {
		guard = vault.NewMountGuard("", 0, "")
	}
	return &EncryptedVault{
		guard: guard,
		bus:   bus,
	}
}

// MountPoint retorna o ponto de montagem isolado configurado no MountGuard (RF-PSI-01).
func (v *EncryptedVault) MountPoint() string {
	return v.guard.MountPoint()
}

// DeviceStatus retorna um resumo textual em ASCII legível do estado do dispositivo
// de bloco do cofre (DISK_MISSING, SAME_DEVICE, MOUNTED ou ERROR) conforme RNF-02.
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

// RemainingLockSeconds retorna os segundos restantes antes do auto-lock por inatividade,
// ou 0 quando o cofre não está destrancado (RF-PSI-03).
func (v *EncryptedVault) RemainingLockSeconds() int {
	if v.Status() != contracts.VaultUnlocked {
		return 0
	}
	return v.guard.RemainingLockSeconds()
}

// Status verifica o isolamento físico do disco, a presença da chave de 32 bytes em
// memória e a expiração do temporizador de inatividade, operando em modo fail-closed
// e publicando EvtVaultLocked se precisar trancar uma sessão ativa (RF-PSI-01 a RF-PSI-03).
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

// Unlock valida a montagem isolada e a senha mestre, abre <mountPoint>/clinica.db
// (permissão 0600, PRAGMAs WAL/busy_timeout/foreign_keys), inicializa vault_meta
// na primeira execução (salt de 16 bytes + verificador "TUI_CLINICAL_VAULT_V1" cifrado
// via Argon2id + AES-256-GCM) ou valida a senha em tempo constante nas execuções
// seguintes (RF-PSI-01, RF-PSI-02).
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
		// Primeira inicialização do cofre: gera salt CSPRNG, deriva chave e cifra o verificador.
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
		// Aberturas subsequentes: deriva a chave com o salt persistido e compara o verificador em tempo constante.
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

// Lock sobrescreve com zeros o material de chave em memória, trunca o WAL e fecha
// o clinica.db, marca o MountGuard como trancado e publica EvtVaultLocked quando
// um EventBus está configurado (RF-PSI-03).
func (v *EncryptedVault) Lock() {
	v.mu.Lock()
	v.lockLocked()
	v.mu.Unlock()
	v.publishLocked()
}

// lockLocked executa a limpeza de chave em memória (zeramento de v.key e remoção
// da referência), realiza checkpoint truncado do WAL e fecha o banco clínico.
// O chamador deve manter v.mu travado.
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

// publishLocked notifica os módulos interessados via EventBus que o cofre clínico
// foi trancado, permitindo limpar prontuários da interface (RF-PSI-03).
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

// TouchActivity reinicia o temporizador de auto-lock por inatividade quando o
// cofre está destrancado e dentro do prazo (RF-PSI-03).
func (v *EncryptedVault) TouchActivity() {
	v.mu.Lock()
	unlocked := len(v.key) == argonKeyLen && v.db != nil && !v.guard.IsAutoLockExpired()
	if unlocked {
		v.guard.TouchActivity()
	}
	v.mu.Unlock()
}

// requireUnlockedLocked garante em modo fail-closed que o disco segue montado em
// dispositivo separado, a chave de 32 bytes está ativa em memória e o auto-lock
// não expirou; caso contrário tranca e limpa a chave imediatamente (RF-PSI-01 a RF-PSI-03).
// O chamador deve manter v.mu travado.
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

// ListPatients decifra via AES-256-GCM e retorna todos os registros de pacientes
// armazenados em clinica.db, ordenados por ID crescente (RF-PSI-02, RF-PSI-04).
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

// CreatePatient cifra codeAlias e status com AES-256-GCM e insere um novo
// paciente em clinica.db (status vazio assume "Ativo") (RF-PSI-02, RF-PSI-04).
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

// ListSessions decifra via AES-256-GCM e retorna todas as sessões clínicas de
// patientID armazenadas em clinica.db, da mais recente para a mais antiga (RF-PSI-02, RF-PSI-04).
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

// SaveSession cifra todos os campos da sessão clínica (data, presença e evolução
// em Markdown) com AES-256-GCM e insere ou atualiza o registro em clinica.db (RF-PSI-02, RF-PSI-04).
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

// migrateClinicalSchema cria de forma idempotente as tabelas do cofre clínico
// em clinica.db: vault_meta (salt Argon2id e verificador cifrado), patients e
// clinical_sessions com exclusão em cascata vinculada ao paciente (RF-PSI-02, RF-PSI-04).
func migrateClinicalSchema(db *sql.DB) error {
	stmts := []string{
		// Metadados únicos do cofre (id fixo = 1): salt de 16 bytes e verificador AES-256-GCM.
		`CREATE TABLE IF NOT EXISTS vault_meta (
			id INTEGER PRIMARY KEY CHECK (id = 1),
			salt BLOB NOT NULL,
			verifier TEXT NOT NULL
		);`,
		// Cadastro de pacientes com código identificador e status cifrados em repouso.
		`CREATE TABLE IF NOT EXISTS patients (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			code_alias_enc TEXT NOT NULL,
			status_enc TEXT NOT NULL,
			created_at TEXT NOT NULL
		);`,
		// Sessões e evoluções clínicas em Markdown cifradas em repouso.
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

// deriveVaultKey deriva uma chave simétrica de 32 bytes (256 bits) a partir da
// senha mestre e do salt via Argon2id com parâmetros argonTime=3,
// argonMemoryKiB=65536 (64 MiB), argonThreads=4 e argonKeyLen=32 (RF-PSI-02).
func deriveVaultKey(passphrase string, salt []byte) []byte {
	return argon2.IDKey([]byte(passphrase), salt, argonTime, argonMemoryKiB, argonThreads, argonKeyLen)
}

// encryptWithKey cifra plaintext com AES-256-GCM usando nonce aleatório de 12 bytes
// gerado via crypto/rand, prefixa o nonce ao texto cifrado autenticado e codifica em Base64.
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

// decryptWithKey decodifica a string Base64, extrai o nonce inicial e autentica/decifra
// o payload via AES-256-GCM, falhando se a chave ou a tag GCM forem inválidas.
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

// zeroBytes sobrescreve todos os bytes de b com zeros na memória RAM para limpar
// material de chave sensível (RF-PSI-03).
func zeroBytes(b []byte) {
	for i := range b {
		b[i] = 0
	}
}
