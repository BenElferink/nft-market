# Storefront design and interaction

The homepage preserves the compact One feed / Buy / Sell / Offer identity and
heartbeat in one glass hero. Its four global statistic pairs occupy evenly
spaced columns on desktop and two columns on mobile. Global volume is explicitly
24h, independent of the selected ranking window. Missing totals stay unknown;
they never become zero or the size of a bounded catalog page. Inner hero sections
stay transparent so the shared glass surface supplies their background.

While trading is unavailable and nothing has sold (no 24h volume, no offer TVL, every
ranking window empty), the hero collapses into one "Trading opens soon" state: the
heading, a single status badge (Checking while readiness is unknown, Trading unavailable
for other failures), one line of guidance and only the catalog's Listings and Collections
counts. The zero totals, the Offline pill and both empty top-ten sections are not
rendered. The state is decided from the same readiness context and the same data as the
full hero, so it returns to the full hero as soon as trading is available or any sale or
volume exists. It is presentation only: it grants no trading capability and does not
change `MARKET_IS_LIVE` or the [market activation boundary](market-activation.md).

Below the hero, the top-ten unique sold assets ranked by highest sale price and
top-ten collections by timeframe volume are followed directly by historical market
activity. The sold-assets carousel uses manual
swipe, keyboard and previous/next navigation with a visible position and no
autoplay. One 24h/7d/30d/90d selector controls both rankings; its chain filter also
scopes activity. Rankings contain at most ten results after chain filtering,
show fewer when necessary, and retain empty states without substituting catalog
rows or manufactured metrics.

The homepage and `/collections` share `TopCollectionsDesk`, a fixed volume
leaderboard with no carousel/list toggle. Ranks 1-5 appear on the left and 6-10
on the right from 768px; narrow screens read 1-10 in one column. Entries show
artwork, collection title, timeframe volume, sales count, current floor and a
relative-volume bar, and link to the collection. The catalog's leaderboard keeps
its own chain/timeframe filter drawer and Clear action. Its loading skeleton
uses the same responsive layout. The all-collections browser below retains its
existing search, collection grid and filters. Ranked collection art uses the existing bounded
mint-image lookups and media fallback.

Market activity is an all-time, newest-first asset-card grid with two columns
below 640px, three below 1024px and four above. It includes all eight event kinds
with explicit colored labels, historical amounts, previous/new prices where
applicable, venue and timestamp. Collection offers use collection identity and
navigation. These records have no purchase actions and do not establish that a
past listing is available. The list is a window feed (`components/window-feed.tsx`):
rows are virtualized against the page, so there is no nested scroll box and the
footer and menu stay reachable. Cursor pages of 48 load as the page scrolls,
with at most one request in flight and 400 ms between loads, and stop at a
"Load more activity" checkpoint every five pages; at a checkpoint and at the end
the footer sits directly below the list. At most 20 pages of items stay in
memory (`lib/use-feed-pages.ts`); evicted pages keep their cursor and measured
height and are refetched when scrolled back into view. Back/Forward restores the
page position within a row from sessionStorage (`lib/scroll-restore.ts`); a new
navigation starts at the top. The feed is `role="feed"` with `article` items, a
"Skip past list" link, and Tab continues into rows that are not yet mounted.
The chain and venue filters live in the URL (`?chain=`, `?venue=`) and are
replaced in place. Initial and append errors offer Retry, and append failures
preserve loaded history. Filter changes cancel stale requests. See
[activity API](activity-api.md) for pagination, suppression, structured fields
and deployment order. The activity drawer keeps
its existing presentation; it reads the global feed from the browser when it first
opens (a skeleton, then rows; Retry on failure) and reuses that read for 15 seconds,
so the feed is never part of a page's HTML or awaited by the root layout. The server reads the first page for the address's
filters, so the first rows are in the HTML for guests and crawlers
(see Window feeds).

