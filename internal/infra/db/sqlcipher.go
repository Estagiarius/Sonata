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
	"strings"
	"sync"
	"syscall"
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
	// vaultVerifierAAD define o AAD fixo de domínio usado na autenticação GCM do verificador em vault_meta (RF-PSI-02).
	vaultVerifierAAD = "vault_meta:verifier:1"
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
// de bloco do cofre (DISK_MISSING, SAME_DEVICE, MOUNTED ou ERROR) conforme RNF-02 e RF-PSI-01.
func (v *EncryptedVault) DeviceStatus() string {
	v.mu.Lock()
	mounted, dev, err := v.guard.IsMountedOnSeparateDevice()
	v.mu.Unlock()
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
// memória e a expiração do temporizador de inatividade de forma serializada sob v.mu,
// operando em modo fail-closed e publicando EvtVaultLocked se precisar trancar
// uma sessão ativa (RF-PSI-01 a RF-PSI-03).
func (v *EncryptedVault) Status() contracts.VaultStatus {
	v.mu.Lock()
	mounted, _, err := v.guard.IsMountedOnSeparateDevice()
	hasKey := len(v.key) == argonKeyLen && v.db != nil

	if err != nil || !mounted {
		wasActive := len(v.key) > 0 || v.db != nil
		v.lockLocked()
		v.mu.Unlock()
		if wasActive {
			v.publishLocked()
		}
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

// Unlock valida a montagem isolada e a senha mestre, rejeita symlink em clinica.db,
// pré-cria o arquivo com permissão 0600 antes do sql.Open com PRAGMA journal_mode=DELETE,
// inicializa ou valida vault_meta via Argon2id + AES-256-GCM com AAD e revalida o
// dispositivo montado sob v.mu contra corridas TOCTOU antes de ativar a sessão (RF-PSI-01, RF-PSI-02, RF-PSI-03).
func (v *EncryptedVault) Unlock(passphrase string) error {
	if strings.TrimSpace(passphrase) == "" {
		return errors.New("passphrase cannot be empty")
	}

	v.mu.Lock()
	mounted, dev, err := v.guard.IsMountedOnSeparateDevice()
	if err != nil || !mounted {
		wasOpen := len(v.key) > 0 || v.db != nil
		if wasOpen {
			v.lockLocked()
		}
		v.mu.Unlock()
		if wasOpen {
			v.publishLocked()
		}
		if err != nil {
			return fmt.Errorf("%w: verify clinical mount: %w", ErrVaultDiskMissing, err)
		}
		if dev != "" {
			return fmt.Errorf("%w: mountpoint %s shares device %s with '/'", ErrVaultDiskMissing, v.guard.MountPoint(), dev)
		}
		return fmt.Errorf("%w: %s", ErrVaultDiskMissing, v.guard.MountPoint())
	}
	v.mu.Unlock()

	dbPath := filepath.Join(v.guard.MountPoint(), vaultDBFilename)
	if info, lerr := os.Lstat(dbPath); lerr == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("clinical vault db %s must not be a symlink", dbPath)
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("clinical vault db %s is not a regular file", dbPath)
		}
	} else if !os.IsNotExist(lerr) {
		return fmt.Errorf("lstat clinical vault db %s: %w", dbPath, lerr)
	}

	preFile, err := os.OpenFile(dbPath, os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return fmt.Errorf("prepare clinical vault db %s: %w", dbPath, err)
	}
	if err := preFile.Close(); err != nil {
		return fmt.Errorf("close prepared clinical vault db %s: %w", dbPath, err)
	}
	if err := os.Chmod(dbPath, 0o600); err != nil {
		return fmt.Errorf("chmod clinical vault db %s: %w", dbPath, err)
	}

	db, err := sql.Open("sqlite", appendSQLitePragmasDSN(dbPath))
	if err != nil {
		return fmt.Errorf("open clinical vault db %s: %w", dbPath, err)
	}
	db.SetMaxOpenConns(1)

	if err := configureVaultSQLitePragmas(db); err != nil {
		_ = db.Close()
		return err
	}
	if err := db.Ping(); err != nil {
		_ = db.Close()
		return fmt.Errorf("ping clinical vault db: %w", err)
	}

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
		// Primeira inicialização do cofre: gera salt CSPRNG, deriva chave e cifra o verificador com AAD.
		salt = make([]byte, vaultSaltLen)
		if _, randErr := io.ReadFull(rand.Reader, salt); randErr != nil {
			_ = db.Close()
			return fmt.Errorf("generate vault salt: %w", randErr)
		}
		derivedKey = deriveVaultKey(passphrase, salt)
		verifierEnc, encErr := encryptWithKey(derivedKey, vaultVerifierAAD, vaultVerifierPlain)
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
		plain, decErr := decryptWithKey(derivedKey, vaultVerifierAAD, verifierEnc)
		if decErr != nil || subtle.ConstantTimeCompare([]byte(plain), []byte(vaultVerifierPlain)) != 1 {
			zeroBytes(derivedKey)
			_ = db.Close()
			v.mu.Lock()
			wasOpen := len(v.key) > 0 || v.db != nil
			v.lockLocked()
			v.mu.Unlock()
			if wasOpen {
				v.publishLocked()
			}
			return ErrInvalidVaultPass
		}
	}

	v.mu.Lock()
	mountedNow, devNow, mountErr := v.guard.IsMountedOnSeparateDevice()
	if mountErr != nil || !mountedNow {
		wasOpen := len(v.key) > 0 || v.db != nil
		v.lockLocked()
		v.mu.Unlock()
		zeroBytes(derivedKey)
		_ = db.Close()
		if wasOpen {
			v.publishLocked()
		}
		if mountErr != nil {
			return fmt.Errorf("%w: verify clinical mount: %w", ErrVaultDiskMissing, mountErr)
		}
		if devNow != "" {
			return fmt.Errorf("%w: mountpoint %s shares device %s with '/'", ErrVaultDiskMissing, v.guard.MountPoint(), devNow)
		}
		return fmt.Errorf("%w: %s", ErrVaultDiskMissing, v.guard.MountPoint())
	}

	if v.db != nil || len(v.key) > 0 {
		v.lockLocked()
	}
	v.db = db
	v.key = derivedKey
	v.guard.MarkUnlocked()
	v.mu.Unlock()

	return nil
}

