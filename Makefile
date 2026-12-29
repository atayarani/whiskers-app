.DEFAULT_GOAL := help
state := $(HOME)/.local/state/whiskers
domain := gui/$(shell id -u)
label := local.whiskers-companion
service := $(domain)/$(label)
plist := $(HOME)/Library/LaunchAgents/$(label).plist
LOG_ARGS ?= -n 80

.PHONY: help setup start status stop logs

help:
	@printf 'macOS companion: make setup | start | status | stop | logs\n'

setup:
	@bash scripts/setup-capture.sh

start:
	@if ! launchctl print "$(service)" >/dev/null 2>&1; then launchctl bootstrap "$(domain)" "$(plist)"; fi

status:
	launchctl print "$(service)"

stop:
	launchctl bootout "$(service)"

logs:
	tail $(LOG_ARGS) "$(state)/companion.log"
