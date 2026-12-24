package body

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"time"

	"threads/internal/brain"
)

type entry struct {
	Who    string   `json:"who"`
	Pass   bool     `json:"pass"`
	Tokens int      `json:"tokens"`
	Secs   float64  `json:"secs"`
	Role   string   `json:"role"`
	Files  []string `json:"files"`
}

func (t *Threads) score(c Task, who string, pass bool, tokens int, start time.Time) {
	b, _ := json.Marshal(entry{who, pass, tokens, time.Since(start).Seconds(), c.Role, c.Files})
	if err := t.Body.Mem.AddScore(string(b)); err != nil {
		log.Printf("[%s] score not saved: %v", c.ID, err)
	}
}

func (t *Threads) scored(ctx context.Context, goal string, c Task, in *Threads) error {
	who, sub := c.Role, *in
	sub.Brains = func(role string, fallback bool) (brain.Brain, error) {
		b, err := in.Brains(role, fallback)
		if m, ok := b.(brain.Named); ok && role == c.Role && m.ModelName() != "" {
			who = m.ModelName()
		}
		return b, err
	}
	start, before := time.Now(), t.Limit.Spent(c.ID)
	err := sub.work(ctx, goal, c)
	if !errors.Is(err, errHandoff) {
		ranked := c
		if err != nil && !errors.Is(err, errEscalate) {
			ranked.Role = "" // died, which says nothing about the role
		}
		t.score(ranked, who, err == nil, t.Limit.Spent(c.ID)-before, start)
	}
	return err
}

func Board(lines []string) string {
	type sum struct{ n, pass, tokens int }
	m := map[string]*sum{}
	var names []string
	for _, l := range lines {
		var e entry
		if json.Unmarshal([]byte(l), &e) != nil {
			continue
		}
		s := m[e.Who]
		if s == nil {
			s = &sum{}
			m[e.Who], names = s, append(names, e.Who)
		}
		s.n, s.tokens = s.n+1, s.tokens+e.Tokens
		if e.Pass {
			s.pass++
		}
	}
	slices.Sort(names)
	out := fmt.Sprintf("%-24s %6s %6s %12s\n", "who", "tries", "passed", "tokens/pass")
	for _, n := range names {
		s, per := m[n], "-"
		if s.pass > 0 {
			per = fmt.Sprint(s.tokens / s.pass)
		}
		out += fmt.Sprintf("%-24s %6d %6d %12s\n", n, s.n, s.pass, per)
	}
	return out
}
