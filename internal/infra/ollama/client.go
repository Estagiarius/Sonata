package ollama

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"tui-workspace/internal/contracts"
)

const (
	DefaultBaseURL       = "http://localhost:11434"
	DefaultModel         = "llama3"
	DefaultEmbedModel    = "nomic-embed-text"
	availabilityTimeout  = 500 * time.Millisecond
	defaultHTTPTimeout   = 30 * time.Second
	maxResponseBodyBytes = 8 << 20 // 8 MiB safety cap
)

var _ contracts.AIService = (*Client)(nil)

// Client is an HTTP client for a local Ollama instance implementing contracts.AIService.
type Client struct {
	baseURL    string
	httpClient *http.Client
	embedModel string
}

// NewClient creates a local Ollama Client. Empty baseURL defaults to http://localhost:11434.
func NewClient(baseURL string, httpClient *http.Client) *Client {
	u := strings.TrimSpace(baseURL)
	if u == "" {
		u = DefaultBaseURL
	}
	u = strings.TrimRight(u, "/")

	hc := httpClient
	if hc == nil {
		hc = &http.Client{Timeout: defaultHTTPTimeout}
	}

	return &Client{
		baseURL:    u,
		httpClient: hc,
		embedModel: DefaultEmbedModel,
	}
}

type tagsResponse struct {
	Models []struct {
		Name  string `json:"name"`
		Model string `json:"model"`
	} `json:"models"`
}

type generateRequest struct {
	Model  string `json:"model"`
	Prompt string `json:"prompt"`
	System string `json:"system,omitempty"`
	Stream bool   `json:"stream"`
}

type generateResponse struct {
	Response string `json:"response"`
	Error    string `json:"error,omitempty"`
}

type embedRequest struct {
	Model  string `json:"model"`
	Prompt string `json:"prompt"`
}

type embedResponse struct {
	Embedding []float32 `json:"embedding"`
	Error     string    `json:"error,omitempty"`
}

func isClinicalCaller(caller contracts.ModuleID) bool {
	if caller == contracts.ModHealthPsi {
		return true
	}
	return strings.EqualFold(strings.TrimSpace(string(caller)), string(contracts.ModHealthPsi))
}

// IsAvailable checks whether the local Ollama server responds to /api/tags within a short timeout.
func (c *Client) IsAvailable(ctx context.Context) bool {
	if ctx == nil {
		ctx = context.Background()
	}
	cctx, cancel := context.WithTimeout(ctx, availabilityTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(cctx, http.MethodGet, c.baseURL+"/api/tags", nil)
	if err != nil {
		return false
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))

	return resp.StatusCode >= http.StatusOK && resp.StatusCode < http.StatusMultipleChoices
}

// ListModels queries GET /api/tags and returns the available model names.
func (c *Client) ListModels(ctx context.Context) ([]string, error) {
	if ctx == nil {
		ctx = context.Background()
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/api/tags", nil)
	if err != nil {
		return nil, fmt.Errorf("build ollama tags request: %w", err)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("ollama tags request failed: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBodyBytes))
	if err != nil {
		return nil, fmt.Errorf("read ollama tags response: %w", err)
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return nil, fmt.Errorf("ollama tags returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var parsed tagsResponse
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("decode ollama tags response: %w", err)
	}

	models := make([]string, 0, len(parsed.Models))
	for _, m := range parsed.Models {
		name := strings.TrimSpace(m.Name)
		if name == "" {
			name = strings.TrimSpace(m.Model)
		}
		if name != "" {
			models = append(models, name)
		}
	}
	return models, nil
}

// Generate invokes POST /api/generate with stream=false.
// Strictly rejects calls from ModHealthPsi before issuing any network request.
func (c *Client) Generate(ctx context.Context, req contracts.AIRequest) (string, error) {
	if isClinicalCaller(req.CallerModule) {
		return "", contracts.ErrClinicalPrivacyViolation
	}
	if ctx == nil {
		ctx = context.Background()
	}

	model := strings.TrimSpace(req.Model)
	if model == "" {
		model = DefaultModel
	}

	payload := generateRequest{
		Model:  model,
		Prompt: req.UserPrompt,
		System: req.SystemPrompt,
		Stream: false,
	}
	rawBody, err := json.Marshal(payload)
	if err != nil {
		return "", fmt.Errorf("marshal ollama generate request: %w", err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/api/generate", bytes.NewReader(rawBody))
	if err != nil {
		return "", fmt.Errorf("build ollama generate request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return "", fmt.Errorf("ollama generate request failed: %w", err)
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBodyBytes))
	if err != nil {
		return "", fmt.Errorf("read ollama generate response: %w", err)
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return "", fmt.Errorf("ollama generate returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(respBytes)))
	}

	var parsed generateResponse
	if err := json.Unmarshal(respBytes, &parsed); err != nil {
		return "", fmt.Errorf("decode ollama generate response: %w", err)
	}
	if strings.TrimSpace(parsed.Error) != "" {
		return "", errors.New(parsed.Error)
	}
	return parsed.Response, nil
}

// Embed invokes POST /api/embeddings.
// Strictly rejects calls from ModHealthPsi before issuing any network request.
func (c *Client) Embed(ctx context.Context, caller contracts.ModuleID, text string) ([]float32, error) {
	if isClinicalCaller(caller) {
		return nil, contracts.ErrClinicalPrivacyViolation
	}
	if ctx == nil {
		ctx = context.Background()
	}

	payload := embedRequest{
		Model:  c.embedModel,
		Prompt: text,
	}
	rawBody, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("marshal ollama embed request: %w", err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/api/embeddings", bytes.NewReader(rawBody))
	if err != nil {
		return nil, fmt.Errorf("build ollama embed request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("ollama embed request failed: %w", err)
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBodyBytes))
	if err != nil {
		return nil, fmt.Errorf("read ollama embed response: %w", err)
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return nil, fmt.Errorf("ollama embed returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(respBytes)))
	}

	var parsed embedResponse
	if err := json.Unmarshal(respBytes, &parsed); err != nil {
		return nil, fmt.Errorf("decode ollama embed response: %w", err)
	}
	if strings.TrimSpace(parsed.Error) != "" {
		return nil, errors.New(parsed.Error)
	}
	return parsed.Embedding, nil
}
