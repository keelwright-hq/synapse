#!/usr/bin/env bash
# Build the mesh retest benchmark repo: copy fixture-mesh-retest/ to DEST and commit it once
# with a fixed author and date, so the commit hash is the same on every machine.
# The members (suggest-svc, service-b, identity, edge) share one git repo;
# synapse.yaml at the root lists them as workspace members.
#
# Usage: make_mesh_retest_fixture.sh DEST
set -euo pipefail

if [ $# -ne 1 ]; then
  echo "usage: $0 DEST" >&2
  exit 2
fi
here="$(cd "$(dirname "$0")" && pwd)"
dest="$1"
if [ -e "$dest" ]; then
  echo "$dest already exists; remove it or pick another path" >&2
  exit 1
fi

mkdir -p "$dest"
cp -R "$here/fixture-mesh-retest/." "$dest/"
cd "$dest"

export GIT_AUTHOR_NAME="Bench Fixture" GIT_AUTHOR_EMAIL="fixture@example.invalid"
export GIT_COMMITTER_NAME="$GIT_AUTHOR_NAME" GIT_COMMITTER_EMAIL="$GIT_AUTHOR_EMAIL"
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1
git init -q -b main .
when="2026-01-01T12:00:00Z"
git add -A
GIT_AUTHOR_DATE="$when" GIT_COMMITTER_DATE="$when" git commit -q -m "Initial mesh retest"

echo "$dest at $(git rev-parse --short HEAD)"
