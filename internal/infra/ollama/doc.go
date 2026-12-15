// Package ollama implementa contracts.AIService sobre HTTP para uma instancia
// local do Ollama (padrao http://localhost:11434).
//
// Responsabilidades: verificar disponibilidade (IsAvailable), listar modelos
// (ListModels), gerar texto sem streaming (Generate) e produzir embeddings
// (Embed).
//
// Barreira de privacidade clinica (RF-PSI-01 a RF-PSI-06): Generate e Embed
// recusam chamadas do modulo ModHealthPsi com contracts.ErrClinicalPrivacyViolation
// antes de qualquer acesso a rede, garantindo que dados clinicos nunca
// alcancem a IA.
//
// Concorrencia e robustez (RNF-03, RNF-05): o Client e imutavel apos a
// criacao e seguro para uso concorrente; todas as chamadas respeitam
// context.Context, IsAvailable usa timeout curto e as respostas sao limitadas
// a 8 MiB. Indisponibilidade do Ollama degrada graciosamente, sem travar a TUI.
package ollama
