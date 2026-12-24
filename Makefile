# terox — interactive multi-shard PostgreSQL client + migration runner.
#
# Quick start:
#   make            # build from source,
#                   # install one fresh `terox` (version from main.go), verify
#   terox           # ...then just run it
#
# Other targets: make build | install | install-go | uninstall | verify | test | race | help

BINARY  := terox
PKG     := .
GO      ?= go

# Install dir. By default terox auto-picks a directory ALREADY ON YOUR PATH and
# writable (so `terox` runs right after install — no sudo, no PATH editing). The
# preference order is ~/bin, ~/.local/bin, /opt/homebrew/bin, /usr/local/bin; if
# none qualifies it falls back to ~/.local/bin (and install warns to add it).
# Override explicitly: `make install BINDIR=/usr/local/bin` or `make install PREFIX=/usr/local`.
PREFIX  ?=
BINDIR  ?= $(if $(strip $(PREFIX)),$(PREFIX)/bin,$(shell sh -c 'for d in "$$HOME/bin" "$$HOME/.local/bin" /opt/homebrew/bin /usr/local/bin; do printf ":%s:" "$$PATH" | grep -qF ":$$d:" || continue; if [ -w "$$d" ]; then echo "$$d"; exit 0; fi; if [ ! -e "$$d" ] && [ -w "$${d%/*}" ]; then echo "$$d"; exit 0; fi; done; echo "$$HOME/.local/bin"'))

# Strip symbols (-s -w) for a smaller binary. The version string is the literal
# `var version` in main.go — we deliberately do NOT override it via -ldflags -X,
# so `terox version` always reports exactly what is compiled into main.go.
LDFLAGS ?= -s -w
GOFLAGS ?= -trimpath
GUI_APP := gui/build/bin/Terox.app
GO_SOURCES := *.go internal gui/*.go

.DEFAULT_GOAL := all

# Build first. A failed build never touches the previously installed CLI.
.PHONY: all
all:
	@$(MAKE) --no-print-directory install
	@$(MAKE) --no-print-directory verify
	@$(MAKE) --no-print-directory clean

# build: compile the binary into the project directory.
.PHONY: build
build:
	$(GO) build $(GOFLAGS) -ldflags '$(LDFLAGS)' -o $(BINARY) $(PKG)
	@echo "✓ built ./$(BINARY) ($$(./$(BINARY) version 2>/dev/null | awk '{print $$NF}'))"

# install: build, then copy the binary into $(BINDIR) (auto-picked to be on your
# PATH; sudo only if not writable). Also deploys the project's ./config.yaml to the
# standard XDG location ~/.config/terox/config.yaml (mode 0600) — the project file
# is the source of truth, so each install refreshes it. Before replacing a different
# existing config, saves it beside the target as config.yaml.bak.YYYYMMDD-HHMMSS.
# If ./config.yaml is absent, the installed config is left untouched.
.PHONY: install
install: build
	@if [ -w "$(BINDIR)" ] || { [ ! -e "$(BINDIR)" ] && [ -w "$(dir $(BINDIR))" ]; }; then \
		install -d "$(BINDIR)" && install -m 0755 $(BINARY) "$(BINDIR)/$(BINARY)"; \
	else \
		echo "→ $(BINDIR) is not writable; installing with sudo"; \
		sudo install -d "$(BINDIR)" && sudo install -m 0755 $(BINARY) "$(BINDIR)/$(BINARY)"; \
	fi
	@echo "✓ installed $(BINARY) → $(BINDIR)/$(BINARY)"
	@cfgdir="$${XDG_CONFIG_HOME:-$$HOME/.config}/terox"; \
	if [ -f config.yaml ]; then \
		mkdir -p "$$cfgdir" && chmod 700 "$$cfgdir"; \
		target="$$cfgdir/config.yaml"; \
		if [ -f "$$target" ] && cmp -s config.yaml "$$target"; then \
			chmod 600 "$$target"; \
			echo "· config unchanged: $$target"; \
		else \
			if [ -f "$$target" ]; then \
				backup="$$target.bak.$$(date +%Y%m%d-%H%M%S)"; \
				if [ -e "$$backup" ]; then backup="$$backup.$$$$"; fi; \
				install -m 0600 "$$target" "$$backup"; \
				echo "✓ config backup: $$backup (0600)"; \
			fi; \
			install -m 0600 config.yaml "$$target"; \
			echo "✓ config: ./config.yaml → $$target (0600)"; \
		fi; \
	else \
		echo "· no ./config.yaml in project — config not installed (create one, e.g. from config.example.yaml)"; \
	fi
	@resolved=$$(command -v $(BINARY) 2>/dev/null); \
	if [ -z "$$resolved" ]; then \
		echo "⚠ $(BINDIR) is not on your PATH — add it, e.g.:"; \
		echo "    echo 'export PATH=\"$(BINDIR):\$$PATH\"' >> ~/.zshrc && source ~/.zshrc"; \
	elif [ "$$resolved" != "$(BINDIR)/$(BINARY)" ]; then \
		echo "⚠ another '$(BINARY)' EARLIER on your PATH will run instead of the one just installed:"; \
		echo "    $$resolved  (shadows $(BINDIR)/$(BINARY))"; \
		echo "  check PATH ordering and BINDIR."; \
	else \
		echo "✓ '$(BINARY)' is on your PATH — run: $(BINARY)"; \
	fi

# install-go: alternative sudo-free install into the Go bin dir (`go env GOPATH`/bin,
# usually ~/go/bin). That dir must be on your PATH.
.PHONY: install-go
install-go:
	$(GO) install $(GOFLAGS) -ldflags '$(LDFLAGS)' $(PKG)
	@gobin=$$($(GO) env GOBIN); [ -n "$$gobin" ] || gobin=$$($(GO) env GOPATH)/bin; \
		echo "✓ go install → $$gobin/$(BINARY)"; \
		case ":$$PATH:" in *":$$gobin:"*) : ;; *) echo "⚠ $$gobin is not on your PATH — add it to use \`$(BINARY)\` directly";; esac

# verify: confirm there is exactly ONE terox on PATH and that it reports the
# version literal from main.go (the source of truth now that we don't stamp -X).
.PHONY: verify
verify:
	@want=$$(sed -n 's/^var version = "\(.*\)".*/\1/p' main.go); \
	bin=$$(command -v $(BINARY) 2>/dev/null); \
	if [ -z "$$bin" ]; then echo "✗ $(BINARY) is not on your PATH"; exit 1; fi; \
	got=$$("$$bin" version 2>/dev/null | awk '{print $$NF}'); \
	copies=$$(which -a $(BINARY) 2>/dev/null | sort -u); \
	n=$$(printf '%s\n' "$$copies" | grep -c .); \
	echo "active:  $$bin"; \
	echo "main.go: $$want    reported: $$got"; \
	if [ "$$want" != "$$got" ]; then echo "✗ version mismatch (stale binary?)"; exit 1; fi; \
	if [ "$$n" != "1" ]; then echo "⚠ $$n copies of $(BINARY) on PATH:"; printf '%s\n' "$$copies" | sed 's/^/    /'; exit 1; fi; \
	echo "✓ single copy, version $$got — matches main.go"

