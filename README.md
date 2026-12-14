# khoai-featguard-mcp

An automatic Feature Dependency & Invariants MCP Server that prevents AI coding agents from breaking existing features or silently overwriting cross-module logic.

## Why this exists

Syntax checks, AST tools, and tests can find many code-level problems, but they do not tell an agent which feature owns a file, what other features depend on it, or which behavior must remain true. Feature Guard records that semantic context as feature nodes, dependencies, and strict invariants.

The server creates `.featguard/graph.json` automatically in the target repository. It needs no database or hosted service. Commit **`graph.json` to Git** so the graph is reviewed and shared with the code. After an edit, `finalize_check` compares staged, unstaged, renamed, deleted, and untracked Git paths with the feature nodes updated in the current session. It reports paths that are missing from the updated graph or still listed after deletion or rename. `.featguard/graph.json` and `.featguard/graph.lock` are excluded from that comparison.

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
    Guard-->>Agent: Owners, 1-2 hop context, strict invariants
    opt Graph is empty
        Guard-->>Agent: Scan repository and register initial features
        Agent->>Guard: upsert_feature for each discovered feature
    end
    Agent->>Git: Edit code while preserving invariants
    Agent->>Guard: upsert_feature for every changed feature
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

For an existing repository, server startup creates an empty graph if needed. The first `inspect_context` call then tells the agent to scan the codebase. Register initial features with `upsert_feature`, then commit `.featguard/graph.json`. A dependency ID must already exist when a feature is upserted; for mutual dependencies, register both nodes first and then update their `depends_on` lists. The graph permits cycles, and traversal remains cycle-safe.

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

Use `--repo-root /absolute/path/to/repository` to view another repository and `--port 9000` to choose a different loopback port. The dashboard reads `.featguard/graph.json` through the same graph store as the MCP server and refreshes every three seconds, so edits made by Codex appear automatically. Click a feature to see its ID, description, owned files, dependencies, and strict invariants; arrows point from each feature to its dependencies. An empty repository graph is initialized automatically. The page loads Vis Network from a pinned CDN URL, so the interactive graph needs an internet connection in the browser. Running without `--ui` continues to serve MCP over stdio.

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

If that repository already has an `AGENTS.md`, merge the [template](templates/AGENTS.md) into it instead of overwriting its instructions. Codex reads repository `AGENTS.md` files at session start; see the [Codex guidance reference](https://learn.chatgpt.com/docs/agent-configuration/agents-md). Commit `AGENTS.md` and `.featguard/graph.json`, and add `.featguard/graph.lock` to the target repository's `.gitignore`.

## MCP tools reference

| Tool | Inputs | Behavior |
| --- | --- | --- |
| `inspect_context` | `paths?: string[]`, `feature_ids?: string[]`, `max_hops?: 1 \| 2` (default `2`) | **Call before editing.** Captures the session baseline on first use. Returns direct feature owners, bounded dependencies and dependents, and their strict invariants. Empty selectors inspect all features; an empty graph prompts bootstrapping. |
| `upsert_feature` | `id`, `name`, `description`, `files`, `depends_on`, `invariants` | **Call after editing for every changed feature.** Validates that listed files exist inside the repository, persists the complete node, and records its ID for finalization. Write names, descriptions, and invariants in English regardless of prompt language. |
| `finalize_check` | None | **Call after edits and upserts.** Compares Git changes with updated graph nodes and the inspection baseline. Returns actionable drift errors until changed, deleted, and renamed paths are reconciled. |

## Architecture and design docs

- [Use cases](docs/design/01-use-case.puml): developer, agent, and MCP server interactions.
- [Activity workflow](docs/design/02-activity.puml): inspect, edit, upsert, and finalization loop.
- [Class and package design](docs/design/03-class.puml): graph, validator, and MCP layers.

Licensed under the [MIT License](LICENSE).
