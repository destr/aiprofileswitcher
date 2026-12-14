package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"
)

// Model is a normalized model entry from a provider catalog.
type Model struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Family      string `json:"family,omitempty"`
	Type        string `json:"type"`
	Context     int    `json:"context,omitempty"`
	Tools       bool   `json:"tools"`
	Free        bool   `json:"free"`
	Description string `json:"description,omitempty"`
}

func (m Model) DisplayName() string {
	if m.Name != "" {
		return m.Name
	}
	return m.ID
}

// Provider lists models available to a token.
type Provider interface {
	ID() string
	Prefix() string
	ListModels(ctx context.Context) ([]Model, error)
}

// OpenCode implements Provider for OpenCode Go and OpenCode Console.
type OpenCode struct {
	id         string
	catalogURL string
	prefix     string
	token      string
	httpClient *http.Client
}

func NewOpenCode(id, catalogURL, prefix, token string) *OpenCode {
	return &OpenCode{
		id:         id,
		catalogURL: catalogURL,
		prefix:     prefix,
		token:      token,
		httpClient: &http.Client{Timeout: 30 * time.Second},
	}
}

func (p *OpenCode) ID() string     { return p.id }
func (p *OpenCode) Prefix() string { return p.prefix }

func (p *OpenCode) ListModels(ctx context.Context) ([]Model, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.catalogURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+p.token)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "aiprofileswitcher/0.1")

	resp, err := p.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("request models: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, fmt.Errorf("read models response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return nil, apiError(resp.StatusCode, body)
	}

	var payload struct {
		Data []struct {
			ID           string `json:"id"`
			Name         string `json:"name"`
			Type         string `json:"type"`
			Family       string `json:"family"`
			Description  string `json:"description"`
			Capabilities struct {
				Tools struct {
					Supported bool `json:"supported"`
				} `json:"tools"`
			} `json:"capabilities"`
			Limit struct {
				Context int `json:"context"`
			} `json:"limit"`
			Cost struct {
				Text struct {
					Input struct {
						Price float64 `json:"price"`
					} `json:"input"`
					Output struct {
						Price float64 `json:"price"`
					} `json:"output"`
				} `json:"text"`
			} `json:"cost"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("parse models response: %w", err)
	}

	models := make([]Model, 0, len(payload.Data))
	for _, m := range payload.Data {
		models = append(models, Model{
			ID:          m.ID,
			Name:        m.Name,
			Family:      m.Family,
			Type:        m.Type,
			Context:     m.Limit.Context,
			Tools:       m.Capabilities.Tools.Supported,
			Free:        m.Cost.Text.Input.Price == 0 && m.Cost.Text.Output.Price == 0,
			Description: m.Description,
		})
	}
	return models, nil
}

// OpenAI lists models from an OpenAI-compatible /models endpoint. DeepSeek
// uses this shape and also reports context and Anthropic capabilities.
type OpenAI struct {
	id         string
	catalogURL string
	prefix     string
	token      string
	httpClient *http.Client
}

func NewOpenAI(id, catalogURL, prefix, token string) *OpenAI {
	return &OpenAI{
		id:         id,
		catalogURL: catalogURL,
		prefix:     prefix,
		token:      token,
		httpClient: &http.Client{Timeout: 30 * time.Second},
	}
}

func (p *OpenAI) ID() string     { return p.id }
func (p *OpenAI) Prefix() string { return p.prefix }

func (p *OpenAI) ListModels(ctx context.Context) ([]Model, error) {
	var payload struct {
		Data []struct {
			ID            string `json:"id"`
			Name          string `json:"name"`
			ContextWindow int    `json:"context_window"`
			Limit         struct {
				Context int `json:"context"`
			} `json:"limit"`
			Capabilities *struct {
				Tools *struct {
					Supported bool `json:"supported"`
				} `json:"tools"`
			} `json:"capabilities"`
			APICapabilities *struct {
				AnthropicMessages *struct{} `json:"anthropic_messages"`
			} `json:"api_capabilities"`
		} `json:"data"`
	}
	if err := getJSON(ctx, p.httpClient, p.catalogURL, p.token, &payload); err != nil {
		return nil, err
	}

	models := make([]Model, 0, len(payload.Data))
	for _, m := range payload.Data {
		contextWindow := m.ContextWindow
		if contextWindow == 0 {
			contextWindow = m.Limit.Context
		}
		tools := true
		if m.Capabilities != nil && m.Capabilities.Tools != nil {
			tools = m.Capabilities.Tools.Supported
		} else if m.APICapabilities != nil && m.APICapabilities.AnthropicMessages != nil {
			tools = true
		}
		models = append(models, Model{
			ID:      m.ID,
			Name:    m.Name,
			Type:    "chat",
			Context: contextWindow,
			Tools:   tools,
		})
	}
	return models, nil
}

// Ollama lists locally available models through the native /api/tags endpoint.
type Ollama struct {
	id         string
	catalogURL string
	prefix     string
	token      string
	httpClient *http.Client
}

func NewOllama(id, catalogURL, prefix, token string) *Ollama {
	return &Ollama{
		id:         id,
		catalogURL: catalogURL,
		prefix:     prefix,
		token:      token,
		httpClient: &http.Client{Timeout: 30 * time.Second},
	}
}

func (p *Ollama) ID() string     { return p.id }
func (p *Ollama) Prefix() string { return p.prefix }

func (p *Ollama) ListModels(ctx context.Context) ([]Model, error) {
	var payload struct {
		Models []struct {
			Name         string   `json:"name"`
			Model        string   `json:"model"`
			Capabilities []string `json:"capabilities"`
			Details      struct {
				Family        string `json:"family"`
				ParameterSize string `json:"parameter_size"`
			} `json:"details"`
		} `json:"models"`
	}
	if err := getJSON(ctx, p.httpClient, p.catalogURL, p.token, &payload); err != nil {
		return nil, err
	}

	models := make([]Model, 0, len(payload.Models))
	for _, m := range payload.Models {
		id := m.Model
		if id == "" {
			id = m.Name
		}
		if id == "" {
			continue
		}
		lower := strings.ToLower(id)
		tools := !strings.Contains(lower, "embed") && !strings.Contains(lower, "bert")
		// Newer Ollama servers and the cloud catalog report capabilities.
		if len(m.Capabilities) > 0 {
			tools = false
			for _, capability := range m.Capabilities {
				if capability == "tools" {
					tools = true
					break
				}
			}
		}
		models = append(models, Model{
			ID:          id,
			Name:        id,
			Family:      m.Details.Family,
			Type:        "chat",
			Tools:       tools,
			Description: m.Details.ParameterSize,
		})
	}
	return models, nil
}

func getJSON(ctx context.Context, client *http.Client, url, token string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "aiprofileswitcher/0.1")

	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("request models: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return fmt.Errorf("read models response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return apiError(resp.StatusCode, body)
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("parse models response: %w", err)
	}
	return nil
}

func apiError(status int, body []byte) error {
	var payload struct {
		Error struct {
			Type    string `json:"type"`
			Message string `json:"message"`
		} `json:"error"`
	}
	_ = json.Unmarshal(body, &payload)

	msg := payload.Error.Message
	if msg == "" {
		msg = strings.TrimSpace(string(body))
		if len(msg) > 300 {
			msg = msg[:300] + "…"
		}
	}

	switch status {
	case http.StatusUnauthorized:
		return fmt.Errorf("API вернул 401: проверьте токен (%s)", msg)
	case http.StatusForbidden:
		return fmt.Errorf("API вернул 403: возможно, нет доступа к провайдеру (%s)", msg)
	default:
		return fmt.Errorf("API вернул %d: %s", status, msg)
	}
}

// ChatModels filters to chat models and, when requireTools is true, to models
// that support tool calling. The result is sorted by display name.
func ChatModels(models []Model, requireTools bool) []Model {
	out := make([]Model, 0, len(models))
	for _, m := range models {
		if m.Type != "chat" {
			continue
		}
		if requireTools && !m.Tools {
			continue
		}
		out = append(out, m)
	}
	sort.SliceStable(out, func(i, j int) bool {
		return strings.ToLower(out[i].DisplayName()) < strings.ToLower(out[j].DisplayName())
	})
	return out
}

// FullID adds the provider prefix to a bare model id.
func FullID(prefix, id string) string {
	if strings.HasPrefix(id, prefix) {
		return id
	}
	return prefix + id
}

// BareID removes the provider prefix from a model id.
func BareID(prefix, id string) string {
	return strings.TrimPrefix(id, prefix)
}

// FindModel returns the model with the given bare or prefixed id.
func FindModel(models []Model, prefix, id string) (Model, bool) {
	bare := BareID(prefix, id)
	for _, m := range models {
		if m.ID == bare {
			return m, true
		}
	}
	return Model{}, false
}

// ErrNoToken is returned by helpers that need a token.
var ErrNoToken = errors.New("token is not configured")
