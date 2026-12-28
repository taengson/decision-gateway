package relay

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"decision-gateway/internal/config"
)

type apiProtocol int

const (
	apiProtocolUnknown apiProtocol = iota
	apiProtocolOpenAI
	apiProtocolAnthropicMessages
	apiProtocolAnthropicCountTokens
)

// classifyAPIProtocol identifies an API from its method and path relative to
// the selected public service mapping. Query parameters do not affect routing.
func classifyAPIProtocol(method, requestPath, publicPrefix string) apiProtocol {
	if method != http.MethodPost {
		return apiProtocolUnknown
	}
	suffix := strings.TrimPrefix(requestPath, publicPrefix)
	switch suffix {
	case "/v1/messages/count_tokens", "/messages/count_tokens":
		return apiProtocolAnthropicCountTokens
	case "/v1/messages", "/messages":
		return apiProtocolAnthropicMessages
	case "/v1/chat/completions", "/chat/completions",
		"/v1/completions", "/completions", "/v1/responses", "/responses", "/v1/embeddings", "/embeddings":
		return apiProtocolOpenAI
	default:
		return apiProtocolUnknown
	}
}

type anthropicMessage struct {
	Role    string          `json:"role"`
	Content json.RawMessage `json:"content"`
}

type anthropicBlock struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Input     json.RawMessage `json:"input"`
	ToolUseID string          `json:"tool_use_id"`
	Content   json.RawMessage `json:"content"`
	Source    struct {
		Type      string `json:"type"`
		MediaType string `json:"media_type"`
		Data      string `json:"data"`
		URL       string `json:"url"`
	} `json:"source"`
}

type openAIMessage struct {
	Role       string           `json:"role"`
	Content    any              `json:"content,omitempty"`
	ToolCallID string           `json:"tool_call_id,omitempty"`
	ToolCalls  []openAIToolCall `json:"tool_calls,omitempty"`
}

type openAIToolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

func anthropicToOpenAIRequest(data []byte, aliases []config.ModelAlias) ([]byte, string, string, bool, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return nil, "", "", false, errors.New("invalid Anthropic Messages request")
	}
	allowed := map[string]bool{"model": true, "messages": true, "system": true, "max_tokens": true, "temperature": true, "top_p": true, "stop_sequences": true, "stream": true, "tools": true, "tool_choice": true, "metadata": true}
	for name := range fields {
		if !allowed[name] {
			return nil, "", "", false, fmt.Errorf("unsupported Anthropic parameter %q", name)
		}
	}
	var in struct {
		Model        string             `json:"model"`
		Messages     []anthropicMessage `json:"messages"`
		System       json.RawMessage    `json:"system"`
		MaxTokens    int                `json:"max_tokens"`
		Temperature  *float64           `json:"temperature"`
		TopP         *float64           `json:"top_p"`
		StopSequence []string           `json:"stop_sequences"`
		Stream       bool               `json:"stream"`
		Tools        []struct {
			Name        string          `json:"name"`
			Description string          `json:"description"`
			InputSchema json.RawMessage `json:"input_schema"`
		} `json:"tools"`
		ToolChoice json.RawMessage `json:"tool_choice"`
		Metadata   struct {
			UserID string `json:"user_id"`
		} `json:"metadata"`
	}
	if err := json.Unmarshal(data, &in); err != nil || in.Model == "" || in.MaxTokens < 1 || len(in.Messages) == 0 {
		return nil, "", "", false, errors.New("invalid Anthropic Messages request")
	}
	requestedModel := in.Model
	if len(aliases) > 0 {
		found := false
		for _, alias := range aliases {
			if alias.Alias == requestedModel {
				in.Model, found = alias.Model, true
				break
			}
		}
		if !found {
			return nil, "", "", false, errors.New("unknown model alias")
		}
	}
	messages := make([]openAIMessage, 0, len(in.Messages)+1)
	if len(in.System) > 0 && string(in.System) != "null" {
		content, err := anthroContent(in.System)
		if err != nil {
			return nil, "", "", false, err
		}
		messages = append(messages, openAIMessage{Role: "system", Content: content})
	}
	for _, item := range in.Messages {
		converted, err := convertAnthropicMessage(item)
		if err != nil {
			return nil, "", "", false, err
		}
		messages = append(messages, converted...)
	}
	out := map[string]any{"model": in.Model, "messages": messages, "max_tokens": in.MaxTokens, "stream": in.Stream}
	if in.Temperature != nil {
		out["temperature"] = *in.Temperature
	}
	if in.TopP != nil {
		out["top_p"] = *in.TopP
	}
	if in.Metadata.UserID != "" {
		out["user"] = in.Metadata.UserID
	}
	if len(in.StopSequence) > 0 {
		out["stop"] = in.StopSequence
	}
	if len(in.Tools) > 0 {
		tools := make([]any, 0, len(in.Tools))
		for _, tool := range in.Tools {
			if tool.Name == "" || !json.Valid(tool.InputSchema) {
				return nil, "", "", false, errors.New("invalid Anthropic tool definition")
			}
			var schema any
			if err := json.Unmarshal(tool.InputSchema, &schema); err != nil {
				return nil, "", "", false, err
			}
			tools = append(tools, map[string]any{"type": "function", "function": map[string]any{"name": tool.Name, "description": tool.Description, "parameters": schema}})
		}
		out["tools"] = tools
	}
	if len(in.ToolChoice) > 0 {
		var choice struct {
			Type string `json:"type"`
			Name string `json:"name"`
		}
		if err := json.Unmarshal(in.ToolChoice, &choice); err != nil {
			return nil, "", "", false, errors.New("invalid Anthropic tool choice")
		}
		switch choice.Type {
		case "auto":
			out["tool_choice"] = "auto"
		case "any":
			out["tool_choice"] = "required"
		case "tool":
			out["tool_choice"] = map[string]any{"type": "function", "function": map[string]any{"name": choice.Name}}
		case "":
		default:
			return nil, "", "", false, errors.New("unsupported Anthropic tool choice")
		}
	}
	result, err := json.Marshal(out)
	return result, requestedModel, in.Model, in.Stream, err
}

