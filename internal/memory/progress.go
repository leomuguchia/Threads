package memory

import (
	"crypto/sha256"
	"fmt"
	"os"
	"strings"
)

// agentFile keeps model-chosen card ids from naming paths.
func agentFile(agent string) string {
	ok := agent != "" && len(agent) < 60 && strings.Trim(agent, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_-~") == ""
	if !ok {
		agent = fmt.Sprintf("%x", sha256.Sum256([]byte(agent)))[:16]
	}
	return "progress/" + agent + ".md"
}

func (s *Store) Note(agent, line string) error {
	return s.Append(agentFile(agent), "- "+strings.ReplaceAll(line, "\n", " "))
}

func (s *Store) Progress(agent string) string { return s.Read(agentFile(agent)) }

// Unfinished lists files marked starting without a later done.
func (s *Store) Unfinished(agent string) (out []string) {
	var order []string
	open := map[string]bool{}
	for _, l := range strings.Split(s.Progress(agent), "\n") {
		if p, ok := strings.CutPrefix(l, "- starting "); ok {
			order, open[p] = append(order, p), true
		} else if p, ok := strings.CutPrefix(l, "- done "); ok {
			open[p] = false
		}
	}
	for _, p := range order {
		if open[p] {
			out, open[p] = append(out, p), false
		}
	}
	return out
}

// Finish moves a passed card out of progress. The detail stays in the log.
func (s *Store) Finish(agent, summary string) error {
	if p := s.Progress(agent); p != "" {
		if err := s.Log(agent, "progress", p); err != nil {
			return err
		}
		if err := os.Remove(s.Path(agentFile(agent))); err != nil {
			return err
		}
	}
	return s.Append("progress/done.md", "- ["+agent+"] "+strings.ReplaceAll(summary, "\n", " "))
}
