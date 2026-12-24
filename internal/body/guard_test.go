package body

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"

	"threads/internal/brain"
	"threads/internal/history"
	"threads/internal/limit"
	"threads/internal/memory"
	"threads/internal/organs"
	"threads/internal/steer"
)

func call(name, input string) brain.Block {
	return brain.Block{Type: "tool_use", ID: name, Name: name, Input: []byte(input)}
}

type always []brain.Block

func (a always) Think(context.Context, string, []brain.Message, []brain.Tool) (brain.Reply, error) {
	return brain.Reply{Blocks: a}, nil
}

func threads(mem *memory.Store, box bool, b brain.Brain) *Threads {
	return &Threads{Body: &organs.Body{Mem: mem, Box: box}, Limit: &limit.Limiter{Mem: mem}, HandoffAt: 1000, Workers: 3,
		Brains: func(string, bool) (brain.Brain, error) { return b, nil }}
}

func read(t *testing.T, p string) string {
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestFailedWorkStaysOut(t *testing.T) {
	dir := t.TempDir()
	mem := &memory.Store{Root: dir}
	os.WriteFile(dir+"/app.txt", []byte("good"), 0o644)
	os.WriteFile(dir+"/x_test.go", []byte("package x // real"), 0o644)
	SaveTasks(mem, []Task{{ID: "a", Goal: "g", Role: "worker", Files: []string{"app.txt", "x_test.go"}, Check: "false"}})
	th := threads(mem, organs.Sandboxed(dir), always{
		call("write", `{"path":"app.txt","content":"bad"}`),
		call("write", `{"path":"x_test.go","content":"package x"}`),
		call("done", `{"text":"ok"}`)})
	th.Body.Hub = &steer.Hub{}
	if err := th.Run(context.Background(), "g"); err == nil {
		t.Fatal("should fail")
	}
	if read(t, dir+"/app.txt") != "good" || read(t, dir+"/x_test.go") != "package x // real" {
		t.Fatal("failed work reached the project")
	}
	ws := mem.Path("work/" + Key("a", "g"))
	if read(t, ws+"/app.txt") != "bad" || read(t, ws+"/x_test.go") != "package x // real" {
		t.Fatal("workspace should keep the work but never the test edit")
	}
}

// parallel cards, step history, and the user's own repository left alone
func TestParallelAndHistory(t *testing.T) {
	dir := t.TempDir()
	if err := exec.Command("git", "init", "-q", dir).Run(); err != nil {
		t.Skip(err)
	}
	mem := &memory.Store{Root: dir}
	var tasks []Task
	for _, id := range []string{"a", "b", "../c"} {
		tasks = append(tasks, Task{ID: id, Goal: "make " + id, Role: "worker", Files: []string{strings.Trim(id, "./") + ".txt"}})
	}
	SaveTasks(mem, tasks)
	var mu sync.Mutex
	th := threads(mem, false, nil)
	th.Brains = func(string, bool) (brain.Brain, error) {
		return script(func(m []brain.Message, _ []brain.Tool) (string, string) {
			mu.Lock()
			defer mu.Unlock()
			first := m[0].Content.(string)
			id := strings.Fields(strings.Split(first, "Your task ")[1])[0]
			id = strings.Trim(id, "./:")
			if len(m) == 1 {
				return "write", `{"path":"` + id + `.txt","content":"` + id + `"}`
			}
			return "done", `{"text":"ok"}`
		}), nil
	}
	h, err := history.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	th.History = h
	if err := th.Run(context.Background(), "g"); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"a", "b", "c"} {
		if read(t, dir+"/"+f+".txt") != f {
			t.Fatal(f)
		}
	}
	gitDir := "--git-dir=" + mem.Path("git")
	out, err := exec.Command("git", gitDir, "log", "--format=%s", "main").CombinedOutput()
	if err != nil || strings.Count(string(out), "make ") != 3 {
		t.Fatal(err, string(out))
	}
	out, _ = exec.Command("git", gitDir, "ls-tree", "-r", "--name-only", "main").CombinedOutput()
	if string(out) != "a.txt\nb.txt\nc.txt\n" {
		t.Fatal(string(out))
	}
	out, _ = exec.Command("git", gitDir, "log", "--all", "--format=%s").CombinedOutput()
	if !strings.Contains(string(out), "a: write a.txt") {
		t.Fatal("no step commits", string(out))
	}
	if out, _ := exec.Command("git", "-C", dir, "log").CombinedOutput(); !strings.Contains(string(out), "does not have any commits") {
		t.Fatal("touched the user's repository", string(out))
	}
}

