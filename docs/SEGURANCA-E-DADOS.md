# Segurança, Isolamento Clínico e Dicionário de Dados

Especificação exata do modelo de dados em SQLite (`core.db` e `clinica.db`), da criptografia Pure-Go AES-256-GCM + Argon2id, da guarda física de montagem (`MountGuard`) e das barreiras arquiteturais de privacidade clínica (`RF-PSI-01`, `RF-PSI-02`, `RF-PSI-03`, `RF-PSI-06`).

---

## 1. Dicionário de Dados Completo

### 1.1 Banco Principal: `core.db` (`internal/infra/db/sqlite.go`)

* **Motor e integridade**: driver Pure-Go `modernc.org/sqlite` com pool serializado (`SetMaxOpenConns(1)`), DSN parametrizado por conexão via `appendSQLitePragmasDSN` (`_pragma=foreign_keys(1)` e `_pragma=busy_timeout(5000)`), promoção atômica em SQL para `ZOMBIE` via `IncrementPostpone` ao atingir 3 adiamentos e verificação normalizada com delimitadores em `containsVaultPath`.
* **PRAGMAs aplicados na abertura**:
  * `PRAGMA journal_mode=WAL;`
  * `PRAGMA busy_timeout=5000;`
  * `PRAGMA foreign_keys=ON;`
* **Dados iniciais (`SeedDefaultsIfEmpty`)**: quando as tabelas estão vazias, insere 4 itens padrão em `routine_items` e 4 nós iniciais da hierarquia acadêmica (`INST -> COURSE -> SUBJECT -> CLASS`) em `academic_hierarchy`.

#### 1. `tasks` (Tarefas TDAH, Focos, Subtarefas e Zumbis)

| Coluna | Tipo / Restrições | Default / Observação |
| :--- | :--- | :--- |
| `id` | `INTEGER PRIMARY KEY AUTOINCREMENT` | Identificador único |
| `title` | `TEXT NOT NULL` | Título da tarefa |
| `description` | `TEXT NOT NULL` | `''` |
| `context` | `TEXT NOT NULL` | `'TDAH'` (`PSI`, `DOC`, `DEV`, `TDAH`, `PESSOAL`, `ARQ`) |
| `status` | `TEXT NOT NULL` | `'INBOX'` (`INBOX`, `FOCUS`, `TODO`, `DOING`, `DONE`, `ZOMBIE`) |
| `priority` | `INTEGER NOT NULL` | `0` |
| `due_date` | `TEXT` | Data/hora opcional (ISO 8601 / RFC 3339) |
| `postpone_count` | `INTEGER NOT NULL` | `0` (ao atingir `>= 3` marca tarefa zumbi) |
| `parent_task_id` | `INTEGER REFERENCES tasks(id) ON DELETE CASCADE` | Hierarquia para micro-passos/subtarefas |
| `created_at` | `TEXT NOT NULL` | Timestamp de criação |

* **Índices**: `idx_tasks_status_context`, `idx_tasks_parent`.

#### 2. `routine_items` (Checklists de Rotina Diária)

| Coluna | Tipo / Restrições | Default / Observação |
| :--- | :--- | :--- |
| `id` | `INTEGER PRIMARY KEY AUTOINCREMENT` | Identificador único |
| `title` | `TEXT NOT NULL` | Descrição do item de rotina |
| `done` | `INTEGER NOT NULL` | `0` (`0` ou `1`) |
| `reset_date` | `TEXT NOT NULL` | `''` (data do último reset diário `YYYY-MM-DD`) |
| `sort_order` | `INTEGER NOT NULL` | `0` |

#### 3. `calendar_events` (Agenda e Blocos de Transição)

