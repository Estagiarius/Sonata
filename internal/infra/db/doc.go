// Package db implementa a camada de persistência local do workspace sobre
// SQLite Pure-Go (modernc.org/sqlite), dividida em dois bancos fisicamente
// isolados: o banco operacional core.db (SQLiteStore) e o cofre clínico
// criptografado clinica.db (EncryptedVault).
//
// # Banco principal (core.db) e modo WAL
//
// SQLiteStore gerencia o banco não clínico core.db usando o driver Pure-Go
// modernc.org/sqlite (sem dependência de CGO em execução). O caminho padrão
// segue RNF-08: usa o caminho explícito informado, ou
// $XDG_DATA_HOME/tui-workspace/core.db, ou ~/.local/share/tui-workspace/core.db.
// A conexão restringe o pool a uma única conexão aberta (SetMaxOpenConns(1))
// com DSN parametrizado por conexão (`_pragma=foreign_keys(1)` e
// `_pragma=busy_timeout(5000)` via appendSQLitePragmasDSN) e configura os PRAGMAs:
//   - journal_mode=WAL (leituras concorrentes e maior resiliência a falhas);
//   - busy_timeout=5000 (espera de até 5 segundos antes de falhar por lock);
//   - foreign_keys=ON (integridade referencial e cascatas de exclusão).
//
// As migrações idempotentes em migrate criam as 13 tabelas do core.db:
// tasks, routine_items, calendar_events, academic_hierarchy, lesson_plans,
// student_grades, teaching_materials, dev_cards, code_snippets,
// health_personal_logs, entity_links, file_bookmarks e search_index.
//
// SQLiteStore implementa os contratos contracts.TaskStore (RF-TDAH-01 a
// RF-TDAH-08), contracts.CalendarStore (RF-CAL-01 a RF-CAL-05),
// contracts.BookmarkStore (RF-ARQ-04), contracts.PersonalHealthStore
// (RF-PSI-05, separado dos prontuários), contracts.TeachingStore (RF-DOC-01 a
// RF-DOC-05), contracts.CodingStore (RF-DEV-01, RF-DEV-02, RF-DEV-04),
// contracts.SearchRegistry (RF-CORE-02) e contracts.LinkGraph (RF-CORE-03).
//
// # Busca global, grafo de vínculos e barreira clínica (RF-PSI-06)
//
// SearchRegistry (Upsert, Delete, Query) mantém o índice global search_index
// com busca lexical por múltiplos tokens (AND) e LinkGraph (Link,
// LinkWithRelation, GetLinks) mantém o grafo polimórfico em entity_links com
// resolução de metadados nas tabelas de domínio.
//
// Ambos impõem estritamente a barreira de privacidade clínica (RF-PSI-06):
//   - Upsert ignora silenciosamente e remove da tabela qualquer item do módulo
//     ModHealthPsi, com prefixo de ID "psi:", tipos "patient" ou
//     "clinical_session", ou que cite o ponto de montagem do cofre clínico
//     (verificação normalizada com delimitadores em containsVaultPath);
//   - Query filtra registros clínicos tanto na cláusula SQL quanto em memória;
//   - LinkWithRelation recusa vínculos envolvendo entidades clínicas com
//     contracts.ErrClinicalPrivacyViolation, e GetLinks omite referências
//     clínicas nos resultados.
//
// # Cofre clínico isolado (clinica.db) e criptografia em repouso (RF-PSI-01 a RF-PSI-06)
//
// EncryptedVault implementa contracts.ClinicalVault sobre o arquivo dedicado
// <mountPoint>/clinica.db (rejeitando links simbólicos via os.Lstat, pré-criado
// com syscall.O_NOFOLLOW e permissão 0600, utilizando PRAGMA journal_mode=DELETE
// para evitar arquivos auxiliares -wal/-shm, além de busy_timeout=5000 e
// foreign_keys=ON), garantindo o isolamento estrito de RF-PSI-01 a RF-PSI-06:
//   - Isolamento físico (RF-PSI-01): via vault.MountGuard, exige antes da
//     abertura e a cada operação que o ponto de montagem (padrão
//     /mnt/cofre_clinico) esteja montado em dispositivo distinto da raiz "/",
//     operando em modo fail-closed (ErrVaultDiskMissing) se ausente ou inválido;
//   - Derivação de chave Argon2id (RF-PSI-02): gera salt aleatório de 16 bytes
//     (vaultSaltLen = 16) via crypto/rand e deriva a chave de 32 bytes
//     (argonKeyLen = 32, 256 bits) com os parâmetros argonTime = 3 iterações,
//     argonMemoryKiB = 64 * 1024 (64 MiB) e argonThreads = 4 threads;
//   - Verificação e criptografia AES-256-GCM com AAD (RF-PSI-02): todos os
//     campos sensíveis das tabelas patients e clinical_sessions (code_alias_enc,
//     status_enc, session_date_enc, attendance_enc em tamanho fixo de 1 byte
//     "1"/"0" e encrypted_evolution_md) são cifrados na aplicação com
//     AES-256-GCM, nonce aleatório de 12 bytes, AAD vinculada a tabela/linha/
//     coluna (vaultVerifierAAD, patientFieldAAD, sessionFieldAAD) e codificação
//     Base64. Na criação do cofre, o verificador "TUI_CLINICAL_VAULT_V1"
//     (vaultVerifierPlain) é cifrado e gravado em vault_meta; em aberturas
//     seguintes, a senha é validada por decifragem autenticado com AAD e
//     comparação em tempo constante (subtle.ConstantTimeCompare), retornando
//     ErrInvalidVaultPass (e publicando EvtVaultLocked se estava aberto) em caso de falha;
//   - Auto-lock e limpeza de memória (RF-PSI-03): cada operação verifica o
//     temporizador de inatividade do MountGuard e renova a atividade. No Lock()
//     explícito ou por expiração/remoção do disco, os bytes da chave em memória
//     (v.key) e buffers temporários derivados são sobrescritos com zero
//     (zeroBytes), o handle SQLite é fechado (sem resíduos -wal/-shm devido a
//     journal_mode=DELETE), a guarda é marcada como trancada e o evento
//     contracts.EvtVaultLocked é publicado no EventBus.
package db
