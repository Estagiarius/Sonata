package contracts

import (
	"context"
	"errors"
)

// ErrClinicalPrivacyViolation is returned whenever an AI operation is requested from ModHealthPsi.
var ErrClinicalPrivacyViolation = errors.New("clinical privacy barrier: AI access forbidden for health_psi")

type AIRequest struct {
	CallerModule ModuleID // Blocks calls if CallerModule == ModHealthPsi (RF-PSI-06)
	Model        string
	SystemPrompt string
	UserPrompt   string
}

type AIService interface {
	IsAvailable(ctx context.Context) bool
	ListModels(ctx context.Context) ([]string, error)
	Generate(ctx context.Context, req AIRequest) (string, error)
	Embed(ctx context.Context, caller ModuleID, text string) ([]float32, error)
}
