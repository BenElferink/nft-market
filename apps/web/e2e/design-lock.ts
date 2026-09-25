import { expect, type Page } from "@playwright/test";

export { assetPath, collectionPath, collectionSettingsPath, walletPath } from "@aggro/types";

export const POLICY_HERO = "a".repeat(56);
export const POLICY_RELIC = "b".repeat(56);
export const POLICY_ION = "c".repeat(56);
export const UNIT_ALPHA = `${POLICY_HERO}416c706861`;
export const UNIT_BRAVO = `${POLICY_HERO}427261766f`;
export const UNIT_FOXTROT = `${POLICY_HERO}466f7874726f74`;
export const UNIT_DUST = `${POLICY_ION}44757374`;
export const UNIT_ION04 = `${POLICY_ION}496f6e34`;
export const OWNER =
  "addr1q9p9yq4lz834729chxsdwa7utfp5wr754zkn6hltxz42m594guty04nldwlxnhw8xcgd5pndaaqzzu5qzyvnc8tlgdsqtazkyh";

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
  bitcoin: hexRgb("#c47a0e"),
  dogecoin: hexRgb("#9a7d45"),
} as const;

export const DARK = {
  background: hexRgb("#07060b"),
  foreground: hexRgb("#f5f2ff"),
  muted: hexRgb("#a8a2bd"),
  accent: hexRgb("#a78bff"),
  accentInk: hexRgb("#1a1038"),
  cardano: hexRgb("#7aa3ff"),
  up: hexRgb("#34d399"),
  down: hexRgb("#f0a8c0"),
  danger: hexRgb("#fb7185"),
  bitcoin: hexRgb("#f5b44a"),
  dogecoin: hexRgb("#e6d4a8"),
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
    { key: "aggro-theme", theme },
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
  await page.goto(path);
  await page.evaluate(() => document.fonts.ready);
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
