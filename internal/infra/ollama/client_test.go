package ollama

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"tui-workspace/internal/contracts"
)

// TestOllamaClientDefaultsAndClinicalBarrier valida os padroes de NewClient e a barreira de privacidade clinica (RF-PSI-01 a RF-PSI-06).
func TestOllamaClientDefaultsAndClinicalBarrier(t *testing.T) {
	def := NewClient("", nil)
	if def.baseURL != DefaultBaseURL {
		t.Fatalf("expected default baseURL %q, got %q", DefaultBaseURL, def.baseURL)
	}

	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	client := NewClient(srv.URL, srv.Client())

	// ModHealthPsi DEVE ser bloqueado antes de qualquer requisicao HTTP (RF-PSI-01 a RF-PSI-06).
	out, err := client.Generate(context.Background(), contracts.AIRequest{
		CallerModule: contracts.ModHealthPsi,
		Model:        "llama3",
		SystemPrompt: "System",
		UserPrompt:   "Notas sigilosas do paciente X",
	})
	if !errors.Is(err, contracts.ErrClinicalPrivacyViolation) || out != "" {
		t.Fatalf("expected ErrClinicalPrivacyViolation and empty output, got out=%q err=%v", out, err)
	}

	emb, err := client.Embed(context.Background(), contracts.ModHealthPsi, "Evolucao clinica confidencial")
	if !errors.Is(err, contracts.ErrClinicalPrivacyViolation) || emb != nil {
		t.Fatalf("expected ErrClinicalPrivacyViolation and nil embedding, got emb=%v err=%v", emb, err)
	}

	// Nenhuma chamada HTTP pode sair do processo quando CallerModule == ModHealthPsi.
	if got := hits.Load(); got != 0 {
		t.Fatalf("expected 0 HTTP requests for ModHealthPsi, got %d", got)
	}
}

// TestOllamaClientSuccessEndpoints valida o caminho feliz de IsAvailable, ListModels, Generate e Embed contra um servidor httptest.
func TestOllamaClientSuccessEndpoints(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/tags":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"models": []map[string]string{
					{"name": "llama3:8b"},
					{"name": "nomic-embed-text:latest"},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/generate":
			var raw map[string]any
			if err := json.NewDecoder(r.Body).Decode(&raw); err != nil {
				t.Fatalf("decode generate body: %v", err)
			}
			streamVal, ok := raw["stream"].(bool)
			if !ok || streamVal {
				t.Fatalf("expected stream=false explicitly in JSON payload, got %v", raw["stream"])
			}
			if raw["model"] != "llama3:8b" {
				t.Fatalf("expected model llama3:8b, got %v", raw["model"])
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"response": "Plano de aula gerado com sucesso",
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/embeddings":
			var req embedRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Fatalf("decode embed body: %v", err)
			}
			if req.Prompt == "" {
				t.Fatalf("expected non-empty prompt")
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"embedding": []float32{0.25, -0.5, 0.75},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	client := NewClient(srv.URL+"/", nil)

	if !client.IsAvailable(context.Background()) {
		t.Fatalf("expected IsAvailable=true against mock server")
	}

	models, err := client.ListModels(context.Background())
	if err != nil {
		t.Fatalf("ListModels failed: %v", err)
	}
	if len(models) != 2 || models[0] != "llama3:8b" || models[1] != "nomic-embed-text:latest" {
		t.Fatalf("unexpected models: %v", models)
	}

	resp, err := client.Generate(context.Background(), contracts.AIRequest{
		CallerModule: contracts.ModTeaching,
		Model:        "llama3:8b",
		SystemPrompt: "Assistente pedagogico",
		UserPrompt:   "Gerar plano de algoritmos",
	})
	if err != nil {
		t.Fatalf("Generate failed: %v", err)
	}
	if resp != "Plano de aula gerado com sucesso" {
		t.Fatalf("unexpected Generate response: %q", resp)
	}

	vec, err := client.Embed(context.Background(), contracts.ModTeaching, "Estruturas de dados")
	if err != nil {
		t.Fatalf("Embed failed: %v", err)
	}
	if len(vec) != 3 || vec[0] != 0.25 || vec[1] != -0.5 || vec[2] != 0.75 {
		t.Fatalf("unexpected embedding vector: %v", vec)
	}
}

// TestOllamaClientGracefulOfflineAndTimeout valida a degradacao graciosa quando o Ollama esta offline ou lento (RNF-03, RNF-05).
func TestOllamaClientGracefulOfflineAndTimeout(t *testing.T) {
	// Servidor fechado simula o daemon Ollama offline (degradacao graciosa, RNF-05).
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	offlineURL := srv.URL
	srv.Close()

	client := NewClient(offlineURL, nil)
	if client.IsAvailable(context.Background()) {
		t.Fatalf("expected IsAvailable=false when server is offline")
	}
	if _, err := client.ListModels(context.Background()); err == nil {
		t.Fatalf("expected error from ListModels when offline")
	}
	if _, err := client.Generate(context.Background(), contracts.AIRequest{
		CallerModule: contracts.ModTDAH,
		UserPrompt:   "Quebrar tarefa",
	}); err == nil {
		t.Fatalf("expected error from Generate when offline")
	}
	if _, err := client.Embed(context.Background(), contracts.ModCoding, "snippet"); err == nil {
		t.Fatalf("expected error from Embed when offline")
	}

	// Servidor lento verifica o timeout curto (<= 600ms) de IsAvailable.
	slowSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(1500 * time.Millisecond)
		w.WriteHeader(http.StatusOK)
	}))
	defer slowSrv.Close()

	slowClient := NewClient(slowSrv.URL, nil)
	start := time.Now()
	avail := slowClient.IsAvailable(context.Background())
	elapsed := time.Since(start)
	if avail {
		t.Fatalf("expected IsAvailable=false on slow server")
	}
	if elapsed > 900*time.Millisecond {
		t.Fatalf("expected IsAvailable to time out quickly (<=600ms), took %v", elapsed)
	}
}

