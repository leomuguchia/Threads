// Package roles is the role manager and key manager: which provider and model does which job.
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

// Provider is any service that speaks the Anthropic Messages format.
type Provider struct{ URL, Env string }

type Choice struct{ Provider, Model string }

type Role struct {
	Choice
	Fallback *Choice
}

type Config struct {
	Providers map[string]Provider
	Roles     map[string]Role
}

// Load reads roles.json, or picks defaults from the keys you have set.
func Load(path string) (c Config, err error) {
	b, err := os.ReadFile(path)
	if err == nil {
		return c, json.Unmarshal(b, &c)
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return c, err
	}
	c.Providers = map[string]Provider{
		"claude":   {"https://api.anthropic.com/v1/messages", "ANTHROPIC_API_KEY"},
		"deepseek": {"https://api.deepseek.com/anthropic/v1/messages", "DEEPSEEK_API_KEY"},
	}
	strong := Role{Choice: Choice{"claude", "claude-opus-5-6"}}
	mid := Role{Choice: Choice{"claude", "claude-sonnet-5-6"}}
	worker := mid
	if os.Getenv("DEEPSEEK_API_KEY") != "" {
		worker = Role{Choice{"deepseek", "deepseek-flash"}, &Choice{"claude", "claude-haiku-5-5"}}
	}
	c.Roles = map[string]Role{"lead": strong, "reviewer": strong, "senior": mid, "worker": worker}
	return c, nil
}

// Set applies a manual choice such as "worker=deepseek:deepseek-v4-pro".
func (c Config) Set(s string) error {
	role, rest, ok := strings.Cut(s, "=")
	p, m, ok2 := strings.Cut(rest, ":")
	if _, known := c.Roles[role]; !ok || !ok2 || !known {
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
	return brain.Claude{URL: p.URL, Key: key, Model: ch.Model}, nil
}
