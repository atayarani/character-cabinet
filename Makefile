domain := gui/$(shell id -u)
service := $(domain)/local.ccm-companion
plist := $(HOME)/Library/LaunchAgents/local.ccm-companion.plist
source_plist := $(HOME)/.local/state/character-card-manager/local.ccm-companion.plist
log_file := $(HOME)/.local/state/character-card-manager/companion.log
LOG_ARGS ?= -n 80
export BACKUP

desktop_app := /Applications/Character Cabinet.app

.PHONY: help ci check build setup start status restart stop install logs backup restore update-desktop
help:
	@printf '%s\n' 'Usage: make <target>' '' 'Targets:' \
		'  help                            Show this help.' \
		'  ci                              Run all checks, then build the macOS disk image.' \
		'  check                           Run the Go, web, and desktop updater checks.' \
		'  build                           Build a signed app and companion in a DMG under dist/.' \
		'  update-desktop                  Rebuild and replace the desktop app in /Applications. Quit the app first.' \
		'  setup                           Install the LaunchAgent without starting the companion.' \
		'  install                         Run setup and start (legacy shortcut).' \
		'  start                           Start the companion.' \
		'  status                          Show the companion status.' \
		'  restart                         Restart the running companion.' \
		'  stop                            Stop the companion.' \
		'  logs [LOG_ARGS="-n 200 -F"]      Show the companion log.' \
		'  backup                          Back up the library.' \
		'  restore BACKUP=/path/to/backup  Restore the library. Stop the companion first.'

ci check build: export GOWORK := off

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

update-desktop:
	@set -eu; \
	app="$(desktop_app)"; \
	previous="$$app"; \
	if [ ! -e "$$app" ] && [ ! -L "$$app" ]; then \
		previous="$$(dirname "$$app")/Character Card Manager.app"; \
	fi; \
	if [ -L "$$previous" ] || [ "$$(plutil -extract CFBundleIdentifier raw -o - "$$previous/Contents/Info.plist" 2>/dev/null)" != local.character-card-manager ]; then \
		printf 'Expected Character Cabinet or its previous installation at %s\n' "$$previous" >&2; exit 1; \
	fi; \
	stage=$$(mktemp -d "$$(dirname "$$app")/.ccm-update.XXXXXX"); \
	trap 'rm -rf "$$stage"' EXIT; \
	bundle="$$stage/$$(basename "$$app")"; \
	ditto "$$previous" "$$bundle"; \
	mise exec -- sh scripts/build-desktop.sh "$$stage/build"; \
	mv -f "$$stage/build/cabinet-desktop" "$$bundle/Contents/MacOS/"; \
	rm -f "$$bundle/Contents/MacOS/ccm-desktop"; \
	mv -f "$$stage/build/AppIcon.icns" "$$bundle/Contents/Resources/"; \
	plutil -replace CFBundleExecutable -string cabinet-desktop "$$bundle/Contents/Info.plist"; \
	plutil -replace CFBundleIconFile -string AppIcon "$$bundle/Contents/Info.plist"; \
	plutil -replace CFBundleDisplayName -string 'Character Cabinet' "$$bundle/Contents/Info.plist"; \
	plutil -replace CFBundleName -string 'Character Cabinet' "$$bundle/Contents/Info.plist"; \
	plutil -replace LSMinimumSystemVersion -string 27.0 "$$bundle/Contents/Info.plist"; \
	codesign --force --sign - "$$bundle"; \
	codesign --verify --strict "$$bundle"; \
	if pgrep -x -u "$$(id -u)" 'ccm-desktop|cabinet-desktop' >/dev/null; then \
		printf 'Quit the desktop app before updating it.\n' >&2; exit 1; \
	fi; \
	swift -e 'import Darwin; let a = CommandLine.arguments; let old = a[2], app = a[3]; if old != app && renameatx_np(AT_FDCWD, old, AT_FDCWD, app, UInt32(RENAME_EXCL)) != 0 { perror("Could not rename the app bundle"); exit(1) }; if renameatx_np(AT_FDCWD, a[1], AT_FDCWD, app, UInt32(RENAME_SWAP)) != 0 { perror("Could not replace the app bundle"); if old != app && renameatx_np(AT_FDCWD, app, AT_FDCWD, old, UInt32(RENAME_EXCL)) != 0 { perror("The unchanged app remains at the new path") }; exit(1) }' "$$bundle" "$$previous" "$$app"; \
	printf 'Updated %s\n' "$$app"

logs:
	@tail $(LOG_ARGS) "$(log_file)"

backup:
	@mise exec -- go run ./cmd/ccm-companion -data-dir "$(HOME)/.local/share/character-card-manager" backup

restore:
	@test -n "$$BACKUP" || { echo 'Usage: make restore BACKUP=/path/to/backup' >&2; exit 1; }
	@if launchctl print "$(service)" >/dev/null 2>&1; then echo 'Run make stop before restoring.' >&2; exit 1; fi
	@mise exec -- go run ./cmd/ccm-companion -data-dir "$(HOME)/.local/share/character-card-manager" -port 8765 restore "$$BACKUP"
