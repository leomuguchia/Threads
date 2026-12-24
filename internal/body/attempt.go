package body

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"threads/internal/brain"
	"threads/internal/organs"
)

func Key(parts ...string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join(parts, "\x00"))))[:16]
}

func habitName(c Task) string {
	return "habits/" + Key(c.Goal, strings.Join(c.Files, "\x00"), c.Check) + ".sh"
}

// attempt runs a card in its own copy of the project. Only work that passes comes out.
func (t *Threads) attempt(ctx context.Context, goal string, c Task) error {
	ws := t.Body.Mem.Path("work/" + Key(c.ID, c.Goal))
	card := *t
	card.Body, card.into = t.Body.Sub(ws, t.History), t.Body
	// a copy left by a dead agent keeps its work
	if _, err := os.Stat(ws); err == nil {
		if _, err := card.refresh(c); errors.Is(err, errMoved) {
			log.Printf("[%s] %v", c.ID, err)
		} else if err != nil {
			return err
		}
	} else {
		integrate.Lock()
		err := organs.Clone(t.Body.Root(), ws)
		if err == nil {
			err = card.remember(c)
		}
		integrate.Unlock()
		if err != nil {
			return err
		}
	}
	err := card.solve(ctx, goal, c)
	if err == nil {
		if err := t.Body.Mem.Finish(c.ID, c.Goal); err != nil {
			return err
		}
		if err := os.RemoveAll(ws); err != nil {
			return err
		}
		if err := os.Remove(ws + ".base"); err != nil {
			return err
		}
	}
	if serr := t.Body.Mem.Snapshot(); serr != nil && err == nil {
		err = serr
	}
	return err
}

func (t *Threads) solve(ctx context.Context, goal string, c Task) error {
	if !t.Body.Box || c.Check == "" || len(c.Files) == 0 || t.steered(c.ID) {
		return t.scored(ctx, goal, c, t)
	}
	if script := t.Body.Mem.Read(habitName(c)); script != "" {
		start := time.Now()
		err := t.replay(ctx, c, script)
		t.score(c, "habit", err == nil, 0, start)
		if err == nil {
			log.Printf("[%s] done by habit, no model used", c.ID)
			return nil
		}
		log.Printf("[%s] habit failed, waking a model: %v", c.ID, err)
		// throw away what the habit left
		if err := organs.Clone(t.into.Root(), t.Body.Root()); err != nil {
			return err
		}
	}
	// snapshot before work, to test a habit against
	pre := t.Body.Mem.Path("pre/" + Key(c.ID, habitName(c)))
	if _, err := os.Stat(pre); err != nil {
		if err := organs.Clone(t.into.Root(), pre); err != nil {
			return err
		}
	}
	var trace []brain.Message
	c.Trace = &trace
	var err error
	if t.Race && c.Role == "worker" {
		err = t.race(ctx, goal, c)
	} else {
		err = t.scored(ctx, goal, c, t)
	}
	if err != nil {
		return err
	}
	if !t.steered(c.ID) {
		if err := t.learn(ctx, c, pre, trace); err != nil {
			log.Printf("[%s] no habit: %v", c.ID, err)
		}
	}
	return os.RemoveAll(pre)
}

func trial(ctx context.Context, deps, src, script, check string) (dir string, err error) {
	if dir, err = os.MkdirTemp("", "threads-"); err != nil {
		return
	}
	if err = organs.Clone(src, dir); err != nil {
		return
	}
	if script != "" {
		if err = organs.Try(ctx, dir, deps, script); err != nil {
			return dir, fmt.Errorf("script: %w", err)
		}
	}
	if err = organs.Try(ctx, dir, deps, check); err != nil {
		err = fmt.Errorf("check: %w", err)
	}
	return
}

// ignoresInputs runs the script with every file emptied. Making the same output
// anyway means it pasted the answer instead of working it out.
func ignoresInputs(ctx context.Context, deps, pre, script, real string, files []string) (bool, error) {
	dir, err := os.MkdirTemp("", "threads-")
	if err != nil {
		return false, err
	}
	defer os.RemoveAll(dir)
	if err := organs.Clone(pre, dir); err != nil {
		return false, err
	}
	err = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		return os.Truncate(p, 0)
	})
	if err != nil {
		return false, err
	}
	organs.Try(ctx, dir, deps, script) // failing here is fine
	for _, f := range files {
		if !filepath.IsLocal(f) {
			continue
		}
		a, aerr := os.ReadFile(filepath.Join(real, f))
		b, berr := os.ReadFile(filepath.Join(dir, f))
		if (aerr == nil) != (berr == nil) || !bytes.Equal(a, b) {
			return false, nil
		}
	}
	return true, nil
}

