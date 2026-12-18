#!/bin/bash
# Cloud setup script for the Synapse Project (Claude Code Projects, beta).
#
# Paste this into the project's cloud environment: claude.ai/code, environment
# selector under the message box, Setup script. It runs as root on Ubuntu before
# Claude starts, and it must exit 0, so every step below is allowed to fail with
# a warning. The cloned repos are not there yet, so nothing here reads them.
#
# What it does:
#   1. Makes sure a C toolchain exists (CGO is required for tree-sitter).
#   2. Fetches the Go version go.mod asks for, through GOTOOLCHAIN=auto.
#   3. Installs the latest released `synapse` on PATH, so threads can query the
#      code graph from the shell. Cloud threads do not load .mcp.json, so the
#      CLI is how they use Synapse.
#
# Keep this file and the pasted copy in step: the environment does not read it
# from the repo.

set -u

GO_WANT="go1.27.4"   # match go.mod (go 1.27.0) or newer
export GOTOOLCHAIN=auto
export CGO_ENABLED=1

warn() { echo "synapse-setup: warning: $*" >&2; }

# 1. C toolchain
if ! command -v gcc >/dev/null 2>&1; then
  (apt-get update -qq && apt-get install -y -qq build-essential) \
    || warn "could not install build-essential; CGO builds will fail"
fi

# 2. Go toolchain
if ! command -v go >/dev/null 2>&1; then
  warn "go not found on the image; threads must install Go before building"
else
  echo "synapse-setup: base $(go version)"
  # Downloads the toolchain into the module cache if the base Go is older.
  GOTOOLCHAIN="${GO_WANT}" go version || warn "could not fetch ${GO_WANT}"
fi

# 3. Released synapse binary on PATH
if command -v go >/dev/null 2>&1; then
  if go install github.com/keelwright-hq/synapse/cmd/synapse@latest; then
    gobin="$(go env GOBIN)"
    [ -n "${gobin}" ] || gobin="$(go env GOPATH)/bin"
    install -m 0755 "${gobin}/synapse" /usr/local/bin/synapse \
      && echo "synapse-setup: $(/usr/local/bin/synapse version | head -1)"
  else
    warn "go install synapse failed; threads can run 'make build' instead"
  fi
fi

exit 0
