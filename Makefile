domain := gui/$(shell id -u)
service := $(domain)/local.ccm-companion
plist := $(HOME)/Library/LaunchAgents/local.ccm-companion.plist
source_plist := $(HOME)/.local/state/character-card-manager/local.ccm-companion.plist
log_file := $(HOME)/.local/state/character-card-manager/companion.log
LOG_ARGS ?= -n 80
export BACKUP

desktop_app := /Applications/Character Cabinet.app

.PHONY: help start restart stop install logs backup restore update-desktop
help:
	@printf '%s\n' 'Usage: make <target>' '' 'Targets:' \
		'  help                            Show this help.' \
		'  update-desktop                  Rebuild and replace the desktop app in /Applications. Quit the app first.' \
		'  install                         Install and start the companion LaunchAgent.' \
		'  start                           Start the companion.' \
		'  restart                         Restart the running companion.' \
		'  stop                            Stop the companion.' \
		'  logs [LOG_ARGS="-n 200 -F"]      Show the companion log.' \
		'  backup                          Back up the library.' \
		'  restore BACKUP=/path/to/backup  Restore the library. Stop the companion first.'

start:
	launchctl bootstrap "$(domain)" "$(plist)"

restart:
	launchctl kill SIGTERM "$(service)"

stop:
	launchctl bootout "$(service)"

install:
	plutil -lint "$(source_plist)"
	mkdir -p "$(dir $(plist))"
	install -m 600 "$(source_plist)" "$(plist)"
	@if ! launchctl print "$(service)" >/dev/null 2>&1; then \
		$(MAKE) start; \
	fi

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
	min_version=27.0; \
	min_flag="-mmacosx-version-min=$$min_version"; \
	CGO_CFLAGS="-O2 -g $$min_flag" CGO_CXXFLAGS="-O2 -g $$min_flag" CGO_LDFLAGS="-O2 -g $$min_flag" \
		mise exec -- go build -tags desktop -ldflags="-extldflags=$$min_flag" -o "$$bundle/Contents/MacOS/cabinet-desktop" ./cmd/cabinet-desktop; \
	rm -f "$$bundle/Contents/MacOS/ccm-desktop"; \
	iconset="$$stage/CharacterCabinet.iconset"; \
	mkdir "$$iconset"; \
	sips -s format png cmd/cabinet-desktop/web/card-mark.svg --out "$$stage/icon.png" >/dev/null; \
	for size in 16 32 128 256 512; do \
		sips -z "$$size" "$$size" "$$stage/icon.png" --out "$$iconset/icon_$${size}x$$size.png" >/dev/null; \
		sips -z "$$((size * 2))" "$$((size * 2))" "$$stage/icon.png" --out "$$iconset/icon_$${size}x$$size@2x.png" >/dev/null; \
	done; \
	rm -f "$$bundle/Contents/Resources/AppIcon.icns"; \
	iconutil -c icns "$$iconset" -o "$$bundle/Contents/Resources/AppIcon.icns"; \
	plutil -replace CFBundleExecutable -string cabinet-desktop "$$bundle/Contents/Info.plist"; \
	plutil -replace CFBundleIconFile -string AppIcon "$$bundle/Contents/Info.plist"; \
	plutil -replace CFBundleDisplayName -string 'Character Cabinet' "$$bundle/Contents/Info.plist"; \
	plutil -replace CFBundleName -string 'Character Cabinet' "$$bundle/Contents/Info.plist"; \
	plutil -replace LSMinimumSystemVersion -string "$$min_version" "$$bundle/Contents/Info.plist"; \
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