The collection page's asset grid and offers list use the same window feed, in
pages of 48 (`lib/use-desk-feed.ts`): the grid keeps its 2/3/4 columns, the offers
list is one column beside a sticky depth chart on wide screens, and neither owns
a scroll box. Filters and sort stay in the URL and a changed filter returns to
the top of the list. The asset grid continues with the desk's keyset cursor
(`nextAssetCursor`, see the [catalogue API](catalogue-api.md#collection-desk-pages)),
so a deep page costs what the first does. Against a desk API without cursors it
falls back to offsets, carried as numeric cursors. The offers list pages by
offset, carried as the feed's cursor. The
first page reuses the server's read while the filters are the defaults; a failed
first or later page shows an error with Retry rather than an empty list. The
depth chart plots at most 60 markers however many offers are loaded and keeps
only the best bid's price label on its axis when the lowest and highest would overlap.

Hero, ranking cards and activity cards share the common glass recipe:
translucent white (60%) in light mode and charcoal violet (50%) in dark mode,
with a light 4px backdrop blur so pointer and click responses remain visible
beneath panels. Trading notices retain their warning tint. Foreground content
keeps full opacity; unsupported backdrop filters and reduced-transparency
preferences use opaque semantic surfaces. The same recipe serves catalog and
personal panels, administration, menus and drawers. `--surface-glass-background`
supplies the theme fill; `.glass`, `.glass-strong`, `.market-card`, `.surface-panel`
and `.market-glass` remain compatible aliases. Header and footer keep their shell
paint. Nested quotes, traits and fee breakdowns use transparent or
`.surface-inset` content instead of layering another backdrop blur.

The heartbeat reports authoritative trading availability, including checking
and offline, using the same release checks as transaction review. It draws its
decorative ECG line only while live; checking and offline states are the dot and
label alone. It never indicates readiness from decoration or wallet connection alone. Shared readiness
context is isolated from home presentation so global availability checks do not
depend on a home-only client chunk. Segment hit areas remain at least 44px with
12px soft rectangular corners.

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
Collection header statistics use two columns below 640px, three below 1024px,
and six above. Dividers and their inset padding appear only between cells in
the same row; every row starts flush with the header content. The Sync cell (the
indexer's catalog marker and the owner-signed re-sync) and the banner's Settings
button are owner tools: `OwnerOnly` renders them only for a connected wallet that
passes `isCollectionOwner` against the page's indexed owner, so a guest sees five
cells and no Settings. This only hides the entry points. The settings drawer still
re-reads live ownership, and the API still verifies the owner's signature on every
save and re-sync. An incomplete catalog marker reads in the muted tone, never red.
Collection cards narrower than 224px stack their statistic label/value pairs
and omit the secondary logo so titles and prices remain readable in mobile grids.
Purple branding is independent of the connected chain: chain colors are confined
to identity marks and badges. Light surfaces are near-white and dark surfaces
are warm charcoal/violet, rather than blue. Keep content surfaces opaque enough
to separate readable text from the decorative glyph field.

Use Geist for readable headings and body text, monospaced identifiers, and tabular
numbers for market quotes. Statuses need readable labels alongside any color or
icon. Lucide icons support navigation and actions; retain visible labels where
space permits, and give icon-only controls accessible names. Chain/venue marks
remain their own brand assets.

`Badge` and its legacy `chip` aliases use the Signal recipe: 5px corners, an
inset 3px semantic rail, and a soft opaque fill over `--surface`. Compact sizes
are 24/28/34px with 11/12/13px text; PRO and count indicators have smaller display
sizes. Use the optional `icon` prop for decorative icons (14/14/16px), while
keeping the visible label. Foreground text stays readable in both themes;
meaning comes from the label as well as the colored rail. Interactive badge links
retain 44px targets. Horizontal badge groups reuse `badge-row` and stay on one
row; long labels wrap inside each badge instead of moving badges to another row
or hiding event meaning. Intentionally stacked artwork overlays retain their
vertical arrangement.
Media thumbnails at 80px or narrower keep their short type label on one line and
omit its decorative icon to leave room for the artwork.
`ActivityKindBadge` owns the eight event labels and their semantic colors for
cards and the drawer. Collection offers and Offer placed share the HandCoins
icon; sparkles are reserved for AI and are not used for offers. Chain badges and
the conditional chain marker inside venue badges use the configured currency symbol (₳ for Cardano, ◆ for Midnight) in the chain tone.
Keep the visible chain/venue label; the symbol is decorative. Blockchain logos
elsewhere in navigation and filters retain their original artwork. Status badges
retain their authoritative loading/error/readiness behavior; the styling conveys no new
permission or trading availability.

`asset-card.tsx` owns the artwork-led asset-card frame used by homepage activity,
top-sold tiles, collection asset grids, catalog/cart/favorites listings and wallet
inventory. Its badge, subtitle, quote, metadata and action slots share the same
geometry. Collection cards and compact list rows retain their own presentations;
the asset detail page and its media gallery do not use this card frame.
`AssetCardPrice` formats integer-string amounts exactly, including large values
and previous prices, without compacting them to K/M labels. Current asks and
historical event prices retain explicit, different labels.

Historical records and sold tiles may link the whole card. Actionable cards use
an article with separate artwork/title and collection links; buttons, inputs and
confirmation drawers must remain outside those links. Callers own eligibility,
wallet identity, amount parsing, transaction intents and availability state.
Keep unlisted records free of invented asks and preserve measured virtualized
row heights when controls or labels wrap.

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

The panel beside the asset media carries asset identity and metadata only: name,
collection, owner, chain, and traits. All market data and actions (current ask,
venue badge, price, buy, cart, list, delist, migrate) sit below the divider under
that grid, directly above offers and activity. This holds on desktop and mobile
and in listed, unlisted and owner states.

On-chain metadata is indexed as flattened paths (`TRAITS[0].ALIEN`,
`LINKS[0].DISCORD`). `lib/trait-display.ts` turns them into rows for collectors:
array indexes and parent segments are dropped, the leaf is split on snake, kebab
and camel case and title-cased (shouted labels are lowercased first), rows whose
value is empty, `None`, `null` or `undefined` are hidden, and rows that clean up to
the same label and value collapse. A card's tooltip keeps the original key. The
Policy row is the fallback only when no attribute remains.

The owner display labels the indexed seller separately until a live lookup
succeeds. Live reads have a ten-second browser deadline, cancel on navigation,
and show an explicit unavailable state with a manual Retry action; no automatic
retry loop runs. Wallet owners without a stake credential link to their payment
address. This display lookup does not grant transaction eligibility or replace
the transaction flow's authoritative ownership checks.

Amount fields start with neutral guidance; editing or leaving an invalid field
reveals a linked validation message. Eligibility and amount parsing still
determine whether review is enabled.

## Window feeds

Every page-level list (homepage activity, a collection's assets and offers,
all collections, a wallet's holdings, favorites) is a window feed. The page is
the only scroller: the wheel, End key, find-in-page and the footer behave as on
any other page.

- **Pattern.** `components/window-feed.tsx` virtualizes rows against the window
  (`useWindowVirtualizer`) over a page store (`lib/use-feed-pages.ts`).
  `lib/use-desk-feed.ts` adapts the desk's keyset cursor (assets) and offset
  paging (offers, collections) to it. The list is
  `role="feed"` with `article` items and a "Skip past list" link. New lists use
  these; do not add another virtualizer or list scroller.
- **Server render.** A feed starts loaded when it is given its first page
  (`initialPage`), so the first rows render on the server and the first request
  is skipped. The homepage reads the activity page for the address's `chain` and
  `venue`; collection pages and `/collections` pass the page they already read;
  a local list (wallet, favorites) starts with its rows. The page answers the key
  the feed mounted with, once: a restored position, another filter or a new
  server read (Retry) loads its own first page. A feed's key carries the server
  read's signature only while it is the default query, so a filtered list keeps
  its place when the server's page changes.
- **Checkpoint.** Auto-loading stops after 5 pages (the first page does not
  count; 240 rows at 48 a page) at a "Load more" button, and the footer sits
  directly below it. One request is in flight at a time, 400 ms apart. At most
  20 pages stay in memory; the feed ends at 10,000 rows with "narrow the
  filters". The default is `pagesPerCheckpoint` in `FEED_DEFAULTS`.
- **Footer.** The footer stays and is reachable at every checkpoint and at the
  end. Nothing lives only in the footer: the Menu ends with an About block that
  carries what the footer holds, with a reserved slot for Terms, Privacy and Help.
- **Performance budget (per list page, per user).** DOM of at most 1,800
  elements (homepage 2,000), flat to within 10% from page 1 to page 50. At most
  36 mounted cards at 1440 px and 16 at 390 px. At most 960 retained items, with
  a 10,000-item ceiling per visit. JS heap growth of at most 10 MB. One request
  in flight, auto-loads at least 400 ms apart. A server cursor page takes at
  most 300 ms at p95.
- **Drawers are the only inner scrollers.** A drawer body, the activity list
  inside it and the 12-result search popup may own a scroll box. Page content
  may not: no fixed-height or `overflow-y-auto` box, and no `useVirtualizer`
  (which needs a scroll element). The asset page's activity list flows with the
  page and grows by a page at a time. `apps/web/eslint.config.mjs` enforces this
  (`no-restricted-imports`, `no-restricted-syntax`); the few allowed files are
  listed there with the reason.
- **Retired.** `VirtualGrid`, `VirtualList`, `use-infinite-results` and
  `use-cursor-results` are gone; `lib/feed-page.ts` holds the shared page type.

## Page layout

- Header, main and footer share one content edge: `.page-frame` in
  `globals.css` (`--page-gutter` 16 px, `--page-max` 80 rem). `scroll-padding-top`
  clears the sticky header (`--header-height`).
- A page root is `PageShell` (`components/page-shell.tsx`): `wide` by default,
  `reading` (`max-w-3xl`, left-aligned, never centred) for forms and long text,
  `space-y-6` between sections. Pages set no minimum height; the shell places
  the footer.
- `PageIntro` is the standard h1 (20/24 px) with an optional badge, one-line
  description and a right-aligned `actions` slot that wraps below 640 px.
- `apps/web/e2e/page-layout.spec.ts` checks every route at 320/768/1440. Routes
  not yet on `PageShell` are `fixme` with the ticket that migrates them.
- Unknown ids are real 404s. There is no root `loading.tsx`: a loading boundary
  flushes a 200 before a streamed `notFound()` can change the status. Each page
  has its own `loading.tsx` (`PageLoading`), and the collection, asset and wallet
  segments resolve their id in a `layout.tsx` above it, where `notFound()` still
  sets the status. An unknown or malformed id (the API answers 400 for a bad
  one) is Not found with a link to `/collections`; an unreachable API is the
  retryable error state, never Not found.
- The collection page streams its asset grid behind the header and never waits
  for activity: the collection Activity drawer reads `GET /activity?policy=` when
  it first opens, as the global Activity drawer does for `GET /activity`.

## Consistency rules

Every storefront UI change follows these rules; reviewers reject a change that
breaks one.

- **Shared primitives only.** Buttons and icon buttons come from `ui/button.tsx`
  (`Button` default and `small`, `IconButton`, `IconLink`; card actions use
  `btn-card` and `btn-card-icon`), navigation and drawer rows from
  `nav-link.tsx` (`NavLink`, `NavDrawerLink`, `NavDrawerExternalLink`, one
  `navItemClassName` recipe), surfaces from the `glass-*` classes, labels from
  `Badge`. Interactive elements carry no one-off padding, height or colour
  classes. If a size or variant is missing, add it to the primitive and use it
  everywhere it applies.
- **Siblings match.** A new element in a group uses its siblings' component,
  spacing, height, alignment and icon treatment: in a list of text rows it is a
  row (same list, same gap, same icon slot). A row group's icon treatment matches
  the group: either every row has an icon in the shared leading slot (`icon` prop
  of `NavDrawerLink` / `NavDrawerExternalLink`, `size-4 shrink-0`) or none does, so
  all labels share one column. Do not open a separate container with its own gap
  for one more item.
- **Glass is the shared recipe.** Floating panels use `glass-strong` with the
  common blur and fill. A nested backdrop blur sees nothing behind an ancestor
  that has its own `backdrop-filter` (the header, drawers), so anchor such panels
  outside that ancestor instead of changing the recipe.
- **One card layout.** Every asset card is the shared `AssetCard`: grid,
  favorites, cart, wallet, activity and top sold. The venue or chain badge sits
  beside the asset and collection names, the price is one line with its age after
  the label ("Current ask · 2m"), and actions sit beside the price under the
  badge. On narrow cards the badge and actions wrap below. Wallet price inputs
  and migration panels are full-width above the price. A card without a price
  shows no price block; its action row exists only when it holds a button, so a
  row of unlisted cards leaves no gap.
- **Heights are reserved.** A card with an ask reserves its action row from first
  paint. Virtualized rows follow measured heights, never an assumed card height.
- **Card prices are summaries.** Native-asset and multi-asset prices read as a
  short summary. Complete order terms belong on the asset page and the cart
  review. The chain badge of an unlisted listing card is the currency mark alone
  on narrow cards.
- **Proof shows context.** Screenshots show the element beside its siblings, at
  desktop and phone width, in light and dark, before and after.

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
Menu ends with an About block (X link and chain coverage) so nothing lives only in the
footer; it sits last on every page (WCAG 3.2.6 Consistent Help), scrolls with the drawer
body and sits inside its focus trap. The footer and the block share `SOCIAL_X` and
`CHAIN_COVERAGE` in `apps/web/src/lib/nav.ts` through `XLink` and `ChainCoverage`
(`site-about.tsx`). `ABOUT_LINKS` reserves the place for Terms, Privacy and Help: the
block renders those links only when the list has entries, so no empty slot or placeholder
ships. Protocol stays last in the navigation lists.
Inline Copy and Re-sync utilities use 32px desktop controls, expanding to 44px
for coarse pointers. Primary actions retain 44px targets. Compact
search opens a focused dialog. Search results support Up/Down, Enter and Escape;
the selected option is linked to the combobox through `aria-activedescendant`.

The cart is a drawer opened from the header, not a page. `/cart` is a
`next.config.ts` redirect (307) to the home page, answered before any rendering. A
route-level `loading.tsx` would turn a page `redirect()` into a streamed 200, so
the route has no page of its own.

The skip link moves keyboard focus to main content. Drawers contain focus, close
with Escape, and return focus to their trigger. Keep focus rings visible and check
all controls at narrow widths. Shared pointer-action focus normalization records
the actual enabled button before its click handler opens an overlay, including
Safari where pointer-clicked buttons do not receive native focus. It preserves
scroll position, keyboard activation, text-input focus and disabled controls.
Activity carries an explicit return target: desktop uses its own trigger, while
Menu hands off the persistent Menu button before its transient contents unmount.

Render every relative time through `TimeAgo`, `EventAgo` or `useLiveText`
(`apps/web/src/lib/live-clock.tsx`). Never print the API's `ago` directly or call
`formatAgo` once during render: both freeze. One timer ticks on each wall-clock
second and a label renders only when its text changes. Seconds show under a
minute; larger units round down and change as each one completes. The root
layout seeds hydration with the server's time. Labels are not live regions, so
screen readers do not announce each tick.

The `/protocol` chain tip reads `GET /protocol` from the browser once a minute
(`apps/web/src/lib/use-live-tip.ts`); venues, liquidity and fees keep their
server-rendered values. Polling stops while the tab is hidden and catches up on
return when a minute has passed. A failed read keeps the last values, shows
"Update failed, retrying" and retries a minute later. Do not poll with
`router.refresh()`: it reloads the whole shell and can replace a working page
with its unavailable state.

`AmbientField` draws scattered seeded hexadecimal fragments on one canvas behind
content. These invented fragments are decoration, not wallet, transaction or
chain data. A cached text atlas avoids per-frame text rasterization. Pointer
movement smoothly displaces and brightens nearby fragments; clicks and taps
launch damped, subtly elliptical fronts with stable angular harmonics. The field
changes up to six fragments every 1.1–1.7 seconds. Each change deciphers through
staggered character reels that turn upward and downward with a slight lateral
arc, decelerating into the next fragment within 872ms. Growing and shrinking
fragments roll blank character positions in and out. Fragment and character
sprites share the cached atlas; frames stop between transitions and after
interactions settle, without a continuous idle animation-frame loop.

Fragments sit behind headings and body copy, so at rest they are a faint texture
(`GLYPH_REST_ALPHA` 0.07 plus up to 0.05 of seeded spread); pointer and wave responses
still brighten nearby fragments to full strength. Do not raise the resting opacity
to make the field more visible: text legibility wins.

Rendering is bounded to 640 fragments, six text transitions, four waves, a
1280×288 atlas, three million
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

Animation is limited to the asset detail view. Cards, grids, logos, activity rows and
collection banners request still variants (`thumb256`, `thumb512`, `still`), so an
animated GIF shows its first frame there; the detail media (`large`) and Open original
(`original`) keep the animation. See [media delivery](media-delivery.md).

## Local verification

Use Node 24.21 or newer within Node 24, as required by `package.json`, and run `bun run lint`, `bun run typecheck`, focused Vitest component tests,
`bun run build`, and `bun run test:e2e` as appropriate. The standard browser suite starts
a synthetic public API fixture against the compiled storefront by default,
locally and in CI. Use `PLAYWRIGHT_PUBLIC_RUNTIME=development` only for local
debugging. Both modes use webpack, matching the isolated production harness.
CI production-boundary tests reuse the production-build job output. Check 320, 390, 768, 1024 and 1440px layouts,
light/dark themes, keyboard focus, clipping, and loading/empty/error states.
To check an already-running local production build against the same isolated API,
set `PLAYWRIGHT_EXISTING_WEB_URL` to its loopback URL and `PLAYWRIGHT_API_PORT` to
the fixture API port, then run `bun run test:e2e`. This mode starts neither server;
the build's public API URL must point to that fixture. Use the public fixture
directly for this suite, not the connected-wallet QA proxy: the proxy intentionally
blocks the suite's `POST /__fixture/*` controls and simulates trading configuration.
External storefront URLs
are rejected to keep these failure-injection checks away from live environments.

For deterministic connected states without a browser wallet or chain actions, run
`AGGRO_STOREFRONT_QA=1 node scripts/storefront-qa/run.mjs`, or use
`bunx playwright test --config playwright.storefront-qa.config.ts`.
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
