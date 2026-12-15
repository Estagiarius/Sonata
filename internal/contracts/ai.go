package contracts

import (
	"context"
	"errors"
)

// ErrClinicalPrivacyViolation é retornado sempre que o módulo clínico
// (ModHealthPsi) tenta acionar qualquer operação de IA, impondo a barreira
// arquitetural de privacidade clínica prevista em RF-PSI-06.
var ErrClinicalPrivacyViolation = errors.New("clinical privacy barrier: AI access forbidden for health_psi")

// AIRequest encapsula uma requisição de geração de texto ao serviço de IA local.
type AIRequest struct {
	// CallerModule identifica o módulo solicitante; chamadas com ModHealthPsi são bloqueadas (RF-PSI-06).
	CallerModule ModuleID // Blocks calls if CallerModule == ModHealthPsi (RF-PSI-06)
	// Model indica o identificador do modelo local no Ollama (ex.: "llama3", "mistral").
	Model string
	// SystemPrompt define as instruções de sistema enviadas ao modelo.
	SystemPrompt string
	// UserPrompt contém o comando ou pergunta estruturada do usuário.
	UserPrompt string
}

// AIService define o contrato do cliente de inteligência artificial local
// (Ollama), utilizado de forma assíncrona pela Docência (RF-DOC-06) e pela
// decomposição de micro-passos TDAH (RF-TDAH-03), com degradação graciosa
// quando o serviço estiver indisponível (RNF-05, RNF-06) e bloqueio estrito
// ao módulo clínico (RF-PSI-06).
type AIService interface {
	// IsAvailable verifica com timeout curto se o servidor local de IA está acessível (RNF-05, RNF-06).
	IsAvailable(ctx context.Context) bool
	// ListModels lista os nomes dos modelos instalados localmente disponíveis para seleção (RF-DOC-06).
	ListModels(ctx context.Context) ([]string, error)
	// Generate gera texto a partir de req, recusando CallerModule == ModHealthPsi com ErrClinicalPrivacyViolation (RF-PSI-06).
	Generate(ctx context.Context, req AIRequest) (string, error)
	// Embed produz o vetor de embedding de text para busca RAG local, recusando ModHealthPsi (RF-DOC-06, RF-PSI-06).
	Embed(ctx context.Context, caller ModuleID, text string) ([]float32, error)
}
