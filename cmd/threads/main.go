package main

import (
	"context"
	"encoding/json"
	"flag"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"threads/internal/body"
	"threads/internal/limit"
	"threads/internal/memory"
	"threads/internal/organs"
	"threads/internal/roles"
	"threads/internal/steer"
	"threads/internal/tui"
)

func main() {
	dir := flag.String("dir", "", "project folder to work in (required)")
	workers := flag.Int("workers", 2, "most agents at once")
	budget := flag.Int("budget", 300_000, "tokens per task")
	window := flag.Int("window", 1_000_000, "tokens per rolling 5 hours")
	conf, _ := os.UserConfigDir()
	rolesPath := flag.String("roles", filepath.Join(conf, "threads", "roles.json"), "role config, keep it outside the project")
	race := flag.Bool("race", false, "two models per worker card, cheapest pass wins")
	replan := flag.Bool("replan", false, "ignore the saved plan for this goal")
	demo := flag.Bool("demo", false, "run on Ollama only, no Claude or DeepSeek key")
	demoModel := flag.String("demo-model", "", "Ollama model for -demo")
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
	if saved := strings.TrimSpace(mem.Read("brief.md")); saved != "" {
		if goal != "" && goal != saved {
			log.Fatalf("unfinished goal in this folder: %q (delete .threads/brief.md and plan.json to start another)", saved)
		}
		goal = saved
	} else if goal == "" {
		log.Fatal("give a goal")
	}
	lim := &limit.Limiter{Path: mem.Path("usage.json"), Budget: *budget, Windows: []limit.Window{{Span: 5 * time.Hour, Tokens: *window}}}
	if err := lim.Load(); err != nil {
		log.Fatal(err)
	}
	if mem.Read("brief.md") == "" {
		lim.Retire()
		if err := mem.Append("brief.md", goal); err != nil {
			log.Fatal(err)
		}
	}
	planFile := "plans/" + body.Key(goal) + ".json"
	if old := mem.Read(planFile); old != "" && mem.Read("plan.json") == "" && !*replan {
		var tasks []body.Task
		if err := json.Unmarshal([]byte(old), &tasks); err != nil {
			log.Fatal(err)
		}
		for i := range tasks {
			tasks[i].Done = false
		}
		b, _ := json.Marshal(tasks)
		if err := os.WriteFile(mem.Path("plan.json"), b, 0o600); err != nil {
			log.Fatal(err)
		}
		log.Println("reusing the saved plan")
	}
	var cfg roles.Config
	var err error
	if *demo {
		cfg = roles.Demo(*demoModel)
		log.Println("demo mode:", cfg.Providers["ollama"].URL)
	} else if cfg, err = roles.Load(*rolesPath); err != nil {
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
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	box := organs.Sandboxed(*dir)
	if !box {
		log.Println("no working bwrap: commands ask first and run unsandboxed")
	}
	// stops same-user processes reading our keys from /proc
	syscall.Syscall(syscall.SYS_PRCTL, syscall.PR_SET_DUMPABLE, 0, 0)
	if mem.Read("plan.json") == "" {
		os.Remove(mem.Path("steer.md"))
	}
	hub := &steer.Hub{
		Save: func(l string) error { return mem.Append("steer.md", l) },
		Load: func() string { return mem.Read("steer.md") },
		Status: func() string {
			var tasks []body.Task
			if json.Unmarshal([]byte(mem.Read("plan.json")), &tasks) != nil {
				return "still planning"
			}
			return body.Cards(tasks)
		},
	}
	ui := tui.Open()
	if ui != nil {
		log.SetOutput(ui)
		go ui.Listen(hub.Line)
	} else {
		go hub.Listen(os.Stdin)
	}
	log.Println(steer.Help)
	t := &body.Threads{
		Hub:     hub,
		Body:    &organs.Body{Mem: mem, Hub: hub, Box: box},
		Limit:   lim,
		Brains:  cfg.Brain,
		Workers: *workers, HandoffAt: 120_000, Race: *race,
	}
	if *race && (!box || cfg.Roles["rival"].Model == "") {
		log.Fatal("-race needs bwrap and a rival role")
	}
	err = t.Run(ctx, goal)
	if ui != nil {
		ui.Close()
		log.SetOutput(os.Stderr)
	}
	log.Print("scoreboard\n" + body.Board(mem.Read("score.jsonl")))
	if err != nil {
		log.Fatal(err)
	}
	if err := os.MkdirAll(mem.Path("plans"), 0o700); err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile(mem.Path(planFile), []byte(mem.Read("plan.json")), 0o600); err != nil {
		log.Fatal(err)
	}
	// done, free the folder for a new goal
	for _, f := range []string{"brief.md", "plan.json"} {
		if err := os.Rename(mem.Path(f), mem.Path("last-"+f)); err != nil {
			log.Fatal(err)
		}
	}
	log.Println("all tasks done")
}
