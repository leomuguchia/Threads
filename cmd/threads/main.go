package main

import (
	"bufio"
	"context"
	"flag"
	"log"
	"os"
	"os/signal"
	"strings"
	"time"

	"threads/internal/body"
	"threads/internal/limit"
	"threads/internal/memory"
	"threads/internal/organs"
	"threads/internal/roles"
)

func main() {
	dir := flag.String("dir", "", "project folder to work in (required)")
	workers := flag.Int("workers", 2, "most agents at once")
	budget := flag.Int("budget", 300_000, "tokens per task")
	window := flag.Int("window", 1_000_000, "tokens per rolling 5 hours")
	var picks []string
	flag.Func("role", "manual choice, role=provider:model (repeatable)", func(s string) error { picks = append(picks, s); return nil })
	flag.Parse()
	goal := strings.Join(flag.Args(), " ")
	if *dir == "" {
		log.Fatal(`usage: threads -dir ~/project "goal"`)
	}
	mem := &memory.Store{Root: *dir}
	if err := os.MkdirAll(mem.Path(""), 0o700); err != nil {
		log.Fatal(err)
	}
	// The goal is saved, so a restart needs only -dir.
	if saved := strings.TrimSpace(mem.Read("brief.md")); saved != "" {
		if goal != "" && goal != saved {
			log.Fatalf("unfinished goal in this folder: %q (delete .threads/brief.md and plan.json to start another)", saved)
		}
		goal = saved
	} else if goal == "" {
		log.Fatal("give a goal")
	} else if err := mem.Append("brief.md", goal); err != nil {
		log.Fatal(err)
	}
	cfg, err := roles.Load("roles.json")
	if err != nil {
		log.Fatal(err)
	}
	for _, p := range picks {
		if err := cfg.Set(p); err != nil {
			log.Fatal(err)
		}
	}
	for name, r := range cfg.Roles {
		log.Printf("role %s: %s %s", name, r.Provider, r.Model)
	}
	lim := &limit.Limiter{Path: mem.Path("usage.json"), Budget: *budget, Windows: []limit.Window{{Span: 5 * time.Hour, Tokens: *window}}}
	if err := lim.Load(); err != nil {
		log.Fatal(err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	t := &body.Threads{
		Body:    &organs.Body{Mem: mem, In: bufio.NewReader(os.Stdin)},
		Limit:   lim,
		Brains:  cfg.Brain,
		Workers: *workers, HandoffAt: 120_000,
	}
	if err := t.Run(ctx, goal); err != nil {
		log.Fatal(err)
	}
	log.Println("all tasks done")
}