# Never walk PATH or remove binaries from unrelated installations.
.PHONY: uninstall
uninstall:
	@test -n "$(BINDIR)" && test "$(BINDIR)" != "/" || exit 1; \
	f="$(BINDIR)/$(BINARY)"; \
	if [ -f "$$f" ]; then \
		if [ -w "$(BINDIR)" ]; then rm -f "$$f"; else sudo rm -f "$$f"; fi; \
	fi

# test / race: run the unit suite (race adds the data-race detector).
.PHONY: test
test:
	$(GO) test ./...

.PHONY: race
race:
	$(GO) test -race ./...

# Native macOS application. The CLI remains the default build/install target.
# Wails bindings are checked into gui/frontend/wailsjs; frontend dependencies
# are installed locally and the resulting .app reads the same Terox config.
.PHONY: gui-build
gui-build:
	cd gui/frontend && npm ci && npm run build
	mkdir -p "$(GUI_APP)/Contents/MacOS" "$(GUI_APP)/Contents/Resources"
	$(GO) build $(GOFLAGS) -buildvcs=false -tags desktop,wv2runtime.download,production \
		-ldflags "-w -s -extldflags '-framework UniformTypeIdentifiers'" \
		-o "$(GUI_APP)/Contents/MacOS/Terox" ./gui
	install -m 0644 gui/build/macos/Info.plist "$(GUI_APP)/Contents/Info.plist"
	@set -eu; tmp=$$(mktemp -d); trap 'rm -rf "$$tmp"' EXIT; \
	icons="$$tmp/Terox.iconset"; mkdir "$$icons"; \
	for size in 16 32 128 256 512; do \
		base="$$icons/icon_$${size}x$$size"; retina=$$((size * 2)); \
		sips -z "$$size" "$$size" gui/build/appicon.png --out "$$base.png" >/dev/null; \
		sips -z "$$retina" "$$retina" gui/build/appicon.png --out "$$base@2x.png" >/dev/null; \
	done; \
	iconutil -c icns "$$icons" -o "$(GUI_APP)/Contents/Resources/iconfile.icns"
	codesign --force --deep --sign - "$(GUI_APP)"
	@echo "✓ built $(GUI_APP)"

.PHONY: gui-open
gui-open: gui-build
	open "$(GUI_APP)"