// TestOllamaClientFailClosedAllowlistAndAvailabilityDrain valida que Generate e
// Embed operam em modo fail-closed aceitando apenas a allowlist explicita de
// modulos nao clinicos (rejeitando vazio, ModHealthPsi e desconhecidos sem
// trafego HTTP) e que IsAvailable drena ate 256 KiB do corpo (RF-PSI-06, RNF-05).
func TestOllamaClientFailClosedAllowlistAndAvailabilityDrain(t *testing.T) {
	var hits atomic.Int32
	largeBody := strings.Repeat("a", 200<<10) // 200 KiB (< 256 KiB)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/tags":
			_, _ = w.Write([]byte(`{"models":[{"name":"` + largeBody + `"}]}`))
		case "/api/generate":
			_ = json.NewEncoder(w).Encode(map[string]any{"response": "ok"})
		case "/api/embeddings":
			_ = json.NewEncoder(w).Encode(map[string]any{"embedding": []float32{1.0}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	client := NewClient(srv.URL, srv.Client())

	blockedCallers := []contracts.ModuleID{
		"",
		contracts.ModHealthPsi,
		"HEALTH_PSI",
		"health-psi",
		"unknown",
		" teaching ",
		"psi",
	}
	for _, caller := range blockedCallers {
		if out, err := client.Generate(context.Background(), contracts.AIRequest{
			CallerModule: caller,
			UserPrompt:   "prompt",
		}); !errors.Is(err, contracts.ErrClinicalPrivacyViolation) || out != "" {
			t.Fatalf("Generate(%q): expected ErrClinicalPrivacyViolation, got out=%q err=%v", caller, out, err)
		}
		if vec, err := client.Embed(context.Background(), caller, "texto"); !errors.Is(err, contracts.ErrClinicalPrivacyViolation) || vec != nil {
			t.Fatalf("Embed(%q): expected ErrClinicalPrivacyViolation, got vec=%v err=%v", caller, vec, err)
		}
	}
	if got := hits.Load(); got != 0 {
		t.Fatalf("expected 0 HTTP requests for blocked callers, got %d", got)
	}

	allowedCallers := []contracts.ModuleID{
		contracts.ModTeaching,
		contracts.ModTDAH,
		contracts.ModCoding,
		contracts.ModDashboard,
		contracts.ModCalendar,
		contracts.ModFiles,
	}
	for _, caller := range allowedCallers {
		out, err := client.Generate(context.Background(), contracts.AIRequest{
			CallerModule: caller,
			UserPrompt:   "ok",
		})
		if err != nil || out != "ok" {
			t.Fatalf("Generate(%q): expected success, got out=%q err=%v", caller, out, err)
		}
		vec, err := client.Embed(context.Background(), caller, "ok")
		if err != nil || len(vec) != 1 || vec[0] != 1.0 {
			t.Fatalf("Embed(%q): expected success, got vec=%v err=%v", caller, vec, err)
		}
	}

	if !client.IsAvailable(context.Background()) {
		t.Fatalf("expected IsAvailable=true even with 200 KiB /api/tags body")
	}
	if availabilityDrainBytes != 256<<10 {
		t.Fatalf("expected availabilityDrainBytes == 256 KiB, got %d", availabilityDrainBytes)
	}
}
