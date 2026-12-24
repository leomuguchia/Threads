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
	Raw        []json.RawMessage // echo back as is
	Blocks     []Block
	Stop       string
	Spent      int
	ContextLen int
}

type Brain interface {
	Think(ctx context.Context, system string, msgs []Message, tools []Tool) (Reply, error)
}

// Named is for brains that can say which model they are, for the scoreboard.
type Named interface{ ModelName() string }
