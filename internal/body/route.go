package body

import (
	"encoding/json"
	"path/filepath"
	"slices"
)

var rank = map[string]int{"worker": 0, "senior": 1, "lead": 2}

// route starts a card higher when history says the planned role will likely fail.
// It never moves a card down, and a role you picked by hand stays.
func (t *Threads) route(c Task, lines []string) (string, string) {
	if t.Manual[c.Role] || up[c.Role] == "" {
		return c.Role, ""
	}
	if c.Role == "worker" && c.Check == "" && c.Review {
		return "senior", "risky and no check"
	}
	var history []entry
	for _, l := range lines {
		var e entry
		if json.Unmarshal([]byte(l), &e) == nil && e.Who != "habit" {
			history = append(history, e)
		}
	}
	// the latest result per role on any of these files
	last := map[string]bool{}
	for _, e := range history {
		if slices.ContainsFunc(e.Files, func(f string) bool {
			return slices.ContainsFunc(c.Files, func(g string) bool { return filepath.Clean(f) == filepath.Clean(g) })
		}) {
			last[e.Role] = e.Pass
		}
	}
	role, why := c.Role, ""
	for r, pass := range last {
		if _, ok := rank[r]; ok && !pass && up[r] != "" && rank[up[r]] > rank[role] {
			role, why = up[r], "failed on these files before"
		}
	}
	if why != "" {
		return role, why
	}
	// the last 10 tries of this role
	n, passed := 0, 0
	for i := len(history) - 1; i >= 0 && n < 10; i-- {
		if history[i].Role == c.Role {
			n++
			if history[i].Pass {
				passed++
			}
		}
	}
	if n >= 6 && passed*2 < n {
		return up[c.Role], "this role passes under half its cards"
	}
	return c.Role, ""
}
