# AGENTS.md — AdGuard Home client_v2 (SolidJS Frontend)

## Table of Contents

- [AGENTS.md — AdGuard Home client_v2 (SolidJS Frontend)](#agentsmd--adguard-home-client_v2-solidjs-frontend)
    - [Table of Contents](#table-of-contents)
- [Project Overview](#project-overview)
- [Technical Context](#technical-context)
- [Project Structure](#project-structure)
- [Build And Test Commands](#build-and-test-commands)
    - [Fast verification loop](#fast-verification-loop)
    - [Backend for UI checks](#backend-for-ui-checks)
- [Contribution Instructions](#contribution-instructions)
- [Code Guidelines](#code-guidelines)
    - [System Design](#system-design)
    - [Architecture](#architecture)
    - [Code Quality](#code-quality)
    - [Testing](#testing)
    - [Storybook](#storybook)
    - [Dependency Management](#dependency-management)
    - [Configuration \& Documentation](#configuration--documentation)
    - [Markdown Formatting](#markdown-formatting)
    - [Other](#other)
        - [Accessibility](#accessibility)
        - [Commits](#commits)
        - [Translations](#translations)

# Project Overview

`client_v2` is the next-generation web UI for **AdGuard Home**, written in
**SolidJS** and TypeScript. It is a multi-entry single-page application that
runs in the browser and communicates with the AdGuard Home backend over its
HTTP `/control` JSON API.

The app ships four separate HTML entry points that share the same codebase,
styles, and theme system:

- `main` — the dashboard / control panel (HashRouter SPA)
- `install` — the first-run setup wizard
- `login` — the sign-in page
- `forgot_password` — the password-reset flow

It replaces the legacy React-based client (`client/`) and is built with
Webpack, styled with PostCSS + CSS Modules, and tested with Vitest (unit) and
Playwright (e2e).

# Technical Context

- **Language/Version**: TypeScript 5.4+ (`strict: false`, `noImplicitAny: true`)
- **UI Framework**: SolidJS 1.9 (`solid-js`, `@solidjs/router` 0.15 with
  `HashRouter`)
- **UI Primitives**: `@ark-ui/solid` (headless components),
  `@modular-forms/solid` (form state)
- **Build Tooling**: Webpack 5 (`webpack.common.js` / `webpack.dev.js` /
  `webpack.prod.js`), Babel (`babel-preset-solid`), PostCSS
- **Styling**: PostCSS (`postcss-import`, `postcss-nested`, `autoprefixer`) +
  CSS Modules (`.module.pcss`); design tokens via CSS custom properties
- **State**: SolidJS `createStore` module-scoped stores (no Redux, no Context
  providers)
- **HTTP**: Native `fetch` wrapped in a single `Api` class
- **i18n**: `@adguard/translate` with 35 bundled locales from `src/__locales/`
  (generated from `.twosky.json` via `npm run locales:generate`) and
  blocked-service group names from `src/__locales-services/` (the
  Hostlists Registry `hostlists-registry` Twosky project)
- **Testing**: Vitest 4 + `@solidjs/testing-library` (unit);
  Playwright 1.56 (e2e against a real backend)
- **Component catalog**: Storybook 10 with `storybook-solidjs-vite` on a Vite
  builder — development/documentation only, the production build stays on
  Webpack
- **Linting/Formatting**: ESLint 8 (`@typescript-eslint`, `eslint-plugin-solid`,
  `eslint-plugin-prettier`), Prettier 3
- **Storage**: Browser `localStorage` (language, theme); no database.  The theme
  of a signed-in operator lives in the server profile and is mirrored to
  `localStorage['account_theme']` for the inlined pre-paint script; a userless
  (auth-disabled or GL-iNet) install keeps the theme only in `localStorage`
- **Target Platform**: Modern evergreen browsers (see `browserslist` in
  `package.json`); output is static assets served by the Go backend
- **Project Type**: Website (single, browser-resident SPA)
- **Performance Goals**: N/A (not formally documented)
- **Constraints**: Output is embedded into the Go binary's `build/static/`;
  the dev server proxies to a running AdGuard Home instance
- **Scale/Scope**: Single-user admin UI (one operator per AdGuard Home
  installation)

# Project Structure

```text
client_v2/
├── src/
│   ├── index.tsx                  # Main app entry (renders <App/>)
│   ├── index.pcss                 # Global CSS (vars, reset)
│   ├── initialState.ts            # Domain model types + initial form state
│   ├── api/                       # Orval-generated typed client + customFetch mutator
│   ├── common/
│   │   ├── controls/              # Input primitives (Checkbox, Input, Select, Switch, …)
│   │   ├── ui/                    # Higher-level UI (Button, Dialog, Table, Tabs, Sidebar, …)
│   │   ├── intl/                  # i18n setup (@adguard/translate)
│   │   └── styles/                # Theme tokens (vars.css, colors/light|dark|adg.css)
│   ├── components/                # Feature/page components (Dashboard, Clients, QueryLog, …)
│   │   ├── App/                   # Root component — HashRouter + layout + <Route>s
│   │   ├── Routes/Paths.ts        # Route path constants
│   │   └── Stats/                 # Dashboard "Show more" detail pages (top clients, domains, upstreams)
│   ├── helpers/                   # Pure utilities, validators, theme helpers
│   ├── hooks/                     # Shared SolidJS hooks
│   ├── lib/                       # Theme aggregation, misc utils
│   ├── store/types.ts             # Legacy type re-exports (post-Redux)
│   ├── stores/                    # SolidJS createStore modules — one per domain
│   ├── types/                     # css-modules.d.ts ambient declarations
│   ├── login/                     # Standalone login entry
│   ├── install/                   # Standalone install-wizard entry
│   ├── forgot_password/           # Standalone password-reset entry
│   ├── __locales/                 # Translation JSON (en, ru, de, …)
│   ├── __locales-services/        # Hostlists Registry blocked-service names
│   ├── stories/                   # Storybook docs pages (theme tokens, icon gallery)
│   └── __tests__/                 # Vitest unit/integration tests
├── tests/e2e/                     # Playwright e2e specs
├── .storybook/                    # Storybook config (Vite preview, docs)
├── public/                        # HTML entry points + `theme-bootstrap.js` (inlined pre-paint theme script)
├── scripts/                       # check-translations.js, translation-audit.js, theme-bootstrap-template.js
├── webpack.common.js              # 4 entry points, loaders, path aliases
├── webpack.dev.js                 # Dev server + backend proxy
├── webpack.prod.js                # Production build
├── tsconfig.json                  # Path aliases: panel/* → src/*, Twosky → ../.twosky.json
├── vitest.config.ts               # jsdom + vite-plugin-solid
├── playwright.config.ts           # e2e config (base URL :3000)
├── postcss.config.js              # postcss-import + nested + autoprefixer
├── package.json                   # Scripts + dependencies
└── constants.js                   # BUILD_ENVS, BASE_URL = 'control'
```

# Build And Test Commands

All commands are run from the `client_v2/` directory. If your terminal's
working directory is the repo root (or anywhere else), `cd client_v2` first —
never run `npm`/`npx` from the repo root.

| Task                                 | Command                        |
| ------------------------------------ | ------------------------------ |
| Dev server (proxies to backend)      | `npm run dev`                  |
| Production build                     | `npm run build-prod`           |
| Dev build (no server)                | `npm run build-dev`            |
| Watch build                          | `npm run watch`                |
| Storybook (component catalog)        | `npm run storybook`            |
| Storybook static build               | `npm run build-storybook`      |
| Type check                           | `npm run typecheck`            |
| Lint                                 | `npm run lint`                 |
| Lint + format fix                    | `npm run lint:fix`             |
| Unit tests (single run)              | `npm run test`                 |
| Unit tests (single file)             | `npm run test -- <path>`       |
| Unit tests (watch)                   | `npm run test:watch`           |
| E2e tests                            | `npm run test:e2e`             |
| E2e interactive UI                   | `npm run test:e2e:interactive` |
| Locale codegen                       | `npm run locales:generate`     |
| Locale freshness check               | `npm run locales:check`        |
| Translation check                    | `npm run translations:check`   |
| Full check (lint + typecheck + test) | `npm run check`                |

> **Note**: `npm run test` runs the **entire** suite. While iterating, run a
> single file with `npm run test -- <path>`, optionally filtered to one
> test by name with `-t "<name>"` (a regex matching test names containing the
> pattern). Run `npm run check` only once, at the end — see "Fast
> verification loop" below.

### Fast verification loop

While iterating, run the focused command and read its result directly: the
terminal tool reports the exit code, and any output over 20 KiB is saved to a
temp file whose path you can search.

```bash
# If your terminal's working directory is the repo root, cd client_v2 first.
npm run typecheck
npm run test -- src/__tests__/stats-pages/stats-page.test.tsx -t "<name>"
```

Replace the path with the file you are working on. Do not chain these into
`... > log 2>&1; echo "exit:$?"; tail log` one-liners: the trailing `tail`
becomes the reported exit code, the redirect hides the output, and the line
falls outside the terminal allow-list, so every run needs manual approval.

Only slow commands you will re-read — the full `npm run check`,
`npm run build-prod` — may be capped to one stable log file, reused across
runs; confirm the command actually ran before trusting its log. A stale log
from an earlier run is the easiest way to "verify" a fix that was never
checked.

### Backend for UI checks

Find a running instance with `curl` or `netstat`, never `lsof`: as a non-root
user `lsof` hides root-owned sockets, and a root-owned (mode `0600`)
`AdGuardHome.yaml` means the instance runs as a service under `root`. The
signature is `GET /control/status` — `401` (login required) or `200` (auth
disabled) on AdGuard Home, `404` on an unrelated server, and a connection
error when nothing listens. The port is `bind_port` from `AdGuardHome.yaml`;
if that file is unreadable, probe the ports listed by
`netstat -an -p tcp | grep LISTEN`.

If no instance is running, do not hand-roll a backend or a proxy — start the
disposable one the e2e suite uses, from the repository root:

```sh
./AdGuardHome --local-frontend -v -c /tmp/AdGuard.e2e.yaml --work-dir /tmp/AdGuard.e2e.work
```

- `npm run test:e2e` writes that config and work dir through
  `tests/e2e/prepareConfig.mjs`; the `webServer` block in
  `playwright.config.ts` holds the exact command and the `E2E_*` values.
- `--local-frontend` serves `../build/static/` from disk, so
  `npm run build-dev` plus a page reload shows your change.
- It listens on `http://127.0.0.1:3000` (not `bind_port`) and is disposable:
  sign in with the test account in `tests/constants.ts`, not with the user's
  `.env.local` credentials. Outside CI, Playwright reuses a running instance.

# Contribution Instructions

- You MUST verify your work with the linter, formatter, and type checker.

    Run only the npm scripts, from the `client_v2/` directory. Do not invoke
    the underlying binaries directly (`npx eslint ...`, `npx tsc`,
    `npx vitest`, `node_modules/.bin/...`, etc.) — the scripts are the only
    supported commands. In particular, never run `npx` from the repo root:
    the repository has no root `package.json`, so `npx` tries to download the
    tooling from the npm registry and can hang for minutes. Ad-hoc `npx` calls
    can also install tooling into the repo root instead of
    `client_v2/node_modules`:
    - `npm run check` — the full gate (lint + typecheck + unit tests)
    - `npm run lint` to run the linter
    - `npm run lint:fix` to fix linting and formatting issues automatically
    - `npm run typecheck` to check for type errors
    - `npm run test` to run the unit tests
    - `npm run test -- <path> [-t "<name>"]` to run a single test file,
      optionally filtered to one test by name — see "Fast verification loop"

- You MUST update the unit tests for changed code. New stores, helpers, and
  components should have corresponding tests under `src/__tests__/`.

- You MUST run `npm run check` after completing your changes: lint,
  typecheck, and all unit tests must pass before the task is done.

- You MUST verify UI changes against the running AdGuard Home instance, not
  the webpack dev server: rebuild with `npm run build-dev` (quick iteration)
  or `npm run build-prod` (final check) — both emit to `../build/static/` —
  and open `http://127.0.0.1:<bind_port>/` from the local `AdGuardHome.yaml`
  (commonly `3001` or `80`, never webpack's `8080`). See "Backend for UI
  checks" above to find or start an instance when nothing is running, or when
  that config is unreadable (root-owned) and the dev server falls back to
  `0.0.0.0:80` without a backend.

- When you need to sign in to the running AdGuard Home instance to verify UI
  changes in the browser, read the credentials from `client_v2/.env.local`
  (git-ignored; keys `ADGUARD_TEST_USERNAME` / `ADGUARD_TEST_PASSWORD`).
  Never echo the password into the chat, terminal output, or log files, and
  never commit or copy the file elsewhere. If the file is missing, ask the
  user for the login and password with `#tool:vscode/askQuestions` — do not
  guess credentials or reuse hardcoded ones.

- When making changes to the project structure, ensure the Project Structure
  section in `AGENTS.md` is updated and remains valid.

- If the prompt essentially asks you to refactor or improve existing code,
  check if you can phrase it as a code guideline. If it is possible, add it to
  the relevant Code Guidelines section in `AGENTS.md`.

- After completing the task you MUST verify that the code you have written
  follows the Code Guidelines in this file.

# Code Guidelines

## System Design

`client_v2` is a browser-resident SPA — it runs entirely client-side and has
no server process of its own. Design for the browser environment:

- **Stateless client, stateful backend.** The UI holds no durable state; all
  configuration and data persist in the AdGuard Home backend via the `/control`
  HTTP API. Treat the browser as a thin view layer.
- **Single source of HTTP.** All backend calls go through the orval-generated
  typed client in `src/api/generated.ts` (with the `customFetch` mutator in
  `src/api/customFetch.ts`). Do not call `fetch` directly from components
  or stores — import a generated function instead.
- **No shared server memory.** Multiple browser tabs / reloads are independent;
  never rely on in-memory module state surviving a reload. Re-fetch data in
  component `onMount` rather than assuming a store is already populated.
- **Disposability.** The app boots in the browser on demand; clean up
  subscriptions and timers in `onCleanup` to avoid leaks across route changes.
- **HashRouter routing.** The main app uses `HashRouter`; route paths are
  defined as constants in `src/components/Routes/Paths.ts`. The three
  standalone pages (`install`, `login`, `forgot_password`) are separate entry
  points, not routes inside the main app.
- **Theme via attributes, not JS state.** Theming is driven by the
  `data-theme` attribute on `<html>` and CSS custom properties; switch themes
  through `setUITheme` in `src/helpers/helpers.tsx`, not by toggling
  component-level classes.  The server profile is authoritative for the
  signed-in operator: `getProfileData` in `src/stores/dashboard.ts` feeds its
  theme into the `App` effect, and `setUITheme` persists the *requested* value
  (including `"auto"`) to `localStorage['account_theme']`.  The pre-paint
  script, `public/theme-bootstrap.js`, reads that key; `webpack.common.js`
  inlines it into every entry point via the `themeBootstrapScript` parameter,
  so the key must match `LOCAL_STORAGE_KEYS.THEME`
  (`src/__tests__/theme-bootstrap.spec.ts` guards this).  A userless install
  ignores the profile theme, since the API only echoes the config default
  there, and falls back to `getTheme()`.
- **Static asset output.** The production build emits static files into
  `../build/static/` which the Go binary embeds. Do not introduce runtime
  server requirements (Node, databases, etc.) — the built output must be
  plain static files.

## Architecture

Universal design principles the codebase follows:

- **Separation of Concerns** — UI components, state stores, API access, and
  pure helpers live in distinct directories.
- **Single Responsibility Principle** — each store module owns one domain;
  each component one page or control.
- **Dependency Direction** — dependencies point downward: components → stores
  → api → backend. Stores never import components; api never imports stores.
- **Explicit Boundaries** — modules interact through named exports; no
  reaching into another module's internals.
- **Data Flow Clarity** — user action → store action function → generated
  API function → `setState` → reactive UI update. Data moves in one
  predictable path.
- **Minimize Coupling, Maximize Cohesion** — stores are self-contained and
  imported directly (no Context providers); components depend on narrow store
  exports.
- **Make Invalid States Impossible** — domain types in `initialState.ts`
  constrain shapes; form builders (e.g. `buildClientConfig`) normalize/sanitize
  before submission.
- **Observability Built-in** — errors surface as user-facing toasts via the
  `toasts` store; `console.warn`/`console.error` are allowed but
  `console.log` is lint-disallowed.
- **Keep It Boring** — prefer SolidJS primitives (`createSignal`,
  `createMemo`, `createStore`) over clever abstractions.

The easiest way to achieve these principles is **layered architecture**.
This project's layers, from top to bottom:

| Layer      | Responsibility                     | Examples                                               |
| ---------- | ---------------------------------- | ------------------------------------------------------ |
| Components | Render UI, handle user interaction | `src/components/Dashboard/`, `src/components/Clients/` |
| Common UI  | Reusable controls and primitives   | `src/common/controls/Select/`, `src/common/ui/Button/` |
| Stores     | Domain state + async actions       | `src/stores/clients.ts`, `src/stores/queryLogs.ts`     |
| API        | HTTP transport to backend          | `src/api/generated.ts`, `src/api/customFetch.ts`       |
| Helpers    | Pure utilities, validators         | `src/helpers/`, `src/lib/`                             |

```text
Components (pages, controls)
     ↓
Stores (domain state + actions)
     ↓
API (generated functions → customFetch → fetch /control)
     ↓
AdGuard Home backend (Go)
```

Components may call stores and helpers. Stores may call the API. The API layer
must not depend on stores or components. Helpers are pure and dependency-free.

**Known exclusions** (to be fixed):

- `src/store/types.ts` is a leftover from the Redux era that only re-exports
  types from `initialState.ts`. New code should import types directly from
  `panel/initialState`; this shim exists for backward compatibility.

## Code Quality

- **Path aliases**: Use the `panel/*` alias for all `src/` imports
  (e.g. `import { status } from 'panel/api/generated'`). Use `Twosky` for the
  root `.twosky.json` config. Avoid deep relative paths (`../../..`).
- **Component conventions**: PascalCase directories and component files.
  Each component lives in its own directory with an `index.tsx` and a
  co-located `*.module.pcss`. Sub-components go in a `blocks/` subfolder.
- **Props**: Use `splitProps` from `solid-js` to separate local props from
  forwarded props (see `src/common/ui/Button`). Name the props type after the
  component (e.g. `ButtonProps`) and export it when consumers need it; prefer
  `type` over `interface`. Prefer explicit prop types over `any`.
- **CSS Modules**: Import component styles as `s` — `import s from
'./Foo.module.pcss'` — and reference classes as `s.button`, `s[variant]`.
  Compose conditional classes with `clsx`, imported as `cn`:
  `import cn from 'clsx'` (e.g. `cn(s.button, s.primary, { [s.active]: on() })`).
- **Hover styles**: Wrap `:hover` styling in `@media (hover: hover)` so touch
  devices do not keep a stuck highlight after a tap. Gate `:hover` together
  with `:focus` on row links, since a tap also focuses an `<a>` in Chrome;
  leave `:focus-visible` outlines ungated for keyboard users.
- **Colors**: Never hardcode color hex values in `.pcss` or inline styles.
  Always reference the CSS custom properties defined in
  `src/common/styles/vars.css` and `src/common/styles/colors/*.css`
  (`var(--default-main-text)`, `var(--default-page-background)`, …). Light and
  dark themes are toggled via the `data-theme` attribute on `<html>`, so using
  the variables handles dark mode automatically. Prefer the semantic tokens
  (`--default-item-divider`, `--default-product-icon`, `--default-error-link`)
  over the raw palette values (`--gray-30`, `--product-primary-50`, …) so the
  element keeps the right _context_: an icon token for an icon, a link token
  for text.
- **Typography**: Do not hardcode `font-size`, `line-height`, or `font-weight`
  in a `.pcss` file. Use the typography classes from `panel/lib/theme` via
  `cn(...)` — `theme.title.h0`–`h6` for headings and `theme.text.t1`–`t4` for
  body copy, with the `theme.text.condenced` / `semibold` / `medium` modifiers
  as needed (e.g. `cn(theme.text.t3, s.label)`). The local class then carries
  only layout, never the same properties.
- **No inline styles**: Do not use the `style` attribute on elements. All
  styling belongs in co-located CSS Modules (`.module.pcss`) using class
  names. If a value must be dynamic, drive it through a CSS custom property or
  a conditional class via `cn(...)`, not an inline `style`. Exception: a single
  computed pixel offset for a dragging/positioning edge case may be acceptable
  when no class-based solution exists — justify it in a comment.
- **Comments**: Write comments only where they earn their place, and keep
  them useful and compact — one or two lines explaining a non-obvious
  _why_: a workaround, a browser quirk, or a cross-file constraint a
  reader would otherwise break. Do not narrate what a rule or function
  does, restate selector/property names, or spell out measurements,
  arithmetic, and design history; that belongs with the value it
  constrains or in the PR description. Applies to `.pcss`, `.tsx`, and
  tests alike. Delete a comment once the code it describes changes.
- **Reactivity**: Use `createSignal` for local state, `createMemo` for
  derived values, `createEffect` for side effects, `onMount` for initial data
  fetches, and `onCleanup` for teardown. Do not read signals imperatively
  inside event handlers without `untrack` when needed.
- **Memo placement in `<Tabs>` children**: Don't put a `createMemo` that reads
  an async store inside a component rendered as `<Tabs tabs={[...]}>` content.
  `intl.getMessage()` calls in the `tabs` array subscribe to `lang()` —
  when it changes SolidJS swaps the child instance, disposing its memos.
  Instead, **lift the memo to the parent** and pass the value as a prop.
  If the child uses that prop in a `render` closure inside another
  `createMemo` (e.g., table columns), **access the prop in the memo body**
  so SolidJS tracks the dependency.
- **Stores**: Module-scoped `createStore` singletons exported directly — no
  Context/Provider. Async actions set a `processing*` flag, call generated
  API functions, then `setState`. Errors are reported via `addErrorToast`.
- **Naming**: Files `PascalCase.tsx` for components, `camelCase.ts` for
  stores/helpers. CSS module files `*.module.pcss`.
- **Error handling**: API errors throw from `customFetch.ts`; store actions
  catch and surface a toast. Do not swallow errors silently.
- **Logging**: `console.warn` and `console.error` are allowed; `console.log`
  is disallowed by ESLint.
- **IP and CIDR validation**: Validate addresses and ranges with the
  `ipaddr.js`-backed helpers in `panel/helpers/helpers` (`isValidIpv6`,
  `isValidCidr`, `isIpInCidr`), not with hand-rolled regexes. IPv6 syntax is
  too easy to get subtly wrong — embedded dotted-decimal IPv4, zone IDs,
  prefix-length bounds — and a wrong pattern fails silently.
- **Static analysis gates**: ESLint, Prettier, and `tsc --noEmit` must pass.
  `@typescript-eslint/no-explicit-any` is off (legacy), but prefer concrete
  types for new code. Unused vars must be prefixed with `_`.
- **Avoid non-null assertions**: Do not use the TypeScript `!` operator. Use
  type narrowing, optional chaining, or SolidJS control-flow render props to
  guarantee values are defined.
- **Do not modify linter/formatter configs** without justification; they
  enforce the conventions above.

## Testing

- **Unit tests**: Vitest, configured in `vitest.config.ts` (jsdom environment,
  `vite-plugin-solid`). Test files live under `src/__tests__/` and match
  `*.{test,spec}.{ts,tsx}`.
- **Component tests**: Use `@solidjs/testing-library` — `render(() => <Comp/>)`,
  `screen.getByTestId`, `fireEvent`/`userEvent`. Setup file
  `src/__tests__/setup.ts` auto-cleans after each test and adds
  `@testing-library/jest-dom` matchers.
- **Store/helper tests**: Call exported action/builder functions directly and
  assert on returned values or state (e.g.
  `src/__tests__/clientForm/buildClientConfig.test.ts`). Mock generated API
  functions when a test would otherwise hit the network.
- **Naming**: Mirror the source path under `__tests__/`
  (e.g. `stores/clients.ts` → `__tests__/stores/clients.test.ts`).
- **Never repeat user-facing copy in a test.** `src/__locales/en.json` owns the
  wording, so assert through `panel/__tests__/helpers/copy`:
    - `copy('key', values?)` — the value a function returns (validator message,
      store field).
    - `copyInDom('key', values?)` — the same text as `getByText` and friends see
      it, with whitespace collapsed (some values use a non-breaking space).
    - `createIntlMock()` — backs `vi.mock('panel/common/intl', …)` from the base
      locale, so components render real copy and a renamed key throws instead of
      silently rendering the key itself.
      Use literal strings only for fixture data (a domain, an IP address, or a
      test-only label). `no-inline-copy.spec.ts` fails the build when a literal
      matches a base-locale value, so this is enforced, not just requested.
- **Assert whole-config payloads.** The backend replaces the entire TLS
  config on every save (`POST /control/tls/configure` is PUT, not PATCH), so a
  field missing from an expected payload is a field left behind on the server.
  Spell the payload out in the test instead of deriving it from the defaults.
- **E2E tests**: Playwright, configured in `playwright.config.ts`
  (`testDir: ./tests/e2e`, base URL `http://127.0.0.1:3000`). Specs run against
  a real AdGuard Home backend prepared by `scripts/prepareConfig.mjs`. E2E
  tests are not part of `npm run check`; run them explicitly with
  `npm run test:e2e`.
- **All unit tests must pass before merge** (`npm run test`).

### Storybook

- Storybook is a **development and documentation** build on Vite. Webpack
  stays the production build; never import Storybook-only code from
  application modules.
- A component's story sits next to it as `<Component>.stories.tsx`
  (e.g. `src/common/ui/Button/Button.stories.tsx`). The glob loads every
  `*.stories.tsx` under `src/`; pages and store-backed components are out of
  scope. The sidebar group comes from the story `title`, not from the file
  location — `Controls/*` for `src/common/controls/`, `UI/*` for
  `src/common/ui/`.
- Docs-only pages with no component behind them live in `src/stories/`, next
  to the shared story layout helpers in `src/stories/Stories.module.pcss`.
  The design tokens are grouped as `Theme/*`, the icon gallery as `UI/Icons`.
- Add or update a story when a common component's props or states change.
  Stories are typechecked and linted with the rest of `src`, so a broken
  story fails `npm run check`.
- Storybook does not type `argTypes`, so a select control's `options` must
  come from the component, never from a hand-copied list: export the values
  as an `as const` list and derive the prop union from it
  (`BUTTON_VARIANTS`/`BUTTON_SIZES`, `SELECT_SIZES`, `SELECT_MENU_SIZES`,
  `TOOLTIP_POSITIONS`, `INPUT_SIZES`, `TEXTAREA_SIZES`), then spread it in
  the story. A typed hand-copy only rejects invalid values; a newly added
  member is still missed. Controls whose values are a curated subset of a
  DOM union (e.g. `Input`'s `type`) keep a literal list.
- The preview imports `src/index.pcss`, mounts the `<Icons/>` sprite once and
  pins the locale to English from `.storybook/preview-head.html`. Switch the
  theme with the `Theme` toolbar, which sets `data-theme` on `<html>`.
- CSS-module class names are exported as-is, matching webpack
  (`s.height_xs`). Vite has no `localsConvention: 'asIs'` value and setting
  it empties the class map; Vite's default already matches webpack.
- `storybook-solidjs-vite` ships its own TypeScript 6 for docgen, which takes
  over the `node_modules/.bin/tsc` link, so `npm run typecheck` runs the
  project compiler directly
  (`node ./node_modules/typescript/bin/tsc`). Keep it that way.
- `npm run build-storybook` writes `storybook-static/` (git-ignored). It is a
  local development tool: nothing from it ships and it is not run in CI.
  Stories are still covered there by `npm run typecheck` and `npm run lint`.

## Dependency Management

- **Pin all dependency versions explicitly.** Do not introduce version ranges
  that allow automatic upgrades to untested versions.
- **Prefer vanilla solutions.** Use the browser's built-in APIs (`fetch`,
  `crypto.randomUUID` via `nanoid`, CSS custom properties) when they adequately
  solve the problem. Only add a dependency when it provides significant value
  over a vanilla implementation.
- **Reputable sources only.** Dependencies must come from well-established,
  actively maintained projects.
- **Avoid unpopular libraries.** Do not add niche or obscure packages with
  limited community adoption.
- **Minimize dependency count.** Each new dependency increases bundle size and
  maintenance burden; justify every addition.
- **Use the latest stable version** when adding a new dependency — check the
  npm registry for the current stable release rather than copying a stale
  version.

**Rationale**: Fewer, well-vetted dependencies reduce security
vulnerabilities, supply-chain risk, and long-term maintenance cost.

**Known exclusions** (to be fixed):

- Most dependencies in `package.json` use caret ranges (`^`) rather than exact
  pins. This should be tightened to exact versions over time.
- `lodash` is a large dependency; prefer importing only the specific functions
  needed or replacing with native equivalents where possible.

## Configuration & Documentation

- **Runtime configuration**: The dev server (`webpack.dev.js`) reads the
  backend host/port from the root `AdGuardHome.yaml` (gitignored, local
  config) and proxies `/control` requests to it. The dev server runs on
  `bind_port + 8000` (overridable via `DEV_SERVER_PORT`), NOT webpack's
  default `8080`. The AdGuard Home instance itself is reachable at
  `http://127.0.0.1:<bind_port>/` — commonly `3001` or `80`.
- **Build configuration**: `BUILD_ENV` (`dev`/`prod`) is set via `cross-env`
  in npm scripts and read from `constants.js`. `BASE_URL = 'control'` is the
  API path prefix.
- **Path aliases**: Defined in `tsconfig.json` (`panel/*`, `Twosky`) and
  consumed by Webpack, Storybook, and Vitest (all read `compilerOptions.paths`
  through `scripts/tsconfig-aliases.js`) and by ESLint (through its TypeScript
  import resolver). Update `tsconfig.json` when adding new aliases.
- **i18n**: Locale JSON files live in `src/__locales/`. The base locale and
  language list come from the root `.twosky.json` (via the `Twosky` alias in
  `src/helpers/twosky.ts`). Run `npm run translations:check` after editing
  translation files.
- **Documentation to keep in sync**: Update this `AGENTS.md` Project Structure
  when directories change. Update `CHANGELOG.md` (root) for user-facing
  changes following the config in `changelog.config.js`.
- **No secrets in code.** Never hardcode credentials, tokens, or API keys.
  The app authenticates at runtime via the backend login flow.

## Markdown Formatting

The repository-wide rules live in `.markdownlint.json`, which `make md-lint`
enforces for the root documents and `scripts/*.md`. That configuration sets
`line-length` to `false`, so those files do not hard-wrap paragraphs: keep each
paragraph on one line. The rules below apply to the `client_v2` documents:

- **Line length**: Keep lines at most 80 characters, but don't overwrap the
  lines artificially short just to hit the limit, keep them close to 80
  characters where possible. This is not a hard lint gate, but SHOULD be
  followed for readability. Lines inside fenced code blocks are exempt from
  this limit.
- **Unordered lists**: Use dashes (`-`) for bullet points. Indent nested
  list items by 4 spaces.
- **Continuation lines**: When a list item wraps to the next line,
  align the continuation with the first character of the item text,
  not the list marker. This applies to all list types (ordered and
  unordered).
- **Emphasis**: Use asterisks (`*`) for emphasis (`*italic*`,
  `**bold**`). Do NOT use underscores.
- **Headings**: Duplicate heading names are allowed only among sibling
  headings (same parent level). Avoid duplicates across different levels.
- **Inline HTML**: Avoid raw HTML in Markdown. The only allowed elements
  are `<a>`, `<p>`, `<details>`, `<summary>`, and `<img>`.
- **Trailing spaces**: Do NOT leave trailing whitespace on any line. Do
  NOT use two-space line breaks — use a blank line instead.
- **Bare URLs**: Bare URLs are permitted and do not need to be wrapped
  in angle brackets.
- **Table formatting**: Align table columns with padding when the table fits
  within 80 characters. If the table exceeds 80 characters or triggers an MD060
  linter warning, switch to a compact format using single spaces only. This
  applies to the separator row as well—it should be written as `| --- |`,
  not `|--|`.

    Example of correct layout:

    ```markdown
    | Col1   | Col2   |
    | ------ | ------ |
    | Value1 | Value2 |
    ```

    Do NOT use extra padding or alignment characters beyond single spaces.

**Rationale**: Uniform Markdown formatting improves readability for both
humans and AI agents that consume project documentation.

### CHANGELOG.md Formatting

The root `CHANGELOG.md` follows these rules when adding entries:

- Add entries to the `## [Unreleased]` section between the
  "NOTE: Add new changes BELOW THIS COMMENT." and
  "NOTE: Add new changes ABOVE THIS COMMENT." markers.
- Within a `###` subsection, new entries go ABOVE older ones (newest first).
- Write each entry as a single-line bullet matching the surrounding block's
  indentation — do not wrap entries onto continuation lines.
- Reference issues as `([#1234])` and add the link reference at the bottom of
  the block, keeping the list sorted and aligned with neighboring references.
- Do not reword or reorder existing entries.

## Other

### Accessibility

All interactive components must be keyboard-operable and screen-reader
friendly:

- Use semantic HTML controls for every interaction (`button`, `a`, `input`,
  `select`). Do **not** attach `onClick` to `div`, `span`, or icon elements —
  wrap them in a `<button>`.
- Exception: click-to-focus delegation on a non-interactive wrapper is
  allowed only when it focuses a form control inside that wrapper and
  ignores clicks on interactive descendants. Share one helper between
  the controls that use it.
- Every interactive element must have an accessible name. Icon-only buttons
  must carry `aria-label={intl.getMessage('key')}` — the label string must be
  a dedicated translation key (see existing usage in `Pagination.tsx`,
  `CopiedText.tsx`, `Input.tsx`).
- Visible labels pair a `<label htmlFor={id}>` with a matching input `id`.
- Focusable rows acting as buttons must be keyboard-activatable: `tabindex` of
  `0` plus an `onKeyDown` handler for Enter/Space.
- Any `id` used for labeling must be unique per rendered instance.

### Commits

- Follow the AdGuard Git guidelines for commit headers:
  `pkg: lowercase description`, where `pkg` is the affected directory, or
  `all` for cross-cutting changes. Keep headers within 80 columns. See
  <https://github.com/AdguardTeam/CodeGuidelines/blob/master/Go/Git.md>.
- You MUST NOT put `#<number>` references in a commit message. The remote
  rejects a message that matches the pattern `(?m)(^|[\s(])#\d+\b`.
- Prefix the subject of code commits with the Jira key, for example
  `AGDNS-4717 client_v2: fix the recheck button after a failed update check`.
  Put the GitHub issue link in `CHANGELOG.md`, not in the commit message.

### Translations

- All user-facing strings must be localized. Add new keys to the base locale
  `src/__locales/en.json`; other locales are managed externally via Twosky.
- Locale imports and the blocked-service group map are **generated** — do not
  hand-edit `src/common/intl/locales.generated.ts` or
  `src/common/intl/services.groups.generated.ts`. `npm run locales:generate`
  reads the language lists in `.twosky.json` and the
  `servicesgroup.<id>.name` keys in `src/__locales-services/en.json`, and
  writes both files. Run it when a language or locale JSON file is added or
  removed, or when a `servicesgroup.<id>.name` key is added or removed;
  editing their values alone does not need it. Use the side-effect-free
  `npm run locales:check` to verify freshness of both files instead.
- Access translations via the `intl` object from `panel/common/intl`:
    - `intl.getMessage('key', values?)` — returns a plain localized string.
      Pass interpolation values as the second argument, referenced inside the
      translation value as `%name%` placeholders (e.g.
      `intl.getMessage('client_blocked', { name })` → `"%name% blocked"`).
    - `intl.getPlural('key', number, values?)` — returns a pluralized string
      selected by `number`. Plural values are pipe-delimited into three forms:
      `zero | singular | plural`, each separated by `|`. The leading `|`
      denotes the zero form (used when `number === 0`); it is usually left
      empty, which is why values start with `|`. Use `%count%` (and other
      `%name%`) placeholders for the interpolated count, e.g.
      `"| %count% query total | %count% queries total"`. Always pass the count
      as the second argument and reuse the existing plural key rather than
      branching into separate `getMessage` calls (see
      `Dashboard/blocks/Header/Header.tsx`, `Settings/helpers.ts`).
- **Never use dynamic keys.** Always pass a string literal as the `key`
  argument to `getMessage`/`getPlural`. Do not build keys from variables,
  template literals, or concatenation (e.g. `getMessage(\`btn\_\${action}\`)`).
  Dynamic keys cannot be statically detected, so the translation tooling will
  not pick them up and the strings will go untranslated.
- **Translate while rendering, never at module load.** `getMessage`/`getPlural`
  track the language signal, but a call at module scope — or in a plain `const`
  in a component body, which SolidJS runs once per mount — happens outside any
  tracked scope, so the string keeps whichever language was active when it ran.
  Resolve the translation where it is rendered: inline in JSX, by reading a
  `createMemo` in the JSX expression (`<For each={items()}>`,
  `options={options()}`), or by calling a per-render accessor
  (`label: () => intl.getMessage('key')`, rendered as `config.label()` — see
  `DnsSettings/Cache/blocks/CacheInputDialog.tsx`). `For`'s row mapper runs
  untracked, so only its `each` expression is reactive: a value read inside the
  row body must be resolved at the JSX read site, not in the mapper.
- Do not add duplicate keys to any locale file.
- Run `npm run translations:check` after adding or editing translation keys.
- Every `aria-*` string must have its own dedicated translation key.
