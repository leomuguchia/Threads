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
	"threads/internal/history"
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
	web := flag.Bool("web", false, "let agents fetch web pages without asking")
	editTests := flag.Bool("edit-tests", false, "let cards change existing tests")
	drop := flag.Bool("drop", false, "abandon the unfinished goal in this folder")
	rollback := flag.String("rollback", "", "undo the last version of a grown organ, then exit")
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
	if *rollback != "" {
		if err := organs.Rollback(mem, *rollback); err != nil {
			log.Fatal(err)
		}
		return
	}
	if *drop {
		if err := body.SaveTasks(mem, nil); err != nil {
			log.Fatal(err)
		}
		for _, f := range []string{"brief.md", "plan.json", "steer.md", "work", "pre", "progress"} {
			if err := os.RemoveAll(mem.Path(f)); err != nil {
				log.Fatal(err)
			}
		}
	}
	if saved := strings.TrimSpace(mem.Read("brief.md")); saved != "" {
		if goal != "" && goal != saved {
			log.Fatalf("unfinished goal in this folder: %q (add -drop to abandon it)", saved)
		}
		goal = saved
	} else if goal == "" {
		log.Fatal("give a goal")
	}
	lim := &limit.Limiter{Mem: mem, Budget: *budget, Windows: []limit.Window{{Span: 5 * time.Hour, Tokens: *window}}}
	if err := lim.Load(); err != nil {
		log.Fatal(err)
	}
	if mem.Read("brief.md") == "" {
		if err := lim.Retire(); err != nil {
			log.Fatal(err)
		}
		// left from an earlier goal
		for _, f := range []string{"work", "pre", "progress"} {
			if err := os.RemoveAll(mem.Path(f)); err != nil {
				log.Fatal(err)
			}
		}
		if err := mem.Append("brief.md", goal); err != nil {
			log.Fatal(err)
		}
	}
	planFile := "plans/" + body.Key(goal) + ".json"
	tasks, err := body.LoadTasks(mem)
	if err != nil {
		log.Fatal(err)
	}
	if old := mem.Read(planFile); old != "" && len(tasks) == 0 && !*replan {
		if err := json.Unmarshal([]byte(old), &tasks); err != nil {
			log.Fatal(err)
		}
		for i := range tasks {
			tasks[i].Done = false
		}
		if err := body.SaveTasks(mem, tasks); err != nil {
			log.Fatal(err)
		}
		log.Println("reusing the saved plan")
	}
	var cfg roles.Config
	if *demo {
		cfg = roles.Demo(*demoModel)
		log.Println("demo mode:", cfg.Providers["ollama"].URL)
	} else if cfg, err = roles.Load(*rolesPath); err != nil {
		log.Fatal(err)
	}
	manual := map[string]bool{}
	for _, p := range picks {
		if err := cfg.Set(p); err != nil {
			log.Fatal(err)
		}
		name, _, _ := strings.Cut(p, "=")
		manual[name] = true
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
	if len(tasks) == 0 {
		os.Remove(mem.Path("steer.md"))
	}
	hub := &steer.Hub{
		Save: func(l string) error { return mem.Append("steer.md", l) },
		Load: func() string { return mem.Read("steer.md") },
		Status: func() string {
			tasks, err := body.LoadTasks(mem)
			if err != nil || len(tasks) == 0 {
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
	past, err := history.Open(*dir)
	if err != nil {
		log.Println("no step history:", err)
	}
	t := &body.Threads{
		Hub:     hub,
		History: past,
		Manual:  manual,
		Body:    &organs.Body{Mem: mem, Hub: hub, Box: box, Web: *web, EditTests: *editTests},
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
	scores, serr := mem.Scores()
	if serr != nil {
		log.Println(serr)
	}
	log.Print("scoreboard\n" + body.Board(scores))
	if err != nil {
		log.Fatal(err)
	}
	if tasks, err = body.LoadTasks(mem); err != nil {
		log.Fatal(err)
	}
	plan, err := json.Marshal(tasks)
	if err != nil {
		log.Fatal(err)
	}
	if err := mem.Write(planFile, string(plan)); err != nil {
		log.Fatal(err)
	}
	// done, free the folder for a new goal
	if err := body.SaveTasks(mem, nil); err != nil {
		log.Fatal(err)
	}
	if err := os.Rename(mem.Path("brief.md"), mem.Path("last-brief.md")); err != nil {
		log.Fatal(err)
	}
	log.Println("all tasks done")
}
