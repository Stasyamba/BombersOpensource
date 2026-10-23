NPM_CACHE ?= /private/tmp/bombers-web-npm-cache
NPM := npm --cache $(NPM_CACHE)

.PHONY: install build typecheck test-unit test-browser

install:
	$(NPM) ci

build:
	$(NPM) run build

typecheck:
	$(NPM) run typecheck

test-unit:
	$(NPM) run test:unit

test-browser:
	$(NPM) run test:browser
