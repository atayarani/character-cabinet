domain := gui/$(shell id -u)
service := $(domain)/local.ccm-companion
plist := $(HOME)/Library/LaunchAgents/local.ccm-companion.plist
source_plist := $(HOME)/.local/state/character-card-manager/local.ccm-companion.plist
log_file := $(HOME)/.local/state/character-card-manager/companion.log
LOG_ARGS ?= -n 80
export BACKUP

APP_DIR ?= /Applications
CABINET_VERSION ?= 0.0.0
export CABINET_VERSION
# Set DMG to install an existing disk image without a build.
DMG ?=
desktop_app = $(APP_DIR)/Character Cabinet.app
previous_app = $(APP_DIR)/Character Card Manager.app
bundle_id := local.character-card-manager
dmg = $(or $(DMG),dist/Character-Cabinet-$(CABINET_VERSION)-macos-$(shell go env GOHOSTARCH).dmg)
data_dir := $(HOME)/.local/share/character-card-manager

.PHONY: help ci check build setup start status restart stop install logs backup restore init migrate install-desktop update-desktop
help:
	@printf '%s\n' 'Usage: make <target>' '' 'Targets:' \
		'  help                            Show this help.' \
		'  ci                              Run all checks, then build the macOS disk image.' \
		'  check                           Run the Go, web, and desktop updater checks.' \
		'  build                           Build a signed app and companion in a DMG under dist/.' \
		'  install-desktop                 Build, then install the app into APP_DIR if it is absent.' \
		'  update-desktop                  Build, then replace the app in APP_DIR. Quit the app first.' \
		'  setup                           Install the LaunchAgent without starting the companion.' \
		'  install                         Run setup and start (legacy shortcut).' \
		'  start                           Start the companion.' \
		'  status                          Show the companion status.' \
		'  restart                         Restart the running companion.' \
		'  stop                            Stop the companion.' \
		'  logs [LOG_ARGS="-n 200 -F"]      Show the companion log.' \
		'  init                            Create a new, empty library. Never replaces one.' \
		'  migrate                         Back up, then upgrade the library schema. Stop the companion first.' \
		'  backup                          Back up the library and test the backup.' \
		'  restore BACKUP=/path/to/backup  Restore the library. Stop the companion first.'

ci check build install-desktop update-desktop: export GOWORK := off

ci: check
	$(MAKE) build

check:
	go mod verify
	go vet -tags desktop ./...
	go test -race -tags desktop ./...
	node --test cmd/cabinet-desktop/*.test.cjs
	sh cmd/cabinet-desktop/update-desktop.test.sh

build:
	bash scripts/build-dmg.sh
	@cd "$(dir $(dmg))" && shasum -a 256 "$(notdir $(dmg))" > "$(notdir $(dmg)).sha256"

start:
	@if ! launchctl print "$(service)" >/dev/null 2>&1; then launchctl bootstrap "$(domain)" "$(plist)"; fi

status:
	launchctl print "$(service)"

restart:
	launchctl kill SIGTERM "$(service)"

stop:
	launchctl bootout "$(service)"

setup:
	plutil -lint "$(source_plist)"
	mkdir -p "$(dir $(plist))"
	install -m 600 "$(source_plist)" "$(plist)"

install: setup
	$(MAKE) start

install-desktop: $(if $(DMG),,build)
	@if [ -e "$(previous_app)" ] || [ -L "$(previous_app)" ]; then echo 'A previous installation exists. Run make update-desktop.' >&2; exit 1; fi
	@bash scripts/install-desktop.sh install "$(dmg)" "$(desktop_app)" "$(bundle_id)"

# The first update renames the previous app. A failed update restores its name.
update-desktop: $(if $(DMG),,build)
	@set -eu; app="$(desktop_app)"; old="$(previous_app)"; renamed=; \
	if [ ! -e "$$app" ] && [ ! -L "$$app" ] && [ -d "$$old" ] && [ ! -L "$$old" ]; then \
		if [ "$$(plutil -extract CFBundleIdentifier raw -o - "$$old/Contents/Info.plist" 2>/dev/null)" != "$(bundle_id)" ]; then \
			printf '%s is a different app. Nothing changed.\n' "$$old" >&2; exit 1; \
		fi; \
		if ps -axww -o comm= | grep -qF -- "$$old/Contents/"; then echo 'Quit the app before you update it.' >&2; exit 1; fi; \
		mv -n "$$old" "$$app"; renamed=1; \
	fi; \
	if ! bash scripts/install-desktop.sh update "$(dmg)" "$$app" "$(bundle_id)"; then \
		if [ -n "$$renamed" ]; then mv -n "$$app" "$$old"; fi; \
		exit 1; \
	fi

logs:
	@tail $(LOG_ARGS) "$(log_file)"

init:
	@mise exec -- go run ./cmd/ccm-companion -data-dir "$(data_dir)" init

migrate:
	@if launchctl print "$(service)" >/dev/null 2>&1; then echo 'Run make stop before the upgrade.' >&2; exit 1; fi
	@mise exec -- go run ./cmd/ccm-companion -data-dir "$(data_dir)" -port 8765 migrate

backup:
	@mise exec -- go run ./cmd/ccm-companion -data-dir "$(data_dir)" backup

restore:
	@test -n "$$BACKUP" || { echo 'Usage: make restore BACKUP=/path/to/backup' >&2; exit 1; }
	@if launchctl print "$(service)" >/dev/null 2>&1; then echo 'Run make stop before restoring.' >&2; exit 1; fi
	@mise exec -- go run ./cmd/ccm-companion -data-dir "$(data_dir)" -port 8765 restore "$$BACKUP"
