package body

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"threads/internal/brain"
	"threads/internal/limit"
	"threads/internal/memory"
	"threads/internal/organs"
)

func TestPlanWorkDieResume(t *testing.T) {
	call := func(name, input string) string {
		return `{"content":[{"type":"tool_use","id":"t1","name":"` + name + `","input":` + input + `}],"stop_reason":"tool_use","usage":{"input_tokens":10,"output_tokens":5}}`
	}
	replies := []string{
		call("plan", `{"tasks":[{"id":"a","goal":"greet","after":[],"files":["hello.txt"]}]}`),
		call("write", `{"path":"hello.txt","content":"hi"}`),
		"",
		call("done", `{"text":"ok"}`),
	}
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if replies[n] == "" {
			w.WriteHeader(400)
		}
		w.Write([]byte(replies[n]))
		n++
	}))
	defer srv.Close()
	mem := &memory.Store{Root: t.TempDir()}
	os.Mkdir(mem.Path(""), 0o700)
	b := brain.Claude{URL: srv.URL}
	th := &Threads{Body: &organs.Body{Mem: mem}, Limit: &limit.Limiter{Mem: mem}, Brains: func(string, bool) (brain.Brain, error) { return b, nil }, Workers: 2, HandoffAt: 1000}
	if err := th.Run(context.Background(), "greet"); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(mem.Root + "/hello.txt")
	if string(got) != "hi" || n != 4 || len(mem.Search("hello", 5)) == 0 || mem.Read("wip.zip") == "" {
		t.Fatal("bad end state", string(got), n)
	}
}

func TestFailedCardMovesUp(t *testing.T) {
	roles := []string{}
	mem := &memory.Store{Root: t.TempDir()}
	os.Mkdir(mem.Path(""), 0o700)
	os.WriteFile(mem.Path("plan.json"), []byte(`[{"id":"a","goal":"g","role":"worker","files":["x.json"]}]`), 0o600)
	th := &Threads{Body: &organs.Body{Mem: mem}, Limit: &limit.Limiter{Mem: mem}, HandoffAt: 1000,
		Brains: func(r string, _ bool) (brain.Brain, error) { roles = append(roles, r); return broken{}, nil }}
	if err := th.Run(context.Background(), "g"); err == nil || len(roles) != 3 {
		t.Fatal(err, roles)
	}
	if _, err := os.Stat(mem.Root + "/x.json"); err == nil {
		t.Fatal("broken output was applied")
	}
}

type broken struct{}

func (broken) Think(context.Context, string, []brain.Message, []brain.Tool) (brain.Reply, error) {
	return brain.Reply{Blocks: []brain.Block{{Type: "tool_use", ID: "1", Name: "write", Input: []byte(`{"path":"x.json","content":"{"}`)}}}, nil
}

func scores(m *memory.Store) []string {
	s, _ := m.Scores()
	return s
}

func plan(m *memory.Store) string {
	s, _ := m.Tasks()
	return strings.Join(s, "\n")
}
