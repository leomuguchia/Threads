package organs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/parser"
	"go/token"
	"io/fs"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"threads/internal/brain"
	"threads/internal/history"
	"threads/internal/memory"
	"threads/internal/steer"
)

// askLock keeps one question on screen at a time, across every body.
var askLock sync.Mutex

type Body struct {
	Mem       *memory.Store
	Hub       *steer.Hub
	Dir       string // where files are worked on, empty for the project itself
	History   *history.Log
	Web       bool // fetch without asking
	EditTests bool // let cards change existing tests
	claim     sync.Mutex
	cards     map[string][]string
	locked    map[string][]string
	Box       bool
}

// Sub is the same body working in another folder.
func (b *Body) Sub(dir string, h *history.Log) *Body {
	return &Body{Mem: b.Mem, Hub: b.Hub, Dir: dir, History: h, Web: b.Web, EditTests: b.EditTests, Box: b.Box}
}

func (b *Body) Root() string {
	if b.Dir != "" {
		return b.Dir
	}
	return b.Mem.Root
}

type Args struct{ Path, Content, Old, New, Text, Command, URL string }

func tool(name, desc string, params ...string) brain.Tool {
	props := map[string]any{}
	for _, p := range params {
		props[p] = map[string]string{"type": "string"}
	}
	s, _ := json.Marshal(map[string]any{"type": "object", "properties": props, "required": params})
	return brain.Tool{Name: name, Description: desc, Schema: s}
}

var Tools = []brain.Tool{
	tool("list", "List project files."),
	tool("read", "Read a file.", "path"),
	tool("search", "Find lines in project files containing text.", "text"),
	tool("recall", "Search the history of all agents.", "text"),
	tool("write", "Create or replace a whole file.", "path", "content"),
	tool("edit", "Replace one unique piece of a file.", "path", "old", "new"),
	tool("run", "Run a shell command to test or inspect. It may not be able to write; change files with write or edit.", "command"),
	tool("note", "Record what you are doing now, what is next, or a decision and why.", "text"),
	tool("web", "Fetch a public web page as text.", "url"),
	tool("done", "Finish the task with a short report.", "text"),
}

func (b *Body) safe(path string) (string, error) {
	if !filepath.IsLocal(path) {
		return "", errors.New("refused: outside the project")
	}
	full := b.Root()
	for _, part := range strings.Split(filepath.Clean(path), string(filepath.Separator)) {
		if part == ".git" || part == ".threads" || strings.HasPrefix(part, ".env") || part == "roles.json" {
			return "", errors.New("refused: protected path")
		}
		full = filepath.Join(full, part)
		if i, err := os.Lstat(full); err == nil && i.Mode()&fs.ModeSymlink != 0 {
			return "", errors.New("refused: symlink")
		}
	}
	return full, nil
}

func (b *Body) files() (out []string) {
	filepath.WalkDir(b.Root(), func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() && (d.Name() == ".git" || d.Name() == ".threads" || d.Name() == "node_modules") {
			return filepath.SkipDir
		}
		if d.Type().IsRegular() && !strings.HasPrefix(d.Name(), ".env") {
			rel, _ := filepath.Rel(b.Root(), p)
			out = append(out, rel)
		}
		return nil
	})
	return out
}

func (b *Body) change(task, path, content string) error {
	p, err := b.safe(path)
	if err != nil {
		return err
	}
	if !b.owns(task, path) {
		return fmt.Errorf("refused: %s is not on your card", path)
	}
	if b.isLocked(task, path) {
		return fmt.Errorf("refused: %s is a test that judges this card, fix the work instead", path)
	}
	if err := b.Mem.Note(task, "starting "+path); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	// broken go/json goes to .draft, never over the real file
	var broken error
	switch filepath.Ext(p) {
	case ".go":
		_, broken = parser.ParseFile(token.NewFileSet(), p, content, 0)
	case ".json":
		if !json.Valid([]byte(content)) {
			broken = errors.New("invalid JSON")
		}
	}
	if broken != nil {
		if err := os.WriteFile(p+".draft", []byte(content), 0o644); err != nil {
			return err
		}
		return fmt.Errorf("saved as %s.draft, not applied: %w", path, broken)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		return err
	}
	if err := b.Mem.Note(task, "done "+path); err != nil {
		return err
	}
	b.History.Commit(task, b.Root(), task+": write "+path, []string{path})
	return nil
}

