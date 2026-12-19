#!/usr/bin/env bash
# Build the eShop benchmark repo: clone dotnet/eShop into DEST at the pinned
# commit and write a synapse.yaml that makes each project under src/ (and
# tests/) a workspace member, so cross-service questions have services to name.
# synapse.yaml is listed in .git/info/exclude, so the checkout stays clean and
# run.py / agent_run.py can check the commit.
#
# Usage: make_eshop_fixture.sh DEST
set -euo pipefail

COMMIT=f75cb1d7f56b6a65dbe0eb578a3e8317a542d6bd
URL=https://github.com/dotnet/eShop.git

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
git clone -q "$URL" "$dest"
cd "$dest"
git -c advice.detachedHead=false checkout -q "$COMMIT"

# Member name = Aspire resource name where AppHost declares one, else the
# folder name in lower case with dots as dashes.
member() {
  case "$1" in
    Basket.API) echo basket-api ;;
    Catalog.API) echo catalog-api ;;
    Identity.API) echo identity-api ;;
    Ordering.API) echo ordering-api ;;
    Webhooks.API) echo webhooks-api ;;
    WebApp) echo webapp ;;
    WebhookClient) echo webhooksclient ;;
    OrderProcessor) echo order-processor ;;
    PaymentProcessor) echo payment-processor ;;
    *) echo "$1" | tr 'A-Z.' 'a-z-' ;;
  esac
}

{
  echo "# Written by make_eshop_fixture.sh: one member per project folder."
  echo "version: 1"
  echo "repos:"
  for d in src/*/; do
    d="${d%/}"
    echo "  - name: $(member "${d#src/}")"
    echo "    path: $d"
  done
  echo "  - name: tests"
  echo "    path: tests"
} > synapse.yaml
echo synapse.yaml >> .git/info/exclude

echo "$dest at $(git rev-parse --short HEAD)"
