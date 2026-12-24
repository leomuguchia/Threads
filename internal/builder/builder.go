// Package builder keeps the code map and picks the smallest useful context for a card.
package builder

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"threads/internal/memory"
)

var (
	comment = regexp.MustCompile(`^\s*(?://|#|--|/\*+|"""|<!--)\s*(.{8,}?)\s*(?:\*/|"""|-->)?\s*$`)
	symbol  = regexp.MustCompile(`(?m)^(?:export\s+(?:default\s+)?)?(?:async\s+)?(?:def|function|class|func|fn|interface|struct|type|const)\s+([A-Za-z_]\w*)`)
)

func cut(s string, n int) string {
	if len(s) > n {
		return strings.ToValidUTF8(s[:n], "") + "..."
	}
	return s
}

// job says in one line what a file does, read from the file itself.
func job(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 64<<10))
	if err != nil {
		return ""
	}
	if bytes.IndexByte(data, 0) >= 0 {
		return "binary"
	}
	if filepath.Ext(path) == ".go" {
		if g, err := parser.ParseFile(token.NewFileSet(), path, data, parser.ParseComments); err == nil {
			var names []string
			for _, d := range g.Decls {
				switch x := d.(type) {
				case *ast.FuncDecl:
					names = append(names, x.Name.Name)
				case *ast.GenDecl:
					for _, sp := range x.Specs {
						if t, ok := sp.(*ast.TypeSpec); ok {
							names = append(names, t.Name.Name)
						}
					}
				}
			}
			doc, _, _ := strings.Cut(strings.TrimSpace(g.Doc.Text()), "\n")
			return cut(strings.TrimSpace("package "+g.Name.Name+". "+doc+" "+strings.Join(names, ", ")), 160)
		}
	}
	lines := strings.Split(string(data), "\n")
	for _, l := range lines[:min(8, len(lines))] {
		if strings.HasPrefix(l, "#!") {
			continue
		}
		if m := comment.FindStringSubmatch(l); m != nil {
			return cut(m[1], 160)
		}
	}
	var names []string
	for _, m := range symbol.FindAllStringSubmatch(string(data), 8) {
		names = append(names, m[1])
	}
	if len(names) > 0 {
		return cut(strings.Join(names, ", "), 160)
	}
	return cut(strings.TrimSpace(lines[0]), 80)
}

type entry struct{ path, job string }

func scan(mem *memory.Store) (out []entry, err error) {
	err = filepath.WalkDir(mem.Root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if n := d.Name(); p != mem.Root && (n == ".git" || n == ".threads" || n == "node_modules" || n == "vendor" || n == ".venv") {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() || strings.HasPrefix(d.Name(), ".env") {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(mem.Root, p)
		stamp := fmt.Sprintf("%d-%d", info.Size(), info.ModTime().UnixNano())
		j, ok := mem.Job(rel, stamp)
		if !ok {
			j = job(p)
			if err := mem.SetJob(rel, stamp, j); err != nil {
				return err
			}
		}
		out = append(out, entry{rel, j})
		return nil
	})
	return out, err
}

func render(entries []entry, limit int) string {
	var b strings.Builder
	for i, e := range entries {
		if b.Len() > limit {
			fmt.Fprintf(&b, "... %d more files, use list and search\n", len(entries)-i)
			break
		}
		fmt.Fprintf(&b, "%s: %s\n", e.path, e.job)
	}
	return b.String()
}

// Map refreshes .threads/map.md and returns it, for the lead.
func Map(mem *memory.Store) (string, error) {
	entries, err := scan(mem)
	if err != nil {
		return "", err
	}
	if err := mem.Write("map.md", render(entries, 1<<20)); err != nil {
		return "", err
	}
	return render(entries, 40_000), nil
}

type Card struct {
	Goal, ID, Task, Check string
	Files                 []string
}

// Context gives an agent, new or replacing another, what it needs and little else.
// Exact lookups come first, then BM25.
func Context(mem *memory.Store, c Card) (string, error) {
	entries, err := scan(mem)
	if err != nil {
		return "", err
	}
	var near []entry
	for _, same := range []bool{true, false} { // the card's files, then their neighbours
		for _, e := range entries {
			own := slices.ContainsFunc(c.Files, func(f string) bool { return filepath.Clean(f) == e.path })
			by := slices.ContainsFunc(c.Files, func(f string) bool { return filepath.Dir(f) == filepath.Dir(e.path) })
			if same && own || !same && by && !own {
				near = append(near, e)
			}
		}
	}
	out := fmt.Sprintf("Overall goal: %s\nYour task %s: %s\nFiles: %v\n", c.Goal, c.ID, c.Task, c.Files)
	if c.Check != "" {
		out += "Check that must pass: " + c.Check + "\n"
	}
	part := func(title, text string, limit int) {
		if text = strings.TrimSpace(text); text != "" {
			out += "\n" + title + ":\n" + cut(text, limit) + "\n"
		}
	}
	tail := func(s string, n int) string {
		lines := strings.Split(strings.TrimSpace(s), "\n")
		return strings.Join(lines[max(0, len(lines)-n):], "\n")
	}
	part("Your progress so far", tail(mem.Progress(c.ID), 40), 6000)
	part("Marked starting but never done, check these first", strings.Join(mem.Unfinished(c.ID), "\n"), 2000)
	part("Finished cards", tail(mem.Read("progress/done.md"), 20), 4000)
	part("Map", render(near, 4000), 5000)
	errs, recent := mem.Recent(c.ID, true, 5), mem.Recent(c.ID, false, 10)
	part("Open errors", strings.Join(errs, "\n"), 4000)
	part("Recent actions", strings.Join(recent, "\n"), 6000)
	var related []string
	for _, l := range mem.Search(c.ID+" "+c.Task, 10) {
		if !slices.Contains(errs, l) && !slices.Contains(recent, l) {
			related = append(related, l)
		}
	}
	part("Related history", strings.Join(related, "\n"), 5000)
	return out, nil
}
