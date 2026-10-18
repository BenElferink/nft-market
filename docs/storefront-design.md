# Storefront design and interaction

The storefront opens with compact market tables: top asset sales by price and
collections by traded volume, using up to ten rows per selected time window.
Artwork is a small identity cue; aligned prices, floor, volume and sales carry
the hierarchy. One compact glass surface groups the One feed / Buy / Sell /
Offer identity and heartbeat above a compact row of global totals and ranking
controls. Totals replace a redundant Market heading; controls wrap below them
when space is limited. The two ranking panels remain separate below the hero,
with collections first/left and top sales second/right. Their document and mobile
reading order matches their desktop order. Inner hero sections stay
transparent so the shared glass surface supplies their background. Segment hit areas stay 44px
high while their inset visual rails and selected surfaces are 36px and 32px,
with 12px soft rectangular corners. The hero, ranking panels and activity panels
share the common glass recipe: translucent white (60%) in light mode
and charcoal violet (50%) in dark mode, with a light 4px backdrop blur so pointer
and click responses remain visible beneath panels. Trading
notices use the same blur while retaining their warning tint. Foreground content
keeps full opacity; unsupported backdrop filters and reduced-transparency
preferences use opaque semantic surfaces, preserving warning tint where needed.
The same recipe serves catalog and personal panels, administration, menus and
drawers. `--surface-glass-background` supplies the theme fill; `.glass`,
`.glass-strong`, `.market-card`, `.surface-panel` and `.market-glass` remain
compatible aliases. Header and footer keep their accepted shell paint.
Nested quotes, traits and fee breakdowns use transparent or `.surface-inset`
content rather than layering another backdrop blur.
The heartbeat reports authoritative trading availability, including checking and
offline, using the same release checks as transaction review. It never indicates
readiness from decoration or wallet connection alone. Shared readiness context
is isolated from home presentation so global availability checks do not depend
on a home-only client chunk.

Rankings share a chain and time selection. When ranked collections are absent,
existing catalog rows appear under the neutral Collections heading without
manufactured ranking metrics. If the compact home payload omits collections and
the reported count is positive or unknown, the route reads one existing catalog
page of ten collections. A declared zero count avoids that read; failures offer
retry and catalog navigation. Missing global totals remain unknown, never zero
or the size of a bounded catalog page. Global volume is explicitly labeled 24h
independently of the selected ranking window. Only ranked collections participate
in existing mint-art lookups; fallback art adds no provider fanout.

Live listings and recent sales use the same compact panel presentation, query
and filtering logic, small artwork and virtualized scrolling. Both default to
All time so long-lived and undated active asks remain browseable. Their optional
date window is shared with each other, independently of the ranking window.
Chain selection remains shared across home. Undated rows sort after dated rows;
explicit date filters exclude them and show an omitted count. Panels sit beside
each other on desktop and stack on narrow screens. Shopping actions sit to the
right of price; panels under 400px place price and actions together beneath
identity without shrinking touch targets. Compact rows use an icon-only cart
with an accessible add/remove name. Home listing, recent-sale and top-sale rows
omit favorites. Both panels use the same viewport, bounded
between 16rem and 24rem with a 50dvh preference, including empty/loading/error states. Listing actions retain the
shared eligibility and cart components; completed sales link to their
assets without a purchase action. Initial sales filtering uses a serialized server boundary for consistent
hydration. Client-loaded and refreshed feeds use their own response time, so
newer asks are not hidden behind an older server timestamp. New server sales
props replace the mounted snapshot and cancel obsolete refreshes. Public feeds are currently bounded snapshots,
not cursor-paginated global history: list every available matching row, state
counts and end conditions truthfully, and never substitute top-price rankings
for chronological sales. Market availability, chain eligibility, ownership and
fee information remain explicit; decoration never indicates transaction readiness.

## Shared visual language

