package brain

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
)

// OpenAI speaks the chat completions format. Threads keeps history in Anthropic's
// block shape, so this converts on the way out and back.
type OpenAI struct{ URL, Key, Model string }

func (o OpenAI) ModelName() string { return o.Model }

type oaCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type anyBlock struct {
	Type      string          `json:"type"`
	Text      string          `json:"text,omitempty"`
	ID        string          `json:"id,omitempty"`
	Name      string          `json:"name,omitempty"`
	Input     json.RawMessage `json:"input,omitempty"`
	ToolUseID string          `json:"tool_use_id,omitempty"`
	Content   string          `json:"content,omitempty"`
}

func convert(system string, msgs []Message) ([]map[string]any, error) {
	out := []map[string]any{{"role": "system", "content": system}}
	for _, m := range msgs {
		if s, ok := m.Content.(string); ok {
			out = append(out, map[string]any{"role": m.Role, "content": s})
			continue
		}
		b, err := json.Marshal(m.Content)
		if err != nil {
			return nil, err
		}
		var blocks []anyBlock
		if err := json.Unmarshal(b, &blocks); err != nil {
			return nil, err
		}
		var text []string
		var calls []oaCall
		for _, x := range blocks {
			switch x.Type {
			case "text":
				text = append(text, x.Text)
			case "tool_use":
				c := oaCall{ID: x.ID, Type: "function"}
				c.Function.Name, c.Function.Arguments = x.Name, string(x.Input)
				calls = append(calls, c)
			case "tool_result":
				out = append(out, map[string]any{"role": "tool", "tool_call_id": x.ToolUseID, "content": x.Content})
			}
		}
		if len(calls) > 0 {
			out = append(out, map[string]any{"role": m.Role, "content": strings.Join(text, "\n"), "tool_calls": calls})
		} else if len(text) > 0 {
			out = append(out, map[string]any{"role": m.Role, "content": strings.Join(text, "\n")})
		}
	}
	return out, nil
}

func (o OpenAI) Think(ctx context.Context, system string, msgs []Message, tools []Tool) (Reply, error) {
	conv, err := convert(system, msgs)
	if err != nil {
		return Reply{}, err
	}
	var fns []map[string]any
	for _, t := range tools {
		fns = append(fns, map[string]any{"type": "function", "function": map[string]any{"name": t.Name, "description": t.Description, "parameters": t.Schema}})
	}
	req := map[string]any{"model": o.Model, "messages": conv, "tools": fns}
	// OpenAI renamed the limit, other servers still use the old name
	if strings.HasPrefix(o.URL, "https://api.openai.com/") {
		req["max_completion_tokens"] = 16000
	} else {
		req["max_tokens"] = 16000
	}
	body, err := json.Marshal(req)
	if err != nil {
		return Reply{}, err
	}
	data, _, err := post(ctx, o.URL, body, map[string]string{"authorization": "Bearer " + o.Key})
	if err != nil {
		return Reply{}, err
	}
	var r struct {
		Choices []struct {
			Message struct {
				Content string   `json:"content"`
				Calls   []oaCall `json:"tool_calls"`
			} `json:"message"`
			Finish string `json:"finish_reason"`
		} `json:"choices"`
		Usage struct {
			In      int `json:"prompt_tokens"`
			Out     int `json:"completion_tokens"`
			Details struct {
				Cached int `json:"cached_tokens"`
			} `json:"prompt_tokens_details"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(data, &r); err != nil {
		return Reply{}, err
	}
	if len(r.Choices) == 0 {
		return Reply{}, errors.New("API gave no choices")
	}
	c := r.Choices[0]
	out := Reply{Spent: r.Usage.In - r.Usage.Details.Cached + r.Usage.Out, ContextLen: r.Usage.In + r.Usage.Out}
	switch c.Finish {
	case "length":
		out.Stop = "max_tokens"
	case "content_filter":
		out.Stop = "refusal"
	}
	add := func(b anyBlock) error {
		raw, err := json.Marshal(b)
		if err != nil {
			return err
		}
		out.Raw = append(out.Raw, raw)
		out.Blocks = append(out.Blocks, Block{Type: b.Type, Text: b.Text, ID: b.ID, Name: b.Name, Input: b.Input})
		return nil
	}
	if c.Message.Content != "" {
		if err := add(anyBlock{Type: "text", Text: c.Message.Content}); err != nil {
			return out, err
		}
	}
	for _, call := range c.Message.Calls {
		in := json.RawMessage(call.Function.Arguments)
		if len(in) == 0 {
			in = json.RawMessage("{}")
		} else if !json.Valid(in) {
			// bad arguments reach the tool as a string, which it rejects
			in, _ = json.Marshal(call.Function.Arguments)
		}
		if err := add(anyBlock{Type: "tool_use", ID: call.ID, Name: call.Function.Name, Input: in}); err != nil {
			return out, err
		}
	}
	return out, nil
}