func (t *Threads) replay(ctx context.Context, c Task, script string) error {
	dir, err := trial(ctx, t.into.Root(), t.into.Root(), script, c.Check)
	defer os.RemoveAll(dir)
	if err != nil {
		return err
	}
	t.Body.Grant(c.ID, c.Files)
	locked, review := t.Body.Judges(c.Files, c.Check)
	t.Body.Lock(c.ID, locked)
	c.Review = c.Review || review
	if err := t.Body.Take(c.ID, t.Body.Sub(dir, nil), c.Files); err != nil {
		return err
	}
	return t.judge(ctx, c, "redone by a saved script")
}

var habitTool = brain.Tool{Name: "habit", Description: "Save a script that redoes this card.", Schema: json.RawMessage(`{"type":"object","properties":{"script":{"type":"string","description":"POSIX sh, or empty"}},"required":["script"]}`)}

const askHabit = `The card passed. Call habit with a POSIX sh script, run from the project root without network, that produces this card's files from the project's current inputs, so it still works when the inputs change. Do not just paste the finished output. If the work needs judgment, pass an empty script.`

func (t *Threads) learn(ctx context.Context, c Task, pre string, trace []brain.Message) error {
	if len(trace) == 0 {
		return nil
	}
	deps := t.into.Root()
	dir, err := trial(ctx, deps, pre, "", c.Check)
	os.RemoveAll(dir)
	if err == nil {
		return errors.New("check passes without any work, it proves nothing")
	}
	b, err := t.Brains(c.Role, c.Fallback)
	if err != nil {
		return err
	}
	// same tools up front so the prompt cache hits
	tools := append(t.Body.Tools(), habitTool)
	trace = append(trace, brain.Message{Role: "user", Content: askHabit})
	r, err := t.think(ctx, b, c.ID+"/habit", agentSystem, trace, tools)
	if err != nil {
		return err
	}
	for _, x := range r.Blocks {
		if x.Name != "habit" {
			continue
		}
		var h struct{ Script string }
		if err := json.Unmarshal(x.Input, &h); err != nil || h.Script == "" {
			return err
		}
		dir, err := trial(ctx, deps, pre, h.Script, c.Check)
		defer os.RemoveAll(dir)
		if err != nil {
			return fmt.Errorf("script did not hold up: %w", err)
		}
		if pasted, err := ignoresInputs(ctx, deps, pre, h.Script, dir, c.Files); err != nil {
			return err
		} else if pasted {
			return errors.New("script makes the same output with its inputs emptied")
		}
		if err := os.MkdirAll(t.Body.Mem.Path("habits"), 0o700); err != nil {
			return err
		}
		log.Printf("[%s] habit saved: .threads/%s", c.ID, habitName(c))
		return os.WriteFile(t.Body.Mem.Path(habitName(c)), []byte(h.Script), 0o600)
	}
	return nil
}

func (t *Threads) race(ctx context.Context, goal string, c Task) error {
	type racer struct {
		t     *Threads
		c     Task
		trace []brain.Message
		err   error
	}
	var rs [2]racer
	var wg sync.WaitGroup
	for i, role := range []string{c.Role, "rival"} {
		dir, err := os.MkdirTemp("", "threads-race-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(dir)
		if err := organs.Clone(t.Body.Root(), dir); err != nil {
			return err
		}
		r := &rs[i]
		sub := *t
		sub.Body, sub.into = t.Body.Sub(dir, nil), nil
		r.t, r.c = &sub, c
		r.c.ID, r.c.Role, r.c.Trace = fmt.Sprintf("%s~%d", c.ID, i+1), role, &r.trace
		wg.Add(1)
		go func() {
			defer wg.Done()
			r.err = t.scored(ctx, goal, r.c, r.t)
		}()
	}
	wg.Wait()
	win := -1
	for i, r := range rs {
		if r.err == nil && (win < 0 || t.Limit.Spent(r.c.ID) < t.Limit.Spent(rs[win].c.ID)) {
			win = i
		}
	}
	if win < 0 {
		return errEscalate
	}
	log.Printf("[%s] racer %d wins", c.ID, win+1)
	*c.Trace = rs[win].trace
	t.Body.Grant(c.ID, c.Files)
	if err := t.Body.Take(c.ID, rs[win].t.Body, c.Files); err != nil {
		return err
	}
	c.Review = false // the winner was reviewed already
	if err := t.judge(ctx, c, "race winner"); err != nil {
		log.Printf("[%s] winner did not hold up: %v", c.ID, err)
		return errEscalate
	}
	return nil
}
