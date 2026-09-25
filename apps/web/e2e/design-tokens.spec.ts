import { test, expect } from "@playwright/test";
import {
  DARK,
  LIGHT,
  cssVar,
  openDesign,
} from "./design-lock";

test.describe("painted tokens", () => {
  test("dark theme matches the locked palette", async ({ page }) => {
    await openDesign(page, "/", "dark");
    expect(await cssVar(page, "--background")).toBe("#07060b");
    expect(await cssVar(page, "--foreground")).toBe("#f5f2ff");
    expect(await cssVar(page, "--muted")).toBe("#a8a2bd");
    expect(await cssVar(page, "--accent")).toBe("#a78bff");
    expect(await cssVar(page, "--accent-ink")).toBe("#1a1038");
    expect(await cssVar(page, "--cardano")).toBe("#7aa3ff");
    expect(await cssVar(page, "--bitcoin")).toBe("#f5b44a");
    expect(await cssVar(page, "--dogecoin")).toBe("#e6d4a8");
    expect(await cssVar(page, "--up")).toBe("#34d399");
    expect(await cssVar(page, "--down")).toBe("#f0a8c0");
    expect(await cssVar(page, "--danger")).toBe("#fb7185");
    await expect(page.locator("body")).toHaveCSS("background-color", DARK.background);
    await expect(page.locator("body")).toHaveCSS("color", DARK.foreground);
  });

  test("light theme matches the locked palette", async ({ page }) => {
    await openDesign(page, "/", "light");
    expect(await cssVar(page, "--background")).toBe("#f3f1f7");
    expect(await cssVar(page, "--foreground")).toBe("#161221");
    expect(await cssVar(page, "--accent")).toBe("#6d4aff");
    expect(await cssVar(page, "--cardano")).toBe("#3d6cf0");
    expect(await cssVar(page, "--bitcoin")).toBe("#c47a0e");
    expect(await cssVar(page, "--dogecoin")).toBe("#9a7d45");
    expect(await cssVar(page, "--up")).toBe("#0f9f6e");
    expect(await cssVar(page, "--down")).toBe("#c45d82");
    await expect(page.locator("body")).toHaveCSS("background-color", LIGHT.background);
    await expect(page.locator("body")).toHaveCSS("color", LIGHT.foreground);
  });

  test("header is sticky glass with a four-stop brand rule", async ({ page }) => {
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
    expect(line.position).toBe("absolute");
    expect(line.height).toBe("1px");
    expect(line.image).toContain("linear-gradient");
  });

  test("primary and ghost buttons keep pill chrome", async ({ page }) => {
    await openDesign(page, "/");
    const primary = page.locator(".btn-primary").first();
    await expect(primary).toHaveCSS("border-radius", "999px");
    await expect(primary).toHaveCSS("background-color", DARK.accent);
    await expect(primary).toHaveCSS("color", DARK.accentInk);
    const ghost = page.locator(".btn-ghost").first();
    await expect(ghost).toHaveCSS("border-radius", "999px");
  });

  test("PRO tag and feed headline use the brand gradient", async ({ page }) => {
    await openDesign(page, "/");
    const pro = page.getByTestId("pro-tag");
    await expect(pro).toHaveCSS("font-size", "10px");
    await expect(pro).toHaveAttribute("data-tone", "accent");
    await expect(pro).toHaveCSS("color", DARK.accent);
    const proBg = await pro.evaluate((el) => getComputedStyle(el).backgroundColor);
    expect(proBg).not.toBe("rgba(0, 0, 0, 0)");
    expect(proBg).not.toBe("transparent");
    const headline = page.locator(".headline-feed");
    const paint = await headline.evaluate((el) => {
      const styles = getComputedStyle(el);
      return {
        color: styles.color,
        clip: styles.webkitBackgroundClip || styles.backgroundClip,
        image: styles.backgroundImage,
      };
    });
    expect(paint.clip).toMatch(/text/);
    expect(paint.image).toContain("linear-gradient");
    expect(paint.color === "rgba(0, 0, 0, 0)" || paint.color === "transparent").toBe(true);
  });

  test("Buy • Sell • Offer keep semantic colors in the hero and footer", async ({ page }) => {
    await openDesign(page, "/");
    const heroBuy = page.locator("main").getByText("Buy", { exact: true }).first();
    const heroSell = page.locator("main").getByText("Sell", { exact: true }).first();
    const heroOffer = page.locator("main").getByText("Offer", { exact: true }).first();
    await expect(heroBuy).toHaveCSS("color", DARK.up);
    await expect(heroSell).toHaveCSS("color", DARK.down);
    await expect(heroOffer).toHaveCSS("color", DARK.accent);
    await expect(page.getByTestId("footer-pro")).toHaveCSS("color", DARK.accent);
  });

  test("keyboard focus uses a 2px accent ring", async ({ page }) => {
    await openDesign(page, "/");
    const market = page.locator("header").getByRole("link", { name: "Market" });
    await market.focus();
    await expect(market).toHaveCSS("outline-width", "2px");
    await expect(market).toHaveCSS("outline-style", "solid");
    await expect(market).toHaveCSS("outline-color", DARK.accent);
    await expect(market).toHaveCSS("outline-offset", "3px");
  });

  test("chips are 11px uppercase pills", async ({ page }) => {
    await openDesign(page, "/");
    const live = page.locator(".chip").filter({ hasText: "Live" }).first();
    await expect(live).toHaveCSS("font-size", "11px");
    await expect(live).toHaveCSS("text-transform", "uppercase");
    await expect(live).toHaveCSS("border-radius", "999px");
  });
});
