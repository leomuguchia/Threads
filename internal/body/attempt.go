package body

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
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

func (t *Threads) attempt(ctx context.Context, goal string, c Task) error {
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
	}
	// snapshot before work, to test a habit against
	pre := t.Body.Mem.Path("pre/" + Key(c.ID, habitName(c)))
	if _, err := os.Stat(pre); err != nil {
		if err := organs.Clone(t.Body.Mem.Root, pre); err != nil {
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

func trial(ctx context.Context, src, script, check string) (dir string, err error) {
	if dir, err = os.MkdirTemp("", "threads-"); err != nil {
		return
	}
	if err = organs.Clone(src, dir); err != nil {
		return
	}
	if script != "" {
		if err = organs.Try(ctx, dir, script); err != nil {
			return dir, fmt.Errorf("script: %w", err)
		}
	}
	if err = organs.Try(ctx, dir, check); err != nil {
		err = fmt.Errorf("check: %w", err)
	}
	return
}

func (t *Threads) replay(ctx context.Context, c Task, script string) error {
	dir, err := trial(ctx, t.Body.Mem.Root, script, c.Check)
	defer os.RemoveAll(dir)
	if err != nil {
		return err
	}
	t.Body.Grant(c.ID, c.Files)
	return t.Body.Take(c.ID, t.copyBody(dir), c.Files)
}

var habitTool = brain.Tool{Name: "habit", Description: "Save a script that redoes this card.", Schema: json.RawMessage(`{"type":"object","properties":{"script":{"type":"string","description":"POSIX sh, or empty"}},"required":["script"]}`)}

const askHabit = `The card passed. Call habit with a POSIX sh script, run from the project root without network, that produces this card's files from the project's current inputs, so it still works when the inputs change. Do not just paste the finished output. If the work needs judgment, pass an empty script.`

func (t *Threads) learn(ctx context.Context, c Task, pre string, trace []brain.Message) error {
	if len(trace) == 0 {
		return nil
	}
	dir, err := trial(ctx, pre, "", c.Check)
	os.RemoveAll(dir)
	if err == nil {
		return errors.New("check passes without any work, it proves nothing")
	}
	b, err := t.Brains(c.Role, c.Fallback)
	if err != nil {
		return err
	}
	// same tools up front so the prompt cache hits
	tools := append(append([]brain.Tool{}, organs.Tools...), habitTool)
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
		dir, err := trial(ctx, pre, h.Script, c.Check)
		os.RemoveAll(dir)
		if err != nil {
			return fmt.Errorf("script did not hold up: %w", err)
		}
		if err := os.MkdirAll(t.Body.Mem.Path("habits"), 0o700); err != nil {
			return err
		}
		log.Printf("[%s] habit saved: .threads/%s", c.ID, habitName(c))
		return os.WriteFile(t.Body.Mem.Path(habitName(c)), []byte(h.Script), 0o600)
	}
	return nil
}

func (t *Threads) copyBody(dir string) *organs.Body {
	return &organs.Body{Mem: t.Body.Mem.At(dir), Box: true}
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
		if err := organs.Clone(t.Body.Mem.Root, dir); err != nil {
			return err
		}
		r := &rs[i]
		sub := *t
		sub.Body = t.copyBody(dir)
		if err := os.MkdirAll(sub.Body.Mem.Path(""), 0o700); err != nil {
			return err
		}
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
	return t.Body.Take(c.ID, rs[win].t.Body, c.Files)
}