| Coluna | Tipo / Restrições | Default / Observação |
| :--- | :--- | :--- |
| `id` | `INTEGER PRIMARY KEY AUTOINCREMENT` | Identificador único |
| `title` | `TEXT NOT NULL` | Título do evento |
| `context` | `TEXT NOT NULL` | `'PESSOAL'` |
| `start_time` | `TEXT NOT NULL` | Início (RFC 3339) |
| `end_time` | `TEXT NOT NULL` | Término (RFC 3339) |
| `is_transition_buffer` | `INTEGER NOT NULL` | `0` (`1` para margem de transição) |
| `linked_task_id` | `INTEGER REFERENCES tasks(id) ON DELETE SET NULL` | Tarefa associada opcional |
| `ics_uid` | `TEXT NOT NULL` | `''` (UID RFC 5545 para deduplicação `.ics`) |

* **Índices**: `idx_calendar_events_range`, `idx_calendar_events_ics_uid`.

#### 4. `academic_hierarchy` (Árvore Acadêmica)

| Coluna | Tipo / Restrições | Default / Observação |
| :--- | :--- | :--- |
| `id` | `INTEGER PRIMARY KEY AUTOINCREMENT` | Identificador único |
| `parent_id` | `INTEGER REFERENCES academic_hierarchy(id) ON DELETE CASCADE` | Nó pai (`NULL` na raiz) |
| `level` | `TEXT NOT NULL` | `INST`, `COURSE`, `SUBJECT`, `CLASS` |
| `name` | `TEXT NOT NULL` | Nome do nó |
| `semester` | `TEXT NOT NULL` | `''` (ex.: `2026/2` em turmas `CLASS`) |

#### 5. `lesson_plans` (Planos de Aula e Diário Pós-Aula)

| Coluna | Tipo / Restrições | Default / Observação |
| :--- | :--- | :--- |
| `id` | `INTEGER PRIMARY KEY AUTOINCREMENT` | Identificador único |
| `class_id` | `INTEGER NOT NULL REFERENCES academic_hierarchy(id) ON DELETE CASCADE` | Turma vinculada |
| `date` | `TEXT NOT NULL` | `''` (`YYYY-MM-DD`) |
| `topic` | `TEXT NOT NULL` | Tema da aula |
| `objectives` | `TEXT NOT NULL` | `''` |
| `methodology` | `TEXT NOT NULL` | `''` |
| `resources` | `TEXT NOT NULL` | `''` |
| `delivered_notes` | `TEXT NOT NULL` | `''` (conteúdo ministrado no Diário) |
| `stop_point` | `TEXT NOT NULL` | `''` (ponto de parada) |
| `next_pending` | `TEXT NOT NULL` | `''` (pendências para próxima aula) |
| `status` | `TEXT NOT NULL` | `'Planejada'` (`Planejada`, `Ministrada`, `Reagendada`) |

* **Índice**: `idx_lesson_plans_class`.

#### 6. `student_grades` (Planilha de Notas e Frequência)

| Coluna | Tipo / Restrições | Default / Observação |
| :--- | :--- | :--- |
| `id` | `INTEGER PRIMARY KEY AUTOINCREMENT` | Identificador único |
| `class_id` | `INTEGER NOT NULL REFERENCES academic_hierarchy(id) ON DELETE CASCADE` | Turma vinculada |
| `student_identifier` | `TEXT NOT NULL` | Nome/código do estudante |
| `evaluation_name` | `TEXT NOT NULL` | Nome da avaliação (ex.: `P1`, `P2`, `Trab`) |
| `score` | `REAL NOT NULL` | `0` |
| `weight` | `REAL NOT NULL` | `1` (peso da avaliação na média ponderada) |
| `absences` | `INTEGER NOT NULL` | `0` (número de faltas) |

* **Índices**: `idx_student_grades_class` e índice único `idx_student_grades_unique` em `(class_id, student_identifier, evaluation_name)`.

#### 7. `teaching_materials` (Repositório de Materiais Didáticos)

