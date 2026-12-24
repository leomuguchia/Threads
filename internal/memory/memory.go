// Package memory is what outlives a brain.
package memory

import (
	"archive/zip"
	"encoding/json"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
)

type Store struct {
	mu   sync.Mutex
	Root string // your project; memory lives in Root/.threads
}

func (s *Store) Path(name string) string { return filepath.Join(s.Root, ".threads", name) }

func (s *Store) Read(name string) string {
	b, _ := os.ReadFile(s.Path(name))
	return string(b)
}

func (s *Store) Append(name, line string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := os.OpenFile(s.Path(name), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = f.WriteString(line + "\n")
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

func (s *Store) Log(task, kind, text string) error {
	b, err := json.Marshal(map[string]string{"time": time.Now().Format(time.RFC3339), "task": task, "kind": kind, "text": text})
	if err != nil {
		return err
	}
	return s.Append("log.jsonl", "\n"+string(b)) // blank line isolates a torn write
}

func words(s string) []string {
	return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
}

// Search ranks log lines with BM25. It scans; move to SQLite FTS5 when slow.
func (s *Store) Search(query string, n int) []string {
	var docs [][]string
	var lines []string
	df, total := map[string]int{}, 0
	for _, l := range strings.Split(s.Read("log.jsonl"), "\n") {
		w := words(l)
		if len(w) == 0 {
			continue
		}
		docs, lines, total = append(docs, w), append(lines, l), total+len(w)
		seen := map[string]bool{}
		for _, x := range w {
			if !seen[x] {
				df[x]++
				seen[x] = true
			}
		}
	}
	score := make([]float64, len(docs))
	var hits []int
	for i, d := range docs {
		for _, q := range words(query) {
			tf := 0.0
			for _, x := range d {
				if x == q {
					tf++
				}
			}
			idf := math.Log(1 + (float64(len(docs)-df[q])+0.5)/(float64(df[q])+0.5))
			score[i] += idf * tf * 2.2 / (tf + 1.2*(0.25+0.75*float64(len(d))*float64(len(docs))/float64(total)))
		}
		if score[i] > 0 {
			hits = append(hits, i)
		}
	}
	slices.SortStableFunc(hits, func(a, b int) int { return int(math.Copysign(1, score[b]-score[a])) })
	var out []string
	for _, i := range hits[:min(n, len(hits))] {
		out = append(out, lines[i])
	}
	return out
}

// Snapshot rebuilds .threads/wip.zip and swaps it in whole.
func (s *Store) Snapshot() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := os.Create(s.Path("wip.tmp"))
	if err != nil {
		return err
	}
	defer f.Close()
	z := zip.NewWriter(f)
	err = filepath.WalkDir(s.Root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && (d.Name() == ".git" || d.Name() == "node_modules") {
			return filepath.SkipDir
		}
		rel, _ := filepath.Rel(s.Root, p)
		if !d.Type().IsRegular() || strings.HasPrefix(d.Name(), "wip.") || d.Name() == ".env" {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		w, err := z.Create(filepath.ToSlash(rel))
		if err == nil {
			_, err = w.Write(b)
		}
		return err
	})
	if err != nil {
		return err
	}
	if err := z.Close(); err != nil {
		return err
	}
	return os.Rename(s.Path("wip.tmp"), s.Path("wip.zip"))
}
