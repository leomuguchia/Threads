# Threads
Brains come and go; the thread of work does not break. For any work done in a folder:
code, writing, data, organizing files. Design and plan: [ARCHITECTURE.md](ARCHITECTURE.md).

## Run
    export ANTHROPIC_API_KEY=...
    export DEEPSEEK_API_KEY=...    # optional; workers then use DeepSeek
    go run ./cmd/threads -dir ~/demo "write a three-day study plan as separate Markdown files"
    go run ./cmd/threads -dir ~/demo -role worker=claude:claude-sonnet-5-6 "..."
Resume with only -dir. Change roles in roles.json (see roles.example.json).

Commands and checks ask first and are not sandboxed.

