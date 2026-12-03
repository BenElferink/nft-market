import { expect, test } from "@playwright/test";

test("production CSP permits hydration/theme/navigation and rejects untrusted scripts", async ({ page, request }, info) => {
  await page.addInitScript(() => {
    const violations: string[] = [];
    Object.assign(window, { cspViolations: violations });
    document.addEventListener("securitypolicyviolation", event => violations.push(event.effectiveDirective));
  });
  await page.setExtraHTTPHeaders({ "x-nonce": "attacker-choice", "content-security-policy": "script-src *" });
  const response = await page.goto("/", { waitUntil: "domcontentloaded" });
  const csp = response!.headers()["content-security-policy"];
  expect(csp).toContain("'strict-dynamic'");
  expect(csp).not.toContain("attacker-choice");
  expect(csp).not.toContain("'unsafe-eval'");
  expect(csp).not.toMatch(/script-src[^;]*unsafe-inline/);
  const nonce = /'nonce-([^']+)'/.exec(csp)![1];
  // With the API down, server reads retry quietly (#373) before the shell renders.
  await expect(page.locator("header")).toHaveAttribute("data-ready", "true", { timeout: 20_000 });
  expect(await page.locator("script:not([src])").evaluateAll(scripts => scripts.filter(script => script.textContent?.length).every(script => (script as HTMLScriptElement).nonce.length > 0))).toBe(true);
  expect(await page.evaluate(() => (window as unknown as { cspViolations: string[] }).cspViolations)).toEqual([]);
  for (const width of [320, 768, 1440]) {
    await page.setViewportSize({ width, height: 900 });
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth + 1)).toBe(true);
    if (width !== 768) await page.screenshot({ path: info.outputPath(`production-${width}.png`) });
  }
  // The color mode control lives in the Menu drawer.
  await page.getByRole("button", { name: "Menu", exact: true }).click();
  await page.locator('[data-theme-option="dark"]').click();
  await expect(page.locator("html")).toHaveClass(/dark/);
  await page.keyboard.press("Escape");
  await page.reload({ waitUntil: "domcontentloaded" });
  await expect(page.locator("html")).toHaveClass(/dark/);
  await page.getByRole("link", { name: "Collections", exact: true }).first().click();
  await expect(page).toHaveURL(/\/collections$/);
  expect(await page.evaluate(() => (window as unknown as { cspViolations: string[] }).cspViolations)).toEqual([]);
  // Rewrite only this test document to model parser-inserted, nonce-less HTML.
  // DevTools-evaluated JavaScript is privileged and is not that attack surface.
  await page.route(url => url.pathname === "/", async route => {
    if (route.request().resourceType() !== "document") return route.continue();
    const original = await route.fetch();
    const html = await original.text();
    await route.fulfill({ response: original, body: html.replace("<head>", "<head><script>window.untrustedScriptRan = true</script>") });
  });
  await page.goto("/", { waitUntil: "domcontentloaded" });
  expect(await page.evaluate(() => Boolean((window as unknown as { untrustedScriptRan?: boolean }).untrustedScriptRan))).toBe(false);
  await expect.poll(() => page.evaluate(() => (window as unknown as { cspViolations: string[] }).cspViolations)).toContain("script-src-elem");
  await page.unrouteAll({ behavior: "wait" });
  const fresh = await request.get("/");
  expect(fresh.headers()["content-security-policy"]).not.toContain(`'nonce-${nonce}'`);
});

test("production disables the arbitrary remote image optimizer", async ({ request }) => {
  const response = await request.get("/_next/image?url=https%3A%2F%2Fexample.invalid%2Fimage.png&w=384&q=75");
  expect(response.status()).toBe(404);
  // Since #303 the index always lists the static page and only adds ranges when the API has them.
  const index = await request.get("/sitemap.xml");
  expect(index.status()).toBe(200);
  expect(await index.text()).toContain("/sitemap-page.xml?static=1");
  const staticPage = await request.get("/sitemap-page.xml?static=1");
  expect(staticPage.status()).toBe(200);
  expect(await staticPage.text()).toContain("https://aggro.pro/collections");
});
