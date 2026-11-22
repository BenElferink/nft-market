import { test, expect, type Page } from "@playwright/test";
import {
  POLICY_HERO,
  SEED_SELLER_STAKE,
  UNIT_ALPHA,
  assetPath,
  collectionPath,
  openDesign,
  walletPath,
} from "./design-lock";

/**
 * All-routes layout spec (NFT-450). Two layers:
 *  - shell edges: header, main and footer share one content edge on EVERY route;
 *  - page contract: h1 on the content edge, expected width, one h1, no
 *    horizontal overflow, footer visible without scrolling on short states.
 * The page contract runs only for routes already on PageShell. The rest are
 * listed with the ticket that migrates them; they are `fixme` until then.
 * Wallet-connected states need the storefront QA harness (NFT-454 extends it).
 */
const WIDTHS = [320, 768, 1440] as const;
const HEIGHT = 800;

type Route = {
  name: string;
  path: string;
  width: "wide" | "reading";
  /** Documented h1 exception: the page owns its own title block. */
  ownTitle?: true;
  /** Short state: the footer must be visible without scrolling. */
  short?: true;
  /** Ticket that moves the route onto PageShell. Unset = migrated. */
  migrates?: string;
};

const ROUTES: Route[] = [
  { name: "favorites", path: "/favorites", width: "wide", short: true },
  { name: "inventory", path: "/inventory", width: "wide", short: true },
  { name: "home", path: "/", width: "wide", ownTitle: true, migrates: "NFT-454" },
  { name: "collections", path: "/collections", width: "wide", migrates: "NFT-454" },
  { name: "collection", path: collectionPath(POLICY_HERO), width: "wide", ownTitle: true, migrates: "NFT-454" },
  { name: "asset", path: assetPath(UNIT_ALPHA), width: "wide", ownTitle: true, migrates: "NFT-454" },
  { name: "discounts", path: "/discounts", width: "wide", short: true, migrates: "NFT-452 (gate and min-height) and NFT-454" },
  { name: "protocol", path: "/protocol", width: "wide", migrates: "NFT-454" },
  { name: "wallet", path: walletPath(SEED_SELLER_STAKE), width: "wide", migrates: "NFT-454" },
  { name: "operator registry", path: "/operator/registry", width: "reading", short: true, migrates: "NFT-454" },
];

async function edges(page: Page) {
  return page.evaluate(() => {
    const inner = (el: Element | null) => {
      if (!el) return null;
      const cs = getComputedStyle(el);
      const r = el.getBoundingClientRect();
      return { left: r.left + parseFloat(cs.paddingLeft), right: r.right - parseFloat(cs.paddingRight) };
    };
    const header = document.querySelector(".header-inner");
    const main = document.querySelector("main");
    const footer = document.querySelector("footer > div");
    return {
      header: inner(header),
      main: inner(main),
      footer: inner(footer),
      overflow: document.documentElement.scrollWidth - document.documentElement.clientWidth,
    };
  });
}

for (const width of WIDTHS) {
  test.describe(`layout at ${width}px`, () => {
    test.use({ viewport: { width, height: HEIGHT } });

    for (const route of ROUTES) {
      test(`${route.name}: header, main and footer share one content edge`, async ({ page }) => {
        await openDesign(page, route.path);
        const e = await edges(page);
        expect(e.header && e.main && e.footer).toBeTruthy();
        expect(e.main!.left).toBeCloseTo(e.header!.left, 0);
        expect(e.main!.left).toBeCloseTo(e.footer!.left, 0);
        expect(e.main!.right).toBeCloseTo(e.header!.right, 0);
        expect(e.main!.right).toBeCloseTo(e.footer!.right, 0);
        expect(e.overflow).toBeLessThanOrEqual(0);
      });

      const contract = route.migrates ? test.fixme : test;
      contract(`${route.name}: page contract${route.migrates ? ` (migrated by ${route.migrates})` : ""}`, async ({ page }) => {
        await openDesign(page, route.path);
        const shell = page.locator("[data-page-shell]");
        await expect(shell).toHaveCount(1);
        const h1s = page.locator("main h1");
        await expect(h1s).toHaveCount(1);
        const e = await edges(page);
        const box = (await h1s.first().boundingBox())!;
        // The title starts on the content edge; reading width is left-aligned, never centred.
        expect(box.x).toBeCloseTo(e.main!.left, 0);
        const shellBox = (await shell.boundingBox())!;
        expect(shellBox.x).toBeCloseTo(e.main!.left, 0);
        if (route.width === "wide") {
          expect(shellBox.width).toBeCloseTo(e.main!.right - e.main!.left, 0);
        } else {
          expect(shellBox.width).toBeLessThanOrEqual(768 + 1);
        }
        expect(e.overflow).toBeLessThanOrEqual(0);
        if (route.short) {
          const footer = page.locator("footer");
          // Visible without scrolling; the stacked footer may be taller than the slack at 320 px.
          await expect(footer).toBeInViewport();
          expect(await page.evaluate(() => window.scrollY)).toBe(0);
        }
      });
    }
  });
}
