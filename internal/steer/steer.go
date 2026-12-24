package steer

import (
	"bufio"
	"context"
	"io"
	"log"
	"strings"
	"sync"
	"time"
)

type Hub struct {
	Save   func(line string) error
	Load   func() string
	Status func() string

	mu             sync.Mutex
	answer         chan string
	paused, replan bool
	closed         bool
}

const Help = "type a note for all agents, @card note for one. /status /pause /resume /replan"

func (h *Hub) Listen(r io.Reader) {
	s := bufio.NewScanner(r)
	for s.Scan() {
		h.Line(s.Text())
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closed = true
	if h.answer != nil {
		h.answer <- ""
		h.answer = nil
	}
}

func (h *Hub) Line(l string) {
	l = strings.TrimSpace(l)
	h.mu.Lock()
	defer h.mu.Unlock()
	// only y/n answers a prompt, anything else is still a note
	if h.answer != nil && (l == "" || l == "y" || l == "n") {
		h.answer <- l
		h.answer = nil
		return
	}
	switch {
	case l == "":
	case l == "/pause":
		h.paused = true
		log.Println("paused, /resume to go on")
	case l == "/resume":
		h.paused = false
		log.Println("resumed")
	case l == "/status" && h.Status != nil:
		log.Print("\n" + h.Status())
	case l == "/replan":
		h.replan, h.paused = true, false
		log.Println("replanning once running cards finish")
	case strings.HasPrefix(l, "/"):
		log.Println(Help)
	default:
		card, text := "", l
		if strings.HasPrefix(l, "@") {
			card, text, _ = strings.Cut(l[1:], " ")
		}
		if err := h.Save(card + "\t" + text); err != nil {
			log.Println("note not saved:", err)
			return
		}
		log.Println("noted, agents see it on their next turn")
	}
}

func (h *Hub) Notes(card string, n int) (out []string, total int) {
	if h == nil {
		return nil, n
	}
	card, _, _ = strings.Cut(card, "~")
	lines := strings.Split(strings.TrimSuffix(h.Load(), "\n"), "\n")
	if lines[0] == "" {
		return nil, 0
	}
	for _, l := range lines[min(n, len(lines)):] {
		to, text, ok := strings.Cut(l, "\t")
		if ok && (to == "" || card == "" || to == card) {
			out = append(out, text)
		}
	}
	return out, len(lines)
}

func (h *Hub) Wait(ctx context.Context) error {
	for h != nil {
		h.mu.Lock()
		p := h.paused
		h.mu.Unlock()
		if !p {
			break
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
	return ctx.Err()
}

func (h *Hub) TakeReplan(clear bool) bool {
	if h == nil {
		return false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	r := h.replan
	if clear {
		h.replan = false
	}
	return r
}

func (h *Hub) Ask(ctx context.Context) string {
	if h == nil {
		return ""
	}
	c := make(chan string, 1)
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return ""
	}
	h.answer = c
	h.mu.Unlock()
	select {
	case a := <-c:
		return a
	case <-ctx.Done():
		return ""
	}
}
