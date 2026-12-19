# tree-sitter-kotlin (vendored grammar)

Synapse registers Kotlin via this tree. Upstream [`fwcd/tree-sitter-kotlin`](https://github.com/fwcd/tree-sitter-kotlin) publishes C sources but no Go bindings.

Upstream license: **MIT** — see [`LICENSE`](./LICENSE) (copyright fwcd). Keep that file when refreshing sources.

## Version

**v0.3.2** (commit `5b7ca7a`, the Go module `github.com/fwcd/tree-sitter-kotlin@v0.3.2`) plus one patch, [`patches/0001-fun-interface.patch`](./patches/0001-fun-interface.patch): the upstream `fun interface` change from [fwcd/tree-sitter-kotlin#169](https://github.com/fwcd/tree-sitter-kotlin/pull/169), applied to `grammar.js`. `src/parser.c` is regenerated from the patched grammar. `scanner.c` and the LICENSE are unchanged from v0.3.2.

Why not a newer upstream tag (SYN-167, 2026-12-19):

- No upstream tag parses `fun interface`. The newest tag is 0.3.8 (2024-08-03); #169 landed on 2025-04-25 and is untagged.
- v0.3.2 is the last release with field names (`name`, `parameters`, `modifiers`, `variable`, `expression`, …). Upstream reverted them afterwards (commit `a133581`), and `extract_kotlin.go`, `jvm_sig.go` and `constants_member.go` read those fields. On android/nowinandroid, moving to upstream commit `5b7b9b7` without changing the extractor dropped all 39 Kotlin constants and the parameter types from every function ID.

## Refresh

Needs Node and `tree-sitter-cli` **0.22.1** (the version in upstream's v0.3.2 `package-lock.json`). It is a one-off generator, not a build dependency. Generation takes about 3 minutes.

```bash
git clone https://github.com/fwcd/tree-sitter-kotlin /tmp/tsk
cd /tmp/tsk && git checkout 5b7ca7a611eac3234cd0a38b6257effa8888f89d
git apply "$SYNAPSE/third_party/tree-sitter-kotlin/patches/"*.patch
npx -y tree-sitter-cli@0.22.1 generate --abi 14
cp LICENSE "$SYNAPSE/third_party/tree-sitter-kotlin/LICENSE"
cp src/parser.c src/scanner.c "$SYNAPSE/third_party/tree-sitter-kotlin/src/"
cp src/tree_sitter/*.h "$SYNAPSE/third_party/tree-sitter-kotlin/src/tree_sitter/"
```

Then change the comment in `bindings/go/binding.go`. Go's build cache keys on the package's own files, not on the `#include`d C sources, so a refresh without a change there can rebuild with the old parser.

Check a refresh by indexing a public Kotlin repo before and after and diffing `synapse graph export`. Generating unpatched v0.3.2 with CLI 0.22.1 gives the same table sizes as upstream's checked-in `parser.c`, and an identical graph for android/nowinandroid (`2982e63`).