| Coluna | Tipo / Restrições | Default / Observação |
| :--- | :--- | :--- |
| `id` | `INTEGER PRIMARY KEY AUTOINCREMENT` | Identificador único |
| `subject_id` | `INTEGER NOT NULL REFERENCES academic_hierarchy(id) ON DELETE CASCADE` | Disciplina vinculada |
| `title` | `TEXT NOT NULL` | Título do material |
| `file_path` | `TEXT NOT NULL` | Caminho no sistema de arquivos |
| `tags` | `TEXT NOT NULL` | `'[]'` (array JSON de tags) |
| `created_at` | `TEXT NOT NULL` | Timestamp de criação |

* **Índice**: `idx_teaching_materials_subject`.

#### 8. `dev_cards` (Quadro Kanban e Context Snapshot)

| Coluna | Tipo / Restrições | Default / Observação |
| :--- | :--- | :--- |
| `id` | `INTEGER PRIMARY KEY AUTOINCREMENT` | Identificador único |
| `repo_path` | `TEXT NOT NULL` | `''` |
| `title` | `TEXT NOT NULL` | Título do card |
| `"column"` | `TEXT NOT NULL` | `'BACKLOG'` (`BACKLOG`, `FOCUS`, `REVIEW`, `DONE`) |
| `priority` | `INTEGER NOT NULL` | `0` |
| `branch` | `TEXT NOT NULL` | `''` |
| `context_snapshot_json` | `TEXT NOT NULL` | `''` (JSON de `contracts.ContextSnapshot`) |
| `created_at` | `TEXT NOT NULL` | Timestamp de criação |

#### 9. `code_snippets` (Cofre Técnico de Snippets)

| Coluna | Tipo / Restrições | Default / Observação |
| :--- | :--- | :--- |
| `id` | `INTEGER PRIMARY KEY AUTOINCREMENT` | Identificador único |
| `title` | `TEXT NOT NULL` | Título do snippet |
| `language` | `TEXT NOT NULL` | `''` |
| `tags` | `TEXT NOT NULL` | `'[]'` (array JSON de tags) |
| `code` | `TEXT NOT NULL` | `''` |
| `summary` | `TEXT NOT NULL` | `''` |
| `created_at` | `TEXT NOT NULL` | Timestamp de criação |

#### 10. `health_personal_logs` (Saúde Pessoal Não Clínica)

| Coluna | Tipo / Restrições | Default / Observação |
| :--- | :--- | :--- |
| `id` | `INTEGER PRIMARY KEY AUTOINCREMENT` | Identificador único |
| `date` | `TEXT NOT NULL UNIQUE` | Data única (`YYYY-MM-DD`) |
| `sleep_hours` | `REAL NOT NULL` | `0` |
| `sleep_quality` | `INTEGER NOT NULL` | `0` (escala 1..5) |
| `energy_level` | `INTEGER NOT NULL` | `0` (escala 1..5) |
| `mood_score` | `INTEGER NOT NULL` | `0` (escala 1..5) |
| `medication_taken` | `INTEGER NOT NULL` | `0` (`0` ou `1`) |
| `notes` | `TEXT NOT NULL` | `''` |

#### 11. `entity_links` (Grafo Polimórfico de Vínculos Cruzados)

| Coluna | Tipo / Restrições | Default / Observação |
| :--- | :--- | :--- |
| `id` | `INTEGER PRIMARY KEY AUTOINCREMENT` | Identificador único |
| `source_type` | `TEXT NOT NULL` | Tipo da entidade origem |
| `source_id` | `TEXT NOT NULL` | ID da entidade origem |
| `target_type` | `TEXT NOT NULL` | Tipo da entidade destino |
| `target_id` | `TEXT NOT NULL` | ID da entidade destino |
| `relation` | `TEXT NOT NULL` | `''` |
| `created_at` | `TEXT NOT NULL` | Timestamp de criação |

* **Restrição**: `UNIQUE(source_type, source_id, target_type, target_id, relation)`.
* **Índices**: `idx_entity_links_src`, `idx_entity_links_tgt`.

#### 12. `file_bookmarks` (Bookmarks Virtuais de Arquivos)

