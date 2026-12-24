# Threads
Brains come and go; the thread of work does not break. For any work done in a folder:
code, writing, data, organizing files. Design and plan: [ARCHITECTURE.md](ARCHITECTURE.md).

## Build
Needs Go, a C compiler (`sudo apt install build-essential`) and git. SQLite search needs a build tag, set once:

    go env -w GOFLAGS=-tags=sqlite_fts5

## Demo mode (Ollama)
Free, on your machine:

    ollama pull qwen3:4b
    OLLAMA_CONTEXT_LENGTH=32768 ollama serve    # separate terminal
    go run ./cmd/threads -demo -dir ~/demo "write a three-day study plan as separate Markdown files"

With OLLAMA_API_KEY set, -demo uses Ollama Cloud instead (billed by Ollama). Pick a model with -demo-model.
Plan quality depends on the model you pick.

## What reaches your project
Each card works in its own copy under `.threads/work/`. Files are copied back only after the check and review pass.
A failed card leaves its copy there for you to read.

- Existing tests are locked. `-edit-tests` allows changing them.
- `-web` lets agents fetch pages without asking. Otherwise each URL needs your y.
- A new organ needs your y. `-rollback name` undoes its last version.
- `-drop` abandons an unfinished goal.
- History: `git --git-dir=~/demo/.threads/git log --all --oneline`

## Other models
Add `"format": "openai"` to a provider for chat completions APIs (see roles.example.json), then:

    export OPENAI_API_KEY=...
    go run ./cmd/threads -dir ~/demo -role worker=openai:MODEL "..."

`-role` needs the provider in your roles.json.

## Steering
Type at the `>` line while it runs:
- any text: a note to all agents, read on their next turn
- `@card text`: a note to one card
- `/status`, `/pause`, `/resume`
- `/replan`: the lead rewrites unfinished cards using your notes. Use it when a note changes what a check expects.

Steered cards neither use nor save habits. Ctrl-C stops.

## Run
    export ANTHROPIC_API_KEY=...    # and/or
    export DEEPSEEK_API_KEY=...
    go run ./cmd/threads -dir ~/demo "..."
    go run ./cmd/threads -dir ~/demo -role worker=claude:claude-sonnet-5-6 "..."
Resume with only -dir (add -demo again for a demo run). Other models that speak Anthropic's format go in roles.json.

With bubblewrap installed, commands and checks run without asking: no network, no home folder, project read-only.
Without it they ask first and are not sandboxed. Linux only.

Roles live in ~/.config/threads/roles.json (or -roles).

