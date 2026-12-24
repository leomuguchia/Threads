package organs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"threads/internal/brain"
	"threads/internal/memory"
)

// Organ is a script an agent proposed, which passed its test and your approval.
type Organ struct {
	Name, Description string
	Params            []string
	Script, Test      string
}

var organName = regexp.MustCompile(`^[a-z][a-z0-9_]{0,30}$`)

var proposeTool = tool("propose_organ", "Propose a reusable tool for later cards. script is POSIX sh, reads its inputs from ARG_<param>, cannot write or use the network. test is sh that calls organ and fails if the organ is wrong. params is a space separated list.", "name", "description", "params", "script", "test")

func builtin(name string) bool {
	return name == "habit" || name == "plan" || name == "verdict" || name == proposeTool.Name ||
		slices.ContainsFunc(Tools, func(t brain.Tool) bool { return t.Name == name })
}

func load(mem *memory.Store, name string) (o Organ, err error) {
	if !organName.MatchString(name) || builtin(name) {
		return o, errors.New("no such organ")
	}
	b, err := os.ReadFile(mem.Path("organs/" + name + ".json"))
	if err != nil {
		return o, errors.New("no such organ")
	}
	return o, json.Unmarshal(b, &o)
}

// Tools lists the built in organs and the grown ones. Growing needs the sandbox.
func (b *Body) Tools() []brain.Tool {
	out := slices.Clone(Tools)
	if !b.Box {
		return out
	}
	out = append(out, proposeTool)
	found, _ := filepath.Glob(b.Mem.Path("organs/*.json"))
	for _, f := range found {
		if o, err := load(b.Mem, strings.TrimSuffix(filepath.Base(f), ".json")); err == nil {
			out = append(out, tool(o.Name, o.Description, o.Params...))
		}
	}
	return out
}

func (b *Body) propose(ctx context.Context, task string, raw json.RawMessage) (string, error) {
	var p struct{ Name, Description, Params, Script, Test string }
	if err := json.Unmarshal(raw, &p); err != nil {
		return "", err
	}
	if !b.Box {
		return "", errors.New("new organs need the sandbox")
	}
	if !organName.MatchString(p.Name) || builtin(p.Name) {
		return "", errors.New("name must be new, lower case letters, digits and _")
	}
	o := Organ{p.Name, p.Description, strings.Fields(strings.ReplaceAll(p.Params, ",", " ")), p.Script, p.Test}
	for _, x := range o.Params {
		if !organName.MatchString(x) {
			return "", fmt.Errorf("bad param %q", x)
		}
	}
	run := func(script string) error {
		dir, err := os.MkdirTemp("", "threads-organ-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(dir)
		if err := Clone(b.Root(), dir); err != nil {
			return err
		}
		return Try(ctx, dir, b.Mem.Root, "organ() (\n"+script+"\n)\n"+o.Test)
	}
	if run("exit 1") == nil {
		return "", errors.New("the test passes without the organ, it proves nothing")
	}
	if err := run(o.Script); err != nil {
		return "", fmt.Errorf("test failed: %w", err)
	}
	if !b.approve(ctx, fmt.Sprintf("[%s] proposes the organ %q: %q\nscript:\n%q\ntest:\n%q", task, o.Name, o.Description, o.Script, o.Test)) {
		return "", errors.New("the user refused this organ")
	}
	name := "organs/" + o.Name + ".json"
	if old := b.Mem.Read(name); old != "" { // keep every old version
		kept, _ := filepath.Glob(b.Mem.Path("organs/" + o.Name + ".json.*"))
		if err := b.Mem.Write(fmt.Sprintf("%s.%04d", name, len(kept)+1), old); err != nil {
			return "", err
		}
	}
	data, err := json.MarshalIndent(o, "", "  ")
	if err != nil {
		return "", err
	}
	return "added, later cards can use it", b.Mem.Write(name, string(data))
}

func (b *Body) grown(ctx context.Context, task, name string, raw json.RawMessage) (string, error) {
	o, err := load(b.Mem, name)
	if err != nil || !b.Box {
		return "", errors.New("no such organ")
	}
	var in map[string]any
	if err := json.Unmarshal(raw, &in); err != nil {
		return "", err
	}
	var env []string
	for _, p := range o.Params {
		v, ok := in[p].(string)
		if !ok || strings.ContainsRune(v, 0) {
			return "", fmt.Errorf("param %q must be text", p)
		}
		env = append(env, "ARG_"+p+"="+v)
	}
	return b.run(ctx, task, o.Script, env...)
}

// Rollback brings back the previous version of a grown organ, or removes it.
func Rollback(mem *memory.Store, name string) error {
	if _, err := load(mem, name); err != nil {
		return err
	}
	p := mem.Path("organs/" + name + ".json")
	kept, err := filepath.Glob(p + ".*")
	if err != nil || len(kept) == 0 {
		return os.Remove(p)
	}
	slices.Sort(kept)
	return os.Rename(kept[len(kept)-1], p)
}