| Coluna | Tipo / Restrições | Default / Observação |
| :--- | :--- | :--- |
| `id` | `INTEGER PRIMARY KEY AUTOINCREMENT` | Identificador único |
| `path` | `TEXT NOT NULL` | Caminho absoluto do arquivo/diretório |
| `alias` | `TEXT NOT NULL` | `''` |
| `tags` | `TEXT NOT NULL` | `'[]'` (array JSON de tags) |
| `created_at` | `TEXT NOT NULL` | Timestamp de criação |

#### 13. `search_index` (Índice de Busca Global `Ctrl+K`)

| Coluna | Tipo / Restrições | Default / Observação |
| :--- | :--- | :--- |
| `id` | `TEXT PRIMARY KEY` | Chave composta lógica (ex.: `devcard:1`, `teaching:plan:10`) |
| `module` | `TEXT NOT NULL` | `ModuleID` proprietário (nunca `health_psi`) |
| `entity_type` | `TEXT NOT NULL` | Tipo da entidade (`task`, `lesson`, `snippet`, `material`, `file`, etc.) |
| `title` | `TEXT NOT NULL` | Título indexado |
| `snippet` | `TEXT NOT NULL` | `''` |
| `tags` | `TEXT NOT NULL` | `'[]'` (array JSON de tags) |
| `updated_at` | `TEXT NOT NULL` | Timestamp da última indexação |

---

### 1.2 Banco Clínico Isolado: `clinica.db` (`internal/infra/db/sqlcipher.go`)

* **Localização obrigatória e proteção contra symlinks**: `<mountPoint>/clinica.db` (padrão `/mnt/cofre_clinico/clinica.db`), verificando ausência de link simbólico via `os.Lstat` e pré-criado com `syscall.O_NOFOLLOW` e permissão `0600`.
* **PRAGMAs**: `journal_mode=DELETE` (sem arquivos auxiliares `-wal`/`-shm`), `busy_timeout=5000`, `foreign_keys=ON`.

#### 1. `vault_meta`

| Coluna | Tipo / Restrições | Função |
| :--- | :--- | :--- |
| `id` | `INTEGER PRIMARY KEY CHECK (id = 1)` | Registro único do cofre |
| `salt` | `BLOB NOT NULL` | Salt aleatório CSPRNG de `16` bytes (`vaultSaltLen`) |
| `verifier` | `TEXT NOT NULL` | Verificador cifrado (`"TUI_CLINICAL_VAULT_V1"` em AES-256-GCM + Base64) |

#### 2. `patients`

| Coluna | Tipo / Restrições | Função |
| :--- | :--- | :--- |
| `id` | `INTEGER PRIMARY KEY AUTOINCREMENT` | ID numérico interno |
| `code_alias_enc` | `TEXT NOT NULL` | Código/iniciais do paciente cifrados (AES-256-GCM + Base64) |
| `status_enc` | `TEXT NOT NULL` | Status (`Ativo`, `Pausa`, `Alta`) cifrado |
| `created_at` | `TEXT NOT NULL` | Timestamp de criação |

#### 3. `clinical_sessions`

| Coluna | Tipo / Restrições | Função |
| :--- | :--- | :--- |
| `id` | `INTEGER PRIMARY KEY AUTOINCREMENT` | ID numérico da sessão |
| `patient_id` | `INTEGER NOT NULL REFERENCES patients(id) ON DELETE CASCADE` | FK para `patients` |
| `session_date_enc` | `TEXT NOT NULL` | Data da sessão cifrada |
| `attendance_enc` | `TEXT NOT NULL` | Comparecimento cifrado |
| `encrypted_evolution_md` | `TEXT NOT NULL` | Evolução clínica em Markdown cifrada |
| `updated_at` | `TEXT NOT NULL` | Timestamp da atualização |

* **Índice**: `idx_clinical_sessions_patient`.

---

## 2. Arquitetura Criptográfica Pure-Go (`EncryptedVault`)

