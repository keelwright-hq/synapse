#!/usr/bin/env bash
# Fetch Netflix/dispatch (Apache-2.0, archived) at the pinned commit into DEST
# (depth 1) and write a synapse.yaml with the repo as its one member.
# Usage: make_dispatch_fixture.sh DEST
set -euo pipefail
COMMIT=dd2837e82a0bf5565b1b4b4b91ea30b7262d4061
[ $# -eq 1 ] || { echo "usage: $0 DEST" >&2; exit 2; }
dest="$1"
[ ! -e "$dest" ] || { echo "$dest already exists; remove it or pick another path" >&2; exit 1; }
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1
git init -q "$dest"
cd "$dest"
git remote add origin https://github.com/Netflix/dispatch.git
git fetch -q --depth 1 origin "$COMMIT"
git -c advice.detachedHead=false checkout -q FETCH_HEAD
printf 'version: 1\nrepos:\n  - name: dispatch\n    path: .\n' > synapse.yaml
printf 'synapse.yaml\n.synapse/\n' >> .git/info/exclude
echo "$dest at $(git rev-parse --short HEAD)"
