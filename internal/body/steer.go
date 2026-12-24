package body

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"threads/internal/brain"
)

func said(notes []string) string {
	if len(notes) == 0 {
		return ""
	}
	return "\nNotes from the user, these override the card:\n- " + strings.Join(notes, "\n- ")
}

func (t *Threads) steered(card string) bool {
	n, _ := t.Hub.Notes(card, 0)
	return len(n) > 0
}

func (t *Threads) revise(ctx context.Context, goal string, tasks []Task) ([]Task, error) {
	var kept, open []Task
	used := map[string]bool{}
	for _, x := range tasks {
		if x.Done {
			kept, used[x.ID] = append(kept, x), true
		} else {
			open = append(open, x)
		}
	}
	lead, err := t.Brains("lead", false)
	if err != nil {
		return nil, err
	}
	files, err := t.Body.Do(ctx, "plan", "list", json.RawMessage("{}"))
	if err != nil {
		return nil, err
	}
	done, _ := json.Marshal(kept)
	todo, _ := json.Marshal(open)
	notes, _ := t.Hub.Notes("", 0)
	ask := fmt.Sprintf("Goal: %s%s\nDone cards: %s\nUnfinished cards: %s\nFiles:\n%s", goal, said(notes), done, todo, files)
	r, err := t.think(ctx, lead, "replan", "Revise the unfinished cards to follow the user's notes. Call plan with only the cards still to do, using ids not used by done cards. To change finished work, add a new card.",
		[]brain.Message{{Role: "user", Content: ask}}, []brain.Tool{planTool})
	if err != nil {
		return nil, err
	}
	for _, b := range r.Blocks {
		if b.Type != "tool_use" || b.Name != "plan" {
			continue
		}
		var p struct{ Tasks []Task }
		if err := json.Unmarshal(b.Input, &p); err != nil {
			return nil, err
		}
		for _, x := range p.Tasks {
			if used[x.ID] {
				return nil, fmt.Errorf("lead reused card id %q", x.ID)
			}
		}
		if len(p.Tasks) > 0 {
			return append(kept, p.Tasks...), nil
		}
	}
	return nil, errors.New("lead gave no new cards")
}