func (b *Body) Grant(task string, files []string) {
	b.claim.Lock()
	defer b.claim.Unlock()
	if b.cards == nil {
		b.cards = map[string][]string{}
	}
	b.cards[task] = files
}

func (b *Body) owns(task, path string) bool {
	b.claim.Lock()
	defer b.claim.Unlock()
	return slices.ContainsFunc(b.cards[task], func(f string) bool { return filepath.Clean(f) == filepath.Clean(path) })
}

func (b *Body) approve(ctx context.Context, question string) bool {
	askLock.Lock()
	defer askLock.Unlock()
	log.Printf("%s\nallow? type y or n", question)
	return b.Hub.Ask(ctx) == "y"
}

func (b *Body) Run(ctx context.Context, task, command string) (string, error) {
	return b.run(ctx, task, command)
}

func (b *Body) run(ctx context.Context, task, command string, env ...string) (string, error) {
	var cmd *exec.Cmd
	if !b.Box && !b.approve(ctx, fmt.Sprintf("[%s] wants to run: %q", task, command)) {
		return "", errors.New("the user refused this command")
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	if b.Box {
		cmd = sandbox(ctx, b.Root(), b.Mem.Root, command, false, env...)
	} else {
		cmd = exec.CommandContext(ctx, "sh", "-c", command)
		cmd.Dir = b.Root()
		cmd.Env = append([]string{"PATH=" + os.Getenv("PATH"), "HOME=" + os.Getenv("HOME")}, env...)
	}
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("%v\n%s", err, clip(string(out)))
	}
	return string(out), nil
}

func clip(s string) string {
	if len(s) > 20000 {
		return s[:10000] + "\n...[cut]...\n" + s[len(s)-10000:]
	}
	return s
}

func (b *Body) Do(ctx context.Context, task, name string, raw json.RawMessage) (out string, err error) {
	var a Args
	if err := json.Unmarshal(raw, &a); err != nil {
		return "", err
	}
	switch name {
	case "list":
		out = strings.Join(b.files(), "\n")
	case "read", "edit":
		p, err := b.safe(a.Path)
		if err != nil {
			return "", err
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return "", err
		}
		if name == "read" {
			out = string(data)
		} else if a.Old == "" || strings.Count(string(data), a.Old) != 1 {
			return "", errors.New("old text must match exactly once")
		} else {
			return "edited", b.change(task, a.Path, strings.Replace(string(data), a.Old, a.New, 1))
		}
	case "search":
		for _, f := range b.files() {
			p, err := b.safe(f)
			if err != nil {
				continue
			}
			data, _ := os.ReadFile(p)
			for i, l := range strings.Split(string(data), "\n") {
				if strings.Contains(l, a.Text) {
					out += fmt.Sprintf("%s:%d: %s\n", f, i+1, l)
				}
			}
		}
	case "recall":
		out = strings.Join(b.Mem.Search(a.Text, 10), "\n")
	case "write":
		return "written", b.change(task, a.Path, a.Content)
	case "run":
		out, err = b.Run(ctx, task, a.Command)
	case "note":
		return "noted", b.Mem.Note(task, a.Text)
	case "web":
		out, err = b.fetch(ctx, task, a.URL)
	case "propose_organ":
		return b.propose(ctx, task, raw)
	default:
		out, err = b.grown(ctx, task, name, raw)
	}
	return clip(out), err
}
