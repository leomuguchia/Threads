# Threads: architecture

Brains come and go; the thread of work does not break.

## 1. Principles
1. Models decide. Plain Go acts and enforces.
2. State lives outside the model, so any agent can be replaced.
3. Roles are separate from providers.
4. Tests judge first, models second.
5. Each developer uses their own account and keys. When a limit is hit, wait, ask for a higher one, or route to another provider.

## 2. Flow
```mermaid
flowchart TD
  U[You] --> L[Lead]
  L --> C[Task cards]
  C --> S[Scheduler]
  S --> W[Workers]
  W --> O[Organs]
  O --> T[Tests]
  T -->|fail| W
  T -->|pass| R[Reviewer, if risky]
  R -->|reject with reason| W
  R --> I[Integrator]
  I --> P[Your project]
```

## 3. Roles
| Role | Job | Needs |
|---|---|---|
| Lead (professor) | plan, write card intent, decide | strongest reasoning |
| Reviewer | check diffs against the card | strong reasoning |
| Integrator | combine work, resolve conflicts | wide context |
| Senior | multi-file tasks | good coder |
| Worker (core) | one card, one clear output | cheap, parallel |

**Role manager.** You assign a provider and model to each role, with a fallback. Nothing in the code assumes who the professor is.

| Role | Example default | Example fallback |
|---|---|---|
| Lead, reviewer, integrator | Claude | DeepSeek Pro |
| Senior | Claude Sonnet | DeepSeek Pro |
| Worker | DeepSeek Flash | an open model |

You can override by role, task or project. A manual choice always wins.

## 4. Parts and contracts
| Part | Takes | Gives |
|---|---|---|
| Brain adapter (one per API format) | context, tools | actions, token use, limit signals |
| Role manager | role, overrides | provider, model, fallback |
| Key manager | provider | key; never shown to agents or logged |
| Limit watcher | API headers, errors, your windows | go, slow down, wait until |
| Scheduler | cards, dependencies, limits, budgets | which agent runs which card, and when |
| Context builder | card | the smallest useful context |
| Eyes and hands | requests | file, search, edit and command results |
| Reflexes | every event | saves, logs, checks, stops |
| Memory | events | current state and history |
| Scoreboard | results | pass rate and cost per passed task |
| Immune system | every action | allow, ask you, or refuse |

### Task card
Goal, files owned, interfaces to respect, expected output, test that proves it, budget, role. Code fills in what it can from the code map, so the lead spends few tokens.

### Scheduler
- Runs a card when its dependencies are done and its files are free.
- Sizes the team to the live limits. One key serves many agents.
- Routes by files touched, risk and past failures.
- After 2 failed tries, moves the card up a tier. After the top tier, asks you.

### Reflexes
No model involved:
- After each change, save it. If it does not parse, keep it marked as a draft.
- Log the action and update progress.
- Run the card's test; commit only on a pass.
- Stop an agent that repeats the same failing action.
- Watch budgets and protected paths.

## 5. Handoff
Every agent, the lead included, can be replaced at any point.
- Triggers: death, full context, spent budget, long limit wait.
- The new agent gets the brief, its card, its progress, the map entries for its files, open errors and recent actions.
- Anything marked "starting" without "done" is checked first.
- A replaced lead reads the task states and decisions; it does not re-plan finished work.

## 6. Memory
```
.threads/
  brief.md          goal and rules
  map.md            each file and its job
  progress/<agent>.md   now, next, decisions and why
  log.jsonl         everything that happened
  threads.db        SQLite: task state, costs, FTS5 search
  wip.zip           the handover bundle
```
Files are the truth and the search index can be rebuilt from them. Task state lives in SQLite and is exported to progress files. Finished detail leaves progress and stays in the log.

Retrieval order: exact lookups (card, files, errors) first, then BM25 text search.

## 7. Safety and growth
- Commands run in a sandbox without API keys.
- Agents cannot edit tests that judge them, permissions or rollback.
- You choose which providers may see each project.
- An agent may propose a new organ. It joins only after tests and your approval, and the old one is kept.

## 8. Current state of the code
Threads is for any work in a folder, not only code.

Built: role and key manager (any Anthropic-format provider, fallback, manual choice), lead planning task cards, parallel scheduling with file ownership, checks, reviewer, escalation, handoff, draft-on-broken-file (Go and JSON), stuck-loop stop, limit waits, budgets, log search, WIP zip. Tested against fake brains only.

Not built: SQLite and FTS5, context builder and map, per-agent progress files, sandbox, commit per step, scoreboard, automatic routing by history, OpenAI-format adapter, web organ, self-grown organs.

## 9. Build plan
| Stage | Build | Passes when |
|---|---|---|
| 1. Survive | run with real Claude key, fix what breaks | killed mid-task, it finishes correctly |
| 2. Roles | role manager, DeepSeek adapter | the lead can be swapped by config alone |
| 3. Cards | cards, tests, reflexes | broken output never reaches the project |
| 4. Memory | SQLite, FTS5, context builder, map | search over 300k log lines takes under 1 s |
| 5. Team | scheduler, reviewer, integrator, escalation | parallel cards merge with tests passing |
| 6. Learn | scoreboard, auto routing | cost per passed task goes down |
| 7. Grow | sandbox, new organs | a proposed organ passes and can be rolled back |

## 10. Open decisions
- Review every output, or only risky and failed ones? Suggested: the second.
- Which sandbox to use for commands.
- Which open models to support first.
