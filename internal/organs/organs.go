// Package organs: eyes, hands and memory, with the immune system and reflexes built in.
package organs

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"threads/internal/brain"
	"threads/internal/memory"
)

type Body struct {
	Mem    *memory.Store
	In     *bufio.Reader // your approvals
	ask    sync.Mutex
	claim  sync.Mutex
	owners map[string]string // file -> task
}

type Args struct{ Path, Content, Old, New, Text, Command string }

func tool(name, desc string, params ...string) brain.Tool {
	props := map[string]any{}
	for _, p := range params {
		props[p] = map[string]string{"type": "string"}
	}
	s, _ := json.Marshal(map[string]any{"type": "object", "properties": props, "required": params})
	return brain.Tool{Name: name, Description: desc, Schema: s}
}

// Tools is what a worker brain can ask its body to do.
var Tools = []brain.Tool{
	tool("list", "List project files."),
	tool("read", "Read a file.", "path"),
	tool("search", "Find lines in project files containing text.", "text"),
	tool("recall", "Search the history of all agents.", "text"),
	tool("write", "Create or replace a whole file.", "path", "content"),
	tool("edit", "Replace one unique piece of a file.", "path", "old", "new"),
	tool("run", "Run a shell command in the project. The user must approve it.", "command"),
	tool("note", "Record a decision, what failed, or the next step in progress.md.", "text"),
	tool("done", "Finish the task with a short report.", "text"),
}

func (b *Body) safe(path string) (string, error) {
	if !filepath.IsLocal(path) {
		return "", errors.New("refused: outside the project")
	}
	full := b.Mem.Root
	for _, part := range strings.Split(filepath.Clean(path), string(filepath.Separator)) {
		if part == ".git" || part == ".threads" || part == ".env" {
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
	filepath.WalkDir(b.Mem.Root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() && (d.Name() == ".git" || d.Name() == ".threads" || d.Name() == "node_modules") {
			return filepath.SkipDir
		}
		if d.Type().IsRegular() && d.Name() != ".env" {
			rel, _ := filepath.Rel(b.Mem.Root, p)
			out = append(out, rel)
		}
		return nil
	})
	return out
}

// change is a reflex: claim, announce, act, record, snapshot.
func (b *Body) change(task, path, content string) error {
	p, err := b.safe(path)
	if err != nil {
		return err
	}
	b.claim.Lock()
	if b.owners == nil {
		b.owners = map[string]string{}
	}
	key := filepath.Clean(path)
	if o := b.owners[key]; o != "" && o != task {
		b.claim.Unlock()
		return fmt.Errorf("refused: task %s owns %s", o, path)
	}
	b.owners[key] = task
	b.claim.Unlock()
	if err := b.Mem.Append("progress.md", "- ["+task+"] starting "+path); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	// Reflex: broken output never replaces a file; it is kept as a draft.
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
	if err := b.Mem.Append("progress.md", "- ["+task+"] done "+path); err != nil {
		return err
	}
	return b.Mem.Snapshot()
}

// Release frees a finished task's files.
func (b *Body) Release(task string) {
	b.claim.Lock()
	defer b.claim.Unlock()
	for f, o := range b.owners {
		if o == task {
			delete(b.owners, f)
		}
	}
}

func (b *Body) Run(ctx context.Context, task, command string) (string, error) {
	b.ask.Lock()
	defer b.ask.Unlock()
	fmt.Printf("\n[%s] wants to run: %q\nallow? [y/N] ", task, command)
	line, _ := b.In.ReadString('\n')
	if strings.TrimSpace(line) != "y" {
		return "", errors.New("the user refused this command")
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "sh", "-c", command)
	cmd.Dir, cmd.WaitDelay = b.Mem.Root, 5*time.Second
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + os.Getenv("HOME")} // no API keys
	out, err := cmd.CombinedOutput()
	if serr := b.Mem.Snapshot(); serr != nil {
		return "", serr
	}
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

// Do runs one organ. Errors go back to the brain as pain.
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
		return "noted", b.Mem.Append("progress.md", "- ["+task+"] "+a.Text)
	default:
		return "", errors.New("no such organ")
	}
	return clip(out), err
}
