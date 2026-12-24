package limit

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"sync"
	"time"
)

type Window struct {
	Span   time.Duration
	Tokens int
}

type Spend struct {
	At     time.Time
	Who    string
	Tokens int
}

type Limiter struct {
	mu      sync.Mutex
	Path    string
	Windows []Window
	Budget  int
	history []Spend
}

var ErrBudget = errors.New("task budget spent")

func (l *Limiter) Load() error {
	b, err := os.ReadFile(l.Path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	return json.Unmarshal(b, &l.history)
}

func (l *Limiter) delay(now time.Time) (d time.Duration) {
	for _, w := range l.Windows {
		total := 0
		for i := len(l.history) - 1; i >= 0; i-- {
			left := l.history[i].At.Add(w.Span).Sub(now)
			if left <= 0 {
				break
			}
			if total += l.history[i].Tokens; total >= w.Tokens {
				d = max(d, left)
				break
			}
		}
	}
	return d
}

func (l *Limiter) Spent(who string) (n int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, s := range l.history {
		if s.Who == who {
			n += s.Tokens
		}
	}
	return n
}

func (l *Limiter) Retire() {
	l.mu.Lock()
	defer l.mu.Unlock()
	for i := range l.history {
		l.history[i].Who = ""
	}
}

func (l *Limiter) Wait(ctx context.Context, who string) error {
	for {
		l.mu.Lock()
		used := 0
		for _, s := range l.history {
			if s.Who == who {
				used += s.Tokens
			}
		}
		d := l.delay(time.Now())
		l.mu.Unlock()
		if l.Budget > 0 && used >= l.Budget {
			return ErrBudget
		}
		if d == 0 {
			return nil
		}
		if err := Sleep(ctx, d); err != nil {
			return err
		}
	}
}

func (l *Limiter) Charge(who string, tokens int) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.history = append(l.history, Spend{time.Now(), who, tokens})
	b, err := json.Marshal(l.history)
	if err != nil {
		return err
	}
	return os.WriteFile(l.Path, b, 0o600)
}

func Sleep(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}
