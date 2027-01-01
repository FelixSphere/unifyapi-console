# Unify API fork — branding, licence obligations, and upstream merge runbook

This fork of [QuantumNous/new-api](https://github.com/QuantumNous/new-api) is the
logged-in console for **Unify API** (`app.unifyapi.ai`) and its OpenAI-compatible
relay (`api.unifyapi.ai`).

- **Upstream base:** `v1.0.0-rc.23` (commit `0ab02020`)
- **Fork:** <https://github.com/FelixSphere/unifyapi-console> (public)
- **Marketing site:** separate repo, `FelixSphere/unifyapi` → `www.unifyapi.ai`

---

## AGPLv3 §7(c) statement of changes

> This is a modified version of New API. Modifications by FelixSphere: visual
> rebranding (colour system, typography, logo, page titles), light-only theme
> enforcement, always-mounted upstream attribution, and a multi-tenant account
> model. Complete corresponding source:
> <https://github.com/FelixSphere/unifyapi-console>

## Licence obligations — read before touching anything

Upstream is AGPL-3.0 **plus** a §7 rider in [`NOTICE`](NOTICE) lines 8–25. Two
things are non-negotiable:

1. The attribution notice ("Designed and developed by the project contributors")
   must stay visible in a prominent about/legal/footer location.
2. A visible link to `https://github.com/QuantumNous/new-api` must stay in that
   same prominent location.

Because we serve this over a network, AGPL §13 also entitles our users to the
Corresponding Source of our modified version. **That is why this fork is public** —
keeping it public is what discharges §13. Making it private would require a
process for handing source to any user who asks.

### Why upstream's own attribution is not enough

`<Footer />` mounts in exactly one place, `web/src/features/home/index.tsx`, and
`Home()` returns earlier whenever the `HomePageContent` option is set — which we
do set. `web/src/features/about/index.tsx` likewise only shows its attribution
when the `About` option is empty. A logged-in product configured normally would
therefore render **no attribution at all**.

So we mount it ourselves, unconditionally, in both shells. `web/src/brand/upstream-attribution.tsx`
renders upstream's own `ProjectAttribution` — imported, not re-implemented — so
the notice text and URL stay single-sourced in `footer.tsx` and any upstream
rewording propagates automatically.

**Known gap:** the `/setup` first-run wizard uses neither layout and shows no
attribution. It is a one-time operator bootstrap, not a user-facing surface, so
we have accepted it. If `/setup` ever becomes user-reachable, mount the bar there
too.

### Tripwires

- **Never run a bulk rename over `web/src/i18n/locales/`.** The attribution key
  is obfuscated twice: built at runtime as `['footer', 'new' + 'api',
  'projectAttributionSuffix'].join('.')`, and stored unicode-escaped as
  `footer.newapi.projectAttributionSuffix` at line 2042 of all seven locale
  files. A `grep` for `newapi` will not find it — but a JSON prettifier that
  normalises the escape makes it findable, and the next careless rename deletes
  a licence-required string.
- **Never run write-mode `bun run copyright` over our own files.** It stamps
  `Copyright (C) 2023-2026 QuantumNous … support@quantumnous.com`, which would be
  a false attribution on files FelixSphere wrote and cuts against §7's
  "must not misrepresent the origin". Our files carry a FelixSphere AGPL header;
  the script correctly classifies them as third-party and skips them.
- `node web/scripts/check-brand-invariants.mjs` enforces all of the above and
  runs as a hard gate in `fork-ci.yml`. Do not satisfy it by deleting the check.

---

## Our delta: 5 modified upstream files, 4 new paths

Kept deliberately tiny because upstream ships ~4 commits/day. Measured churn over
the 12 days after upstream's `web/` rewrite: `i18n/locales/en.json` 5 commits,
`styles/index.css` 3, `ci.yml` 2, `package.json`/`bun.lock` 1 each — and **zero**
for every file below.

Every one of our edits carries a `UNIFYAPI-BRAND` comment, so `grep -rn UNIFYAPI-BRAND`
finds the whole delta without consulting git history.

### Modified

| File | Change | Why there |
|---|---|---|
| `web/src/main.tsx` | import `./styles/unifyapi.css` instead of `./styles/index.css` | Our stylesheet re-imports `index.css` first, so upstream's stays **byte-untouched** and merges fast-forward forever. Appending an `@import` inside `index.css` would touch their highest-churn stylesheet, in the exact import block they last edited. |
| `web/src/main.tsx` | import `useAuthStore`; call `watchHubSpotChat(window, router, useAuthStore)` | The router is created here, so this is the one place that sees every route, public and logged-in, next to the auth store that says who is looking. The logic (no inject before the first resolve, sync on each resolved path change, reload on sign-in) lives in our own `brand/hubspot-chat.ts`; this file only carries the import and the one call. |
| `web/src/main.tsx` | render `<CookieNotice router={router} auth={useAuthStore} />` beside `<RouterProvider>` | Mounted once, next to the router it reads the path from, so it covers every route; it shows only where `shouldShowHubSpotChat()` is true for the auth store's visitor (signed out only). The logic lives in our own `brand/cookie-notice.tsx` and `brand/cookie-consent.ts`; this file only carries the import and the one element. |
| `web/src/main.tsx` | `<ThemeProvider defaultTheme='light'>` | Required, not cosmetic. CSS cannot reach the JS consumers of `resolvedTheme` — VChart (`lib/use-chart-theme.ts`, the three dashboard chart components) and Sonner. Without it, charts and toasts render dark on a paper-white page. |
| `web/src/hooks/use-table-url-state.ts` | import `recallTableFilters` / `rememberTableFilters`; read the column filters through the first, call the second where a filter change is written to the URL | The one hook every list table (Users, Keys, Models, Deployments, Redemption Codes, Channels, Usage Logs) reads its filters from, so three lines here cover them all. The logic lives in our own `brand/remembered-table-filters.ts`; a table's faceted filter chips are remembered per signed-in user and page, the URL still wins, and a filter with its own `deserialize` (Channels status, Usage Logs type) is left alone. Operator, 2026-11-22. |
| `…/users/components/users-table.tsx`, `…/models/components/models-table.tsx`, `…/models/components/deployments-table.tsx`, `…/redemption-codes/components/redemptions-table.tsx` | pass `columnVisibilityStorageKey` to `useDataTable` | Upstream's own option, already used by Channels, Keys and Usage Logs: the View column choice is remembered on these four tables too. One added line each. |
| `…/layout/components/authenticated-layout.tsx` | mount `<UpstreamAttribution />`; `<AppHeader showConfigDrawer={false} />`; mount `<SupportWidget />` (the floating support chat, `features/support/widget.tsx`, fixed-position and outside `SidebarInset`, so it never sits in or over the attribution bar) | The config drawer is simultaneously the dark-mode switch and the theme-preset/font/radius picker. Disabling it pins the brand and guarantees `data-theme-preset` is never written to `<body>` — which matters because the preset bridge selector in `theme-presets.css` has specificity (0,4,0) and would out-rank our `:root`. |
| `…/layout/components/public-layout.tsx` | mount `<UpstreamAttribution />`, then `<MalaysianCompany />` below it; default `showThemeSwitch` to `false` | One line covers all nine early returns across `features/home` and `features/about`, plus `/pricing`, `/rankings`, and the legal pages. `public-header.tsx` defaults the switch on. |
| `…/layout/components/footer.tsx` | `export` `ProjectAttribution` | One word, so our bar reuses upstream's notice verbatim instead of duplicating it. |
| `web/index.html` | title, `meta[name=title]`, description, `theme-color: #faf9f6` | First-paint / no-JS / crawler surface only; `main.tsx` overwrites the title from `/api/status` once loaded. Line 5 (`href="/logo.png"`) is left alone — the asset swap covers it. |
| `VERSION` | `unifyapi-v0.1.0+upstream-v1.0.0-rc.23` | Upstream ships this file **empty** (populated only by their release workflow), so a plain `docker build` produces an empty version string. |

### New (ours; no conflict surface)

- `web/src/styles/unifyapi.css` — the entire visual rebrand.
- `web/src/assets/fonts/` — four vendored `latin` woff2 + three OFL-1.1 licences.
- `web/src/brand/upstream-attribution.tsx` — the always-mounted attribution.
- `web/src/brand/malaysian-company.tsx` — the Malaysian company block (operator, 2026-12-31), mounted by
  `public-layout.tsx` and `features/auth/auth-layout.tsx`; not in the signed-in app. Facts in `brand/company.ts`.
- `web/src/brand/hubspot-chat.ts` — HubSpot live chat (portal `46127314`, shared with
  the marketing site). Loaded from the bundle, not `index.html`, so it can stay off
  `/oauth/*` (bind popup), `/chat/*` + `/chat2link` (full-viewport third-party chat
  iframes), `/setup` and the sign-in/sign-up/password-reset pages, and never loads
  when the console is itself framed. **Signed-out visitors only** (operator decision,
  2026-10-02): signed in is the app's own test, a user in `useAuthStore` (as the
  `/_authenticated` guard and `features/home` use). Nothing is injected until the root
  route has awaited the auth bootstrap (the first resolve), so a signed-in user never sees
  it flash in. Signing in on a page that already has the loader (this tab or another)
  reloads it, as a move to a hidden route does, because `widget.remove()` leaves
  HubSpot's analytics and collected-forms scripts live. Signing out injects nothing until
  the next eligible route resolves.
- `web/src/brand/cookie-notice.tsx` + `cookie-consent.ts` — the cookie notice, copied from FelixSphere (same
  copy, look and `localConsent` / `rejectTimestamp` storage). Shown only where HubSpot chat
  loads, so never to a signed-in user and not before auth has answered. Unlike FelixSphere,
  Reject queues HubSpot's `doNotTrack` (Accept opts back in).
  Links to https://www.unifyapi.ai/privacy. Its four strings are in all seven locales.
- `web/src/brand/remembered-table-filters.ts` — remembers a table's filter chips in `localStorage`
  (`unifyapi:table-filters:<user id>:<path>`), read and written by `hooks/use-table-url-state.ts`.
