# khoai-featguard-mcp

An automatic Feature Dependency & Invariants MCP Server that prevents AI coding agents from breaking existing features or silently overwriting cross-module logic.

## Why this exists

Syntax checks, AST tools, and tests can find many code-level problems, but they do not tell an agent which feature owns a file, what other features depend on it, or which behavior must remain true. Feature Guard records that semantic context as feature nodes, dependencies, and strict invariants.

The server creates `.featguard/graph.json`, starter system-wide `.featguard/use-case.puml` and `.featguard/class.puml` diagrams, and an `activities/` directory automatically in the target repository. Each use case gets its own `.featguard/activities/<slug>.puml`. It needs no database or hosted service for storage. Commit **`graph.json`, the two system diagrams, and all activity diagrams to Git** so they are reviewed with the code. After an edit, `finalize_check` compares staged, unstaged, renamed, deleted, and untracked Git paths with the feature nodes updated in the current session. It reports paths missing from the updated graph or still listed after deletion or rename. Feature Guard's graph, UML files, and lock file are excluded from that code-path comparison.

Feature Guard surfaces invariants and enforces graph consistency; it does not prove that changed code satisfies an invariant. Keep running the project's tests and reviewing behavior.

## How it works

```mermaid
sequenceDiagram
    actor Developer
    participant Agent as Codex
    participant Guard as Feature Guard MCP
    participant Git as Git worktree
    Developer->>Agent: Request a code change
    Agent->>Guard: inspect_context(paths, feature_ids, max_hops)
    Guard-->>Agent: Owners, invariants, diagrams, confirmation_policy
    alt Existing behavior, public contract, invariant, or flow must change
        Agent->>Developer: Summarize affected features, current versus proposed behavior, and downstream dependents; ask for confirmation
        Developer-->>Agent: Explicit approval before source edits
    else Additive change preserves existing behavior and invariants
        Agent->>Agent: Proceed with existing behavior preserved
    end
    opt Graph is empty
        Guard-->>Agent: Scan repository and register initial features
        Agent->>Guard: upsert_feature for each discovered feature
    end
    Agent->>Git: Edit code while preserving invariants
    Agent->>Guard: upsert_feature for every changed feature
    Agent->>Guard: upsert_uml to sync reviewed diagrams
    Agent->>Guard: finalize_check
    Guard->>Git: Read git status and staged/unstaged git diff
    alt Graph drift
        Guard-->>Agent: Actionable paths and feature updates needed
        Agent->>Guard: upsert_feature with corrected graph entries
        Agent->>Guard: Retry finalize_check
    else Graph synchronized
        Guard-->>Agent: Session may complete
    end
```

**Change Gate (Mandatory Confirmation).** After `inspect_context`, never silently modify existing functionality, public interfaces or schemas, documented invariants, or Use Case or Activity flows. Additive changes that preserve all existing feature behaviors and invariants may proceed directly. If the request requires changing an existing feature, invariant, public contract, or flow, stop before editing source files. Tell the user which features are affected, how existing behavior or invariants differ from the proposed change, and which downstream dependents are impacted. Proceed only after explicit user approval, then call `upsert_feature` and `upsert_uml` to reflect the approved change.

For an existing repository, server startup creates an empty graph and valid starter Use Case and Class diagrams if needed. On load, it renames legacy `.featguard/01-use-case.puml` and `.featguard/03-class.puml` to the new filenames when those new files are absent, preserving their contents. `inspect_context` returns those diagrams, all activity slugs, and matching Activity diagram contents; it returns all activities when there are five or fewer. Register initial features with `upsert_feature`, replace placeholders and add per-use-case workflows with `upsert_uml`, then commit the files in `.featguard/`. Non-placeholder content from the legacy `.featguard/02-activity.puml` is migrated to `activities/legacy-workflow.puml` on load. A dependency ID must already exist when a feature is upserted; for mutual dependencies, register both nodes first and then update their `depends_on` lists. The graph permits cycles, and traversal remains cycle-safe.

Feature paths are stored as clean repository-relative slash paths. An upsert rejects paths outside the repository or files that do not exist. Remove deleted or renamed-away paths from the feature's `files` list.

## Installation and build

Requires **Go 1.25+** and **Git**. `make` is needed for the Makefile targets.

```sh
git clone https://github.com/khoai-tay-lab/khoai-featguard-mcp.git
cd khoai-featguard-mcp
make build                           # bin/khoai-featguard
make test                            # go test -race ./...
make install                         # ~/.local/bin/khoai-featguard
go install ./cmd/khoai-featguard     # installs to GOBIN or GOPATH/bin
```

`make install` builds and copies the binary to `~/.local/bin/khoai-featguard`. Add `~/.local/bin` to your `PATH` if needed. To cross-compile from a POSIX shell, run:

```sh
mkdir -p bin
GOOS=linux   GOARCH=amd64 go build -o bin/khoai-featguard-linux-amd64        ./cmd/khoai-featguard
GOOS=darwin  GOARCH=arm64 go build -o bin/khoai-featguard-darwin-arm64       ./cmd/khoai-featguard
GOOS=windows GOARCH=amd64 go build -o bin/khoai-featguard-windows-amd64.exe ./cmd/khoai-featguard
```

Run the binary in the repository whose graph you want to maintain: `khoai-featguard --repo-root /absolute/path/to/target-repository`. The flag defaults to the current working directory. The server speaks MCP over stdin and stdout; start it through an MCP client for normal use.

## Local graph visualizer

Run the optional browser dashboard from the target repository:

```sh
khoai-featguard --ui
# Open http://127.0.0.1:8765
```

