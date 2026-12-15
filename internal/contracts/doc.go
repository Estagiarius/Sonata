// Package contracts define as interfaces puras, os tipos de domínio e os
// eventos compartilhados entre o núcleo (core), a infraestrutura (db, vault,
// ollama) e os módulos de domínio da TUI.
//
// # Isolamento arquitetural entre módulos
//
// Nenhum pacote em internal/modules/* pode importar outro pacote de módulo.
// Toda integração intermodular (ex.: Captura Rápida TDAH criando bloqueio no
// Calendário ou aula marcada como ministrada abrindo o Diário de Classe)
// ocorre exclusivamente através das abstrações e dos eventos declarados neste
// pacote (RF-CORE-01, RF-CORE-03, RF-CORE-04).
//
// # Dependências e fronteiras
//
// Este pacote não depende de implementações concretas de banco de dados, UI ou
// rede; sua única dependência externa é github.com/charmbracelet/bubbletea em
// module.go para expressar o ciclo de vida TEA (The Elm Architecture) dos
// módulos (RF-CORE-01, RNF-03).
//
// # Contratos e requisitos atendidos
//
//   - module.go: contrato WorkspaceModule e capacidades opcionais de Modo Túnel
//     (RF-TDAH-05), sub-abas e proteção de captura de texto (RF-CORE-01, RNF-03).
//   - events.go: tópicos e payloads do barramento de eventos pub/sub
//     (RF-CORE-04, RF-DOC-03, RF-PSI-03, RF-TDAH-01, RF-TDAH-04).
//   - storage.go: repositórios do banco principal core.db e do Cofre Clínico
//     isolado clinica.db (RF-PSI-01 a RF-PSI-05, RF-CAL, RF-ARQ, RF-DOC, RF-DEV,
//     RF-TDAH, RNF-08).
//   - ai.go: serviço de IA local via Ollama e barreira de privacidade clínica
//     (RF-DOC-06, RF-TDAH-03, RF-PSI-06, RNF-06).
//   - search.go: busca global unificada e grafo polimórfico de vínculos
//     cruzados entre entidades (RF-CORE-02, RF-CORE-03, RF-PSI-06).
package contracts
