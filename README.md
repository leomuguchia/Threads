# Threads
Brains come and go; the thread of work does not break. For any work done in a folder:
code, writing, data, organizing files. Design and plan: [ARCHITECTURE.md](ARCHITECTURE.md).

## Demo mode (Ollama)
Free, on your machine:

    ollama pull qwen3:4b
    OLLAMA_CONTEXT_LENGTH=32768 ollama serve    # separate terminal
    go run ./cmd/threads -demo -dir ~/demo "write a three-day study plan as separate Markdown files"

With OLLAMA_API_KEY set, -demo uses Ollama Cloud instead (billed by Ollama). Pick a model with -demo-model.
Small models may plan badly: demo mode shows how Threads works, not its quality.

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