func convertAnthropicMessage(item anthropicMessage) ([]openAIMessage, error) {
	var raw string
	if json.Unmarshal(item.Content, &raw) == nil {
		return []openAIMessage{{Role: item.Role, Content: raw}}, nil
	}
	var blocks []anthropicBlock
	if err := json.Unmarshal(item.Content, &blocks); err != nil {
		return nil, errors.New("invalid Anthropic message content")
	}
	var content []any
	var calls []openAIToolCall
	var results []openAIMessage
	for _, block := range blocks {
		switch block.Type {
		case "text":
			content = append(content, map[string]any{"type": "text", "text": block.Text})
		case "image":
			url := block.Source.URL
			if block.Source.Type == "base64" {
				url = "data:" + block.Source.MediaType + ";base64," + block.Source.Data
			}
			if url == "" {
				return nil, errors.New("invalid Anthropic image source")
			}
			content = append(content, map[string]any{"type": "image_url", "image_url": map[string]any{"url": url}})
		case "tool_use":
			if item.Role != "assistant" || block.ID == "" || block.Name == "" {
				return nil, errors.New("invalid Anthropic tool use")
			}
			args := block.Input
			if len(args) == 0 {
				args = []byte(`{}`)
			}
			var compact bytes.Buffer
			if json.Compact(&compact, args) != nil {
				return nil, errors.New("invalid Anthropic tool input")
			}
			call := openAIToolCall{ID: block.ID, Type: "function"}
			call.Function.Name, call.Function.Arguments = block.Name, compact.String()
			calls = append(calls, call)
		case "tool_result":
			if item.Role != "user" || block.ToolUseID == "" {
				return nil, errors.New("invalid Anthropic tool result")
			}
			result, err := anthroContent(block.Content)
			if err != nil {
				return nil, err
			}
			results = append(results, openAIMessage{Role: "tool", ToolCallID: block.ToolUseID, Content: result})
		default:
			return nil, fmt.Errorf("unsupported Anthropic content block %q", block.Type)
		}
	}
	var converted []openAIMessage
	if len(content) > 0 || len(calls) > 0 {
		var body any
		if len(content) == 1 && content[0].(map[string]any)["type"] == "text" {
			body = content[0].(map[string]any)["text"]
		} else if len(content) > 0 {
			body = content
		}
		converted = append(converted, openAIMessage{Role: item.Role, Content: body, ToolCalls: calls})
	}
	converted = append(converted, results...)
	return converted, nil
}

