# Bombers web bootstrap

This directory contains the technical client bootstrap: React owns the DOM root and PixiJS owns a resizable canvas. It does not contain a game screen, game rules, networking, assets, or product design.

## Commands

```sh
npm ci
npm run typecheck
npm run build
make test-unit
make test-browser
```

`test-unit` and `test-browser` invoke separate real Vitest and Playwright runners. Vitest discovers `tests/component/**/*.test.ts(x)`; Playwright discovers `tests/component/**/*.spec.ts`. They are shared component-runner entry points for subsequent cards. An empty suite is not a passing check.

The `#root` element exposes `data-web-bootstrap="ready"` only after JavaScript has initialized PixiJS and attached its canvas. The value is `error` if initialization fails and `stopped` during React cleanup. This is the browser-smoke synchronization contract.

Vite exposes only deliberately prefixed client variables. This bootstrap reads no environment variables and contains no credential or test hook. Production builds contain only the application bundle and its static assets.
