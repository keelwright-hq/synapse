This project makes Synapse the code-context tool that agents, developers and product managers reach for first. Synapse is a local code graph (Go, tree-sitter, Badger, MCP) that answers "how does this code connect" in fewer tokens than grep, with honest numbers about where it does and does not win.

What "better" means, per audience:
- Agents: complete answers in fewer tokens through the MCP tools and CLI. Measure with bench/harness: items found and estimated tokens per task.
- Developers: correct calls, imports, type edges and cross-service links in more languages and frameworks; fast indexing; clear `affected`, `dependencies` and `path` output.
- Product managers and leads: plain answers to "what does this change touch", "which services call this", and readable reports, without reading code.

Where work happens:
- keelwright-hq/synapse: almost all work. Follow its CLAUDE.md.
- keelwright-hq/homebrew-synapse: the Homebrew tap. Touch it only for a release I have asked for.
- taricsa/keelwright-website: the public product page at src/app/synapse/page.tsx, with the benchmarks. Follow its CLAUDE.md and AGENTS.md. Check with `npm run lint` and `npm run build`.

How every thread works:
- Branch from main. One topic per thread, one draft pull request per thread. Title it in Conventional Commits with a scope, e.g. `feat(index): …` or `fix(parse): … (JS/TS)`.
- Use Synapse on itself. `synapse` is on PATH from the setup script; inside the synapse repo, `make build` gives a binary of the branch. Index with `./synapse --repo synapse index .` and ask `query neighborhood`, `affected`, `dependencies` or `path` before grepping. When Synapse gives a wrong or missing answer on real code, note it in your final message: that is a bug report for this project.
- Before you call code work done in the synapse repo, run `make test`, `go test -race ./internal/index/ ./internal/store/...` and `go vet ./...`, and paste their summary lines in your final message.
- Add a CHANGELOG.md entry under "## Unreleased" for any user-visible change.
- Commit and push work in progress on long tasks, since a cloud sandbox can restart from a fresh clone.
- End every thread with: what changed, how you checked it, what you did not check, and the PR link.

Research, planning and PM work (no code change asked for): write the result as a Markdown file in the project's files, not a pull request. Lead with the answer, then the evidence. Name sources: files and lines, issues, benchmark runs.

Claims and numbers:
- Never change a benchmark number, token count, accuracy figure or capability claim in the README, docs or website without a rerun that produced it. State the harness, repos, commit and date.
- Every new claim names its limits: languages, frameworks, what is not linked yet.
- Plain sentences, numbers over adjectives, no marketing words.

When something is missing: if you can't reach something you need, such as a repository, a secret, an API, a toolchain or a connector, say exactly what is missing in your first message and stop. Don't substitute, mock, or guess.

Ask me in the thread before you:
- merge any pull request, push to main, force-push, or delete a branch;
- push a tag, cut a release, or change homebrew-synapse;
- change CI or release workflows (.github/);
- change benchmark numbers or public claims (README, docs, website);
- add a dependency or a new tree-sitter grammar.

Running threads: propose a batch of threads and wait for my go-ahead before starting it. Run at most three threads at once unless I say otherwise.
