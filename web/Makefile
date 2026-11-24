NPM ?= npm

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
