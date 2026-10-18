import { test, expect, type Page } from "@playwright/test";
import { mkdir, readFile } from "node:fs/promises";
import { resolve } from "node:path";
import { prepareDesign } from "./design-lock";

const evidence = process.env.QA_EVIDENCE_DIR ?? "test-results/market-glass";
async function fits(page: Page) {
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1 && document.body.scrollWidth <= innerWidth + 1)).toBe(true);
}
async function screenshot(page: Page, name: string) {
  await mkdir(evidence, { recursive: true });
  await page.screenshot({ path: `${evidence}/${name}.png`, fullPage: true, animations: "disabled" });
}
async function contrast(page: Page, full = false) {
  // Installed test-only axe source; no CDN/script download or production dependency.
  const source = await readFile(process.env.QA_AXE_SOURCE ?? resolve("node_modules/.pnpm/axe-core@4.14.0/node_modules/axe-core/axe.min.js"), "utf8");
  await page.evaluate(source => {
    const script = document.createElement("script");
    script.nonce = document.querySelector<HTMLScriptElement>("script[nonce]")?.nonce ?? "";
    script.textContent = source;
    document.head.append(script);
  }, source);
  const result = await page.evaluate(async full => {
    const axe = (window as unknown as { axe: { run: (context: unknown, options: unknown) => Promise<{ violations: unknown[]; incomplete: unknown[] }> } }).axe;
    return axe.run({ exclude: [["nextjs-portal"], ["[data-next-badge-root]"]] }, full
      ? { runOnly: { type: "tag", values: ["wcag2a", "wcag2aa", "wcag21a", "wcag21aa"] } }
      : { runOnly: { type: "rule", values: ["color-contrast"] } });
  }, full);
  await test.info().attach("contrast-review", { body: JSON.stringify(result, null, 2), contentType: "application/json" });
  expect(result.violations, "Accessibility violations require review; incomplete image-background checks remain manual").toEqual([]);
}
const frostedSurfaces = [
  "trading-status", "home-market-hero", "home-top-sales",
  "home-collections", "live-listings", "recent-sales",
] as const;
for (const width of [1210, 320, 390, 1440]) for (const theme of ["light", "dark"] as const) {
  test(`six frosted surfaces: ${width}x866 ${theme} retains readable foregrounds and native targets`, async ({ page, browserName }) => {
    const errors: string[] = [];
    const consoleErrors: { text: string; url: string }[] = [];
    page.on("pageerror", error => errors.push(error.message));
    page.on("console", message => {
      if (message.type() === "error") consoleErrors.push({ text: message.text(), url: message.location().url });
    });
    await prepareDesign(page, theme);
    await page.route("**/*", async route => {
      const url = new URL(route.request().url());
      const local = ["127.0.0.1", "localhost"].includes(url.hostname);
      if (local && /^\/_vercel\/(insights|speed-insights)\/script\.js$/.test(url.pathname))
        return route.fulfill({ status: 200, contentType: "application/javascript", body: "/* Deployed Vercel telemetry is unavailable in isolated loopback QA. */" });
      if (local && browserName === "webkit" && route.request().resourceType() === "document") {
        // WebKit upgrades HTTP loopback under this directive. Preserve every
        // other CSP directive/nonce; Chromium uses the unmodified response.
        const response = await route.fetch();
        const headers = response.headers();
        if (headers["content-security-policy"])
          headers["content-security-policy"] = headers["content-security-policy"].replace(/upgrade-insecure-requests;?/g, "");
        return route.fulfill({ response, headers });
      }
      return local || ["data:", "blob:"].includes(url.protocol) ? route.fallback() : route.abort();
    });
    await page.setViewportSize({ width, height: 866 });
    await page.goto("/", { waitUntil: "domcontentloaded" });
    await page.locator("header[data-ready=true]").waitFor();
    await page.evaluate(() => document.fonts.ready);
    // Exercise the actual production TradingStatus/Provider, with the local
    // public API fixture reporting unavailable trading.
    await expect(page.getByTestId("trading-status")).toContainText("trading is unavailable", { ignoreCase: true });
    await expect(page.getByTestId("live-listings")).toHaveAttribute("aria-busy", "false");
    await expect(page.getByTestId("recent-sales")).toHaveAttribute("aria-busy", "false");
    await expect(page.getByTestId("home-market")).toHaveCSS("background-color", "rgba(0, 0, 0, 0)");
    await expect(page.getByTestId("market-intro")).toHaveCSS("background-color", "rgba(0, 0, 0, 0)");

    async function paint(id: typeof frostedSurfaces[number]) {
      return page.getByTestId(id).evaluate(element => {
        const style = getComputedStyle(element);
        const canvas = document.createElement("canvas");
        canvas.width = canvas.height = 1;
        const context = canvas.getContext("2d")!;
        context.fillStyle = style.backgroundColor;
        context.fillRect(0, 0, 1, 1);
        const alpha = context.getImageData(0, 0, 1, 1).data[3] / 255;
        const text = element.querySelector("h1,h2,dt,p") ?? element;
        const textStyle = getComputedStyle(text);
        context.clearRect(0, 0, 1, 1);
        context.fillStyle = textStyle.color;
        context.fillRect(0, 0, 1, 1);
        return {
          color: style.backgroundColor,
          alpha,
          blur: style.backdropFilter || style.getPropertyValue("-webkit-backdrop-filter"),
          opacity: style.opacity,
          textOpacity: textStyle.opacity,
          textColor: textStyle.color,
          textAlpha: context.getImageData(0, 0, 1, 1).data[3] / 255,
        };
      });
    }
    const surfaces = [];
    for (const id of frostedSurfaces) {
      const surface = page.getByTestId(id);
      await expect(surface).toHaveClass(/market-glass/);
      const style = await paint(id);
      expect(style.alpha).toBeGreaterThan(0);
      expect(style.alpha).toBeLessThan(1);
      expect(style.blur).toMatch(/blur\([\d.]+px\)/);
      expect(Number(style.blur.match(/blur\(([\d.]+)px\)/)![1])).toBeGreaterThan(0);
      expect(style.opacity).toBe("1");
      expect(style.textOpacity).toBe("1");
      expect(style.textAlpha).toBe(1);
      surfaces.push({ id, ...style });
    }
    const hero = page.getByTestId("home-market-hero");
    for (const id of ["home-top-sales", "home-collections", "live-listings", "recent-sales"])
      await expect(hero.getByTestId(id)).toHaveCount(0);
    for (const control of await hero.getByRole("radio").all()) {
      const box = (await control.boundingBox())!;
      expect(box.height).toBeGreaterThanOrEqual(44);
      expect(box.width).toBeGreaterThanOrEqual(44);
    }
    for (const id of ["live-listings", "recent-sales"] as const) {
      for (const name of [id === "live-listings" ? "Refresh live listings" : "Refresh recent sales", id === "live-listings" ? "Live listings filters" : "Recent sales filters"]) {
        const box = (await page.getByTestId(id).getByRole("button", { name, exact: true }).boundingBox())!;
        expect(box.height).toBeGreaterThanOrEqual(44);
        expect(box.width).toBeGreaterThanOrEqual(44);
      }
    }
    if (width === 1210 && theme === "light") {
      await expect(page.getByTestId("ambient-canvas")).toHaveAttribute("data-motion", "static");
      const trigger = page.getByTestId("live-listings-filters-open");
      await trigger.click();
      const drawer = page.getByTestId("live-listings-filters-drawer");
      await expect(drawer).toBeVisible();
      await drawer.getByTestId("live-listings-venue").click();
      await expect(page.getByRole("option", { name: "Aggro", exact: true })).toBeVisible();
      await page.keyboard.press("Escape");
      await expect(drawer).toBeVisible();
      await page.keyboard.press("Escape");
      await expect(drawer).toHaveCount(0);
      await expect(trigger).toBeFocused();
      const scroller = page.getByTestId("live-listings").getByRole("region", { name: "Live listings results" });
      await scroller.hover();
      await page.mouse.wheel(0, 600);
      await expect.poll(() => scroller.evaluate(element => element.scrollTop)).toBeGreaterThan(0);
      await scroller.evaluate(element => { element.scrollTop = 0; });
      await page.evaluate(() => window.scrollTo(0, 0));
    }
    await fits(page);
    await screenshot(page, `frosted-${width}-${theme}`);
    await page.screenshot({ path: `${evidence}/frosted-${width}-${theme}-first-fold.png`, animations: "disabled" });
    await contrast(page, width === 1210 || width === 320);

    if (width === 1210 || width === 320) {
      // This build retains the real lazy wallet runtime. No extension is
      // installed or enabled, and the fixture keeps trading unavailable.
      const wallet = page.locator("header").getByTestId("wallet-button");
      await wallet.click();
      const connect = page.getByTestId("wallet-modal");
      await expect(connect).toBeVisible();
      await expect(connect.getByRole("heading", { name: "Connect wallet", exact: true })).toBeVisible();
      const actual = await connect.evaluate(node => {
        const style = getComputedStyle(node);
        const canvas = document.createElement("canvas"), context = canvas.getContext("2d")!;
        context.fillStyle = style.backgroundColor;
        context.fillRect(0, 0, 1, 1);
        return { alpha: context.getImageData(0, 0, 1, 1).data[3] / 255,
          blur: style.backdropFilter || style.getPropertyValue("-webkit-backdrop-filter"),
          radius: style.borderRadius, opacity: style.opacity,
          fits: node.scrollWidth <= node.clientWidth + 1 };
      });
      expect(actual.alpha).toBeCloseTo(theme === "light" ? .6 : .5, 2);
      expect(actual.blur).toBe("blur(4px)");
      expect(actual.radius).toBe("0px");
      expect(actual.opacity).toBe("1");
      expect(actual.fits).toBe(true);
      for (const control of await connect.locator("button, a[href]").all()) {
        if (!(await control.isVisible())) continue;
        const box = (await control.boundingBox())!;
        expect(box.height).toBeGreaterThanOrEqual(44);
        await expect(control).toHaveCSS("border-radius", "12px");
      }
      const scrim = page.locator(".drawer-scrim").last();
      await expect(scrim).toHaveCSS("backdrop-filter", "none");
      await fits(page);
      await screenshot(page, `actual-connect-${width}-${theme}`);
      await contrast(page, true);
      await page.keyboard.press("Escape");
      await expect(connect).toBeHidden();
      await expect(wallet).toBeFocused();
      await wallet.hover();
      await wallet.click();
      await expect(connect).toBeVisible();
      await page.keyboard.press("Escape");
    }

    if (width === 1210 && browserName === "chromium") {
      // CDP emulates the native media feature; no synthetic replacement CSS is
      // injected, so the production reduced-transparency fallback is exercised.
      const session = await page.context().newCDPSession(page);
      try {
        await session.send("Emulation.setEmulatedMedia", { features: [
          { name: "prefers-color-scheme", value: theme },
          { name: "prefers-reduced-motion", value: "reduce" },
          { name: "prefers-reduced-transparency", value: "reduce" },
        ] });
        expect(await page.evaluate(() => matchMedia("(prefers-reduced-transparency: reduce)").matches)).toBe(true);
        const fallback = [];
        for (const id of frostedSurfaces) {
          const style = await paint(id);
          expect(style.alpha).toBe(1);
          expect(style.blur).toBe("none");
          expect(style.opacity).toBe("1");
          expect(style.textOpacity).toBe("1");
          expect(style.textAlpha).toBe(1);
          fallback.push({ id, ...style });
        }
        await fits(page);
        await screenshot(page, `frosted-${width}-${theme}-reduced-transparency`);
        await test.info().attach("native-reduced-transparency", { body: JSON.stringify(fallback, null, 2), contentType: "application/json" });
      } finally { await session.detach(); }
    }
    await test.info().attach("six-surface-glass-paint", { body: JSON.stringify({ width, theme, surfaces }, null, 2), contentType: "application/json" });
    await test.info().attach("browser-console-errors", { body: JSON.stringify(consoleErrors, null, 2), contentType: "application/json" });
    const unexpectedConsoleErrors = consoleErrors.filter(message => {
      try {
        const url = new URL(message.url);
        return ["127.0.0.1", "localhost"].includes(url.hostname) || !message.text.includes("net::ERR_FAILED");
      } catch { return true; }
    });
    expect(unexpectedConsoleErrors, "Only explicitly blocked external requests may produce console errors").toEqual([]);
    expect(errors).toEqual([]);
  });
}
