// Package brain is pluggable: implement Brain to use another model.
package brain

import (
	"context"
	"encoding/json"
)

type Tool struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Schema      json.RawMessage `json:"input_schema"`
}

type Message struct {
	Role    string `json:"role"`
	Content any    `json:"content"`
}

type Block struct {
	Type, Text, ID, Name string
	Input                json.RawMessage
}

type Reply struct {
	Raw        []json.RawMessage // sent back unchanged on the next turn
	Blocks     []Block
	Stop       string
	Spent      int // tokens to charge
	ContextLen int // size of the conversation
}

type Brain interface {
	Think(ctx context.Context, system string, msgs []Message, tools []Tool) (Reply, error)
}
