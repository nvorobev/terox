#!/bin/sh
# Use only our own temporary PostgreSQL instances, never a developer's DSN.
set -eu
cd "$(dirname "$0")/.."
unset TEROX_CONFIG PGHOSTADDR PGSERVICE PGSERVICEFILE PGOPTIONS
work=$(mktemp -d)
export TEROX_LIVE_DIR="$work" XDG_CONFIG_HOME="$work/config" TEROX_GUI_FIXTURES="$work/fixtures"
export TEROX_LIVE=1 TEROX_TEST_LIVE=1 TEROX_GUI_LIVE=1
export TEROX_LIVE_HOST=127.0.0.1 TEROX_TEST_HOST=127.0.0.1 TEROX_TEST_PORT=5433
cleanup() {
  scripts/live-db.sh down || return 1
  rm -rf -- "$work"
}
trap cleanup EXIT
trap 'exit 1' INT TERM
mkdir "$TEROX_GUI_FIXTURES" "$XDG_CONFIG_HOME"
node --test scripts/check-regressions.test.mjs
if command -v golangci-lint >/dev/null 2>&1; then
  make lint
else
  make fmt-check vet
fi
scripts/live-db.sh up
if ! go test -race -count=1 -shuffle=on -coverprofile="$work/coverage" -json ./... > "$work/go.json"; then
  node -e 'for (const line of require("fs").readFileSync(process.argv[1],"utf8").trim().split("\n")) {
    if (line) process.stdout.write(JSON.parse(line).Output || "")
  }' "$work/go.json"
  exit 1
fi
go tool cover -func="$work/coverage" > "$work/summary"
tail -1 "$work/summary"
if ! (cd gui/frontend && node --test --test-reporter=tap tests/*.test.mjs) > "$work/node.tap"; then
  cat "$work/node.tap"
  exit 1
fi
node scripts/check-regressions.mjs "$work/go.json" "$work/node.tap"
go build -o "$work/terox" .
node scripts/check-cli.mjs "$work"
(cd gui/frontend && npm run build)
ldflags="-s -w"
tags=desktop,production
case "$(go env GOOS)" in
  darwin) ldflags="$ldflags -extldflags '-framework UniformTypeIdentifiers'" ;;
  linux) if pkg-config --exists webkit2gtk-4.1; then tags="$tags,webkit2_41"; fi ;;
esac
go build -buildvcs=false -tags "$tags" -ldflags "$ldflags" -o "$work/TeroxDesktop" ./gui
echo 'CLI and Desktop builds: OK'
