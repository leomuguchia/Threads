package organs

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
)

func isTest(path string) bool {
	path = filepath.ToSlash(filepath.Clean(path))
	parts := strings.Split(path, "/")
	for _, d := range parts[:len(parts)-1] {
		if d == "tests" || d == "test" || d == "__tests__" || d == "spec" || d == "testdata" {
			return true
		}
	}
	name := parts[len(parts)-1]
	stem := strings.TrimSuffix(name, filepath.Ext(name))
	return strings.HasSuffix(stem, "_test") || strings.HasSuffix(stem, "_spec") || strings.HasSuffix(stem, ".test") ||
		strings.HasSuffix(stem, ".spec") || strings.HasSuffix(stem, "Test") || (strings.HasPrefix(name, "test_") && strings.HasSuffix(name, ".py"))
}

// scripts are the files a check runs, such as sh verify.sh or ./check.
func scripts(check string) (out []string) {
	words := strings.Fields(strings.NewReplacer(";", " ; ", "&", " ", "|", " ", "(", " ", ")", " ").Replace(check))
	for i, w := range words {
		w = strings.Trim(w, `"'`)
		run := i > 0 && slices.Contains([]string{"sh", "bash", "python", "python3", "node", "ruby"}, words[i-1])
		if run || strings.HasPrefix(w, "./") {
			out = append(out, filepath.Clean(w))
		}
	}
	return out
}

// Judges reports what the card may not change, and whether its check proves too little on its own.
func (b *Body) Judges(files []string, check string) (locked []string, review bool) {
	runners := []string{"Makefile", "package.json", "go.mod", "pyproject.toml", "conftest.py", "pytest.ini", "tox.ini", "setup.cfg", "Cargo.toml"}
	run := scripts(check)
	for _, f := range files {
		f = filepath.Clean(f)
		_, err := os.Lstat(filepath.Join(b.Mem.Root, f))
		exists := err == nil && filepath.IsLocal(f)
		judge := isTest(f) || slices.Contains(run, f)
		switch {
		case judge && exists && !b.EditTests:
			locked = append(locked, f)
		case check != "" && (judge || slices.Contains(runners, filepath.Base(f))):
			review = true
		}
	}
	return locked, review
}

func (b *Body) Lock(task string, files []string) {
	b.claim.Lock()
	defer b.claim.Unlock()
	if b.locked == nil {
		b.locked = map[string][]string{}
	}
	b.locked[task] = files
}

func (b *Body) isLocked(task, path string) bool {
	b.claim.Lock()
	defer b.claim.Unlock()
	return slices.Contains(b.locked[task], filepath.Clean(path))
}
