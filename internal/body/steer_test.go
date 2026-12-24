package body

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"threads/internal/brain"
	"threads/internal/limit"
	"threads/internal/memory"
	"threads/internal/organs"
	"threads/internal/steer"
)

type script func(msgs []brain.Message, tools []brain.Tool) (string, string)

func (s script) Think(_ context.Context, _ string, m []brain.Message, t []brain.Tool) (brain.Reply, error) {
	name, in := s(m, t)
	return brain.Reply{Blocks: []brain.Block{{Type: "tool_use", ID: "1", Name: name, Input: []byte(in)}}}, nil
}

func TestSteer(t *testing.T) {
	mem := &memory.Store{Root: t.TempDir()}
	os.Mkdir(mem.Path(""), 0o700)
	os.WriteFile(mem.Path("plan.json"), []byte(`[{"id":"a","goal":"g"}]`), 0o600)
	hub := &steer.Hub{Save: func(l string) error { return mem.Append("steer.md", l) }, Load: func() string { return mem.Read("steer.md") }}
	turn, heard, replanned := 0, false, false
	fake := script(func(m []brain.Message, tools []brain.Tool) (string, string) {
		if len(tools) == 1 {
			replanned = true
			return "plan", `{"tasks":[{"id":"b","goal":"new","after":[]}]}`
		}
		turn++
		if turn == 1 {
			hub.Line("use caps")
			return "done", `{"text":"ok"}`
		}
		b, _ := json.Marshal(m)
		heard = heard || strings.Contains(string(b), "use caps")
		if turn == 2 {
			hub.Line("/replan")
		}
		return "done", `{"text":"ok"}`
	})
	th := &Threads{Body: &organs.Body{Mem: mem, Hub: hub}, Hub: hub, HandoffAt: 1000, Limit: &limit.Limiter{Path: mem.Path("u")},
		Brains: func(string, bool) (brain.Brain, error) { return fake, nil }}
	if err := th.Run(context.Background(), "g"); err != nil {
		t.Fatal(err)
	}
	if !heard || !replanned || !strings.Contains(mem.Read("plan.json"), `"b"`) {
		t.Fatal(heard, replanned, turn, mem.Read("plan.json"))
	}
}