func TestPastedHabitRefused(t *testing.T) {
	dir := t.TempDir()
	if !organs.Sandboxed(dir) {
		t.Skip("bwrap unavailable")
	}
	os.WriteFile(dir+"/in.txt", []byte("hi\n"), 0o644)
	mem := &memory.Store{Root: dir}
	SaveTasks(mem, []Task{{ID: "a", Goal: "upper", Role: "worker", Files: []string{"out.txt"}, Check: `test "$(cat out.txt)" = HI`}})
	th := threads(mem, true, script(func(m []brain.Message, _ []brain.Tool) (string, string) {
		if s, ok := m[len(m)-1].Content.(string); ok && s == askHabit {
			return "habit", `{"script":"cat in.txt >/dev/null; echo HI > out.txt"}`
		} else if len(m) == 1 {
			return "write", `{"path":"out.txt","content":"HI\n"}`
		}
		return "done", `{"text":"ok"}`
	}))
	if err := th.Run(context.Background(), "g"); err != nil {
		t.Fatal(err)
	}
	if mem.Read(habitName(Task{Goal: "upper", Files: []string{"out.txt"}, Check: `test "$(cat out.txt)" = HI`})) != "" {
		t.Fatal("a pasting script was saved")
	}
}

func TestRoute(t *testing.T) {
	th := &Threads{}
	past := []string{`{"role":"worker","pass":false,"files":["a.go"]}`}
	card := Task{Role: "worker", Files: []string{"a.go"}, Check: "true"}
	if r, _ := th.route(card, past); r != "senior" {
		t.Fatal(r)
	}
	if r, _ := th.route(card, append(past, `{"role":"worker","pass":true,"files":["a.go"]}`)); r != "worker" {
		t.Fatal(r)
	}
	th.Manual = map[string]bool{"worker": true}
	if r, _ := th.route(card, past); r != "worker" {
		t.Fatal("manual pick must win")
	}
}

// your edit made while a card was waiting to resume must survive
func TestOutsideEditWins(t *testing.T) {
	dir := t.TempDir()
	mem := &memory.Store{Root: dir}
	os.WriteFile(dir+"/app.txt", []byte("v1"), 0o644)
	SaveTasks(mem, []Task{{ID: "a", Goal: "g", Role: "lead", Files: []string{"app.txt"}, Check: "false"}})
	th := threads(mem, organs.Sandboxed(dir), always{call("write", `{"path":"app.txt","content":"agent"}`), call("done", `{"text":"ok"}`)})
	th.Body.Hub = &steer.Hub{}
	if th.Run(context.Background(), "g") == nil {
		t.Fatal("should fail")
	}
	os.WriteFile(dir+"/app.txt", []byte("mine"), 0o644)
	SaveTasks(mem, []Task{{ID: "a", Goal: "g", Role: "lead", Files: []string{"app.txt"}}})
	th = threads(mem, false, always{call("done", `{"text":"ok"}`)})
	if err := th.Run(context.Background(), "g"); err != nil {
		t.Fatal(err)
	}
	if got := read(t, dir+"/app.txt"); got != "mine" {
		t.Fatal("overwrote the user's edit:", got)
	}
}
