package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Message represents a chat message in OpenAI chat/completions format.
type Message struct {
	Role       string     `json:"role"` // "system", "user", "assistant", "tool"
	Content    string     `json:"content"`
	ToolCalls  []ToolCall `json:"tool_calls,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
	Name       string     `json:"name,omitempty"`
}

// ToolCall represents an LLM function tool invocation.
type ToolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

// ToolDef describes an OpenAI-compatible JSON Schema tool definition.
type ToolDef struct {
	Type     string          `json:"type"` // "function"
	Function ToolFunctionDef `json:"function"`
}

// ToolFunctionDef describes a tool's name, description, and JSON Schema parameters.
type ToolFunctionDef struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters"`
}

// CompletionResponse is returned by any LLM Provider.
type CompletionResponse struct {
	Content   string
	ToolCalls []ToolCall
	Model     string
}

// Provider is the provider-agnostic LLM interface (OpenAI, OpenRouter, Ollama, future Gemini/Anthropic).
type Provider interface {
	Complete(ctx context.Context, messages []Message, tools []ToolDef) (*CompletionResponse, error)
}

// OpenAICompatProvider calls OpenAI, OpenRouter, Groq, or any OpenAI-compatible /chat/completions API.
type OpenAICompatProvider struct {
	BaseURL string
	APIKey  string
	Model   string
	Client  *http.Client
}

// NewOpenAICompatProvider creates an OpenAI / OpenRouter compatible client.
func NewOpenAICompatProvider(baseURL, apiKey, model string) *OpenAICompatProvider {
	if baseURL == "" {
		baseURL = "https://openrouter.ai/api/v1"
	}
	if model == "" {
		model = "openai/gpt-4o-mini"
	}
	return &OpenAICompatProvider{
		BaseURL: strings.TrimRight(baseURL, "/"),
		APIKey:  apiKey,
		Model:   model,
		Client:  &http.Client{Timeout: 45 * time.Second},
	}
}

func (p *OpenAICompatProvider) Complete(ctx context.Context, messages []Message, tools []ToolDef) (*CompletionResponse, error) {
	payload := map[string]any{
		"model":    p.Model,
		"messages": messages,
	}
	if len(tools) > 0 {
		payload["tools"] = tools
		payload["tool_choice"] = "auto"
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.BaseURL+"/chat/completions", bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if p.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+p.APIKey)
	}
	// OpenRouter attribution headers (ignored gracefully by standard OpenAI)
	req.Header.Set("HTTP-Referer", "https://gopress.local")
	req.Header.Set("X-Title", "GoPress AI Copilot")

	resp, err := p.Client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("agent provider request: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("agent provider HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var parsed struct {
		Model   string `json:"model"`
		Choices []struct {
			Message struct {
				Content   string     `json:"content"`
				ToolCalls []ToolCall `json:"tool_calls"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("agent provider decode: %w", err)
	}
	if len(parsed.Choices) == 0 {
		return nil, fmt.Errorf("agent provider returned no choices")
	}
	ch := parsed.Choices[0].Message
	return &CompletionResponse{
		Content:   ch.Content,
		ToolCalls: ch.ToolCalls,
		Model:     parsed.Model,
	}, nil
}