- `web/scripts/check-brand-invariants.mjs` — the licence/brand guard.
- `.github/workflows/fork-ci.yml` — fork-owned CI.
- `BRANDING.md` — this file.
- `model/credit_supplier.go`, `model/credit_lot.go`, `model/credit_supply_consume.go`,
  `model/credit_supplier_portal.go`, `model/credit_supply_terms.go`, `model/credit_share_payout.go`,
  `service/credit_supply.go`, `controller/credit_supply.go`,
  `controller/credit_supplier_portal.go`, `docs/credit-supply.md` —
  the supplier credit supply: third-party vendor credits routed through a channel
  and drawn down at list price, on either of two deals. Bought outright, the
  supplier is paid once at an acquisition rate that doubles as the channel's
  `ChannelCostRatio`. Contributed, nothing is paid up front and the owner is
  paid a share of what their key earns, settled from `credit_share_payouts`; the
  share is the only deal offered to sellers, who file a payout account first.
- `common/build_id.go`, `web/src/lib/stale-bundle.ts`, `web/src/features/errors/stale-bundle-error.tsx`
  (plus the `BUILD_ID` arg in
  `Dockerfile` / `fork-image.yml` and the `unifyapi-build` meta in `rsbuild.config.ts`) —
  a per-build id stamped into the bundle and echoed by the server on every response
  (`X-UnifyAPI-Build`, `/api/status.build_id`), so a tab left open across a release
  gets a "new version available, reload" prompt instead of the /500 page.

### Not touched, on purpose

`LICENSE`, `NOTICE`, `THIRD-PARTY-LICENSES.md`, all 7 `web/src/i18n/locales/*.json`,
`web/scripts/add-copyright.mjs`, `web/scripts/format-with-protected-headers.mjs`,
`web/src/styles/{index,theme,theme-presets}.css`, `web/package.json`, `web/bun.lock`.

Also deliberately skipped, because the runtime options below make them dead code:
`web/src/lib/constants.ts` (`DEFAULT_SYSTEM_NAME`), `common/constants.go`
(`SystemName` — the hottest Go file in range), the `'New API'` literal fallbacks
in `footer.tsx`/`system-brand.tsx`, and the admin-form placeholders.

### Design notes

- **Fonts are vendored, not installed.** `bun add` would touch `package.json` and
  the 322 KB machine-generated `bun.lock`; both `Dockerfile` and `makefile` run
  `bun install --frozen-lockfile`, so a conflicted lockfile breaks the *release*
  build, not just CI.
- **Fonts live in `web/src/assets/fonts/`, not `web/public/fonts/`.** Rspack's
  css-loader resolves `url()` as a module and fails on root-relative `/fonts/…`.
  Relative paths from `src/` let the bundler emit them with content hashes and
  need no `rsbuild.config.ts` change (one fewer upstream file in our delta).
- **Palette uses the marketing site's exact hex** for the warm neutrals
  (`#faf9f6` `#ffffff` `#1c1b19` `#6b6862` `#e7e4dd`) and **Tailwind v4's exact
  OKLCH** for the accent ramp, because the marketing site styles those with the
  `indigo-600` / `emerald-600` utility classes — copying Tailwind's own values
  keeps them pixel-identical rather than approximately close.
- **Light-only** is enforced in two halves: `@custom-variant dark (&:is(.unifyapi-never-dark *))`
  makes the `dark:` utilities in ~81 files inert, and `defaultTheme='light'`
  handles the JS consumers. The palette block targets `:root, .dark` with
  identical values, so it is correct even if the `dark` class ever lands.
- **Not built on `[data-theme-preset='anthropic']`**, tempting as it is (warm
  cream + serif already): it is user-selectable, hard-codes clay `#d97757`, and
  its (0,4,0) bridge selector would out-rank anything we write cheaply.

---

## Runtime configuration (set in the DB, not in code)

These produce **zero** merge conflicts, so anything that is just text or a URL
belongs here rather than in code. `main.tsx` already plumbs `SystemName` →
`document.title` and `Logo` → favicon, cache-first from `localStorage['status']`
then refreshed from `GET /api/status`. There is **no environment variable** for
any of them — DB only, via the admin UI or `PUT /api/option/`.

**Set these on first boot or the console renders as "New API".** Verified: with
`SystemName` unset, the title flips from our static `<title>Unify API</title>` back
to "New API" as soon as `/api/status` resolves.

| Option | Value |
|---|---|
| `SystemName` | `Unify API` |
| `Logo` | `/logo.png` |
| `Footer` | Unify API HTML, and a visible **Source code** link to this fork (discharges §13). Safe: the `footerHtml` branch still renders `<ProjectAttribution inline />`. |
| `About` | Must contain: "Unify API Console is a modified version of **New API**" + link to `https://github.com/QuantumNous/new-api`; the §7(b) notice; the AGPL licence link; the §7(c) statement at the top of this file; and the chain from upstream's own about page — "Based on One API © 2023 JustSong". |
| `HomePageContent` | Unify API console landing (safe: `PublicLayout` now carries attribution unconditionally). |

The split we hold to: **anything visible before `/api/status` resolves, or needed
at build time (fonts, colours, bundled assets, the static `<title>`) goes in
code. Anything that is text or a URL goes in the DB.**

### Also worth configuring

- Default language is Chinese out of the box; set it for an English product.
- Verification and password-reset emails are hardcoded Chinese in
  `controller/misc.go` — they need rewriting for an English product.

---

## Upstream merge runbook

### One-time local setup after cloning

```bash
git remote add upstream https://github.com/QuantumNous/new-api.git
git config remote.upstream.tagOpt --no-tags        # see the warning below
git config merge.keepours.driver true
printf 'web/src/assets/fonts/** merge=keepours\n' >> .git/info/attributes
```

`.gitattributes` is an upstream file, so the merge driver is deliberately kept in
`.git/info/attributes` (untracked) rather than added to it.

### Never push upstream tags to this fork

`docker-build.yml`, `release.yml`, `electron-build.yml`, and
`sync-release-to-gitcode.yml` all trigger on `push: tags: '*'`. A
`git fetch upstream --tags && git push --tags` would fire four upstream release
pipelines inside our fork. Hence `tagOpt = --no-tags`; fetch a tag explicitly:

```bash
git fetch upstream tag v1.0.0-rc.24 --no-tags
```

### Upstream Actions are neutralised via repo state, not by editing files

Editing upstream's seven workflow files would add seven files to our delta and
conflict on every upstream CI change, so we neutralise them through GitHub repo
settings instead. `pr-check.yml` is the dangerous one: it runs
`peakoss/anti-slop` on `pull_request_target` with `close-pr: true`, which
auto-closes our own PRs.

**Current state: Actions are disabled repo-wide.**

```bash
gh api repos/FelixSphere/unifyapi-console/actions/permissions   # {"enabled": false}
```

This is deliberate and is the safe state until the first push. GitHub registers
workflow files lazily — they do not appear in the workflows API until something
triggers them — so they cannot be disabled individually before that first push.
A repo-wide disable is the only way to be safe in the window between forking and
pushing.

**Sequence to switch to selective enablement**, once you are ready for CI:

```bash
# 1. Push. Nothing runs, because Actions are still disabled repo-wide.
git push -u origin brand/unifyapi-rebrand

# 2. Workflows are now registered. Disable every upstream one by id.
gh api repos/FelixSphere/unifyapi-console/actions/workflows \
  --jq '.workflows[] | select(.path | test("fork-ci|dependabot") | not) | .id' \
  | while read -r id; do
      gh api -X PUT "repos/FelixSphere/unifyapi-console/actions/workflows/$id/disable"
    done

# 3. Re-enable Actions repo-wide. Only fork-ci.yml can now run.
gh api -X PUT repos/FelixSphere/unifyapi-console/actions/permissions -F enabled=true

# 4. Confirm. Everything except fork-ci.yml must read disabled_manually.
gh api repos/FelixSphere/unifyapi-console/actions/workflows \
  --jq '.workflows[] | "\(.state)\t\(.path)"'
```

Upstream's `ci.yml` is safe to leave enabled if you want it — it checks out
`github.event.pull_request.base.repo.full_name`, which resolves to this repo in a
fork PR. The four tag-triggered release workflows and `pr-check.yml` are not.

Re-verify after any change to Actions settings, since a repo-wide re-enable does
**not** re-disable individual workflows but a newly-appearing upstream workflow
file will arrive enabled.

### The merge itself

```bash
git switch main && git pull
git fetch upstream tag v1.0.0-rc.NN --no-tags
git switch -c merge/upstream-v1.0.0-rc.NN
git merge v1.0.0-rc.NN          # tag-to-tag, never upstream/main

# Expected conflict set is only:
#   web/src/main.tsx                    (import + provider lines) -> keep both
#   web/index.html                      -> keep ours
#   the three layout/footer edits        -> keep ours
#   web/src/assets/fonts/**              -> --ours (merge driver handles it)

cd web && bun install
node scripts/check-brand-invariants.mjs   # must pass before anything else
bun run typecheck && bun run build
```

Release tags: `unifyapi-v<n>+upstream-v1.0.0-rc.NN` — the suffix records the
exact upstream base, which is what you will want at 3am.

### Post-merge smoke checks

1. `node web/scripts/check-brand-invariants.mjs` passes.
2. Dashboard charts render **light** — the canary for `defaultTheme='light'`
   surviving the merge. If they go dark, `main.tsx` lost the prop.
3. `getComputedStyle(document.documentElement).getPropertyValue('--background')`
   is `#faf9f6`, and `document.fonts.check('16px "Instrument Serif"')` is true.
4. `document.body` has **no** `data-theme-preset` attribute.
5. Set `HomePageContent`, reload the landing page → attribution strip still
   visible. Set `About`, open `/about` → notice and upstream link still there.
6. Log in → attribution strip at the bottom of `/dashboard`, `/channels`,
   `/playground`.

### Gate baseline at v1.0.0-rc.23

Three of upstream's own scripts fail on a **clean** checkout of their release
tag, so `fork-ci.yml` runs them as advisory. Re-check at every bump and promote
them to hard gates once a tag lands green.

| Script | Clean-tree result at rc.23 |
|---|---|
| `bun run typecheck` | green |
| `bun run build` | green |
| `bun run copyright:check` | **fails** — `features/auth/lib/oauth-callback-mode.ts`, `features/channels/lib/channel-field-update.ts` (cosmetic blank line after the licence header) |
| `bun run format:check` | **fails** — `channel-mutate-drawer.tsx`, `channel-form.ts`, `api-key-group-cell.tsx` |
| `bun test` | **fails** — 9 fail / 6 errors (`node:test` vs `bun test` incompatibility) |

We deliberately do **not** "fix" these: the changes are cosmetic, carry no licence
significance, and each one would add an upstream file to our delta for nothing.

---

## Building

`main.go` embeds `web/dist`, so **the Go build fails unless the frontend is built
first**:

