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

export function hexRgb(hex: string): string {
  const n = hex.replace("#", "");
  const r = Number.parseInt(n.slice(0, 2), 16);
  const g = Number.parseInt(n.slice(2, 4), 16);
  const b = Number.parseInt(n.slice(4, 6), 16);
  return `rgb(${r}, ${g}, ${b})`;
}

export const LIGHT = {
  background: hexRgb("#f3f1f7"),
  foreground: hexRgb("#161221"),
  muted: hexRgb("#6b6580"),
  accent: hexRgb("#6d4aff"),
  accentInk: hexRgb("#ffffff"),
  cardano: hexRgb("#3d6cf0"),
  up: hexRgb("#0f9f6e"),
  down: hexRgb("#c45d82"),
  danger: hexRgb("#e11d48"),
  warning: hexRgb("#b45309"),
  midnightBlob: hexRgb("#000000"),
} as const;

export const DARK = {
  background: hexRgb("#07060b"),
  foreground: hexRgb("#f5f2ff"),
  muted: hexRgb("#a8a2bd"),
  accent: hexRgb("#a78bff"),
  accentInk: hexRgb("#1b1038"),
  cardano: hexRgb("#7aa3ff"),
  up: hexRgb("#34d399"),
  down: hexRgb("#f0a8c0"),
  danger: hexRgb("#fb7185"),
  warning: hexRgb("#fbbf24"),
  midnightBlob: hexRgb("#ffffff"),
} as const;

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
  await page.route("**/api/rates/ada-usd", async (route) => {
    await route.fulfill({
      status: 200,
      contentType: "application/json",
      body: JSON.stringify({ usdPerAda: 0.5 }),
    });
  });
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
  await page.addStyleTag({
    content: "nextjs-portal, [data-next-badge-root] { display: none !important; }",
  });
  await expect(page.locator("html")).toHaveClass(new RegExp(theme));
}

export function cssVar(page: Page, name: string) {
  return page.evaluate(
    (token) =>
      getComputedStyle(document.documentElement).getPropertyValue(token).trim(),
    name,
  );
}

/** Browsers may normalize #ffffff → #fff when reading custom properties. */
export function normalizeCssHex(value: string): string {
  const raw = value.trim().toLowerCase();
  if (!raw.startsWith("#")) return raw;
  const body = raw.slice(1);
  if (body.length === 3) {
    return `#${body
      .split("")
      .map((ch) => ch + ch)
      .join("")}`;
  }
  return `#${body}`;
}

export async function waitForHomeDesks(page: Page) {
  await expect(page.getByTestId("sale-card").first()).toBeVisible({ timeout: 15_000 });
  await expect(page.getByTestId("collection-row").first()).toBeVisible({ timeout: 15_000 });
}

export async function waitForLiveListings(page: Page) {
  await expect(page.getByTestId("listing-card").first()).toBeVisible({ timeout: 15_000 });
}

export async function openFilterDrawer(page: Page, testIdPrefix: string) {
  await page.getByTestId(`${testIdPrefix}-filters-open`).click();
  await expect(page.getByTestId(`${testIdPrefix}-filters-drawer`)).toBeVisible();
}

export async function expectNotFoundPage(page: Page) {
  await expect(page.getByRole("heading", { name: "Not found" })).toBeVisible();
}

export async function expectCartRedirect(page: Page) {
  await expect(page.getByRole("heading", { name: /one feed/i })).toBeVisible({ timeout: 15_000 });
  await expect(page).toHaveURL(/\/(?:\?.*)?$/);
}