`apps/web/src/app/globals.css` defines the light and dark themes. Use semantic
`background`, `foreground`, `muted`, `card`, `border`, `accent`, `up`, `down`,
`danger` and `warning` colors rather than embedding theme-specific paint in JSX.
`--surface`, `--surface-raised` and `--surface-inset` distinguish content layers;
`--shadow-card` and `--shadow-raised` provide elevation. Control/card radii and
motion durations have shared `--radius-*` and `--motion-*` tokens. Controls use
12px radii and primary touch targets of at least 44px; panels use 20px radii.
Compact content uses 12px mobile / 16px desktop padding, with 8–12px gaps.
Page headings are 20px mobile / 24px desktop. Wallet and favorites catalogs use
the shared 2/3/4-column pattern at the existing 640px and 1024px boundaries;
virtualized rows keep measured heights when their actions wrap.
Purple branding is independent of the connected chain: chain colors are confined
to identity marks and badges. Light surfaces are near-white and dark surfaces
are warm charcoal/violet, rather than blue. Keep content surfaces opaque enough
to separate readable text from the decorative glyph field.

Use Geist for readable headings and body text, monospaced identifiers, and tabular
numbers for market quotes. Statuses need readable labels alongside any color or
icon. Lucide icons support navigation and actions; retain visible labels where
space permits, and give icon-only controls accessible names. Chain/venue marks
remain their own brand assets.

`ui/button.tsx` provides native Button, labeled IconButton, and external IconLink
controls using shared focus, radius and target-size recipes. Keep external social
destinations outside the canonical route navigation. Filter triggers reuse
`IconButton`, including their accessible active-count labels and 44px targets.
Desktop navigation marks the
current page with a purple underline and `aria-current`; drawer navigation retains
its selected surface. `PageIntro` provides page hierarchy. Use a concise heading without decorative
kickers or descriptions that repeat nearby dataset titles. Keep consequential
fee, eligibility and recovery guidance. `ui/empty-state.tsx` provides an explanatory
compact resting state with an optional icon and recovery/discovery action.
Drawer headers show a single meaningful title; collection activity includes the
collection name in that title. Edge-attached, full-height drawer sheets retain
square viewport edges, while floating menus use 12px corners.
The Discounts content region keeps a viewport-sized minimum height while the
wallet restores, so the footer starts below the fold rather than jumping out
of view. Fee-history loading reserves its responsive summary/holder area and
four placeholder rows without displaying invented prices, keeping the table
stable while authoritative data arrives.
The modal scrim retains 48% semantic dimming without backdrop blur. Only the
panel applies the common 4px blur; header/body/footer regions remain transparent.
Keep Radix focus trapping, portal placement and explicit return-focus behavior. Put asynchronous
errors in an alert and loading/success messages in status regions at the call site;
empty states do not automatically announce themselves. The route error boundary
retries through a full document reload so a failed server-rendered payload is not
reused. Inline unavailable states refresh their server data in place.

`ui/tabs.tsx` provides linked tablists and panels, roving focus, arrow navigation,
and Home/End keys. Give each widget a unique base ID and provide a panel for every
option. Keep dialog triggers such as collection Activity outside the tablist.
Shared radio controls use the same keyboard navigation utility. Preserve virtual
lists/grids when composing result panels; do not replace windowed results with an
unbounded collection of cards.

The asset page keeps price and eligible market actions beside its identity and
artwork on desktop, before traits. Offers and activity follow below. Amount fields
start with neutral guidance; editing or leaving an invalid field reveals a linked
validation message. Eligibility and amount parsing still determine whether review
is enabled.

## Navigation and motion

Canonical `NAV` and `PERSONAL_NAV` metadata define destinations and Lucide glyphs; header,
Menu and footer reuse it. Icon and label share a centered wrapper with an 8px
gap. The footer repeats useful market and personal destinations, the Wordmark,
concise brand actions and chain coverage. Coming-soon chains remain labeled. Internal destinations use forward arrows where an indicator is
useful; reserve external-link glyphs for destinations outside the storefront.