// Lock sobrescreve com zeros o material de chave em memória, fecha o clinica.db,
// marca o MountGuard como trancado e publica EvtVaultLocked quando um EventBus
// está configurado (RF-PSI-03).
func (v *EncryptedVault) Lock() {
	v.mu.Lock()
	v.lockLocked()
	v.mu.Unlock()
	v.publishLocked()
}

// lockLocked executa a limpeza de chave em memória (zeramento de v.key via
// zeroBytes e remoção da referência) e fecha o banco clínico (RF-PSI-03).
// O chamador deve manter v.mu travado.
func (v *EncryptedVault) lockLocked() {
	zeroBytes(v.key)
	v.key = nil
	if v.db != nil {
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
// cofre está destrancado e dentro do prazo; se já estiver expirado com estado
// aberto, tranca imediatamente e publica EvtVaultLocked (RF-PSI-03).
func (v *EncryptedVault) TouchActivity() {
	v.mu.Lock()
	if v.guard.IsAutoLockExpired() && (len(v.key) > 0 || v.db != nil) {
		v.lockLocked()
		v.mu.Unlock()
		v.publishLocked()
		return
	}
	if len(v.key) == argonKeyLen && v.db != nil {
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

// ListPatients decifra via AES-256-GCM com AAD vinculada ao ID e campo e retorna
// todos os registros de pacientes armazenados em clinica.db, ordenados por ID
// crescente (RF-PSI-02, RF-PSI-04).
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
		alias, err := decryptWithKey(v.key, patientFieldAAD(p.ID, "code_alias"), aliasEnc)
		if err != nil {
			_ = rows.Close()
			v.mu.Unlock()
			return nil, fmt.Errorf("decrypt patient alias %d: %w", p.ID, err)
		}
		status, err := decryptWithKey(v.key, patientFieldAAD(p.ID, "status"), statusEnc)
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

// CreatePatient insere transacionalmente um placeholder em patients para obter
// o ID gerado, cifra codeAlias e status com AES-256-GCM usando AAD vinculada ao
// ID e atualiza o registro em clinica.db (status vazio assume "Ativo") (RF-PSI-02, RF-PSI-04).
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
	defer v.mu.Unlock()

	tx, err := v.db.Begin()
	if err != nil {
		return contracts.Patient{}, fmt.Errorf("begin create patient tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	createdAt := time.Now().UTC()
	res, err := tx.Exec(
		`INSERT INTO patients (code_alias_enc, status_enc, created_at) VALUES ('', '', ?)`,
		formatTime(createdAt),
	)
	if err != nil {
		return contracts.Patient{}, fmt.Errorf("insert placeholder patient: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return contracts.Patient{}, fmt.Errorf("patient last insert id: %w", err)
	}

	aliasEnc, err := encryptWithKey(v.key, patientFieldAAD(id, "code_alias"), alias)
	if err != nil {
		return contracts.Patient{}, fmt.Errorf("encrypt patient alias: %w", err)
	}
	statusEnc, err := encryptWithKey(v.key, patientFieldAAD(id, "status"), st)
	if err != nil {
		return contracts.Patient{}, fmt.Errorf("encrypt patient status: %w", err)
	}

	if _, err := tx.Exec(
		`UPDATE patients SET code_alias_enc = ?, status_enc = ? WHERE id = ?`,
		aliasEnc, statusEnc, id,
	); err != nil {
		return contracts.Patient{}, fmt.Errorf("update encrypted patient %d: %w", id, err)
	}
	if err := tx.Commit(); err != nil {
		return contracts.Patient{}, fmt.Errorf("commit create patient %d: %w", id, err)
	}

	return contracts.Patient{
		ID:        id,
		CodeAlias: alias,
		Status:    st,
		CreatedAt: createdAt,
	}, nil
}

// ListSessions decifra via AES-256-GCM com AAD vinculada a id e patient_id e retorna
// todas as sessões clínicas de patientID armazenadas em clinica.db, validando que
// attendance decifrada é estritamente "1" ou "0" (RF-PSI-02, RF-PSI-04).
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
		datePlain, err := decryptWithKey(v.key, sessionFieldAAD(s.ID, s.PatientID, "session_date"), dateEnc)
		if err != nil {
			_ = rows.Close()
			v.mu.Unlock()
			return nil, fmt.Errorf("decrypt session date %d: %w", s.ID, err)
		}
		attPlain, err := decryptWithKey(v.key, sessionFieldAAD(s.ID, s.PatientID, "attendance"), attEnc)
		if err != nil {
			_ = rows.Close()
			v.mu.Unlock()
			return nil, fmt.Errorf("decrypt session attendance %d: %w", s.ID, err)
		}
		evoPlain, err := decryptWithKey(v.key, sessionFieldAAD(s.ID, s.PatientID, "evolution_md"), evoEnc)
		if err != nil {
			_ = rows.Close()
			v.mu.Unlock()
			return nil, fmt.Errorf("decrypt session evolution %d: %w", s.ID, err)
		}

		var attBool bool
		switch attPlain {
		case "1":
			attBool = true
		case "0":
			attBool = false
		default:
			_ = rows.Close()
			v.mu.Unlock()
			return nil, fmt.Errorf("clinical session %d attendance integrity check failed", s.ID)
		}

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

// SaveSession cifra todos os campos da sessão clínica (data, presença em tamanho
// fixo de 1 byte "1"/"0" e evolução em Markdown) com AES-256-GCM e AAD vinculada a
// id e patient_id, inserindo em transação com placeholder ou atualizando o registro
// existente em clinica.db (RF-PSI-02, RF-PSI-04).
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
	defer v.mu.Unlock()

	attPlain := "0"
	if s.Attendance {
		attPlain = "1"
	}
	s.UpdatedAt = time.Now().UTC()

	if s.ID > 0 {
		dateEnc, err := encryptWithKey(v.key, sessionFieldAAD(s.ID, s.PatientID, "session_date"), s.SessionDate)
		if err != nil {
			return contracts.ClinicalSession{}, fmt.Errorf("encrypt session date: %w", err)
		}
		attEnc, err := encryptWithKey(v.key, sessionFieldAAD(s.ID, s.PatientID, "attendance"), attPlain)
		if err != nil {
			return contracts.ClinicalSession{}, fmt.Errorf("encrypt session attendance: %w", err)
		}
		evoEnc, err := encryptWithKey(v.key, sessionFieldAAD(s.ID, s.PatientID, "evolution_md"), s.EncryptedEvolutionMD)
		if err != nil {
			return contracts.ClinicalSession{}, fmt.Errorf("encrypt session evolution: %w", err)
		}

		res, err := v.db.Exec(
			`UPDATE clinical_sessions
			 SET patient_id = ?, session_date_enc = ?, attendance_enc = ?, encrypted_evolution_md = ?, updated_at = ?
			 WHERE id = ?`,
			s.PatientID, dateEnc, attEnc, evoEnc, formatTime(s.UpdatedAt), s.ID,
		)
		if err != nil {
			return contracts.ClinicalSession{}, fmt.Errorf("update clinical session %d: %w", s.ID, err)
		}
		affected, err := res.RowsAffected()
		if err != nil {
			return contracts.ClinicalSession{}, fmt.Errorf("update clinical session %d rows affected: %w", s.ID, err)
		}
		if affected == 0 {
			return contracts.ClinicalSession{}, fmt.Errorf("clinical session %d: %w", s.ID, sql.ErrNoRows)
		}
		return s, nil
	}

	tx, err := v.db.Begin()
	if err != nil {
		return contracts.ClinicalSession{}, fmt.Errorf("begin create clinical session tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	res, err := tx.Exec(
		`INSERT INTO clinical_sessions (patient_id, session_date_enc, attendance_enc, encrypted_evolution_md, updated_at)
		 VALUES (?, '', '', '', ?)`,
		s.PatientID, formatTime(s.UpdatedAt),
	)
	if err != nil {
		return contracts.ClinicalSession{}, fmt.Errorf("insert placeholder clinical session: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return contracts.ClinicalSession{}, fmt.Errorf("clinical session last insert id: %w", err)
	}

	dateEnc, err := encryptWithKey(v.key, sessionFieldAAD(id, s.PatientID, "session_date"), s.SessionDate)
	if err != nil {
		return contracts.ClinicalSession{}, fmt.Errorf("encrypt session date: %w", err)
	}
	attEnc, err := encryptWithKey(v.key, sessionFieldAAD(id, s.PatientID, "attendance"), attPlain)
	if err != nil {
		return contracts.ClinicalSession{}, fmt.Errorf("encrypt session attendance: %w", err)
	}
	evoEnc, err := encryptWithKey(v.key, sessionFieldAAD(id, s.PatientID, "evolution_md"), s.EncryptedEvolutionMD)
	if err != nil {
		return contracts.ClinicalSession{}, fmt.Errorf("encrypt session evolution: %w", err)
	}

	if _, err := tx.Exec(
		`UPDATE clinical_sessions
		 SET session_date_enc = ?, attendance_enc = ?, encrypted_evolution_md = ?
		 WHERE id = ? AND patient_id = ?`,
		dateEnc, attEnc, evoEnc, id, s.PatientID,
	); err != nil {
		return contracts.ClinicalSession{}, fmt.Errorf("update encrypted clinical session %d: %w", id, err)
	}
	if err := tx.Commit(); err != nil {
		return contracts.ClinicalSession{}, fmt.Errorf("commit clinical session %d: %w", id, err)
	}
	s.ID = id
	return s, nil
}

// configureVaultSQLitePragmas configura o cofre clínico com journal_mode=DELETE
// (eliminando arquivos -wal/-shm no volume externo), busy_timeout=5000 e
// foreign_keys=ON (RF-PSI-01, RF-PSI-02).
func configureVaultSQLitePragmas(db *sql.DB) error {
	pragmas := []string{
		"PRAGMA journal_mode=DELETE;",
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

// patientFieldAAD monta a string de dados autenticados adicionais (AAD) para
// vincular criptograficamente cada campo cifrado ao registro do paciente (RF-PSI-02).
func patientFieldAAD(patientID int64, field string) string {
	return fmt.Sprintf("patients:%d:%s", patientID, field)
}

// sessionFieldAAD monta a string de dados autenticados adicionais (AAD) para
// vincular criptograficamente cada campo cifrado ao ID da sessão e ao paciente (RF-PSI-02).
func sessionFieldAAD(sessionID, patientID int64, field string) string {
	return fmt.Sprintf("clinical_sessions:%d:%d:%s", sessionID, patientID, field)
}

// deriveVaultKey deriva uma chave simétrica de 32 bytes (256 bits) a partir da
// senha mestre e do salt via Argon2id com parâmetros argonTime=3,
// argonMemoryKiB=65536 (64 MiB), argonThreads=4 e argonKeyLen=32, zerando os
// bytes temporários da senha em RAM ao concluir (RF-PSI-02, RF-PSI-03).
func deriveVaultKey(passphrase string, salt []byte) []byte {
	passBytes := []byte(passphrase)
	defer zeroBytes(passBytes)
	return argon2.IDKey(passBytes, salt, argonTime, argonMemoryKiB, argonThreads, argonKeyLen)
}

// encryptWithKey cifra plaintext com AES-256-GCM vinculando aad como dados
// autenticados adicionais e usando nonce aleatório de 12 bytes gerado via
// crypto/rand, codificando nonce+ciphertext+tag em Base64 (RF-PSI-02).
func encryptWithKey(key []byte, aad string, plaintext string) (string, error) {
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
	var aadBytes []byte
	if aad != "" {
		aadBytes = []byte(aad)
	}
	plainBytes := []byte(plaintext)
	defer zeroBytes(plainBytes)
	sealed := gcm.Seal(nonce, nonce, plainBytes, aadBytes)
	return base64.StdEncoding.EncodeToString(sealed), nil
}

// decryptWithKey decodifica a string Base64, extrai o nonce inicial e autentica/decifra
// o payload via AES-256-GCM verificando aad, zerando o buffer plain em RAM ao retornar
// e falhando se a chave, a AAD ou a tag GCM forem inválidas (RF-PSI-02, RF-PSI-03).
func decryptWithKey(key []byte, aad string, encoded string) (string, error) {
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
	var aadBytes []byte
	if aad != "" {
		aadBytes = []byte(aad)
	}
	nonce, ciphertext := raw[:gcm.NonceSize()], raw[gcm.NonceSize():]
	plain, err := gcm.Open(nil, nonce, ciphertext, aadBytes)
	if err != nil {
		return "", err
	}
	defer zeroBytes(plain)
	return string(plain), nil
}

// zeroBytes sobrescreve todos os bytes de b com zeros na memória RAM para limpar
// material de chave e buffers sensíveis (RF-PSI-03).
func zeroBytes(b []byte) {
	for i := range b {
		b[i] = 0
	}
}