```bash
cd web && bun install --frozen-lockfile && bun run build && cd ..
GOWORK=off CGO_ENABLED=0 go build \
  -ldflags "-s -w -X 'github.com/QuantumNous/new-api/common.Version=$(cat VERSION)'" \
  -o unifyapi-console .
```

Requires `bun` (pinned to 1.3.14, matching upstream CI) and Go 1.26.

### Builder API bridge (unreleased)

`model/builder_integration.go` and `controller/builder_integration.go` add an
opt-in server-authenticated Builder account bridge. `model/main.go` registers
its additive identity table; `router/api-router.go` registers its endpoint.
See `docs/builder-integration.md` for scope and incomplete team-credit work.

### Compute billing bridge (unreleased, dark)

`model/compute_hold.go` and `controller/compute_bridge.go` add the console half
of the unify-compute billing bridge: HMAC-signed `/api/compute/v1/*` routes that
verify a key and hold, settle, extend and release wallet quota through the
console's own billing-entity and token paths. `model/main.go` registers its three
additive tables; `router/api-router.go` registers the routes and the expired-hold
sweeper. The routes answer 404 until `COMPUTE_BRIDGE_SECRET` is set. See
`docs/compute-bridge.md`.

### Durable settlement (unreleased)

`model/settlement_outbox.go` makes the post-response wallet/token settlement
and the consume log survive a database that refuses connections: a bounded
retry on connection-class errors only (refused before the statement ran), then
a Redis-or-memory outbox replayed by a worker, exactly once via the additive
`settlement_ledgers` table. `model/db_pool_ceiling.go` caps an unset
`SQL_MAX_OPEN_CONNS` below Postgres `max_connections`. Upstream touch points,
all marked `UNIFYAPI-FORK`: `main.go` (start worker, shutdown flush),
`model/main.go` (migration, pool ceiling), `model/user.go` and `model/log.go`
(retried calls), `service/billing_session.go` (park on refusal).

### Pricing group rename (unreleased)

A pricing group has no id: its name is what logins, API keys, the wallet,
per-model prices and channel rules store. `model/unifyapi_pricing_group_rename.go`
adds `RenamePricingGroup`, which moves every reference in one transaction
without re-homing a wallet, and `protectPricingGroupsInUse`, which refuses a
Group Pricing save that drops a group something still depends on.
`controller/unifyapi_pricing_group_rename.go` serves it at
`POST /api/pricing/group/rename` (root only). In the web console
`group-rename-dialog.tsx` and `group-rename-logic.ts` are new; a saved group's
name is read-only in the table and is changed through the dialog. Upstream
touch points, all marked `UNIFYAPI-FORK`: `model/option.go` (the guard, and one
shared helper for how a stored option is loaded into memory),
`controller/audit.go`, `router/api-router.go`, and in `web/`
`group-ratio-visual-editor.tsx`, `group-ratio-form.tsx`,
`ratio-settings-card.tsx` (which also stops a save at the first setting the
server refuses), `api.ts`, `types.ts` and `usage-logs/lib/format.ts`.

### Access tier groups (unreleased)

A pricing group is a customer with one wallet (`model/customer_wallet.go`). A
group that only grants something, such as access to a model, is not: its
members are strangers. `model/unifyapi_access_tier_group.go` adds the option
`AccessTierGroups` (a JSON list of group names, empty by default) and
`SetPricingGroupAccessTier`, which marks or un-marks one group and refuses when
logins of the group already share a wallet; a login in a marked group keeps a
wallet of its own, as a `default` login does.
`controller/unifyapi_access_tier_group.go` serves it at
`GET` and `POST /api/pricing/group/access-tier` (root only). In the web console
`group-access-tier-dialog.tsx` and `group-access-tier-logic.ts` are new, and
Group Pricing has an "Access tier" box per saved group. Touch points, all
marked `UNIFYAPI-FORK`: `model/customer_wallet.go` (`isCustomerGroupTx` answers
no for a marked group), `model/option.go` (the list is not saved as a plain
option), `model/unifyapi_pricing_group_rename.go` (a rename renames the mark;
Group Pricing cannot drop a marked group), `model/partnership_program.go` (a
program cannot use a marked group), `controller/audit.go`,
`router/api-router.go`, and in `web/` `group-ratio-visual-editor.tsx`,
`api.ts`, `types.ts` and `usage-logs/lib/format.ts`.

### Channel hard rate limit (unreleased)

A channel's `rate_limit_rpm` / `rate_limit_tpm` (`model/channel_rate_limit.go`)
is load balancing: a channel over its limit is still used when no other
candidate at its priority can serve. `model/unifyapi_channel_hard_rate_limit.go`
adds the channel setting `hard_rate_limit` (in `channels.settings`, off by
default) which makes the same two numbers a cap: a full channel is not chosen
by selection, affinity, a channel-pinned key or a retry, and when nothing else
can serve the caller gets 429 with `Retry-After`
(`middleware/unifyapi_channel_hard_rate_limit.go`). Requests are counted
exactly at admission; tokens after the fact. Touch points, all marked
`UNIFYAPI-FORK`: `model/channel_cache.go` (full hard channels are not
candidates), `model/channel_rate_limit.go` (in-process token count),
`service/channel_select.go` (admit, then reselect), `middleware/distributor.go`
(affinity, pinned key, the 429), `controller/relay.go` (retry and task paths),
`relaykit/dto/channel_settings.go`, and in `web/` `channel-form.ts`,
`constants.ts` and `channel-mutate-drawer.tsx` (the "Enforce as a hard cap"
switch).

### Per-user limit on a channel (unreleased)

`model/unifyapi_channel_user_rate_limit.go` adds two channel settings in
`channels.settings`, both absent by default: `user_rate_limit` (`rpm`, `tpm`,
`daily_requests`, `daily_tokens`; a zero or missing field is unlimited) and
`user_limit_bucket`. They cap what one user may send through the channel,
counted per user and channel -- or per user and bucket, for channels that name
the same one -- and never per token group. Minute windows are clock minutes
and daily windows are UTC days. A user who is over is not routed to the
channel; when no other channel can serve, the caller gets 429 with
`Retry-After` and the error code `user_rate_limit_exceeded`.
`service/unifyapi_channel_admission.go` is the one place a chosen channel is
admitted against this and against the hard channel limit. Touch points, all
marked `UNIFYAPI-FORK`: `model/channel_cache.go`
(`GetRandomSatisfiedChannelExcluding`), `model/channel.go` (a malformed limit
is refused on save), `model/log.go` (tokens), `service/channel_select.go`,
`middleware/distributor.go`, `controller/relay.go`,
`relaykit/dto/channel_settings.go`, and in `web/` `channel-form.ts`,
`constants.ts` and `channel-mutate-drawer.tsx`.

### Per-user override of a channel's per-user limit (unreleased)

A third key in `channels.settings`, absent by default:
`user_rate_limit_overrides`, a map from user id (as a decimal string) to an
allowance of the same shape as `user_rate_limit`, for example
`{"user_rate_limit":{"rpm":20},"user_rate_limit_overrides":{"1203":{"rpm":5,"daily_requests":200}}}`.
It exists so one account can be throttled on a channel, and un-throttled by
deleting its entry, without changing what any other account may send. A user
with an entry is admitted against the entry instead of `user_rate_limit`;
everyone else, and every channel without the key, behaves as before. It
applies on a channel that has no `user_rate_limit` of its own.

- An entry is the user's whole allowance on the channel, not a patch on the
  channel's. A zero or missing field in it is unlimited for that user, as it
  is in `user_rate_limit`, even where the channel sets that field.