The compact header keeps search, cart, wallet and Menu accessible. Inline navigation
and search appear at the large breakpoint; the theme control appears inline at the
extra-large breakpoint. Menu places Appearance above navigation, reuses the
header's active underline, and puts ambience help in a hover/focus/tap tooltip.
Inline Copy and Re-sync utilities use 32px desktop controls, expanding to 44px
for coarse pointers. Primary actions retain 44px targets. Compact
search opens a focused dialog. Search results support Up/Down, Enter and Escape;
the selected option is linked to the combobox through `aria-activedescendant`.

The skip link moves keyboard focus to main content. Drawers contain focus, close
with Escape, and return focus to their trigger. Keep focus rings visible and check
all controls at narrow widths. Shared pointer-action focus normalization records
the actual enabled button before its click handler opens an overlay, including
Safari where pointer-clicked buttons do not receive native focus. It preserves
scroll position, keyboard activation, text-input focus and disabled controls.
Activity carries an explicit return target: desktop uses its own trigger, while
Menu hands off the persistent Menu button before its transient contents unmount.

`AmbientField` draws scattered seeded hexadecimal fragments on one canvas behind
content. These invented fragments are decoration, not wallet, transaction or
chain data. A cached text atlas avoids per-frame text rasterization. Pointer
movement smoothly displaces and brightens nearby fragments; clicks and taps
launch damped, subtly elliptical fronts with stable angular harmonics. The field
changes up to six fragments every 1.1–1.7 seconds at rest with one redraw, without
an idle animation-frame loop. Interaction frames stop after settling.

Rendering is bounded to 640 fragments, four waves, a 1280×256 atlas, three million
canvas pixels and DPR 1.5. Hidden pages, disabled interactive Appearance and
reduced motion cancel both mutation timers and animation frames. Visible disabled
and reduced-motion states retain static ambience. Theme and resize changes
redraw it. Menu's preference remains `aggro:ambience:v1`; it cannot override
reduced motion. Content surfaces keep text and controls legible above the field.

## Cart transaction recovery

A pending submission retains the cart and signed recovery record; it does not
hide listings, report success or request another wallet signature. Cart review
shows the original transaction hash with a status-only check and an explicit
retry that resends the saved body and witnesses. Recovery resumes when the cart
reopens in the same wallet, including after a page restart within the session.
Status polling pauses while the cart is closed. Unconfirmed status, provider
timeouts and retry rejection keep the recovery available. Only ledger
confirmation or a recovery response proving expiry with all inputs unspent
releases the pending state for a fresh review.

Successful checkout or confirmed recovery removes only the listings in the
original signed bulk purchase;
items added later remain in the cart. Wallet identity generations isolate late
status/retry responses, including disconnect-and-reconnect to the same wallet,
so a previous wallet operation cannot clear the active cart or replace its
recovery message.

Single-action transaction drawers scope pending recovery, errors and active
requests to the wallet connection identity. Closing preserves that wallet's
pending submission but clears transient errors; reopening restores its saved
recovery. Switching wallets resets the review scope, and late results from an
older connection cannot update a later review, including after reconnecting the
same wallet. Registry preparation/signing uses the same connection lifetime
boundary and requires a fresh reviewed draft after a wallet change.

Critical collection banners keep native eager loading and high fetch priority,
with `decoding="auto"` so the browser chooses decode scheduling. Other image
media retains async decoding and lazy thumbnails. These hints never delay the
source, replace pending images, or change explicit retry/fallback behavior.

## Local verification

