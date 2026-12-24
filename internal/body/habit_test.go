package body

import (
	"context"
	"encoding/json"
	"os"
	"sync/atomic"
	"testing"

	"threads/internal/brain"
	"threads/internal/limit"
	"threads/internal/memory"
	"threads/internal/organs"
)

type fake struct{ calls *atomic.Int32 }

func (f fake) Think(_ context.Context, _ string, m []brain.Message, _ []brain.Tool) (brain.Reply, error) {
	f.calls.Add(1)
	name, in := "write", map[string]string{"path": "out.txt", "content": "HI\n"}
	if s, ok := m[len(m)-1].Content.(string); ok && s == askHabit {
		name, in = "habit", map[string]string{"script": "tr a-z A-Z < in.txt > out.txt"}
	} else if len(m) > 1 {
		name, in = "done", map[string]string{"text": "ok"}
	}
	raw, _ := json.Marshal(in)
	return brain.Reply{Blocks: []brain.Block{{Type: "tool_use", ID: "1", Name: name, Input: raw}}, Spent: 10}, nil
}

func TestHabit(t *testing.T) {
	for _, race := range []bool{false, true} {
		dir := t.TempDir()
		if !organs.Sandboxed(dir) {
			t.Skip("bwrap unavailable")
		}
		mem := &memory.Store{Root: dir}
		os.Mkdir(mem.Path(""), 0o700)
		os.WriteFile(dir+"/in.txt", []byte("hi\n"), 0o600)
		var calls atomic.Int32
		run := func() {
			os.WriteFile(mem.Path("plan.json"), []byte(`[{"id":"a","goal":"upper","role":"worker","files":["out.txt"],"check":"test \"$(tr a-z A-Z < in.txt)\" = \"$(cat out.txt)\""}]`), 0o600)
			th := &Threads{Body: &organs.Body{Mem: mem, Box: true}, Limit: &limit.Limiter{Path: mem.Path("u")}, HandoffAt: 1000, Race: race,
				Brains: func(string, bool) (brain.Brain, error) { return fake{&calls}, nil }}
			if race {
				th.Workers = 1
				calls.Store(0)
			}
			if err := th.Run(context.Background(), "g"); err != nil {
				t.Fatal(err)
			}
		}
		run()
		first := calls.Load()
		os.WriteFile(dir+"/in.txt", []byte("bye\n"), 0o600)
		run()
		got, _ := os.ReadFile(dir + "/out.txt")
		if string(got) != "BYE\n" || (!race && calls.Load() != first) || (race && calls.Load() != 0) {
			t.Fatal(race, string(got), first, calls.Load(), Board(mem.Read("score.jsonl")))
		}
	}
}
