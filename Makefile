.DEFAULT_GOAL := help
state := $(HOME)/.local/state/whiskers
domain := gui/$(shell id -u)
label := local.whiskers-companion
service := $(domain)/$(label)
plist := $(HOME)/Library/LaunchAgents/$(label).plist
LOG_ARGS ?= -n 80
WHISKERS_VERSION ?= 0.1.0
export WHISKERS_VERSION
APP_DIR ?= /Applications
VAULT ?= $(or $(WHISKERS_VAULT),$(HOME)/Whiskers Vault)
app = $(APP_DIR)/Whiskers.app
bundle_id := io.github.atayarani.whiskers
dmg = dist/Whiskers-$(WHISKERS_VERSION)-macos-$(shell go env GOHOSTARCH).dmg

.PHONY: help check build ci install-desktop update-desktop backup setup start stop restart status logs

help:
	@printf 'Desktop app:     make check | build | ci | install-desktop | update-desktop | backup\n'
	@printf 'macOS companion: make setup | start | stop | restart | status | logs\n'

check:
	go mod verify
	go vet ./...
	go test -race -count=1 ./...
	node --test tests/*.test.cjs cmd/whiskers-desktop/web/static/*.test.mjs

build:
	@set -eu; stage=$$(mktemp -d); trap 'rm -rf "$$stage"' EXIT; \
	sh scripts/build-dmg.sh "$$stage/dmg"; mkdir -p dist; mv -f "$$stage"/dmg/*.dmg dist/; \
	(cd dist && shasum -a 256 '$(notdir $(dmg))' > '$(notdir $(dmg)).sha256'); \
	printf 'Built %s\n' '$(dmg)'

ci: check
	$(MAKE) build

install-desktop: build
	@bash scripts/install-desktop.sh install '$(dmg)' '$(app)' '$(bundle_id)'

update-desktop: build
	@bash scripts/install-desktop.sh update '$(dmg)' '$(app)' '$(bundle_id)'

# Fails while a write-enabled companion holds the vault. Then use "Back up vault…" in the app.
backup:
	@install -d -m 700 "$(state)" "$(state)/backups"
	go run ./cmd/whiskers-companion -backup-vault "$(VAULT)" -backup-dir "$(state)/backups"

setup:
	@bash scripts/setup-capture.sh

start:
	@if ! launchctl print "$(service)" >/dev/null 2>&1; then launchctl bootstrap "$(domain)" "$(plist)"; fi

stop:
	launchctl bootout "$(service)"

restart:
	launchctl kill SIGTERM "$(service)"

status:
	launchctl print "$(service)"

logs:
	tail $(LOG_ARGS) "$(state)/companion.log"
