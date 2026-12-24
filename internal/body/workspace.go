package body

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"threads/internal/organs"
)

// integrate lets one card at a time read the project as a whole or change it.
var (
	integrate  sync.Mutex
	generation int // goes up with every change to the project
)

// versions records what the card's files looked like when its copy last took them from the project.
func versions(root string, files []string) map[string]string {
	out := map[string]string{}
	for _, f := range files {
		out[f] = ""
		if !filepath.IsLocal(f) {
			continue
		}
		if b, err := os.ReadFile(filepath.Join(root, f)); err == nil {
			out[f] = Key(string(b))
		}
	}
	return out
}

func (t *Threads) remember(c Task) error {
	b, err := json.Marshal(versions(t.into.Root(), c.Files))
	if err != nil {
		return err
	}
	return os.WriteFile(t.Body.Root()+".base", b, 0o600)
}

// refresh brings a card's copy up to date, keeping the card's own work.
func (t *Threads) refresh(c Task) (int, error) {
	integrate.Lock()
	defer integrate.Unlock()
	return generation, t.sync(c)
}

// errMoved means you, or another card, changed one of the card's files after it took its copy.
var errMoved = errors.New("changed in the project since you started; your copy now has the new version, redo your change")

func (t *Threads) sync(c Task) error {
	var base map[string]string
	if b, err := os.ReadFile(t.Body.Root() + ".base"); err == nil {
		if err := json.Unmarshal(b, &base); err != nil {
			return err
		}
	}
	now := versions(t.into.Root(), c.Files)
	var moved []string
	locked, _ := t.into.Judges(c.Files, c.Check)
	// locked tests and files changed outside the card: the project's version wins
	keep := slices.DeleteFunc(slices.Clone(c.Files), func(f string) bool {
		if slices.Contains(locked, filepath.Clean(f)) {
			return true
		}
		if old, ok := base[f]; ok && old != now[f] {
			moved = append(moved, f)
			return true
		}
		return false
	})
	if err := organs.Sync(t.into.Root(), t.Body.Root(), keep); err != nil {
		return err
	}
	if err := t.remember(c); err != nil {
		return err
	}
	if len(moved) > 0 {
		return fmt.Errorf("%v %w", moved, errMoved)
	}
	return nil
}

func (t *Threads) check(ctx context.Context, c Task) error {
	if c.Check != "" {
		if _, err := t.Body.Run(ctx, c.ID, c.Check); err != nil {
			return fmt.Errorf("check failed: %w", err)
		}
	}
	return nil
}

// apply copies passed work into the project. The caller has checked it against generation seen.
func (t *Threads) apply(ctx context.Context, c Task, seen int) error {
	integrate.Lock()
	defer integrate.Unlock()
	if generation != seen { // another card landed meanwhile
		if err := t.sync(c); err != nil {
			return err
		}
		if err := t.check(ctx, c); err != nil {
			return err
		}
	}
	for _, f := range c.Files {
		if _, err := os.Lstat(t.Body.Root() + "/" + f); err == nil {
			t.into.Grant(c.ID, c.Files)
			if err := t.into.Take(c.ID, t.Body, c.Files); err != nil {
				return err
			}
			generation++
			break
		}
	}
	t.History.Commit("", t.into.Root(), c.ID+": "+c.Goal, c.Files)
	return nil
}