func anthroContent(raw json.RawMessage) (any, error) {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text, nil
	}
	var blocks []anthropicBlock
	if err := json.Unmarshal(raw, &blocks); err != nil {
		return nil, errors.New("invalid Anthropic content")
	}
	var out []any
	for _, block := range blocks {
		if block.Type == "text" {
			out = append(out, map[string]any{"type": "text", "text": block.Text})
			continue
		}
		if block.Type == "image" {
			url := block.Source.URL
			if block.Source.Type == "base64" {
				url = "data:" + block.Source.MediaType + ";base64," + block.Source.Data
			}
			if url == "" {
				return nil, errors.New("invalid Anthropic image source")
			}
			out = append(out, map[string]any{"type": "image_url", "image_url": map[string]any{"url": url}})
			continue
		}
		return nil, fmt.Errorf("unsupported Anthropic content block %q", block.Type)
	}
	return out, nil
}

func openAIToAnthropicResponse(data []byte) ([]byte, error) {
	var in struct {
		ID      string `json:"id"`
		Model   string `json:"model"`
		Choices []struct {
			FinishReason string `json:"finish_reason"`
			Message      struct {
				Content   json.RawMessage  `json:"content"`
				ToolCalls []openAIToolCall `json:"tool_calls"`
			} `json:"message"`
		} `json:"choices"`
		Usage struct {
			Prompt     int `json:"prompt_tokens"`
			Completion int `json:"completion_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(data, &in); err != nil || len(in.Choices) == 0 {
		return nil, errors.New("invalid OpenAI chat completion response")
	}
	choice := in.Choices[0]
	content := make([]any, 0, 1+len(choice.Message.ToolCalls))
	var text string
	if len(choice.Message.Content) > 0 && string(choice.Message.Content) != "null" {
		_ = json.Unmarshal(choice.Message.Content, &text)
	}
	if text != "" {
		content = append(content, map[string]any{"type": "text", "text": text})
	}
	for _, call := range choice.Message.ToolCalls {
		var input any
		if json.Unmarshal([]byte(call.Function.Arguments), &input) != nil {
			input = map[string]any{}
		}
		content = append(content, map[string]any{"type": "tool_use", "id": call.ID, "name": call.Function.Name, "input": input})
	}
	stop := "end_turn"
	if choice.FinishReason == "length" {
		stop = "max_tokens"
	} else if choice.FinishReason == "tool_calls" || len(choice.Message.ToolCalls) > 0 {
		stop = "tool_use"
	}
	out := map[string]any{"id": in.ID, "type": "message", "role": "assistant", "model": in.Model, "content": content, "stop_reason": stop, "stop_sequence": nil, "usage": map[string]int{"input_tokens": in.Usage.Prompt, "output_tokens": in.Usage.Completion}}
	return json.Marshal(out)
}

func replaceResponseBody(resp *http.Response, data []byte, contentType string) {
	resp.Body.Close()
	resp.Body = io.NopCloser(bytes.NewReader(data))
	resp.ContentLength = int64(len(data))
	resp.Header.Set("Content-Length", fmt.Sprint(len(data)))
	resp.Header.Set("Content-Type", contentType)
}

func writeAnthropicError(w http.ResponseWriter, status int, kind, message string) {
	if kind == "" {
		kind = "api_error"
	}
	if message == "" {
		message = http.StatusText(status)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"type": "error", "error": map[string]string{"type": kind, "message": message}})
}

// anthropicSSEBody translates OpenAI chat-completion SSE frames as they arrive.
func anthropicSSEBody(source io.ReadCloser, model string) io.ReadCloser {
	reader, writer := io.Pipe()
	go func() {
		defer source.Close()
		defer writer.Close()
		s := bufio.NewScanner(source)
		s.Buffer(make([]byte, 4096), 1<<20)
		started, textStarted := false, false
		textIndex := 0
		toolCalls := map[int]openAIToolCall{}
		finish := "end_turn"
		inputTokens, outputTokens := 0, 0
		emit := func(event string, value any) error {
			b, err := json.Marshal(value)
			if err != nil {
				return err
			}
			_, err = fmt.Fprintf(writer, "event: %s\ndata: %s\n\n", event, b)
			return err
		}
		start := func(id string) error {
			if started {
				return nil
			}
			started = true
			if id == "" {
				id = "msg_gateway"
			}
			return emit("message_start", map[string]any{"type": "message_start", "message": map[string]any{"id": id, "type": "message", "role": "assistant", "model": model, "content": []any{}, "stop_reason": nil, "stop_sequence": nil, "usage": map[string]int{"input_tokens": 0, "output_tokens": 0}}})
		}
		for s.Scan() {
			line := s.Text()
			if !strings.HasPrefix(line, "data:") {
				continue
			}
			data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
			if data == "[DONE]" {
				break
			}
			var chunk struct {
				ID      string `json:"id"`
				Model   string `json:"model"`
				Choices []struct {
					FinishReason *string `json:"finish_reason"`
					Delta        struct {
						Content   string `json:"content"`
						ToolCalls []struct {
							Index    int    `json:"index"`
							ID       string `json:"id"`
							Function struct {
								Name      string `json:"name"`
								Arguments string `json:"arguments"`
							} `json:"function"`
						} `json:"tool_calls"`
					} `json:"delta"`
				} `json:"choices"`
				Usage struct {
					Prompt     int `json:"prompt_tokens"`
					Completion int `json:"completion_tokens"`
				} `json:"usage"`
			}
			if json.Unmarshal([]byte(data), &chunk) != nil {
				continue
			}
			if err := start(chunk.ID); err != nil {
				return
			}
			if chunk.Usage.Prompt > 0 {
				inputTokens = chunk.Usage.Prompt
			}
			if chunk.Usage.Completion > 0 {
				outputTokens = chunk.Usage.Completion
			}
			if len(chunk.Choices) == 0 {
				continue
			}
			choice := chunk.Choices[0]
			if choice.Delta.Content != "" {
				if !textStarted {
					if err := emit("content_block_start", map[string]any{"type": "content_block_start", "index": textIndex, "content_block": map[string]any{"type": "text", "text": ""}}); err != nil {
						return
					}
					textStarted = true
				}
				if err := emit("content_block_delta", map[string]any{"type": "content_block_delta", "index": textIndex, "delta": map[string]any{"type": "text_delta", "text": choice.Delta.Content}}); err != nil {
					return
				}
			}
			for _, part := range choice.Delta.ToolCalls {
				call := toolCalls[part.Index]
				if part.ID != "" {
					call.ID = part.ID
				}
				call.Type = "function"
				call.Function.Name += part.Function.Name
				call.Function.Arguments += part.Function.Arguments
				toolCalls[part.Index] = call
			}
			if choice.FinishReason != nil {
				switch *choice.FinishReason {
				case "length":
					finish = "max_tokens"
				case "tool_calls", "function_call":
					finish = "tool_use"
				}
			}
		}
		if !started {
			_ = start("")
		}
		if textStarted {
			if emit("content_block_stop", map[string]any{"type": "content_block_stop", "index": textIndex}) != nil {
				return
			}
			textIndex++
		}
		indices := make([]int, 0, len(toolCalls))
		for index := range toolCalls {
			indices = append(indices, index)
		}
		for i := 0; i < len(indices); i++ {
			for j := i + 1; j < len(indices); j++ {
				if indices[j] < indices[i] {
					indices[i], indices[j] = indices[j], indices[i]
				}
			}
		}
		for _, index := range indices {
			call := toolCalls[index]
			if emit("content_block_start", map[string]any{"type": "content_block_start", "index": textIndex, "content_block": map[string]any{"type": "tool_use", "id": call.ID, "name": call.Function.Name, "input": map[string]any{}}}) != nil {
				return
			}
			if call.Function.Arguments != "" {
				if emit("content_block_delta", map[string]any{"type": "content_block_delta", "index": textIndex, "delta": map[string]any{"type": "input_json_delta", "partial_json": call.Function.Arguments}}) != nil {
					return
				}
			}
			if emit("content_block_stop", map[string]any{"type": "content_block_stop", "index": textIndex}) != nil {
				return
			}
			textIndex++
		}
		if s.Err() != nil {
			return
		}
		_ = emit("message_delta", map[string]any{"type": "message_delta", "delta": map[string]any{"stop_reason": finish, "stop_sequence": nil}, "usage": map[string]int{"output_tokens": outputTokens, "input_tokens": inputTokens}})
		_ = emit("message_stop", map[string]any{"type": "message_stop"})
	}()
	return reader
}