Em vez de depender da extensão C `libsqlcipher`, `internal/infra/db/sqlcipher.go` implementa criptografia autenticada Pure-Go sobre `modernc.org/sqlite` (mantendo o binário único estático sem CGO):

* **Derivação de Chave (`Argon2id` via `golang.org/x/crypto/argon2`)**:
  * `argonTime = 3` (iterações)
  * `argonMemoryKiB = 64 * 1024` (`65536` KiB / 64 MiB)
  * `argonThreads = 4`
  * `argonKeyLen = 32` bytes (256 bits)
  * `vaultSaltLen = 16` bytes gerados via `crypto/rand`
* **Cifragem por Campo (`AES-256-GCM`) com AAD**:
  * Cada valor sensível recebe um nonce aleatório de `12` bytes gerado via `crypto/rand`, autenticado com AAD vinculada a tabela/linha/coluna (`vaultVerifierAAD`, `patientFieldAAD`, `sessionFieldAAD`), prefixado ao ciphertext gerado pelo `cipher.AEAD` e codificado em Base64 (`nonce || ciphertext`), impedindo troca de ciphertexts entre linhas ou colunas.
  * Campos cifrados no banco: `vault_meta.verifier`, `patients.code_alias_enc`, `patients.status_enc`, `clinical_sessions.session_date_enc`, `clinical_sessions.attendance_enc` (codificado em tamanho fixo de `1` byte `"1"`/`"0"` para evitar vazamento de tamanho) e `clinical_sessions.encrypted_evolution_md`.
* **Verificação de Senha Mestre (Zero-Knowledge)**:
  * No primeiro desbloqueio (`Unlock`), gera o salt, deriva a chave e grava em `vault_meta.verifier` a string `"TUI_CLINICAL_VAULT_V1"` (`vaultVerifierPlain`) cifrada com AES-256-GCM e AAD `vaultVerifierAAD`.
  * Nos desbloqueios seguintes, decifra `vault_meta.verifier` com AAD e compara com `vaultVerifierPlain` usando `subtle.ConstantTimeCompare`; qualquer falha retorna `contracts.ErrInvalidVaultPass`, limpa a chave em memória e publica `contracts.EvtVaultLocked` se havia uma sessão aberta.

---

## 3. `MountGuard`, Auto-Lock e Limpeza de Memória

O guarda físico (`internal/infra/vault/guard.go`) garante que nenhum dado clínico seja criado ou aberto no sistema de arquivos raiz (`/`):

* **Constantes padrão**:
  * `DefaultMountPoint = "/mnt/cofre_clinico"`
  * `DefaultAutoLockDuration = 5 * time.Minute`
  * `DefaultMountsFile = "/proc/mounts"`
* **Validação de dispositivo físico (`/proc/mounts`)**:
  * Faz parsing do arquivo de montagens com scanner de até 4 MiB (`mountsScannerMaxBuf`) decodificando escapes octais (`unescapeMountField`, última entrada encontrada prevalece).
  * Rejeita o volume (retornando `contracts.ErrVaultDiskMissing`, comportamento *fail-closed*) caso qualquer condição falhe: ponto de montagem ausente em `/proc/mounts`, raiz `/` ausente, `mountPoint == "/"`, tipo de sistema de arquivos pertencente aos 17 voláteis/pseudo-fs rejeitados em `volatileFSTypes` (`tmpfs`, `ramfs`, `overlay`, `proc`, `sysfs`, `devtmpfs`, `cgroup`, `cgroup2`, `squashfs`, `autofs`, `devpts`, `mqueue`, `hugetlbfs`, `pstore`, `securityfs`, `debugfs`, `tracefs`), ponto de montagem ausente/não-diretório/link simbólico em `os.Lstat`, dispositivo resolvido (`/dev/*` via `resolveDevPath`) igual à raiz, ou `syscall.Stat_t.Dev` idêntico ao da raiz `/`.