Use Node 24.21 or newer within Node 24, as required by `package.json`, and run `pnpm lint`, `pnpm typecheck`, focused Vitest component tests,
`pnpm build`, and `pnpm test:e2e` as appropriate. The standard browser suite starts
a synthetic public API fixture against the compiled storefront by default,
locally and in CI. Use `PLAYWRIGHT_PUBLIC_RUNTIME=development` only for local
debugging. Both modes use webpack, matching the isolated production harness.
CI production-boundary tests reuse the production-build job output. Check 320, 390, 768, 1024 and 1440px layouts,
light/dark themes, keyboard focus, clipping, and loading/empty/error states.
To check an already-running local production build against the same isolated API,
set `PLAYWRIGHT_EXISTING_WEB_URL` to its loopback URL and `PLAYWRIGHT_API_PORT` to
the fixture API port, then run `pnpm test:e2e`. This mode starts neither server;
the build's public API URL must point to that fixture. Use the public fixture
directly for this suite, not the connected-wallet QA proxy: the proxy intentionally
blocks the suite's `POST /__fixture/*` controls and simulates trading configuration.
External storefront URLs
are rejected to keep these failure-injection checks away from live environments.

For deterministic connected states without a browser wallet or chain actions, run
`AGGRO_STOREFRONT_QA=1 node scripts/storefront-qa/run.mjs`, or use
`pnpm exec playwright test --config playwright.storefront-qa.config.ts`.
The opt-in harness binds to loopback and substitutes wallet/trading contexts only
inside a disposable source copy, built in production mode by default. Set
`QA_DEV=1` only for interactive development debugging. It serves the actual application routes;
no QA route is added to the production app. Copied wallet and
trading fixtures live under `apps/web/e2e/fixtures/`; the original source and
production gates remain unchanged. The runner removes its copy and child servers
on shutdown. Fixture forwarding accepts only origin-form paths on the pinned
loopback upstream and rejects redirects; chain and write routes remain explicitly
simulated or blocked. Default source/API/web ports are
44120/44121/44112, configurable through `QA_SOURCE_PORT`, `QA_API_PORT` and
`QA_WEB_PORT`. Stop other Next development instances for the same checkout before
starting it. The fixture's `POST /__qa/scenario` and the browser-only
`aggro_qa_role` storage key select synthetic scenarios; see the harness and
`storefront-experience.spec.ts` for the supported values. These checks establish
local UI behavior, not deployed service health or ledger settlement.

For an automated WCAG rule pass against this isolated app, install `axe-core` in
a disposable tools directory, then run
`QA_AXE_SOURCE=/absolute/path/to/axe-core/axe.min.js node scripts/storefront-qa/accessibility.mjs http://127.0.0.1:44112 /tmp/aggro-accessibility.json`.
The script checks both themes at 320px and 1440px, waits for route content,
returns a failing exit code for violations, and preserves incomplete checks for
manual review. A clean automated result alone does not establish WCAG compliance.
Use `QA_WEBKIT=1` with the storefront Playwright config for a Safari-engine pass.
The WebKit local HTTP adapter removes only CSP `upgrade-insecure-requests` on
loopback HTML responses because Safari otherwise upgrades local script/style
requests to HTTPS. All nonce and other CSP directives are retained; production
uses HTTPS, and the Chromium production-boundary suite exercises unmodified CSP.
Set `QA_REPORT_PATH` to retain a separate JSON ledger for each browser run.
For screenshots or throttled mobile LCP/CLS samples, use
`node scripts/storefront-qa/capture.mjs http://127.0.0.1:44112 /tmp/storefront-captures final all`.
The helper accepts `screenshots`, `perf`, or `all`; compare baseline and final
using matching fixture media, cache, CPU/network and browser conditions.
Samples retain the LCP element tag, test ID, image load time and painted size to
distinguish a changed content target from a loading regression. Investigate any
failed budget before repeating a paired baseline/final comparison; retain the
earlier result as well.

## Reference visual review

The loopback reference suite (`scripts/storefront-qa/market-reference.config.mjs`)
checks the home, catalog, collection and asset compositions, control geometry,
brand stability, keyboard/touch navigation, accessible contrast and canvas idle
behavior. Its screenshots and recordings explicitly identify fixture artwork.
Use real-preview checks separately for API availability and original media:
external image failures must not be reported as successful original delivery.
Visual acceptance requires rendered screenshots in both themes and an ordinary
pointer/click recording, not only successful test execution.
