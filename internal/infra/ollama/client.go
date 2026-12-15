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

// Constantes de configuracao do cliente Ollama. Todos os limites existem para
// manter a TUI responsiva (RNF-03, RNF-05) e protegida contra respostas abusivas.
const (
	// DefaultBaseURL e o endereco padrao do daemon Ollama local; nenhum host remoto e usado por padrao.
	// DefaultModel e o modelo de geracao usado quando AIRequest.Model vem vazio.
	// DefaultEmbedModel e o modelo fixo usado para embeddings.
	// availabilityTimeout e o prazo curto de IsAvailable, para nao travar a interface.
	// defaultHTTPTimeout e o timeout do http.Client criado quando nenhum e injetado.
	// maxResponseBodyBytes limita (8 MiB) o corpo lido de qualquer resposta.
	DefaultBaseURL      = "http://localhost:11434"
	DefaultModel        = "llama3"
	DefaultEmbedModel   = "nomic-embed-text"
	availabilityTimeout = 500 * time.Millisecond
	// availabilityDrainBytes limita (256 KiB) a drenagem do corpo em IsAvailable para reaproveitar conexoes HTTP (RNF-05).
	availabilityDrainBytes = 256 << 10 // 256 KiB
	defaultHTTPTimeout     = 30 * time.Second
	maxResponseBodyBytes   = 8 << 20 // 8 MiB safety cap
)

// Garantia em tempo de compilacao de que Client satisfaz contracts.AIService.
var _ contracts.AIService = (*Client)(nil)

// Client e o cliente HTTP de uma instancia local do Ollama e implementa
// contracts.AIService. Nao guarda estado mutavel apos NewClient (os campos sao
// somente leitura), logo e seguro para uso concorrente por varias goroutines,
// desde que o http.Client injetado tambem o seja (o padrao da biblioteca e).
// Assegura a barreira de privacidade clinica (RF-PSI-01 a RF-PSI-06).
type Client struct {
	baseURL    string
	httpClient *http.Client
	embedModel string
}

// NewClient cria um Client para o Ollama local. Um baseURL vazio assume
// http://localhost:11434; barras finais sao removidas. Um httpClient nil
// resulta em http.Client com timeout padrao de 30s (RNF-05).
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

// tagsResponse e o formato JSON da resposta de GET /api/tags.
type tagsResponse struct {
	Models []struct {
		Name  string `json:"name"`
		Model string `json:"model"`
	} `json:"models"`
}

// generateRequest e o corpo enviado a POST /api/generate (Stream sempre false).
type generateRequest struct {
	Model  string `json:"model"`
	Prompt string `json:"prompt"`
	System string `json:"system,omitempty"`
	Stream bool   `json:"stream"`
}

// generateResponse e o corpo retornado por /api/generate; Error preenchido indica falha logica.
type generateResponse struct {
	Response string `json:"response"`
	Error    string `json:"error,omitempty"`
}

// embedRequest e o corpo enviado a POST /api/embeddings.
type embedRequest struct {
	Model  string `json:"model"`
	Prompt string `json:"prompt"`
}

// embedResponse e o corpo retornado por /api/embeddings; Error indica falha logica.
type embedResponse struct {
	Embedding []float32 `json:"embedding"`
	Error     string    `json:"error,omitempty"`
}

// isAllowedAICaller verifica em modo fail-closed se caller pertence a allowlist
// explicita de modulos nao clinicos autorizados (ModTeaching, ModTDAH,
// ModCoding, ModDashboard, ModCalendar, ModFiles), bloqueando vazio,
// ModHealthPsi e desconhecidos (RF-PSI-06).
func isAllowedAICaller(caller contracts.ModuleID) bool {
	switch caller {
	case contracts.ModTeaching,
		contracts.ModTDAH,
		contracts.ModCoding,
		contracts.ModDashboard,
		contracts.ModCalendar,
		contracts.ModFiles:
		return true
	default:
		return false
	}
}

// IsAvailable verifica se o servidor Ollama local responde a /api/tags dentro
// de um timeout curto (500ms), drenando ate 256 KiB do corpo para permitir reuso
// de conexao HTTP. Nunca retorna erro: qualquer falha significa indisponivel,
// permitindo degradacao graciosa da IA (RNF-03, RNF-05). Um ctx nil e tratado
// como context.Background().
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
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, availabilityDrainBytes))

	return resp.StatusCode >= http.StatusOK && resp.StatusCode < http.StatusMultipleChoices
}

// ListModels consulta GET /api/tags e devolve os nomes dos modelos instalados
// (usa Name e, se vazio, Model; entradas vazias sao descartadas). Respeita o
// cancelamento de ctx e limita o corpo lido a 8 MiB.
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

// Generate invoca POST /api/generate com stream=false e retorna o texto gerado.
// Barreira clinica fail-closed: exige caller na allowlist nao clinica via
// isAllowedAICaller e rejeita vazio, ModHealthPsi ou desconhecidos com
// contracts.ErrClinicalPrivacyViolation ANTES de qualquer requisicao de rede
// (RF-PSI-01 a RF-PSI-06). Modelo vazio usa DefaultModel. Respeita ctx
// (cancelamento/prazo, RNF-05) e e seguro para chamadas concorrentes.
func (c *Client) Generate(ctx context.Context, req contracts.AIRequest) (string, error) {
	if !isAllowedAICaller(req.CallerModule) {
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

// Embed invoca POST /api/embeddings e retorna o vetor de embedding do texto.
// Barreira clinica fail-closed: exige caller na allowlist nao clinica via
// isAllowedAICaller e rejeita vazio, ModHealthPsi ou desconhecidos com
// contracts.ErrClinicalPrivacyViolation ANTES de qualquer requisicao de rede
// (RF-PSI-01 a RF-PSI-06). Usa sempre o modelo de embedding do cliente e e
// seguro para chamadas concorrentes.
func (c *Client) Embed(ctx context.Context, caller contracts.ModuleID, text string) ([]float32, error) {
	if !isAllowedAICaller(caller) {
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