* **Controle de inatividade (`5 minutos`)**:
  * `Status()` e todas as operações clínicas (`requireUnlockedLocked()`) verificam se o volume continua montado e se o tempo desde a última atividade não excedeu `DefaultAutoLockDuration` (`5m`).
  * `TouchActivity()` atualiza o timestamp apenas enquanto o cofre está aberto dentro do prazo; **nunca** reativa uma sessão já expirada.
* **Zeramento de RAM e bloqueio (`Lock()` / `lockLocked()`)**:
  1. Sobrescreve todos os bytes de `v.key` (e buffers temporários derivados) com `0` e define `v.key = nil`.
  2. Fecha a conexão `v.db` e define `v.db = nil` (sem arquivos residuais `-wal`/`-shm` em razão de `journal_mode=DELETE`).
  3. Chama `v.guard.MarkLocked()`.
  4. Publica `contracts.EvtVaultLocked` (`Source: contracts.ModHealthPsi`).
* **Limpeza na UI (`internal/modules/health_psi`)**:
  * Campos de entrada de senha e edição (`secretInput`, `lineBuffer`, `markdownEditor`) sobrescrevem seus slices de runes com zero via `ZeroAndClear()` e `BytesAndZero()`.
  * `wipeClinicalDataLocked()` limpa `patients`, `sessions` e buffers do editor tanto no `Ctrl+L` quanto ao receber `EvtVaultLocked` ou detectar expiração/desmontagem, retornando imediatamente ao Estado A.

---

## 4. Barreiras de Privacidade Clínica (`RF-PSI-06`)

Quatro camadas independentes garantem que nenhum dado de paciente ou evolução vaze para a busca global (`Ctrl+K`), grafo de vínculos ou Ollama:

1. **Isolamento estrutural de dependências em `health_psi`**:
   * `healthpsi.Config` aceita apenas `Styles`, `Bus`, `Vault` e `Personal` (`PersonalHealthStore`). Não possui `SearchRegistry` nem `AIService` (validado automaticamente por reflexão em `TestContractsAndPrivacyBarrierConfig`).
2. **Allowlist fail-closed em `ollama.Client` (`internal/infra/ollama/client.go`)**:
   * Tanto `Generate(ctx, req)` quanto `Embed(ctx, caller, text)` executam `isAllowedAICaller`, permitindo apenas os módulos não clínicos explícitos (`ModTeaching`, `ModTDAH`, `ModCoding`, `ModDashboard`, `ModCalendar`, `ModFiles`) e bloqueando `ModHealthPsi`, identificador vazio ou desconhecido com `contracts.ErrClinicalPrivacyViolation` **antes** de abrir qualquer conexão HTTP com `http://localhost:11434`.
3. **Filtro ativo em `SQLiteStore` (`internal/infra/db/sqlite.go`)**:
   * `Upsert` no `SearchRegistry` ignora silenciosamente (e apaga eventual registro pré-existente) qualquer item com `Module == ModHealthPsi`, prefixo `psi:`, `EntityType` `patient` ou `clinical_session`, ou ID/título/snippet contendo o caminho do `vaultMountPoint` (normalizado com delimitadores em `containsVaultPath`).
   * `Query` aplica filtro tanto na consulta SQL quanto pós-leitura com `isClinicalSearchItem`.
   * `LinkWithRelation` rejeita vínculos envolvendo entidades clínicas com `contracts.ErrClinicalPrivacyViolation`, e `GetLinks` descarta qualquer par clínico.
4. **Barreira com resolução passo a passo de symlinks no navegador de arquivos (`internal/modules/files`)**:
   * `isInsideVault` (percorrendo toda a cadeia de links simbólicos por componente em até 40 saltos, inclusive em diretórios pais ou alvos apontando para um cofre desmontado, e falhando de modo fechado em loops ou erros de leitura) impede indexação no `SearchRegistry` de bookmarks e entradas dentro de `VaultMountPoint`.
