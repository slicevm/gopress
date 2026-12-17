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

// AnthropicProvider calls the native Anthropic Messages API (/v1/messages) with full tool_use support.
type AnthropicProvider struct {
	BaseURL string
	APIKey  string
	Model   string
	Client  *http.Client
}

// NewAnthropicProvider creates a native Anthropic Messages API client.
func NewAnthropicProvider(baseURL, apiKey, model string) *AnthropicProvider {
	if baseURL == "" {
		baseURL = "https://api.anthropic.com"
	}
	if model == "" {
		model = "claude-sonnet-4-5"
	}
	return &AnthropicProvider{
		BaseURL: strings.TrimRight(baseURL, "/"),
		APIKey:  apiKey,
		Model:   model,
		Client:  &http.Client{Timeout: 60 * time.Second},
	}
}

func (p *AnthropicProvider) Complete(ctx context.Context, messages []Message, tools []ToolDef) (*CompletionResponse, error) {
	var sysParts []string
	var apiMsgs []map[string]any

	for _, m := range messages {
		switch m.Role {
		case "system":
			if strings.TrimSpace(m.Content) != "" {
				sysParts = append(sysParts, m.Content)
			}
		case "user":
			apiMsgs = append(apiMsgs, map[string]any{
				"role":    "user",
				"content": m.Content,
			})
		case "assistant":
			blocks := make([]map[string]any, 0, len(m.ToolCalls)+1)
			if strings.TrimSpace(m.Content) != "" {
				blocks = append(blocks, map[string]any{"type": "text", "text": m.Content})
			}
			for _, tc := range m.ToolCalls {
				var inp map[string]any
				_ = json.Unmarshal([]byte(tc.Function.Arguments), &inp)
				if inp == nil {
					inp = map[string]any{}
				}
				blocks = append(blocks, map[string]any{
					"type":  "tool_use",
					"id":    tc.ID,
					"name":  tc.Function.Name,
					"input": inp,
				})
			}
			if len(blocks) > 0 {
				apiMsgs = append(apiMsgs, map[string]any{"role": "assistant", "content": blocks})
			}
		case "tool":
			// Anthropic expects tool_result blocks inside a user message
			resBlock := map[string]any{
				"type":        "tool_result",
				"tool_use_id": m.ToolCallID,
				"content":     m.Content,
			}
			if len(apiMsgs) > 0 && apiMsgs[len(apiMsgs)-1]["role"] == "user" {
				if prevBlocks, ok := apiMsgs[len(apiMsgs)-1]["content"].([]map[string]any); ok {
					apiMsgs[len(apiMsgs)-1]["content"] = append(prevBlocks, resBlock)
					continue
				}
			}
			apiMsgs = append(apiMsgs, map[string]any{"role": "user", "content": []map[string]any{resBlock}})
		}
	}

	apiTools := make([]map[string]any, 0, len(tools))
	for _, t := range tools {
		schema := t.Function.Parameters
		if schema == nil {
			schema = map[string]any{"type": "object", "properties": map[string]any{}}
		}
		apiTools = append(apiTools, map[string]any{
			"name":         t.Function.Name,
			"description":  t.Function.Description,
			"input_schema": schema,
		})
	}

	payload := map[string]any{
		"model":      p.Model,
		"max_tokens": 4096,
		"messages":   apiMsgs,
	}
	if len(sysParts) > 0 {
		payload["system"] = strings.Join(sysParts, "\n\n")
	}
	if len(apiTools) > 0 {
		payload["tools"] = apiTools
	}

	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	endpoint := p.BaseURL + "/v1/messages"
	if strings.HasSuffix(p.BaseURL, "/v1") {
		endpoint = p.BaseURL + "/messages"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-api-key", p.APIKey)
	req.Header.Set("anthropic-version", "2023-06-01")

	resp, err := p.Client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("anthropic request: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("anthropic HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var parsed struct {
		Model   string `json:"model"`
		Content []struct {
			Type  string         `json:"type"`
			Text  string         `json:"text"`
			ID    string         `json:"id"`
			Name  string         `json:"name"`
			Input map[string]any `json:"input"`
		} `json:"content"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("anthropic decode: %w", err)
	}

	out := &CompletionResponse{Model: parsed.Model}
	var textParts []string
	for _, blk := range parsed.Content {
		switch blk.Type {
		case "text":
			textParts = append(textParts, blk.Text)
		case "tool_use":
			argsBytes, _ := json.Marshal(blk.Input)
			tc := ToolCall{ID: blk.ID, Type: "function"}
			tc.Function.Name = blk.Name
			tc.Function.Arguments = string(argsBytes)
			out.ToolCalls = append(out.ToolCalls, tc)
		}
	}
	out.Content = strings.Join(textParts, "\n")
	return out, nil
}

// GeminiProvider calls the native Google Gemini generateContent REST API with function calling.
type GeminiProvider struct {
	BaseURL string
	APIKey  string
	Model   string
	Client  *http.Client
}

// NewGeminiProvider creates a native Google Gemini API client.
func NewGeminiProvider(baseURL, apiKey, model string) *GeminiProvider {
	if baseURL == "" {
		baseURL = "https://generativelanguage.googleapis.com"
	}
	if model == "" {
		model = "gemini-2.5-flash"
	}
	return &GeminiProvider{
		BaseURL: strings.TrimRight(baseURL, "/"),
		APIKey:  apiKey,
		Model:   strings.TrimPrefix(model, "models/"),
		Client:  &http.Client{Timeout: 60 * time.Second},
	}
}

func (p *GeminiProvider) Complete(ctx context.Context, messages []Message, tools []ToolDef) (*CompletionResponse, error) {
	var sysParts []string
	var contents []map[string]any

	for _, m := range messages {
		switch m.Role {
		case "system":
			if strings.TrimSpace(m.Content) != "" {
				sysParts = append(sysParts, m.Content)
			}
		case "user":
			contents = append(contents, map[string]any{
				"role":  "user",
				"parts": []map[string]any{{"text": m.Content}},
			})
		case "assistant":
			parts := make([]map[string]any, 0, len(m.ToolCalls)+1)
			if strings.TrimSpace(m.Content) != "" {
				parts = append(parts, map[string]any{"text": m.Content})
			}
			for _, tc := range m.ToolCalls {
				var inp map[string]any
				_ = json.Unmarshal([]byte(tc.Function.Arguments), &inp)
				if inp == nil {
					inp = map[string]any{}
				}
				parts = append(parts, map[string]any{
					"functionCall": map[string]any{
						"name": tc.Function.Name,
						"args": inp,
					},
				})
			}
			if len(parts) > 0 {
				contents = append(contents, map[string]any{"role": "model", "parts": parts})
			}
		case "tool":
			var respObj map[string]any
			if json.Unmarshal([]byte(m.Content), &respObj) != nil || respObj == nil {
				respObj = map[string]any{"result": m.Content}
			}
			part := map[string]any{
				"functionResponse": map[string]any{
					"name":     m.Name,
					"response": respObj,
				},
			}
			contents = append(contents, map[string]any{"role": "user", "parts": []map[string]any{part}})
		}
	}

	payload := map[string]any{
		"contents": contents,
	}
	if len(sysParts) > 0 {
		payload["systemInstruction"] = map[string]any{
			"parts": []map[string]any{{"text": strings.Join(sysParts, "\n\n")}},
		}
	}
	if len(tools) > 0 {
		decls := make([]map[string]any, 0, len(tools))
		for _, t := range tools {
			decl := map[string]any{
				"name":        t.Function.Name,
				"description": t.Function.Description,
			}
			if t.Function.Parameters != nil {
				decl["parameters"] = t.Function.Parameters
			}
			decls = append(decls, decl)
		}
		payload["tools"] = []map[string]any{{"functionDeclarations": decls}}
	}

	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	endpoint := fmt.Sprintf("%s/v1beta/models/%s:generateContent?key=%s", p.BaseURL, p.Model, p.APIKey)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := p.Client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("gemini request: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("gemini HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var parsed struct {
		Candidates []struct {
			Content struct {
				Parts []struct {
					Text         string `json:"text"`
					FunctionCall *struct {
						Name string         `json:"name"`
						Args map[string]any `json:"args"`
					} `json:"functionCall"`
				} `json:"parts"`
			} `json:"content"`
		} `json:"candidates"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("gemini decode: %w", err)
	}
	if len(parsed.Candidates) == 0 {
		return nil, fmt.Errorf("gemini returned no candidates")
	}

	out := &CompletionResponse{Model: p.Model}
	var textParts []string
	for idx, part := range parsed.Candidates[0].Content.Parts {
		if part.Text != "" {
			textParts = append(textParts, part.Text)
		}
		if part.FunctionCall != nil {
			argsBytes, _ := json.Marshal(part.FunctionCall.Args)
			tc := ToolCall{ID: fmt.Sprintf("gem_tc_%d", idx+1), Type: "function"}
			tc.Function.Name = part.FunctionCall.Name
			tc.Function.Arguments = string(argsBytes)
			out.ToolCalls = append(out.ToolCalls, tc)
		}
	}
	out.Content = strings.Join(textParts, "\n")
	return out, nil
}
