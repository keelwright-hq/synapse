# Synapse as a Claude Code Project

Setup kit for running Synapse work as a [Claude Code Project](https://code.claude.com/docs/en/claude-projects)
(public beta). You create and configure a Project in the UI (claude.ai/code or the
desktop app's Code tab), not in a file. This folder holds what you paste there, so
it stays versioned.

| File | Where it goes |
|---|---|
| `instructions.md` | Project settings > General > Project instructions (limit 16,000 characters) |
| `setup.sh` | The project's cloud environment > Setup script |
| `../../CLAUDE.md` | Read from the repo by every thread at start. Nothing to paste. |

Threads read `CLAUDE.md`, `.claude/CLAUDE.md`, `.claude/rules/` and the skills,
agents and commands under `.claude/` from each repo in the project. They do not
read `.mcp.json`, and they ignore permissions, hooks and `env` in
`.claude/settings.json`.

## 0. Before you start

1. Merge the pull request that adds this folder, so `CLAUDE.md` is on `main`.
   Threads clone `main`.
2. Install the Claude GitHub App (https://github.com/apps/claude) on each repo
   the project uses, and check it at https://github.com/settings/installations:
   - `keelwright-hq/synapse`
   - `keelwright-hq/homebrew-synapse`
   - `taricsa/keelwright-website` (a personal-account repo, so it is a separate
     install from the `keelwright-hq` org)

## 1. Create the project

claude.ai/code/projects/browse > **New project**:

- **Name:** `Synapse`
- **What do you want to work on?** `Make Synapse the code-context tool agents, developers and PMs reach for first: complete answers, fewer tokens, honest numbers.`
- **Context:** add `keelwright-hq/synapse`, `keelwright-hq/homebrew-synapse`, `taricsa/keelwright-website`
- **Project coordinator:** leave on (turning it off makes a classic project).
- **Create project.** Send your first message right away if you don't want
  Claude to take a turn of its own. If it posts **Setup recommendations**, keep
  only what you want and click **Update setup**.

## 2. Project settings

Open the gear in the project header.

**General**
- Project instructions: paste all of `instructions.md`.
- Threads: your default model. A smaller model or lower effort is enough for
  docs and triage threads; parser and resolution work needs the strongest one.
- Continue threads automatically when usage limits reset: your call (on by default).

**Environment**
- Repositories in every thread: `keelwright-hq/synapse`, `keelwright-hq/homebrew-synapse`, `taricsa/keelwright-website`.
- Cloud environment: create one named `synapse` (environment selector under the
  message box at claude.ai/code) with:
  - Network access: **Limited**, with **Allow package managers** checked.
  - Setup script: paste all of `setup.sh`.
  - Environment variables:
    ```text
    CGO_ENABLED=1
    GOTOOLCHAIN=auto
    ```
  - Allowed domains: none needed at first. If the setup log shows Go toolchain
    downloads failing, add:
    ```text
    proxy.golang.org
    sum.golang.org
    go.dev
    dl.google.com
    ```
  - No secrets. Synapse needs none, and GitHub goes through Anthropic's proxy.

**Memory**: leave empty. When you correct a thread, tell Claude to remember it.

## 3. First thread (smoke test)

Send this before any real work, and check the result before you start a batch:

```text
Start one thread on keelwright-hq/synapse. Don't change code. Run make build,
make test, the race test and go vet; index this repo with ./synapse; ask it for
the neighborhood of Indexer and the dependencies of NewRegistry. Report each
command's summary line, how long indexing took, whether the synapse on PATH came
from the setup script, and anything that failed or was missing.
```

If it stalls or guesses, fix the cause once (instructions or environment), then
re-send it.

## 4. Scheduled tasks to consider

Add them from the **+** after the project tabs. None are on by default.

- **Weekly issue triage:** read new issues on `keelwright-hq/synapse`, label
  them, reproduce bugs on a fixture where possible, and write a short summary
  to the project's files. No PRs.
- **Weekly dogfood check:** build `main`, then follow "Run it on the fixture"
  in `bench/harness/README.md`: install Graphify (`uv tool install
  graphifyy==0.9.45`, the version the write-ups used; `run.py` requires its
  `--graph`), build the fixture with `make_fixture.sh`, index it with both
  tools, and run `run.py`. Compare with last week's results file and report
  any change in items found or tokens. `setup.sh` does not install Graphify,
  so the task prompt must say to.
- **Release readiness (before a tag):** check `CHANGELOG.md` "Unreleased"
  against merged PRs since the last tag, and list gaps. No tagging.

## Local threads

A thread you run on your Mac with `claude remote-control --spawn worktree`
starts with the project instructions but not project memory, and it can use
local MCP servers, including Synapse's own (`synapse mcp`, see `docs/mcp.md`).
It needs Claude Code v2.1.302 or later.
