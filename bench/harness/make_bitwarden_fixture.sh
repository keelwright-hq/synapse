#!/usr/bin/env bash
# Build the Bitwarden benchmark repo: fetch bitwarden/server at the pinned
# commit into DEST (depth 1, so co-change is not available) and write a
# synapse.yaml with one workspace member per project folder under src/ and
# bitwarden_license/src/, plus test, license-test and util.
# synapse.yaml is listed in .git/info/exclude, so the checkout stays clean and
# run.py / agent_run.py can check the commit.
#
# Bitwarden's code is AGPL-3.0 and Bitwarden License: it is cloned for a local
# run and never copied into this repository.
#
# Usage: make_bitwarden_fixture.sh DEST
set -euo pipefail

COMMIT=416c90ae0a4025ac4ce9b209c9d78beabebfe60c
URL=https://github.com/bitwarden/server.git

if [ $# -ne 1 ]; then
  echo "usage: $0 DEST" >&2
  exit 2
fi
dest="$1"
if [ -e "$dest" ]; then
  echo "$dest already exists; remove it or pick another path" >&2
  exit 1
fi

export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1
git init -q "$dest"
cd "$dest"
git remote add origin "$URL"
git fetch -q --depth 1 origin "$COMMIT"
git -c advice.detachedHead=false checkout -q FETCH_HEAD

# Member name = folder name in lower case with dots as dashes
# (Infrastructure.Dapper -> infrastructure-dapper).
member() {
  echo "$1" | tr 'A-Z.' 'a-z-'
}

{
  echo "# Written by make_bitwarden_fixture.sh: one member per project folder."
  echo "version: 1"
  echo "repos:"
  for d in src/*/; do
    d="${d%/}"
    [ "$d" = src/Sql ] && continue  # stored procedures only; .sql is not indexed
    echo "  - name: $(member "${d#src/}")"
    echo "    path: $d"
  done
  for d in bitwarden_license/src/*/; do
    d="${d%/}"
    name="$(member "${d#bitwarden_license/src/}")"
    [ "$name" = services ] && name=license-services
    echo "  - name: $name"
    echo "    path: $d"
  done
  echo "  - name: test"
  echo "    path: test"
  echo "  - name: license-test"
  echo "    path: bitwarden_license/test"
  echo "  - name: util"
  echo "    path: util"
} > synapse.yaml
echo synapse.yaml >> .git/info/exclude

echo "$dest at $(git rev-parse --short HEAD)"
