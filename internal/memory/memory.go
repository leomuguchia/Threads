// Package memory keeps everything Threads knows outside the models: plain files and one SQLite database.
package memory

import (
	"archive/zip"
	"database/sql"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type Store struct {
	mu   sync.Mutex
	Root string
	db   *sql.DB
}

func (s *Store) Path(name string) string { return filepath.Join(s.Root, ".threads", name) }

func (s *Store) Read(name string) string {
	b, _ := os.ReadFile(s.Path(name))
	return string(b)
}

func (s *Store) Write(name, text string) error {
	p := s.Path(name)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	return os.WriteFile(p, []byte(text), 0o600)
}

func (s *Store) Append(name, line string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.Path(name)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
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
	return s.Append("log.jsonl", "\n"+string(b)) // leading newline isolates a torn write
}

// Snapshot writes the handover bundle. It reads the whole project, so call it per card, not per step.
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
		if d.IsDir() && (d.Name() == ".git" || d.Name() == "node_modules" || p == s.Path("pre") || p == s.Path("work") || p == s.Path("git")) {
			return filepath.SkipDir
		}
		rel, _ := filepath.Rel(s.Root, p)
		if !d.Type().IsRegular() || strings.HasPrefix(d.Name(), "wip.") || strings.HasPrefix(d.Name(), ".env") {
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