- An entry must set at least one field. One that limits nothing is refused on
  save (and ignored at routing, where the channel's own limit then applies),
  so a mistyped throttle cannot lift the limit it was meant to tighten. A
  user cannot be cut off entirely this way; the lowest allowance is 1.
- Keys are user ids spelled as routing spells them (`"42"`, not `"042"`);
  values are non-negative; at most 200 entries per channel. Anything else is
  refused on save.
- With `user_limit_bucket` the count is shared across the bucket's channels
  but the override is read from the channel being admitted: set the entry on
  every channel of the bucket, or the user is held to the override on some
  and to the channel allowance on the others, against one shared count.
- The counters are the ones `user_rate_limit` uses. A dimension is only
  counted for a user while their allowance sets it, so a daily cap that the
  override introduces starts from the moment it is set.
- The caller gets the same 429, `Retry-After` and `user_rate_limit_exceeded`
  as any account over `user_rate_limit`; nothing says it was singled out.
- It is written through the existing `PUT /api/channel/` with `{id,
  settings}`; `settings` is the whole JSON string, so read it, change the one
  key and write it back. That field needs the channel sensitive-write
  permission. The instance that takes the PUT rebuilds its channel cache
  before answering; any other instance picks it up at its next channel sync
  (`SYNC_FREQUENCY`, 60 seconds by default).

No admin UI and no new option. Code: `(*Channel).UserRateLimitFor` in
`model/unifyapi_channel_user_rate_limit.go`,
`ValidateUserRateLimitOverrides` in `relaykit/dto/channel_settings.go`, and
the save-time check in `model/channel.go`, marked `UNIFYAPI-FORK`.

### Admin email to customers (unreleased)

Admins can email one customer, or many at once, from the Users page: the
username opens a "Send email" dialog, the bulk bar has "Send email" for the
selected rows, and "Email templates" manages reusable messages. Two tables,
ours: `admin_email_templates` (two built-ins, Welcome and Claude Mythos access,
seeded once each; soft delete keeps a deleted built-in deleted) and
`admin_email_sends` (one row per recipient per send, skipped ones included).
Messages use the shared branded layout (`SendBrandedEmail`), are queued in
memory and delivered by one worker at 4 per second, and carry the
`admin_email.reply_to` option as Reply-To when it is set. A bulk send skips
disabled accounts and users on the shared product-email opt-out
(`retention_email_unsubscribes`) and carries the unsubscribe link and
`List-Unsubscribe`; a message to one user is personal and does neither.
Backend in `model/`, `service/`, `controller/`, `router/` and
`setting/system_setting/` `unifyapi_admin_email*.go`; routes under
`/api/admin-email` (admin; the Reply-To setting is root). Touch points, all
marked `UNIFYAPI-FORK`: `main.go` (migration, boot sweep of interrupted rows),
`router/api-router.go`, `common/email_template_unifyapi.go` (Reply-To header),
and in `web/` `features/users/index.tsx`, `users-columns.tsx`,
`data-table-bulk-actions.tsx` and `users-primary-buttons.tsx`; the dialogs are
new files in `features/users/admin-email/`.

### Low-balance reminders to large customers (unreleased)

When a wallet in the configured User Groups falls to a set share (25% by
default) of its balance right after the last top-up, every enabled login with
an address is emailed at once, then daily from 10:00 Beijing time until the
wallet is topped up or an admin marks the customer as replied (3-day pause).
The operator's Reply-To address gets a copy, which says so when the customer
has no address on file. Settings are `balance_reminder.enabled`, `.percent`
and `.groups` (root), edited in Users > Balance reminders. Nothing is sent to
customers unless the host also has `UNIFYAPI_RETENTION_EMAIL=on`, because
staging holds production's options and customer addresses. Two tables, ours:
`balance_reminders` and `balance_reminder_sends` (one row per address per day,
claimed before the send). Files `unifyapi_balance_reminder*.go` and
`balance-reminders-dialog.tsx`; touch points `main.go`,
`router/unifyapi_admin_email.go` and `users-primary-buttons.tsx`. The upstream
notice (`checkAndSendQuotaNotify`, a fixed amount, sent on a request) is
unchanged.

### Hide upstream identity (unreleased)

A channel whose upstream is a reseller passes the reseller's answer on as it
arrived: its model id, its response id, a `provider` key, `usage.cost`, and
its response headers. `service/unifyapi_hide_upstream.go` adds the channel
setting `hide_upstream` (in `channels.settings`, off by default; set through
the channel API, there is no switch in the editor). With it on the client gets
the model it asked for, an id derived from `X-Oneapi-Request-Id`
(`chatcmpl-`, `msg_`, `resp_`), no `provider`, `native_finish_reason`,
`usage.cost`, `usage.cost_details`, `usage.is_byok`, `reasoning_details` or
the console's own `usage.billing_usage` (which repeats the cost), `reasoning`
as `reasoning_content`, only `Content-Type`, `Content-Encoding`,
`Content-Disposition` and `Cache-Control` of the upstream's headers, and an
error message without the upstream's name, model id, request id or metadata.
The rewrite happens where a response is written, on a copy, so usage is read
from the upstream's bytes as before. Separately, and for every channel, a
user's own log view no longer shows `is_model_mapped` / `upstream_model_name`
(`model/log.go`); the admin view does. Touch points, all marked
`UNIFYAPI-FORK`: `service/http.go` (`ShouldCopyUpstreamHeader`,
`IOCopyBytesGracefully`), `relay/helper/common.go` (the SSE writers),
`middleware/distributor.go` (the requested model is remembered once),
`controller/relay.go` (the error writer), `model/log.go` and
`relaykit/dto/channel_settings.go`.

Video tasks (`service/unifyapi_hide_upstream_task.go`): a customer polls for a
task later, and that answer is built from the upstream's stored body, so it does
not pass the writers above. With `hide_upstream` on, both query endpoints and the
customer's own task list show our `/v1/videos/:id/content` in place of a link on
the upstream's host, our task id in place of its id, and the requested model; the
download keeps only the headers a player needs. A link to another host (a
vendor's storage) is left as it is. The stored task and the operator's list are
unchanged. Touch points: `relay/relay_task.go`, `controller/task.go`,
`controller/video_proxy.go`.

### Refused requests in the usage log (unreleased)

A request refused before the relay -- the key's IP allow list, a disabled
login, a group the key may not use, the model rate limits, the channel and
per-user limits, model_not_found -- used to leave no `logs` row, so its owner
saw nothing on their usage log page. Once `TokenAuth` has validated the key,
it now writes one `logs.type = 5` row for that key's owner when a middleware
aborts the request before `Distribute` hands it to the relay
(`middleware/unifyapi_rejected_request_log.go`,
`model/unifyapi_rejected_request_log.go`). The row is not billed (quota 0,
channel 0), carries the message the caller got (the IP allow-list refusal adds
the client IP), and `other` holds `rejected: true`, `status_code`,
`error_code` and `request_path`. Nothing is written for a key we do not
recognise, for session auth, or for refusals before `TokenAuth` (concurrency
and system load checks). It follows `ERROR_LOG_ENABLED` like the relay's error
rows, is written off the request path, and is capped at 60 rows per token per
minute per process. Touch points, all marked `UNIFYAPI-FORK`:
`middleware/auth.go`, `middleware/distributor.go`, `middleware/utils.go` and
`middleware/unifyapi_channel_hard_rate_limit.go`.

### SLA outcome on log rows, content-free logs, log retention (unreleased)

A customer contract makes our `logs` rows the basis of the SLA, so a row has
to say what the client received.

**`other.sla`.** Every relay request that reached `controller.Relay`, and
every request refused after `TokenAuth` accepted its key, has exactly one row
whose `other.sla.final` is `true`: the consume row on success, the last
attempt's error row on failure, or a refusal row. Its keys are `final`,
`status` (HTTP status sent to the client; 499 when the caller had closed the
connection before the answer, which then reached nobody), `stream_error` (a stream that
failed after its 200; `status` stays 200), `attempts`, `channels`, `switched`,
`upstream_status`, `upstream_kind` (`ok`, `http_error`, `bad_response`,
`timeout`, `connect_error`, `tls_error`, `client_gone`, `not_sent`),
`upstream_model`, `total_ms`, `upstream_ms` (waiting for upstream response
headers, summed over attempts), `gateway_ms` (request received to first
upstream send) and `refused_by` (`auth`, `balance`, `bad_request`,
`rate_limit_user`, `rate_limit_channel`, `content_filter`, `overload`,
`no_channel`; `maintenance` and `degraded` are reserved and unset),
`last_upstream_status` / `last_upstream_kind` (the last attempt that was
actually sent; they differ from `upstream_*` only when the request ended on a
step of ours that sent nothing, which then reads `not_sent` / null) and, only
on the row of a request that ended in a recovered panic, `panic: true`. Error rows
of attempts that were followed by another carry `final: false`. A user's own
log view drops `channels` and `upstream_model` (`model/log.go`). Code:
`common/unifyapi_sla_outcome.go`, `controller/unifyapi_sla_outcome.go`,
`service/unifyapi_sla_outcome.go`, `middleware/unifyapi_sla_refusal_log.go`.

**Rows that did not exist.** An error the relay answers itself (invalid body,
insufficient balance, the word filter, a retry that finds no usable channel)
now writes a final type-5 row, under the same 60 rows per token per minute as
other refusals. Refusals past that cap, and the 503s sent before the key is
read (concurrency cap, load shedding), are counted in memory and written once
a minute as one type-5 row per distinct owner/model/status/reason with
`other.sla = {final: false, aggregate: true, count: N, ...}`; at most 500
distinct keys a minute per process.

**No request or response content.** Error text kept on a row (`content`,
`admin_info.upstream_error`, `stream_status` messages) goes through
`common.ScrubErrorTextForStorage`: quoted spans are removed unless they are a
single identifier-like token, long unbroken runs of ASCII letters, digits and
base64/URL punctuation are removed, and the text is cut to 400 characters. The client still receives the upstream's own words.
`DEBUG=true` no longer logs bodies or SQL parameters; that needs
`UNSAFE_LOG_REQUEST_AND_RESPONSE_BODIES=true` as well, which logs a warning
at startup (`common/unifyapi_log_content_guard.go`,
`logger/unifyapi_debug_bodies.go`).

**Retention.** Option `LogRetentionDays` (0 = keep forever, the default;
otherwise 30 to 3650; anything else, saved or read from the table, is off). When set, the scheduled system task `log_retention`
deletes `logs` rows of every type older than that, every 6 hours, 500 rows at
a time with a one-second pause, stopping early when host CPU is at 60% or
after 1,200 batches (`controller/unifyapi_log_retention_task.go`,
`model/unifyapi_log_retention.go`). Not run against a ClickHouse log store.

Touch points in upstream files, all marked `UNIFYAPI-FORK`:
`controller/relay.go`, `relay/channel/api_request.go`,
`service/text_quota.go`, `service/quota.go`, `service/log_info_generate.go`,
`middleware/request-id.go`, `middleware/performance.go`, `model/log.go`,
`model/option.go`, `model/system_task.go`, `model/gorm_logger.go`,
`controller/system_task_handlers.go`, `logger/logger.go`, `common/init.go`,
`main.go` (also the panic recovery, which writes the final row of a relay
request that panicked), `middleware/recover.go`, `relay/compatible_handler.go`,
`relay/channel/ollama/stream.go`.

### Retry policy, circuit breaker, surge protection (unreleased)

A customer contract with an availability SLA asks for backoff between
retries, failover away from a channel that keeps failing, and protection
against a traffic surge that is visible in the logs. Every option below
defaults to the behaviour before it existed.

**Retry** (`controller/unifyapi_retry_policy.go`,
`setting/operation_setting/unifyapi_resilience.go`). `RetryBackoffBaseMs`
(0 = no wait) and `RetryBackoffMaxMs` (2000): the wait before retry n is
between half of and the whole of `min(base * 2^(n-1), max)`; it stops when the
caller goes. `RetryGatewayTimeoutOnOtherChannel` (false): lets 504 and 524
follow `AutomaticRetryStatusCodes`, which upstream ignores for them because
the origin may still be working on (and billing) the request; such a retry is
only ever sent to a channel the request has not used.
`RetryEmptyAnswerOnOtherChannel` (false): an answer with no content and no
output tokens is a failed attempt, sent on to an unused channel before the
caller has seen anything of it (`relay/helper/unifyapi_empty_answer.go`,
`relay/helper/unifyapi_empty_answer_detect.go`,
`relay/common/unifyapi_attempt_state.go`; hooks in `controller/relay.go`, the
text, Claude, Gemini and Responses handlers under `relay/`,
`relay/channel/gemini/relay-gemini.go` and `model/channel_cache.go`).
`GroupRetryPolicy`
(`{}`): group -> `{retry_times, retry_status_codes, backoff_base_ms,
backoff_max_ms, retry_gateway_timeout_on_other_channel, retry_empty_answer}`, looked up by the
request's using group, then the user's group. `MaskUpstreamCredentialErrors`
(false): when the request ends on a supplier's 401/402/429 the caller is
sent 503 `upstream_unavailable`; the log row keeps the supplier's status in
`other.status_code` and `sla.upstream_status` (which the customer can read in
their own log), and `sla.status` is the 503 that was sent. A supplier's 403
is not masked and not a breaker failure: suppliers use it for moderation
refusals of the caller's input. A `GroupRetryPolicy` entry is capped at
`retry_times` 5 and 10 s of total wait per request.

**Circuit breaker** (`model/unifyapi_channel_breaker.go`).
`ChannelBreakerEnabled` (false), `ChannelBreakerConsecutiveFailures` (5),
`ChannelBreakerFailureRatePercent` (50), `ChannelBreakerMinRequests` (20),
`ChannelBreakerWindowSeconds` (60), `ChannelBreakerCooldownSeconds` (30),
`ChannelBreakerMaxCooldownSeconds` (300), `ChannelBreakerHalfOpenProbes` (1).
Per channel, in this process's memory only (no Redis mirror: nothing else of
this kind is shared between instances), and only with the channel memory
cache on. A channel's `settings` JSON may carry `"breaker": "off"`. An open
channel is left out of selection only while another channel serves the same
group and model. Transitions write a system log row with the channel id;
`GET /api/channel/breaker` (channel read permission) lists the states;
`other.sla.breaker_skipped` (admin only) lists what a request stepped past.

**Surge protection** (`common/unifyapi_surge.go`,
`service/unifyapi_surge_protection.go`). `SurgeProtection`
(`{"enabled":false,"groups":{}}`): group -> `{mode, scope, metric, factor,
window_seconds, floor, max_requests_per_minute, retry_after_seconds,
queue_max_wait_ms, queue_max_length}`. Only named groups are touched. A
request arrives inside a surge when its subject's metric over the last window
is above `floor` and above `factor` times the window before (defaults 1.2 and
180 s), or its requests in the last minute are above the ceiling. `mark` (the
default mode) only records `other.sla.surge` and sets `other.sla.degraded` on
a request that then fails upstream (5xx, 429, timeout, connection error, or
a stream the upstream broke; never a caller who left, a caller's 4xx, a
content refusal or a credential error) or is shed for the surge; `limit` refuses the excess
with 429 `surge_protection` and `sla.refused_by = degraded`; `queue` holds it
first. In-process counters; growth is not judged for two windows after a
start. A subject with no traffic in the window before is surging as soon as
it passes the floor, so `limit` holds a customer starting from idle to the
floor per window, growing 1.2x a window: a reason to stay on `mark`.

**Content filter.** Our own sensitive-word refusal is now 400, not 500, with
the same code `sensitive_words_detected`.

Touch points in upstream files, all marked `UNIFYAPI-FORK`:
`controller/relay.go`, `controller/option.go`, `model/channel_cache.go`,
`model/option.go`, `model/log.go`, `service/channel_select.go`,
`middleware/distributor.go`, `router/channel-router.go`,
`relaykit/dto/channel_settings.go`.

### Streamed Responses cut short are billed

A streamed `/v1/responses` request that stops at `max_output_tokens` ends
with a `response.incomplete` event, not `response.completed`. Upstream read
usage only from the latter, so such a request was logged with zero tokens and
zero quota ("上游没有返回计费信息") while the supplier billed us for it; with a
reasoning model nothing was even estimated, because no `output_text` had been
streamed. Usage is now read from `response.incomplete` too. `response.failed`
and `response.cancelled` stay unbilled, and images from an incomplete
response stay unbilled, as before. Touch point, marked `UNIFYAPI-FORK`:
`relay/channel/openai/relay_responses.go`.

### Upstream health page and alerts (unreleased)

A root-only page, **Upstream Health** (`/upstream-health`), shows traffic,
reliability and latency per upstream channel, and
`GET /api/upstream-health/alerts` serves the firing alerts for an external
alerter. `perf_metrics` has no channel dimension, and reading `logs` on every
page load is not affordable on the production host, so a rollup is kept:
`channel_health_buckets`, one row per channel per minute with traffic
(attempts, successes, failed attempts by class, attempts retried away, tokens,
and 11-bucket histograms of time to upstream headers and of total time for
successful requests). The master node folds new `logs` rows (types 2 and 5)
into it once a minute from an id cursor stored in the options row
`UpstreamHealthLogCursor`, written in the same transaction as the buckets;
first start backfills at most 7 days; rows younger than 15 s wait for the next
tick; the tick is skipped at 70% host CPU; buckets older than 30 days are
deleted hourly. `UPSTREAM_HEALTH_AGGREGATOR=off` stops it. Not run against a
ClickHouse log store. Every attempt leaves its own row with its own
`channel_id`, so a failed attempt is charged to the channel that failed it.

Alert rules are the options row `UpstreamHealthAlertRules` (JSON; missing
fields keep their defaults, a bad value is refused on save):
`error_rate` (>= 20% of >= 20 attempts in 5 min, upstream 4xx other than
401/402 excluded), `slow_ttfb` (p95 >= 30 s over >= 20 attempts in 10 min),
`no_success` (attempts in the last 60 min, >= 1 attempt and no success in the
last 10 min) and `auto_disabled`.

New files: `model/unifyapi_channel_health.go`,
`model/unifyapi_channel_health_rules.go`,
`service/unifyapi_upstream_health.go`,
`service/unifyapi_upstream_health_report.go`,
`controller/unifyapi_upstream_health.go`, `web/src/features/upstream-health/`,
`web/src/routes/_authenticated/upstream-health/`. Touch points in upstream
files, all marked `UNIFYAPI-FORK`: `main.go` (migration, start),
`router/api-router.go` (routes, RootAuth), `model/option.go` (save-time check
of the rules), `web/src/hooks/use-sidebar-data.ts` (sidebar entry,
`SUPER_ADMIN`); `web/src/routeTree.gen.ts` is regenerated.

### Contract SLA monitor (unreleased)

A customer contract's Appendix 2 sets availability per model type per
calendar month: per five-minute window, failed / valid requests (deemed 0
under 5 valid requests); availability = 1 - sum of window rates / (12 x 24 x
days); commitment 99.5%. Main contract 3.3 counts our upstreams' failures
except a global outage published on the upstream's status page.

- **Rollup.** `sla_contract_buckets`, one row per pricing group x
  customer-facing model x five-minute window x channel, one counter per
  class. The master node folds new `logs` rows (types 2 and 5) into it once
  a minute from the cursor option `SLAContractLogCursor`, written in the same
  transaction; first start backfills from the start of the current UTC month
  less a day; rows younger than 15 s wait; skipped at 70% host CPU; windows
  older than 400 days are deleted daily. `SLA_CONTRACT_AGGREGATOR=off` stops
  it. Not run against a ClickHouse log store. A row counts only if it is a
  customer relay row: a pricing group, an API key (channel tests and the
  playground have none), and `other.sla` with `final` or `aggregate` (a
  counter row stands for `count` requests). Rows without `other.sla` are
  counted as `untracked`. Refusal counter rows with no group (the 503s sent
  before the key is read, and the counter's overflow) are kept under the
  empty group and model when their class is a failure, and shown in the
  overview as unattributed platform refusals per window; no customer's
  figure reads them.
- **Classification** is `service.ClassifySLAContractRow`, one table
  (`SLAContractClasses`, served with the API). Where the rows cannot settle
  a question the request counts as failed: our figure must be at least as
  strict as the one the customer can compute from the same rows. `ok`;
  failed `failed_upstream_error` (upstream 5xx, timeout, connection, TLS,
  unusable answer, including one that arrived after the caller left),
  `failed_upstream_refused` (supplier 401/402/404/429, a 403 without a
  content-filter signature, any other upstream 4xx but 400/413/422),
  `failed_stream_broken`, `failed_no_channel`, `failed_platform` (overload,
  our channel limit, internal error, panic, any refusal of ours no rule
  recognises), `user_rate_limit` (our per-user limits are set by us, not by
  the user, so exclusion 5 does not apply until the operator records
  otherwise); not valid `invalid_auth`, `invalid_balance`, `invalid_request`
  (400/413/422); excluded `content_filter` (our word filter, or an upstream
  403 carrying one of `service.SLAContentFilterSignatures`), `burst`
  (surge protection shed), `maintenance` (valid, not failed); neither
  `client_closed` (sla.status 499, or a pre-499 row with upstream_kind
  client_gone, or a caller who left mid-stream, when the upstream itself
  had not failed).
- **Operator-kept exclusions**, options validated on save:
  `SLAContractExclusionWindows` (`[{start, end, kind: maintenance |
  customer_attack | burst, reason, groups?, models?}]`) and
  `SLAContractUpstreamOutages` (`[{vendor?, channel_ids?, models?, start,
  end, source}]`, vendor as `service.ModelTokenVendor` names it). Applied only
  to five-minute windows that lie entirely inside the span (a partly covered
  window keeps its failures); they move failures out of "failed" and keep
  the requests valid. An outage excuses only upstream 5xx, unusable answers
  and broken streams, never a refusal of our account there, "no channel" or
  a failure of our own.
  `SLAContractUTCOffsetMinutes` (default 480: UTC+8, Malaysia, contract
  jurisdiction) sets the calendar.
- **Arithmetic** is exact (`math/big.Rat`); shown values are rounded to 6
  decimals (9 for the sum of rates), halves away from zero.
- **API**, RootAuth: `GET /api/sla/contract?group=&month=YYYY-MM[&model=]`
  (operator view, failure windows with reasons), `GET
  /api/sla/contract/report?group=&month=[&format=json|csv]` (customer report:
  model names the customer called, counts, windows and excluded periods by
  reason only, never a channel, upstream, vendor or status-page URL), `GET
  /api/sla/contract/overview[?month=]` (every group x model, to date).
- **Daily check**: system task `sla_contract_monitor` (option
  `SLAContractMonitorEnabled`, default on): month to date below 99.8% is a
  warning, below 99.5% critical, and a warning per model for windows of the
  last day with at least 5 valid requests above 5%; on the first of a month
  the month just ended is checked too. A warning also fires when the rollup
  is behind, measured as log rows past its cursor (more than 100 000) or no
  completed tick for an hour, never by the age of the last row; the task
  result's `rollup_check` says ok, behind, pending, or skipped and why (not
  the master node, aggregator off). Findings have the reconcile alerts'
  shape and go where they go: `logger.LogWarn` ("SLA <severity> [...]") and
  the task row's result.
- **Page**: a "Contract SLA, month to date" card on Upstream Health.

New files: `model/unifyapi_sla_contract.go`,
`model/unifyapi_sla_contract_exclusions.go`,
`service/unifyapi_sla_contract.go`,
`service/unifyapi_sla_contract_aggregator.go`,
`service/unifyapi_sla_contract_report.go`,
`controller/unifyapi_sla_contract.go`, `router/unifyapi_sla_contract.go`,
`web/src/features/upstream-health/components/contract-sla.tsx`. Touch points
in upstream files, all marked `UNIFYAPI-FORK`: `main.go` (migration, start),
`router/api-router.go` (routes), `model/option.go` (save-time checks),
`model/system_task.go` (task type), `controller/system_task_handlers.go`
(registration), and in `web/` `features/upstream-health/index.tsx`,
`api.ts` and the seven locale files.

### Vendor-scoped API keys (unreleased)

Operator decision 2026-12-11: every API key a customer creates is bound to one
model vendor ("GLM key") and may call only that vendor's models; the customer
picks the vendor when creating the key and sees their own discount for it.
Billing is unchanged. The one exception is the group named by
`service.TokenVendorExemptGroup` (`UnifyAI`, our own staff and automation),
and admin or root logins in any group (production's root is in `Vip User`),
may still create an all-models key; `service.MayCreateAllModelsKey` is the
one predicate.

- `tokens.vendor` (varchar(64), default `''`) is added by AutoMigrate. A key
  with no vendor (every key made before this, and UnifyAI's all-models keys)
  keeps calling every model; migrating old keys is a separate operator step.
- A model's vendor is derived on every request, never stored:
  `service.ModelTokenVendor` puts names containing `mythos` or `-cvp` in their
  own vendor, **Anthropic CVP**, then uses the catalogue `Vendor`, then the
  model family prefix. A model none of these place is callable by no vendor
  key.
- `GET /api/user/self/vendors` lists the vendors whose models the login's group
  can route (enabled abilities, priced models) with the discount per vendor:
  `GroupModelDiscount[group][model]` when set, else the group ratio, as one
  ratio plus the models that differ. A vendor nobody in the group can route is
  not listed, which is what keeps Anthropic CVP private.
  `TestVendorBadgeEqualsTheLoggedGroupRatio` pins the badge to the
  `group_ratio` the usage log records.

Each vendor's models come newest first (`service/unifyapi_model_recency.go`):
the order is read from the model name's version, because the catalogue
carries no release dates and the newest models are the ones models.dev does
not list yet. In the drawer each vendor is a card: its mark from the
`@lobehub/icons` set the console already ships
(`unifyapi-vendor-icon.tsx`), the customer's price for it as the headline,
and the three newest models as chips with the rest behind "+N more".

New files: `service/unifyapi_token_vendor.go`,
`controller/unifyapi_token_vendor.go`, and in `web/`
`features/keys/lib/unifyapi-vendors.ts` and
`features/keys/components/unifyapi-vendor-picker.tsx`. Touch points in
upstream files, all marked `UNIFYAPI-FORK`: `model/token.go` (column, Update),
`constant/context_key.go`, `middleware/auth.go` (context),
`middleware/distributor.go` (the 403 naming the key's vendor),
`relay/relay_task.go` (a video remix names no model, so the stored task's
model is checked against the key's vendor),
`controller/model.go` (`/v1/models` lists the key's vendor only),
`controller/token.go` (create requires a routable vendor outside UnifyAI;
update keeps the vendor when none is sent and refuses clearing it outside
UnifyAI), `model/log.go` (`other.token_vendor`), `router/api-router.go`,
`i18n/` (three messages), and in `web/` the key drawer (vendor picker; the
group picker shows only for admins or when there is a choice), key list
(vendor column), `api.ts`, `types.ts`, `lib/api-key-form.ts`, the usage-log
token cell and all seven locale files.

#### Several vendors on one key (unreleased)

Operator decision 2026-12-23: a NEW key may hold several vendors (Kingdee
calls GLM and Gemini on one key); existing keys stay exactly as they are.
`tokens.vendor` stores the list sorted, deduplicated and joined by commas
(`service.FormatTokenVendors`), so `"zai"` written before is already a list of
one and `""` still means all models. No row is rewritten and the column stays
varchar(64): a list longer than that is refused at creation
(`service.TokenVendorListMaxLength`). A request is allowed when the model's
one vendor is any of the key's; the 403 names all of them. Billing is
unchanged: the price is group x model and never reads the key's vendors.
Anthropic and Anthropic CVP may share a key because no model belongs to both
(`TestAnthropicAndAnthropicCVPNeverClaimTheSameModel`). On create every vendor
must be routable for the group. On update a single vendor behaves as before,
and a list is accepted only when it is the list the key already holds
(`token.vendor_multi_on_update` otherwise), so no edit widens a key into a
multi-vendor set. In `web/` the picker is checkboxes when creating and stays
single-select when editing; the all-models card stays exclusive. Touch points:
the files above, plus changed or added strings in all seven web locales and
four backend messages.

### Channel settings per model (unreleased)

Operator decision 2026-12-11: channels are merged into one per customer x
supplier x model vendor ("Kingdee · Flatkey · Anthropic" holds every Claude
model). Three per-channel settings can now be scoped to one model. A channel
that uses none of them behaves exactly as before; the tests run the old and
new paths on the same inputs.

- **Rate limits.** `channels.settings.model_rate_limits`, e.g.
  `{"model_rate_limits":{"claude-opus-4-1":{"rpm":60,"tpm":2000000}}}`, keyed
  by the model name the client asks for (the name abilities store and
  selection routes by, not the `model_mapping` target). A model with an entry
  is counted in its own window (`chLimitModel:<rpm|tpm>:<channel>:<model>:<minute>`)
  and limited by it alone; other models share `rate_limit_rpm`/`rate_limit_tpm`
  and the channel's `chLimit:` keys as before. A dimension an entry leaves out
  or sets to 0 inherits the channel's `rate_limit_rpm`/`rate_limit_tpm` for
  that dimension, counted in the model's own window; it is unlimited only when
  the channel sets none either (`{"tpm":500}` on a channel with RPM 30 means
  30 RPM and 500 TPM for that model alone). An entry with both numbers 0 is
  ignored. The model name is fixed at a request's first attempt: a retry that
  the relay renames (`-nothinking`, `-openai-compact`) is still checked and
  counted in the first name's window. `hard_rate_limit` applies to entries as well, even on a channel
  with no channel-wide limit. The per-user allowance (`user_rate_limit`) stays
  channel-wide. Code: `model/unifyapi_channel_model_rate_limit.go`.
- **Upstream cost.** The `ChannelCostRatio` option accepts `"<channelId>:<model>"`
  next to `"<channelId>"`, e.g. `{"412":0.7,"412:claude-opus-4-1":0.6}`; the
  model key wins for that model (the logged model name, which is the
  requested one; a name logged as `<model>-nothinking` falls back to the
  `<model>` key). Reconcile, statements and alerts resolve it through
  `ratio_setting.GetChannelModelCostRatio`. The credit-pool drawdown does
  not: a supplier credit lot's rate is written under the channel key
  (`model/credit_lot.go`), so reservation and settlement read the channel's
  own ratio only. Customer
  billing still never reads it. Saving the upstream cost screen keeps model
  keys it does not show; remove one by writing the option.
- **Overrides.** `param_override` operations already take
  `conditions`. Scope an operation to one model with
  `{"path":"original_model","mode":"full","value":"<model>"}`. Use
  `original_model`, not `model`: a condition path is read from the request
  body first, and the body's `model` is the mapped name (or absent on
  Gemini). `original_model` and the other server-derived keys are never read
  from the body (see "Merge safety" below). Headers are scoped the same way with a `set_header` operation; the
  plain `header_override` field has no conditions. Pinned by
  `relay/common/unifyapi_model_scoped_override_test.go`.
- **Vendor icon.** The admin channel list shows the models' vendor icon
  (`service.ChannelModelVendor`, built on `service.ModelTokenVendor`); "mixed"
  and unknown fall back to the API type's icon. `model.Channel.ModelVendor`
  is `gorm:"-"`, filled by the list endpoints only.

Touch points in upstream files, all marked `UNIFYAPI-FORK`:
`model/channel_rate_limit.go` (refresh probes model windows),
`model/channel_cache.go` and `model/unifyapi_channel_failover.go` (drops judged
per model), `model/log.go` (tokens counted under the requested model),
`model/channel.go` (`ModelVendor`), `service/channel_select.go`,
`service/unifyapi_channel_admission.go`, `middleware/distributor.go` (admission
per model), `relaykit/dto/channel_settings.go`,
`setting/ratio_setting/unifyapi_channel_cost.go`, `service/statement.go`,
`controller/reconcile.go`, `controller/channel.go`,
`controller/channel_authz.go` (`model_vendor` is read-only), and in `web/`
`features/channels/types.ts`, `lib/channel-utils.ts`,
`components/channels-columns.tsx` and all seven locale files (one string).
No schema change.

### Channel cost, sell price and margin (unreleased)

Operator request 2026-12-12: on the admin channel list, per channel (one per
customer x supplier x model vendor), what we pay the supplier, what the
customer pays and the margin, all as fractions of the official list price,
so a channel or model that loses money or makes nothing stands out. Read
only: billing and routing are untouched.

- **Cost** is `ChannelCostRatio`, resolved by
  `ratio_setting.LookupChannelModelCost`, the same keys and order as
  `GetChannelModelCostRatio` (`TestChannelCostLookupAgreesWithReconcile`),
  except that nothing registered is reported as "Not registered", never as
  the 1.0 reconcile assumes.
- **Sell** per group the abilities rows route for is
  `service.CustomerListFraction`: `GroupModelDiscount[group][model]` when
  set (it replaces everything), else `CustomerGroupRatio` (GroupGroupRatio,
  then GroupRatio; the vendor-key badge's helper) times the global
  `ModelDiscount`. `TestChannelMarginSellEqualsWhatBillingCharges` pins it
  to `ModelPriceHelper`. The customer is taken to be a login in the routing
  group itself. Rows of a group no longer in Group Pricing are left out.
- **Margin** is sell - cost in exact decimals (`shopspring/decimal`,
  already a dependency), rounded to 6 places only when served; `margin_pct`
  is margin / sell. A row is a loss below 0 and zero margin below 0.005.
  Models disabled on their own (#339) are listed but left out of the
  summary.
- **API**, RootAuth (cost is internal; the channel list stays AdminAuth and
  does not carry it): `GET /api/channel/margins?ids=1,2,...` (at most 1000)
  returns per channel a summary (cost and sell ranges, worst margin, loss,
  zero, unregistered and disabled row counts, status) and the per model x
  group rows. Each row says whether it is first tier (the highest enabled
  priority of its group x model, judged against every channel, so the route
  that carries the traffic); the summary counts first-tier rows at a loss, at
  zero or with no registered cost. `GET /api/channel/?margin=problem` lists
  only channels with a loss or zero row, `?margin=first_tier` only those with
  a first-tier problem; root only, anyone else's request ignores both.
- **Page**: root-only "Supplier cost", "Sell price" and "Margin" columns in
  list and card mode, the breakdown on hover or click (each row marked
  Primary or Fallback), and two filters: "Primary route losses only" and
  "All losses, fallbacks included". Same PR, same page: the type column is now "Vendor /
  Interface" (the models' vendor, the API protocol under it, so a Kimi
  channel on the OpenAI protocol no longer reads "OpenAI"); the remark is one
  faint truncated line with the full text on hover; the "Sub2API Accounts"
  button shows only while an enabled channel is of the Sub2API type or has
  its base URL on the Sub2API host.
- **Tag Mode** (same PR, after review on production data): a tag row shows
  the cost and sell ranges across its channels, the worst margin and how
  many channels have a loss, a zero margin or an unregistered cost. Its
  priority is read-only ("mixed" when the channels differ): a tag is all of
  one customer's suppliers, and one tag-wide priority erased their order.
  Edit Tag and Batch Edit send models only when they were changed (the field
  is prefilled with one channel's models, and every save used to write them
  to the whole tag), and a save that writes models or groups asks first,
  naming the number of channels from `GET /api/channel/tag/count`
  (ChannelRead).
- **Daily check**: system task `channel_margin_monitor` (option
  `ChannelMarginMonitorEnabled`, default on, read from the options row; it
  has no settings screen). For every group x model it takes the routes that
  can carry it (abilities row enabled, model not disabled on its own) and
  checks the highest priority tier: cost >= sell or no registered cost is a
  warning. Lower tiers only carry traffic after the first fails and are
  expected to cost more, so their findings are listed as `info` and not
  counted. Findings have the reconcile alerts' shape and go where they go:
  `logger.LogWarn` ("channel margin warning [...]") and the task row's
  result.

New files: `service/unifyapi_channel_margin.go`,
`model/unifyapi_channel_margin.go`, `controller/unifyapi_channel_margin.go`,
`controller/unifyapi_channel_tag_count.go`,
`web/src/features/channels/components/dialogs/tag-overwrite-confirm.tsx`,
and in `web/` `features/channels/lib/channel-margin.ts`,
`components/channel-margin-cells.tsx`, `components/channel-margin-context.ts`.
Touch points in upstream files, all marked `UNIFYAPI-FORK`:
`controller/channel.go` (`margin` filter, Sub2API condition),
`controller/sub2api.go`, `controller/system_task_handlers.go`,
`model/system_task.go`, `router/api-router.go`, `router/channel-router.go`,
`setting/ratio_setting/unifyapi_channel_cost.go`, and in `web/`
`features/channels/api.ts`, `types.ts`, `lib/channel-utils.ts`,
`components/channels-columns.tsx`, `channels-table.tsx`, `channel-card.tsx`,
`dialogs/edit-tag-dialog.tsx`, `dialogs/tag-batch-edit-dialog.tsx` and all
seven locale files. No schema change.

### Wallet moves and the cached wallet (unreleased)

The Redis user hash carries `tenant_id`, and `ResolveBillingEntity` read it.
A login moved into a wallet kept its cached `tenant_id = 0` until the hash
expired (or longer, when a request that had read the row before the move
wrote it back), and in that window `IncreaseUserQuota` / `DecreaseUserQuota`
settled and refunded on the login's own `users.quota` while the reservation,
resolved from the database, came out of the wallet.
`model/unifyapi_wallet_move_cache.go`: the two balance writers resolve the
wallet from the database (`resolveBillingEntityForWrite`), and reuse it for
the write instead of resolving it twice; the batch flush sends a delta queued
before a move into the wallet the login is in at flush time. Every wallet move
(`JoinCustomerPoolTx`, `EnsureTenantForUserTx`, `AddUserToTenant`, a login
leaving a shared wallet) advances the login's AuthVersion in the database in
its own transaction and writes nothing to Redis before the commit, so a move
in flight or rolled back never refuses or slows the login. After the commit it
publishes the version as the cache floor and drops the hash, best effort: a
Redis failure is logged and counted and the move stands. A request that read
the row before the commit is refused its cache fill and reads the row again
(`GetUserCache`). A logged-in login that joins a customer through
`POST /api/partnership/:code/connect` keeps its current session with a rotated
token (`auth` in the response); its other sessions end, as after any security
change. `CreateTenantWithTx` retries a slug collision under a savepoint, and
the pool backfill moves each member under a savepoint and each customer in its
own transaction, so on PostgreSQL a failed statement no longer poisons the
rest of the transaction, and one customer's failure is reported without
stopping the others. Existing balances are not
touched. Touch points, all marked `UNIFYAPI-FORK`: `model/user.go`,
`model/customer_pool.go`, `model/tenant.go`, `model/customer_wallet.go`,
`model/customer_pool_migration.go`, `model/partnership_program.go`,
`model/billing_entity.go`, `model/user_cache.go`,
`controller/partnership_program.go`.

### Merge safety: model-level auto-disable, unspoofable override context (unreleased)

Two behaviours that were harmless while each channel had one model, fixed
before the merge above. A channel that serves one model, a multi-key channel,
and a channel with nothing disabled are unaffected by both.

- **Auto-disable per model.** When `ShouldDisableChannel` (unchanged) says yes
  on a single-key channel that serves more than one model, the error is
  classified in one place, `service/unifyapi_channel_disable_scope.go`.
  Channel-level, as before: channel errors, status 401/402 and every other
  configured code except 403/404, and every configured keyword except the two
  below (credit balance, organization disabled, exceeded quota, invalid
  security token, account not authorized, BALANCE_EXHAUSTED, and any added
  later). Model-level: "Permission denied", "Operation not allowed", and
  403/404 when they are configured disable codes, provided nothing
  channel-level is also present. A multi-key channel keeps upstream's per-key
  disabling whatever the error.
  - Stored in its own table, `channel_model_disables` (channel, model,
    reason, disabled_at, expires_at), not in `other_info`, so no whole-row
    channel save or PATCH can overwrite or resurrect a record; every write is
    a single-row insert or a conditional delete. The abilities rows of that
    channel x model are disabled in every group; re-enabling the channel (by
    status or tag) and rebuilding its abilities keep them disabled.
  - Every record expires, by default after 30 minutes (option
    `ChannelModelDisableMinutes`). The cache stops honouring it at its next
    rebuild and a master-node sweeper deletes it and re-enables the abilities
    once a minute; real traffic or the next test then decides again, and a
    repeat error disables it again. Models the channel test cannot exercise
    (video, task, some image/rerank) rely on this.
  - A second model disabled on the same channel within 10 minutes (option
    `ChannelModelDisableEscalateMinutes`) is treated as key-level: the channel
    is disabled exactly as upstream would and the model records are cleared.
  - The scheduled channel test re-tests each disabled model under
    `AutomaticEnableChannelEnabled` (reusing the result of the model it has
    just tested) and re-enables it early on success. Its summary counts a
    disable only when the channel itself was disabled. An operator's
    single-channel test of the model, or the re-enable action, clears it too.
  - Editing a channel's model list drops records of removed models.
  - Shown in the admin channel list (a warning badge on the Models column)
    and in the channel editor, with reason, expiry and a Re-enable button
    (`POST /api/channel/:id/models/enable`); the list and detail endpoints
    return them as `auto_disabled_models` (read-only, never stored on the
    channel). Disable/enable notifications are limited to one per hour per
    channel x model x kind.
  Code: `model/unifyapi_channel_model_disable.go`,
  `service/unifyapi_channel_disable_scope.go`,
  `controller/unifyapi_channel_model_retest.go`,
  `setting/operation_setting/unifyapi_channel_model_disable.go`,
  `web/src/features/channels/components/auto-disabled-models.tsx`.
- **Override context keys.** A request-level condition (an operation's own
  `conditions`) whose path starts with a key that `BuildParamOverrideContext`
  fills (`original_model`, `upstream_model`, `request_path`,
  `request_headers`, `header_override`, `retry_index`, `is_retry`, `retry`,
  `last_error*`, `is_channel_test`) is read from that context only; upstream
  read the body first, so a client could send its own `original_model` and
  choose whether a per-model override applied. `model` is a body field and
  still reads the body first. `prune_objects` conditions are read against
  each nested object and keep their old meaning. Code:
  `relay/common/unifyapi_override_context_keys.go`.

Touch points in upstream files, all marked `UNIFYAPI-FORK`:
`controller/relay.go` (`processChannelError`), `controller/channel-test.go`
(scheduled re-test and count, operator test), `controller/channel.go` (list
and detail fill), `controller/channel_authz.go` (`auto_disabled_models` is
read-only), `router/channel-router.go`, `model/ability.go` (abilities rebuilt
and re-enabled keep a disabled model off; removed models' records dropped),
`model/channel_cache.go` (rebuild skips unexpired records), `model/channel.go`
(`AutoDisabledModels`), `model/main.go` (migration), `model/option.go` (two
options), `main.go` (sweeper), `relay/common/override.go`
(`checkConditionsScoped`), and in `web/` `features/channels/{api,types}.ts`,
`components/channels-columns.tsx`, `components/drawers/channel-mutate-drawer.tsx`,
`features/system-settings/{types.ts,models/index.tsx,models/section-registry.tsx,models/routing-reliability-section.tsx}`,
`features/models/components/drawers/model-mutate-drawer.tsx` and all seven
locale files. One new table.

### Shadow balance ledger (unreleased, off)

Operator requirement 2026-12-11: balances, statements and reconciliation must
be exact to the cent. Step 1 is an append-only table, `balance_ledger`, with
one row for every change to a balance column: `users.quota`, `tenants.quota`
and `tenant_credit_grants.remaining_quota`. A row carries the account (kind and
id), a signed int64 delta in quota units, a reason, a reference (request id,
top-up trade number, redemption id, hold id ...), the operator's id for admin
edits, and the balance after the change where the writer already knows it.

It is a SHADOW: the balance columns stay the source of truth, nothing reads
the ledger to decide a charge, and a ledger insert that fails is counted and
logged while the customer's write goes ahead (a PostgreSQL insert runs under a
SAVEPOINT for that reason). The switch is the options row
`BalanceLedgerEnabled`, `false` by default; off, no row is written and every
balance write runs the statement it always ran. On, a balance write made
outside a transaction (the relay's reserve and settle) gets one of its own so
the balance and its row commit together; batched user deltas
(`BATCH_UPDATE_ENABLED`) carry their rows in memory beside the delta and write
both in one transaction at the flush; when the flush sends a login's delta to
the wallet it has since joined (see "Wallet moves and the cached wallet"),
the rows go to that wallet with it.
Every ledger-only statement inside a customer's transaction (the insert, and
the before-value `SELECT ... FOR UPDATE` of an absolute write or a hard
delete) runs under `SAVEPOINT balance_ledger` on PostgreSQL and MySQL, so its
failure is rolled back alone; SQLite needs none.

The `balance_ledger` system task (hourly wake, master only) writes one
`opening` row per account the first time it runs after the switch goes on,
waiting `max(3 x SYNC_FREQUENCY, 2 min)` so every node sees the switch first;
any node that sees the switch off -- through the admin API or the options
row edited in the database, which every node re-reads each sync -- marks the
bookkeeping (options row `BalanceLedgerState`) dirty, and the next run starts
a new epoch with a new opening. The task only ever changes that row by
compare-and-set, so a run that started before the mark cannot erase it.
After that it checks every
account at least daily: balance = base.balance_after + the deltas after it,
where the base is the latest opening or `checkpoint` row; a difference is
confirmed at a consistent moment (the balance row's lock is held only for
two index lookups; the long sum runs unlocked) before it is reported, and logged as
`RECONCILE critical [balance_ledger/<kind>:<id>] ledger-mismatch`. A GORM
update of a balance column that no ledgered path made is counted and logged
with its caller. Root API: `GET /api/balance-ledger/status`, `/mismatches`,
`/entries?account_kind=&account_id=`, `POST /api/balance-ledger/check`.

New files: `model/unifyapi_balance_ledger.go`,
`model/unifyapi_balance_ledger_check.go`,
`controller/unifyapi_balance_ledger.go`. Touch points in upstream files, all
marked `UNIFYAPI-FORK`: `main.go` (migration), `model/main.go` (callbacks, registered in `InitDB` before any goroutine starts), `model/option.go`
(the switch), `model/user.go` (`IncreaseUserQuotaFor` /
`DecreaseUserQuotaFor`, the direct and batched writes, invite reward save,
affiliate transfer, hard delete), `model/utils.go` (batch flush),
`model/topup.go`, `model/checkin.go`, `model/redemption.go`,
`model/subscription.go`, `controller/midjourney.go` (task refund),
`controller/topup.go` (epay),
`controller/user.go` (operator named), `controller/system_task_handlers.go`,
`router/api-router.go`, `service/quota.go`, `service/billing_session.go`,
`service/funding_source.go`, `service/task_billing.go`; and in fork files
`model/billing_entity.go`, `model/tenant.go`, `model/customer_pool.go`,
`model/customer_pool_migration.go`, `model/customer_wallet.go`,
`model/partnership_program.go`, `model/builder_integration.go`,
`model/credit_pool.go`, `model/credit_share_payout.go`,
`model/compute_hold.go`, `model/settlement_outbox.go`,
`model/binance_pay.go`, `model/operator_grant.go`.

### Profit per request in the admin usage log (unreleased)

Operator request 2026-12-17: every billed request in the admin usage log
shows what it earned or lost. Read only: billing and routing are untouched.

- **Written at settlement** under `other.admin_info.profit` on the consume
  log (`service/unifyapi_log_profit.go`): `cost_quota`, `charged_quota`
  (= `logs.quota`), `profit_quota` = charged - cost, `cost_ratio` and its
  `cost_ratio_source` ("model" or "channel"), `sell_ratio`, and
  `promotional` when the request was paid from promotional credit (charged
  is then 0). Stored once, so a later change to a channel's cost ratio does
  not rewrite history; rows written before this have no figures.
- **Cost** uses the channel margin view's prices on the request's own
  quantity. With Q the request priced at group ratio 1: cost = Q / basis x
  `ChannelCostRatio`, where basis is the global `ModelDiscount` (baked into
  model ratios, per-call prices and tiered expressions) or 1 under a
  negotiated `GroupModelDiscount`, whose price is rebuilt at list. Q is the
  gross charge / group ratio, exact because the group ratio is the last
  multiplier in every price formula; for a free group (ratio 0) the text
  path re-runs the price at ratio 1 and the task path re-applies the
  per-call price and its ratios, so a free request records its cost as a
  loss. The cost ratio is `LookupChannelModelCost` on the channel that served
  the request (the one the row is logged under, after any retry); none
  registered writes nothing, never a cost of 0.
- **Paths**: `PostTextConsumeQuota` (chat, responses, Claude, Gemini,
  embeddings, rerank, image generation), task submit
  (`LogTaskConsumption`) and a task's extra charge after it finishes
  (`RecalculateTaskQuota`). Not covered: audio (`PostAudioConsumeQuota`),
  realtime (`PostWssConsumeQuota`), Midjourney, violation fees and refund rows.
- **Who sees it**: root only. `formatUserLogs` drops all of `admin_info` for
  customers; `GET /api/log/` (AdminAuth) drops `admin_info.profit` for an
  admin who is not root, as `/api/channel/margins` is RootAuth.
- **Page**: a root-only "Profit" column after "Cost" in the common usage
  log, red for a loss and amber under half a point; hover shows the supplier
  cost, the charge (each with its fraction of list) and the margin
  percentage. A row without figures shows "—".

New files: `service/unifyapi_log_profit.go`, `model/unifyapi_log_profit.go`,
`web/src/features/usage-logs/lib/log-profit.ts`,
`web/src/features/usage-logs/components/log-profit-cell.tsx`. Touch points in
upstream files, all marked `UNIFYAPI-FORK`: `service/text_quota.go`,
`service/task_billing.go`, `controller/log.go`, and in `web/`
`features/usage-logs/types.ts`,
`components/columns/common-logs-columns.tsx` and all seven locale files
(three strings). No schema change.

### Image models show how to draw, and a missing model is named (unreleased)

The model page showed a chat sample asking an image model to explain quantum
entanglement, and a request to `/v1/images/generations` without a `model` was
refused as a call to `dall-e`, upstream's default, which nothing here serves.

- **Input images**: `/v1/images/generations` on Gemini image models accepts
  `image` / `images` (URL, data URI, base64, or OpenAI `image_url` objects) and
  edits them; it used to answer 400. `mask` is refused, empty fields are ignored.
- **Missing model**: `/v1/images/generations` with no `model` is now a 400
  "Model name not specified" for every key, instead of a 403 or 503 naming
  `dall-e`.
- **Catalogue**: Gemini image models advertise `image-generation` first, then
  their Gemini and chat endpoints; `gpt-image-*` advertises
  `image-generation` only, because it has no chat endpoint. Metadata only:
  nothing on the relay path reads it.
- **Samples**: every sample of an image model asks for a picture, and the
  image and Gemini samples save the base64 image the API returns (they printed
  a `url` that is never sent).

New files are tests only. Touch points in upstream files:
`middleware/distributor.go`, `common/model.go`, `common/endpoint_type.go`,
`web/src/features/pricing/components/model-details-api.tsx`. No schema or
setting change.

### Seedance 2.0 on a FlatKey channel is charged its tokens (unreleased)

`seedance-2.0`, `seedance2.0-pro`, `-fast` and `-mini` are priced per token, but
the Sora adaptor sized them with the per-second multipliers of Seedance 2.5. A
token price is pre-charged as 250000 tokens, so a task cost 250000 tokens for
every second of video, and nothing corrected it when the task finished.

- **Reservation**: the tokens of the requested length and resolution, as the
  Doubao Video adaptor already did. An unknown resolution counts as 4k at the
  dearest rate and a missing length as 15 s.
- **Settlement**: `usage.completion_tokens` (else `total_tokens`) x the
  request-time price x the customer's ratio, in the adaptor's
  `AdjustBillingOnComplete`. No usage keeps the reservation; a failed task is
  refunded in full. Per-second models are untouched.
- **Price**: the four rows are now BytePlus's list price. 2.0 and 2.0-pro
  charge 1080p and 4k at their own list rates on both adaptors; the submit-time
  ratio `resolution_rate` carries the requested resolution's rate to the
  settlement.

New file: `relay/channel/task/sora/unifyapi_seedance20_billing.go`. Touch points:
`relay/channel/task/sora/adaptor.go` (marked `UNIFYAPI-FORK`),
`relay/channel/task/sora/flatkey_seedance.go`,
`relay/channel/task/doubao/seedance_billing.go`, `adaptor.go`,
`setting/ratio_setting/unifyapi_catalog.go`. No schema or setting change.

### Our own usage is cost, never profit (unreleased)

Operator decision: profit is customers' profit only. The Profit screen and the
Profit column counted what our own accounts were charged as revenue.

- **Setting**: `InternalUserIds`, comma-separated user ids, default empty
  (every account is a customer, as before). Saved from the Profit screen or the
  option API; anything but positive ids is refused. Its previous values are kept
  in the pricing config history. Reporting only: billing, routing, wallets and
  channel access of these accounts are untouched, and it applies to past
  periods as soon as it is saved.
- **Profit report**: every existing field describes customers only. Our own use
  is in `internal_requests` and `internal_cost_usd`, with `net_margin_usd` =
  margin - own use, and `internal_unpriced_requests` / `_models` for own use
  that could not be costed. By customer it is a line of its own, "Internal (own
  use)", because one of our accounts can sit in a customer's pricing group. The
  CSV appends these columns at the end.
- **Supplier side**: an invoice is compared with customers' cost plus our own,
  since the supplier bills both. A nightly snapshot's columns hold the
  customers' figures; `/reconcile/snapshots` adds `internal_cost_usd` from the
  stored report, and cost + that is the supplier total. Snapshots stored
  before the option was set are not rewritten: re-run the period with `force`.
- **Alerts**: loss and thin-margin findings judge customers only. Own use with
  no catalogue price raises an `unpriced-own-use` warning.
- **Usage log**: for root, `GET /api/log/` restates our own rows as it reads
  them: `profit.internal = true` and `profit_quota = -cost_quota`. Stored rows
  do not change, and other admins and customers still see none of it.
- **Not covered**: Settlement statements. A customer statement still holds
  every account in the pricing group, and a supplier statement every request.

New files: `setting/operation_setting/unifyapi_internal_users.go`,
`web/src/features/system-settings/models/internal-users-field.tsx`. Touch
points in upstream files, marked `UNIFYAPI-FORK`: `model/option.go`,
`controller/log.go`, and in `web/` `features/system-settings/types.ts`,
`billing/index.tsx` and all seven locale files. No schema change.