# live: run ALL live integration tests against local PostgreSQL fixtures.
#
# There are TWO independent fixtures, each behind its own env gate:
#   TEROX_LIVE       multi-shard fixture: shard_0/1/2 + master on 127.0.0.1:55432
#                    (postgres/secret) + pgbouncer on 6432 (override: TEROX_LIVE_HOST).
#   TEROX_TEST_LIVE  single terox_test DB on 127.0.0.1:5433 (postgres/test) — the repl
#                    diagnostic/COPY/advisor tests (override: TEROX_TEST_HOST/TEROX_TEST_PORT).
#
# `make live` sets BOTH gates so the full set actually runs. Previously it set only
# TEROX_LIVE, so the terox_test-gated tests (TestLiveDiagnosticSQL, TestLiveStatementsSQL,
# TestLiveCopyRoundTrip, TestLiveAdvise) SILENTLY SKIPPED and `make live` went green
# without running them. Bring up both fixtures first — or use the focused targets below
# to run just one fixture's tests when only one is available.
.PHONY: live
live:
	TEROX_LIVE=1 TEROX_TEST_LIVE=1 $(GO) test -count=1 -v -run Live ./internal/db/ ./internal/repl/

# live-up / live-down: throwaway PostgreSQL instances with every fixture the
# live tests need (initdb + pg_ctl on PATH). `make live-all` = up, test, down.
.PHONY: live-up live-down live-all
live-up:
	scripts/live-db.sh up

live-down:
	scripts/live-db.sh down

live-all:
	@scripts/live-db.sh up
	@status=0; $(MAKE) --no-print-directory live || status=$$?; \
	TEROX_GUI_LIVE=1 $(GO) test -count=1 -run TestLiveGUI ./internal/guiapp/ || status=$$?; \
	scripts/live-db.sh down; exit $$status

# live-shards: only the multi-shard fixture tests (TEROX_LIVE).
.PHONY: live-shards
live-shards:
	TEROX_LIVE=1 $(GO) test -count=1 -v -run Live ./internal/db/ ./internal/repl/

# live-test: only the terox_test single-DB tests (TEROX_TEST_LIVE).
.PHONY: live-test
live-test:
	TEROX_TEST_LIVE=1 $(GO) test -count=1 -v -run Live ./internal/repl/

.PHONY: regression
regression:
	sh scripts/regression.sh

# gui-test: frontend unit tests plus the isolated live GUI test. The live test
# starts its own throwaway PostgreSQL (initdb + pg_ctl must be on PATH) and never
# reads the user's config or connects outside loopback.
.PHONY: gui-test
gui-test:
	cd gui/frontend && npm test
	TEROX_GUI_LIVE=1 $(GO) test -count=1 -run TestLiveGUI ./internal/guiapp/

# Include new files and OS-specific builds without walking vendor or node_modules.
.PHONY: vet
vet:
	$(GO) vet ./...

.PHONY: fmt
fmt:
	gofmt -w $(GO_SOURCES)

.PHONY: fmt-check
fmt-check:
	@files=$$(gofmt -l $(GO_SOURCES)) || exit 1; \
	if [ -n "$$files" ]; then printf 'Run make fmt:\n%s\n' "$$files"; exit 1; fi

.PHONY: lint
lint: fmt-check vet
	golangci-lint run --max-same-issues 0 --max-issues-per-linter 0 ./...

# clean: remove the locally built binary.
.PHONY: clean
clean:
	rm -f $(BINARY)
	@echo "✓ removed ./$(BINARY)"

.PHONY: help
help:
	@echo "terox Makefile targets:"
	@echo "  make / make all   build and install into a PATH dir (+config), then verify"
	@echo "  make build        compile ./terox only"
	@echo "  make install      install binary + config.yaml to $(BINDIR) (backs up a changed existing config)"
	@echo "  make install-go   install to the Go bin dir (no sudo; must be on PATH)"
	@echo "  make verify       check single copy on PATH + version matches main.go"
	@echo "  make uninstall    remove only the binary in BINDIR"
	@echo "  make test | race  run the test suite (race adds the detector)"
	@echo "  make live         run ALL live PostgreSQL tests (TEROX_LIVE + TEROX_TEST_LIVE)"
	@echo "  make live-shards  live tests on the multi-shard fixture only (TEROX_LIVE)"
	@echo "  make live-test    live tests on the terox_test DB only (TEROX_TEST_LIVE)"
	@echo "  make live-all     start throwaway PostgreSQL, run every live test, stop it"
	@echo "  make gui-build    build native macOS app → $(GUI_APP)"
	@echo "  make gui-open     build and open the macOS app"
	@echo "  make regression   isolated PostgreSQL, race, Desktop fixtures, journal and builds"
	@echo "  make gui-test     frontend tests + live GUI test on a throwaway PostgreSQL"
	@echo "  make vet | fmt    static checks / formatting"
	@echo "  make lint         check formatting, vet and golangci-lint"
	@echo "  make clean        remove ./terox"
	@echo ""
	@echo "Install dir auto-picks a writable dir on PATH (now: $(BINDIR))."
	@echo "Override:  make install BINDIR=/usr/local/bin   (or PREFIX=/usr/local)"
