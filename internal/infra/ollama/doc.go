// Package ollama implementa contracts.AIService sobre HTTP para uma instancia
// local do Ollama (padrao http://localhost:11434).
//
// Responsabilidades: verificar disponibilidade (IsAvailable), listar modelos
// (ListModels), gerar texto sem streaming (Generate) e produzir embeddings
// (Embed).
//
// Barreira de privacidade clinica (RF-PSI-01 a RF-PSI-06): Generate e Embed
// aplicam allowlist em modo fail-closed (isAllowedAICaller), permitindo apenas
// modulos nao clinicos explicitos (ModTeaching, ModTDAH, ModCoding,
// ModDashboard, ModCalendar, ModFiles) e recusando ModHealthPsi, caller vazio
// ou desconhecido com contracts.ErrClinicalPrivacyViolation antes de qualquer
// acesso a rede.
//
// Concorrencia e robustez (RNF-03, RNF-05): o Client e imutavel apos a
// criacao e seguro para uso concorrente; todas as chamadas respeitam
// context.Context, IsAvailable usa timeout curto e as respostas sao limitadas
// a 8 MiB. Indisponibilidade do Ollama degrada graciosamente, sem travar a TUI.
package ollama
