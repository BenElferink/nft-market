import { test, expect } from "@playwright/test";
import {
  semanticColors,
  openDesign,
  waitForHomeDesks,
} from "./design-lock";

test.describe("painted tokens", () => {
  for (const theme of ["dark", "light"] as const) {
    test(`${theme} theme paints the shared semantic colors`, async ({ page }) => {
      await openDesign(page, "/", theme);
      const colors = await semanticColors(page);
      for (const color of Object.values(colors)) expect(color).toMatch(/^rgba?\(/);
      expect(colors.foreground).not.toBe(colors.background);
      expect(colors.accentInk).not.toBe(colors.accent);
      expect(colors.up).not.toBe(colors.down);
      await expect(page.locator("body")).toHaveCSS("background-color", colors.background);
      await expect(page.locator("body")).toHaveCSS("color", colors.foreground);
    });
  }

  test("switching themes updates semantic paint and restores the previous theme", async ({ page }) => {
    await openDesign(page, "/", "dark");
    const dark = await semanticColors(page);
    // The color mode control lives in the Menu drawer.
    await page.getByRole("button", { name: "Menu", exact: true }).click();
    await page.getByRole("radio", { name: "Light", exact: true }).click();
    await expect(page.locator("html")).toHaveClass(/light/);
    const light = await semanticColors(page);
    expect(light.background).not.toBe(dark.background);
    expect(light.foreground).not.toBe(dark.foreground);
    await expect(page.locator("body")).toHaveCSS("background-color", light.background);
    await expect(page.locator("body")).toHaveCSS("color", light.foreground);
    await expect(page.getByRole("radio", { name: "Light", exact: true })).toHaveCSS("background-color", light.accent);
    await expect(page.getByRole("radio", { name: "Light", exact: true })).toHaveCSS("color", light.accentInk);
    await page.getByRole("radio", { name: "Dark", exact: true }).click();
    await expect(page.locator("html")).toHaveClass(/dark/);
    expect(await semanticColors(page)).toEqual(dark);
    await expect(page.locator("body")).toHaveCSS("background-color", dark.background);
    await expect(page.locator("body")).toHaveCSS("color", dark.foreground);
  });

  test("header is sticky glass without a decorative gradient rule", async ({
    page,
  }) => {
    await openDesign(page, "/");
    const header = page.locator("header");
    await expect(header).toHaveCSS("position", "sticky");
    await expect(header).toHaveCSS("top", "0px");
    await expect(header).toHaveCSS("z-index", "80");
    const line = await header.evaluate((el) => {
      const after = getComputedStyle(el, "::after");
      return {
        height: after.height,
        position: after.position,
        image: after.backgroundImage,
      };
    });
    expect(line.position).toBe("static");
    expect(line.image).toBe("none");
  });

  test("header actions retain usable rounded hit targets", async ({ page }) => {
    await openDesign(page, "/");
    const header = page.locator("header");
    for (const control of [
      header.getByTestId("wallet-button"),
      header.getByRole("button", { name: "Cart" }),
      header.getByRole("button", { name: "Menu" }),
    ]) {
      const box = await control.boundingBox();
      expect(box?.height).toBeGreaterThanOrEqual(36);
      expect(
        Number.parseFloat(
          await control.evaluate((el) => getComputedStyle(el).borderRadius),
        ),
      ).toBeGreaterThanOrEqual(12);
    }
  });

  test("collection market is bounded above the static glyph field", async ({ page }) => {
    await openDesign(page, "/");
    const market = page.getByTestId("home-market");
    await expect(market.getByRole("heading", { name: "Top 10 collections", level: 2 })).toBeVisible();
    expect(await market.evaluate(el => el.scrollWidth - el.clientWidth)).toBeLessThanOrEqual(1);
    await expect(page.getByTestId("ambient-canvas")).toHaveAttribute("data-motion", "static");
    await expect(page.getByTestId("ambient-canvas")).toHaveAttribute("data-glyphs", /^[1-9]\d*$/);
  });

  test("PRO tag keeps the Signal accent rail across desk states", async ({ page }) => {
    await openDesign(page, "/");
    const colors = await semanticColors(page);
    const pro = page.locator("header").getByTestId("pro-tag");
    await expect(pro).toHaveCSS("font-size", "10px");
    await expect(pro).toHaveCSS("min-height", "20px");
    await expect(pro).toHaveCSS("border-radius", "5px");
    await expect(pro).toHaveAttribute("data-tone", "accent");
    await expect(pro).toHaveCSS("color", colors.foreground);
    expect(await pro.evaluate(el => getComputedStyle(el, "::before").backgroundColor)).toBe(colors.accent);
    const before = colors.accent;
    await page.getByTestId("brand-orbs").evaluate(el => el.setAttribute("data-desk", "cardano"));
    expect((await semanticColors(page)).accent).toBe(before);
    await expect(pro).toHaveCSS("color", colors.foreground);
    expect(await pro.evaluate(el => getComputedStyle(el, "::before").backgroundColor)).toBe(before);
  });

  test("footer retains brand identity and canonical market and personal routes", async ({ page }) => {
    await openDesign(page, "/");
    const colors = await semanticColors(page);
    const footer = page.getByRole("contentinfo");
    await expect(footer.getByRole("link", { name: "Aggro PRO home" })).toHaveAttribute("href", "/");
    const nav = footer.getByRole("navigation", { name: "Footer" });
    await expect(nav.getByRole("link")).toHaveCount(5);
    for (const [label, href] of [["Market", "/"], ["Collections", "/collections"], ["Protocol", "/protocol"], ["Favorites", "/favorites"], ["Fee benefits", "/discounts"]]) {
      await expect(nav.getByRole("link", { name: label, exact: true })).toHaveAttribute("href", href);
    }
    await expect(footer.getByTestId("pro-tag")).toHaveCSS("color", colors.foreground);
  });

  test("keyboard focus uses a 2px accent ring", async ({ page }) => {
    await openDesign(page, "/");
    const colors = await semanticColors(page);
    const market = page.locator("header").getByRole("link", { name: "Market" });
    await market.focus();
    await expect(market).toHaveCSS("outline-width", "2px");
    await expect(market).toHaveCSS("outline-style", "solid");
    await expect(market).toHaveCSS("outline-color", colors.accent);
    await expect(market).toHaveCSS("outline-offset", "3px");
  });

  test("inline chain controls retain readable labels and full touch targets", async ({ page }) => {
    await openDesign(page, "/");
    await waitForHomeDesks(page);
    const chip = page.getByTestId("home-market").getByTestId("home-chain-filter-cardano");
    await expect(chip).toBeVisible();
    await expect(chip).toHaveCSS("text-transform", "none");
    await expect(chip).toHaveCSS("border-radius", "12px");
    const box = (await chip.boundingBox())!;
    expect(box.width).toBeGreaterThanOrEqual(44);
    expect(box.height).toBeGreaterThanOrEqual(44);
  });
});

for (const theme of ["light", "dark"] as const) {
  test(`${theme} leaderboard titles use readable foreground text`, async ({
    page,
  }) => {
    await openDesign(page, "/collections", theme);
    const colors = await semanticColors(page);
    const label = page.getByTestId("top-collections-list").getByTestId("collection-row-title").first();
    await expect(label).toHaveCSS(
      "color",
      colors.foreground,
    );
  });
}
