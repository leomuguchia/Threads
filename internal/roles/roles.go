package roles

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"

	"threads/internal/brain"
)

// Format is "" for Anthropic's API or "openai" for chat completions.
type Provider struct{ URL, Env, Format string }

type Choice struct{ Provider, Model string }

type Role struct {
	Choice
	Fallback *Choice
}

type Config struct {
	Providers map[string]Provider
	Roles     map[string]Role
}

var (
	claude   = Provider{URL: "https://api.anthropic.com/v1/messages", Env: "ANTHROPIC_API_KEY"}
	deepseek = Provider{URL: "https://api.deepseek.com/anthropic/v1/messages", Env: "DEEPSEEK_API_KEY"}
)

func Demo(model string) Config {
	url, def := "https://ollama.com/v1/messages", "gpt-oss:20b"
	if os.Getenv("OLLAMA_API_KEY") == "" {
		url, def = "http://localhost:11434/v1/messages", "qwen3:4b"
		os.Setenv("OLLAMA_API_KEY", "ollama") // local ignores it
	}
	if model == "" {
		model = def
	}
	c := Config{Providers: map[string]Provider{"ollama": {URL: url, Env: "OLLAMA_API_KEY"}}, Roles: map[string]Role{}}
	for _, r := range []string{"lead", "reviewer", "senior", "worker", "rival"} {
		c.Roles[r] = Role{Choice: Choice{"ollama", model}}
	}
	return c
}

func Load(path string) (c Config, err error) {
	b, err := os.ReadFile(path)
	if err == nil {
		return c, json.Unmarshal(b, &c)
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return c, err
	}
	hasClaude, hasDeep := os.Getenv(claude.Env) != "", os.Getenv(deepseek.Env) != ""
	if !hasClaude && !hasDeep {
		return c, errors.New("set ANTHROPIC_API_KEY and/or DEEPSEEK_API_KEY, or try -demo")
	}
	opus := Choice{"claude", "claude-opus-5-6"}
	sonnet := Choice{"claude", "claude-sonnet-5-6"}
	haiku := Choice{"claude", "claude-haiku-5-5"}
	pro := Choice{"deepseek", "deepseek-v4-pro"}
	flash := Choice{"deepseek", "deepseek-flash"}

	strong, mid, worker, rival := Role{Choice: opus}, Role{Choice: sonnet}, Role{Choice: sonnet}, Role{Choice: haiku}
	switch {
	case hasClaude && hasDeep:
		strong.Fallback, mid.Fallback = &pro, &pro
		worker = Role{flash, &haiku}
	case hasDeep:
		strong, mid, worker, rival = Role{Choice: pro}, Role{Choice: pro}, Role{Choice: flash}, Role{Choice: pro}
	}
	c.Providers = map[string]Provider{"claude": claude, "deepseek": deepseek}
	c.Roles = map[string]Role{"lead": strong, "reviewer": strong, "senior": mid, "worker": worker, "rival": rival}
	return c, nil
}

func (c Config) Set(s string) error {
	role, rest, ok := strings.Cut(s, "=")
	p, m, ok2 := strings.Cut(rest, ":")
	_, known := c.Roles[role]
	_, has := c.Providers[p]
	if !ok || !ok2 || !known || !has {
		return fmt.Errorf("want role=provider:model, got %q", s)
	}
	c.Roles[role] = Role{Choice: Choice{p, m}}
	return nil
}

func (c Config) Brain(role string, fallback bool) (brain.Brain, error) {
	r, ok := c.Roles[role]
	if !ok {
		return nil, fmt.Errorf("unknown role %q", role)
	}
	ch := r.Choice
	if fallback && r.Fallback != nil {
		ch = *r.Fallback
	}
	p := c.Providers[ch.Provider]
	key := os.Getenv(p.Env)
	if key == "" {
		return nil, fmt.Errorf("%s: set the key for provider %q (%s)", role, ch.Provider, p.Env)
	}
	switch p.Format {
	case "", "anthropic":
		return brain.Claude{URL: p.URL, Key: key, Model: ch.Model}, nil
	case "openai":
		return brain.OpenAI{URL: p.URL, Key: key, Model: ch.Model}, nil
	}
	return nil, fmt.Errorf("provider %q: unknown format %q", ch.Provider, p.Format)
}
