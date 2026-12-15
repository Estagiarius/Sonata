// Package main implementa o ponto de entrada e a composição final do binário
// tui-workspace, conectando infraestrutura, barramento de eventos, modelo raiz
// e os 7 módulos de domínio (Onda 3, Seção 5.1 e 5.3 da especificação).
//
// # Composição e isolamento modular
//
// O pacote main é o único ponto onde as implementações concretas de
// infraestrutura (internal/infra/db, internal/infra/vault,
// internal/infra/ollama, internal/ui) e os 7 módulos independentes
// (dashboard, calendar, files, health_psi, teaching, coding, tdah) são
// instanciados e injetados no core.Registry e no core.App. Os módulos não
// conhecem uns aos outros e comunicam-se apenas via internal/contracts e
// core.InMemoryBus (RF-CORE-01, RF-CORE-04).
//
// # Automações globais e segurança
//
//   - wireGlobalAutomations conecta EvtLessonCompleted (quando originado do
//     Calendário) a EvtNavigateModule para abrir o Diário de Classe em Docência
//     (RF-CORE-04, RF-DOC-03).
//   - MountGuard e EncryptedVault protegem o Cofre Clínico (/mnt/cofre_clinico)
//     com bloqueio ao encerrar e auto-lock por inatividade (RF-PSI-01 a RF-PSI-03).
//   - Flags de linha de comando configuram diretórios XDG (RNF-08), ponto de
//     montagem clínico, URL do Ollama e o modo --dry-run-ui para validação
//     automatizada de RNF-01 e RNF-02 em TTY puro.
//
// # Validação de aceitação (QA)
//
// O arquivo qa_acceptance_test.go implementa os 4 cenários ponta a ponta da
// Seção 7 da especificação: TTY Puro (QA 1), Isolamento Clínico (QA 2),
// Fluxo TDAH Ctrl+Space (QA 3) e Degradação Graciosa Ollama (QA 4).
package main