Use `--repo-root /absolute/path/to/repository` to view another repository and `--port 9000` to choose a different loopback port. The four tabs show the interactive **Feature Graph**, system-wide **Use Case** and **Class** diagrams, and a selectable **Activity Diagram** for each use case. Use the Activity dropdown or Previous/Next buttons to switch workflows. The active view refreshes every three seconds, including new, edited, or deleted activity files. Click a feature to inspect its files and invariants; use **View source** and **Copy source** on a UML tab to read its PlantUML text offline.

The browser loads Vis Network from a CDN and sends the UML source encoded in SVG image URLs to Kroki, falling back to the PlantUML server. SVG rendering therefore needs internet access and shares diagram text with those services; the raw source view stays available offline. Running without `--ui` continues to serve MCP over stdio.

## Setup with Codex (CLI and VS Code)

Add this STDIO server to `~/.codex/config.toml` and replace **both absolute paths**. Point `--repo-root` at the Git repository Codex will edit:

```toml
[mcp_servers.khoai-featguard]
command = "/absolute/path/to/khoai-featguard-mcp/bin/khoai-featguard"
args = ["--repo-root", "/absolute/path/to/target-repository"]
```

Run `codex mcp list` to confirm registration. In the Codex CLI, `/mcp` shows active servers. The Codex VS Code extension shares the same MCP configuration; open its **MCP servers** menu and restart the extension after changing the file. For separate target repositories, use a distinct named server entry and repo root for each, or put the entry in a trusted project's `.codex/config.toml`. See the [Codex MCP setup guide](https://learn.chatgpt.com/docs/extend/mcp?surface=cli).

Copy the agent workflow into the **target repository root** before starting a new Codex session:

```sh
cp /absolute/path/to/khoai-featguard-mcp/templates/AGENTS.md /absolute/path/to/target-repository/AGENTS.md
```

If that repository already has an `AGENTS.md`, merge the [template](templates/AGENTS.md) into it instead of overwriting its instructions. Codex reads repository `AGENTS.md` files at session start; see the [Codex guidance reference](https://learn.chatgpt.com/docs/agent-configuration/agents-md). Commit `AGENTS.md`, `.featguard/graph.json`, the two system diagrams, and `.featguard/activities/*.puml`; add `.featguard/graph.lock` to the target repository's `.gitignore`.

For `khoai-llm`, keep its root `AGENTS.md` synchronized with the template when these rules change:

```sh
cp /absolute/path/to/khoai-featguard-mcp/templates/AGENTS.md /absolute/path/to/khoai-llm/AGENTS.md
```

The rules require `upsert_uml` after the last `upsert_feature`; a session cannot pass `finalize_check` until that UML sync call succeeds.

## Bootstrapping an Existing Repository
```text
Perform a complete architectural bootstrap of this repository using the `khoai-featguard` MCP tools. Do not modify any source code or documentation files—only populate and verify `.featguard/graph.json` and the PlantUML diagrams in `.featguard/`.

Follow these exact steps:
1. Call `inspect_context` first to initialize the session baseline.
2. Read `README.md`, build/dependency manifests, configuration files, and scan the repository directory tree and core source files to understand the project's purpose, modules, architecture, and runtime workflows.
3. Register all core features in English using `upsert_feature`:
   - Group related source files into cohesive feature nodes and map every real tracked source/config file in the repository to its owning feature node (verify paths exist on disk).
   - Define accurate `dependsOn` relationships across feature nodes.
   - Extract strict, concrete `invariants` for each feature directly from the codebase and `README.md` (e.g., data formats, protocol contracts, concurrency/memory rules, state transitions, CLI/API boundaries).
4. Generate and persist living PlantUML diagrams in English via `upsert_uml`:
   - `use_case_puml`: System-wide Use Case diagram covering all external actors and end-to-end user/developer/system interactions described in `README.md` and the codebase.
   - `class_puml`: System-wide Class/Struct/Module architecture diagram showing the core components, interfaces/traits, data models, and their relationships.
   - `activities`: Create separate per-use-case Activity Diagrams inside `.featguard/activities/<use-case-slug>.puml` for each primary workflow/use case in the project.
5. Call `finalize_check` to confirm `.featguard/graph.json` and all `.puml` diagrams pass validation cleanly.
```

## MCP tools reference

| Tool | Inputs | Behavior |
| --- | --- | --- |
| `inspect_context` | `paths?: string[]`, `feature_ids?: string[]`, `keywords?: string[]`, `max_hops?: 1 \| 2` (default `2`) | **Call before editing.** Returns owners, dependencies, invariants, system-wide UML content, all activity slugs, and relevant Activity contents (all when at most five exist). When existing features are returned, `confirmation_policy` states the mandatory change gate. Starter content prompts bootstrapping. |
| `upsert_feature` | `id`, `name`, `description`, `files`, `depends_on`, `invariants` | **Call after editing for every changed feature.** Validates that listed files exist inside the repository, persists the complete node, and records its ID for finalization. Write names, descriptions, and invariants in English regardless of prompt language. |
| `upsert_uml` | `use_case_puml?`, `class_puml?`, `activities?: {slug: string}`, `delete_activities?: string[]` | **Call after the last feature upsert.** Atomically replaces supplied diagrams under the graph lock; activity names become safe kebab-case files. Use complete English `@startuml` … `@enduml` text. Delete obsolete activities by slug. |
| `finalize_check` | None | **Call after graph and UML sync.** Compares Git changes with updated graph nodes and the inspection baseline. Returns drift or missing-UML-sync errors until both are reconciled. |

## Architecture and design docs

- [Use cases](docs/design/01-use-case.puml): developer, agent, and MCP server interactions.
- [Activity workflow](docs/design/02-activity.puml): inspect, edit, upsert, and finalization loop.
- [Class and package design](docs/design/03-class.puml): graph, validator, and MCP layers.

Licensed under the [MIT License](LICENSE).
