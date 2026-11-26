import { expect, type Page } from "@playwright/test";
import { SERVICE_ADDRESS, SERVICE_STAKE_KEY, THEME_STORAGE_KEY } from "@aggro/types";

export { assetPath, collectionPath, collectionSettingsPath, walletPath } from "@aggro/types";

/** Seed listings and offers use the platform service address as seller / offeror. */
export { SERVICE_ADDRESS as LISTING_SELLER };

export const POLICY_HERO = "a".repeat(56);
export const POLICY_RELIC = "b".repeat(56);
export const POLICY_ION = "c".repeat(56);
export const UNIT_ALPHA = `${POLICY_HERO}416c706861`;
export const UNIT_BRAVO = `${POLICY_HERO}427261766f`;
export const UNIT_FOXTROT = `${POLICY_HERO}466f7874726f74`;
export const UNIT_DUST = `${POLICY_ION}44757374`;
export const UNIT_ION04 = `${POLICY_ION}496f6e34`;
/** Same wallet as seed sellers / default collection CMS owner. */
export const OWNER = SERVICE_ADDRESS;

export function shortAddr(addr: string): string {
  if (addr.length < 16) return addr;
  return `${addr.slice(0, 8)}…${addr.slice(-6)}`;
}

export const SEED_SELLER_SHORT = shortAddr(SERVICE_ADDRESS);
export const SEED_SELLER_STAKE = SERVICE_STAKE_KEY;
export const SEED_SELLER_STAKE_SHORT = shortAddr(SERVICE_STAKE_KEY);

/** Resolve semantic custom properties through the browser's color parser.
 * A hidden root probe never receives focus or changes layout. */
export async function semanticColors(page: Page) {
  return page.evaluate(() => {
    const tokens = {
      background: "--background", foreground: "--foreground", muted: "--muted",
      accent: "--accent", accentInk: "--accent-ink", cardano: "--cardano",
      up: "--up", down: "--down", danger: "--danger", warning: "--warning",
      midnightBlob: "--midnight-blob",
    } as const;
    const root = document.documentElement;
    const probe = document.createElement("span");
    probe.setAttribute("aria-hidden", "true");
    probe.style.cssText = "position:fixed;visibility:hidden;pointer-events:none";
    root.appendChild(probe);
    try {
      const styles = getComputedStyle(root);
      return Object.fromEntries(Object.entries(tokens).map(([key, variable]) => {
        if (!styles.getPropertyValue(variable).trim()) throw new Error(`Missing semantic color ${variable}`);
        probe.style.color = `var(${variable})`;
        return [key, getComputedStyle(probe).color];
      })) as Record<keyof typeof tokens, string>;
    } finally { probe.remove(); }
  });
}

export async function prepareDesign(page: Page, theme: "light" | "dark" = "dark") {
  await page.emulateMedia({ reducedMotion: "reduce", colorScheme: theme });
  await page.addInitScript(
    ({ key, theme: next }) => {
      try {
        localStorage.setItem(key, next);
      } catch {
        /* private mode */
      }
    },
    { key: THEME_STORAGE_KEY, theme },
  );
  await page.route("**/rates/ada-usd", async (route) => {
    await route.fulfill({
      status: 200,
      contentType: "application/json",
      body: JSON.stringify({ usdPerAda: 0.5 }),
    });
  });
}

/**
 * React reveals streamed Suspense content in batches, which can land after `load`. Until then the
 * document holds the boundary's fallback and the hidden streamed copy side by side (two
 * `collection-quotes`, two `asset-filters-open`), and rows keep moving as the copy replaces it.
 * The hidden copy is `display: none`, so users and assistive technology never reach it;
 * a locator that matches both is a test that read the page too early.
 */
export async function waitForStreamsRevealed(page: Page) {
  await page.waitForFunction(
    () => !document.querySelector('div[hidden][id^="S:"], template[id^="B:"]'),
    undefined,
    { timeout: 15_000 },
  );
}

export async function openDesign(
  page: Page,
  path: string,
  theme: "light" | "dark" = "dark",
) {
  await prepareDesign(page, theme);
  await page.goto(path, { waitUntil: "load", timeout: 45_000 });
  try {
    await page.evaluate(() => document.fonts.ready);
  } catch {
    await page.waitForLoadState("domcontentloaded");
  }
  await waitForStreamsRevealed(page);
  await page.addStyleTag({
    content: "nextjs-portal, [data-next-badge-root] { display: none !important; }",
  });
  await expect(page.locator("html")).toHaveClass(new RegExp(theme));
}

export async function waitForHomeDesks(page: Page) {
  await expect(page.getByTestId("top-sold").filter({ visible: true })).toBeVisible({ timeout: 15_000 });
  await expect(page.getByTestId("collection-discovery").filter({ visible: true })).toBeVisible({ timeout: 15_000 });
  await expect(page.getByTestId("collection-discovery").filter({ visible: true }).getByTestId("collection-row").first()).toBeVisible({ timeout: 15_000 });
}

export async function waitForLiveListings(page: Page) {
  await expect(page.locator('[data-testid="market-listing-row"], [data-testid="listing-card"]').first()).toBeVisible({ timeout: 15_000 });
}

export async function openFilterDrawer(page: Page, testIdPrefix: string) {
  await page.getByTestId(`${testIdPrefix}-filters-open`).click();
  await expect(page.getByTestId(`${testIdPrefix}-filters-drawer`)).toBeVisible();
}

export async function expectNotFoundPage(page: Page) {
  await expect(page.getByRole("heading", { name: "Not found" })).toBeVisible();
}

export async function expectCartRedirect(page: Page) {
  await expect(page.getByTestId("home-market")).toBeVisible({ timeout: 15_000 });
  await expect(page).toHaveURL(/\/(?:\?.*)?$/);
}
