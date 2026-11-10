import { expect, test } from "@playwright/test";
import path from "node:path";

test("unified branded workspace, progressive detail and both themes across breakpoints", async ({
  page,
}) => {
  const errors: string[] = [];
  const requests: string[] = [];
  page.on("pageerror", (error) => errors.push(error.message));
  page.on("request", (request) => requests.push(request.url()));
  expect((await page.request.post("/__test/reset-login-budget")).status()).toBe(
    204,
  );
  expect(
    (await page.request.post("/__test/tip-state?state=current")).status(),
  ).toBe(204);
  expect(
    (await page.request.post("/__test/recovery-state?state=observed")).status(),
  ).toBe(204);
  await page.setViewportSize({ width: 1440, height: 1000 });
  await page.goto("/indexers");
  await page.getByLabel("Owner password").fill("console-browser-only-password");
  await page.getByRole("button", { name: "Enter control room" }).click();
  await expect(
    page.getByRole("heading", { name: "Pipeline", exact: true }),
  ).toBeVisible();
  await expect(
    page.getByRole("heading", { name: "Providers", exact: true }),
  ).toHaveCount(1);
  await expect(
    page.getByRole("article", { name: "Ogmios admission" }),
  ).toContainText("Fenced");
  await expect(
    page.getByRole("button", { name: "Explore pipeline" }),
  ).toHaveAttribute("aria-expanded", "false");
  expect(
    requests.filter((url) =>
      /\/api\/v1\/(database|failures|pipeline\/node|pipeline\/children)/.test(
        url,
      ),
    ),
  ).toHaveLength(0);
  await page.evaluate(() => document.fonts.ready);
  expect(await page.evaluate(() => document.fonts.check("16px Geist"))).toBe(
    true,
  );
  expect(
    await page.evaluate(() =>
      getComputedStyle(document.documentElement)
        .getPropertyValue("--accent")
        .trim(),
    ),
  ).toBe("#c4a4ff");
  await expect(page.locator(".stage-card").first()).toHaveCSS(
    "background-color",
    "rgb(21, 16, 29)",
  );
  // Headline facts have a single main-view home, with full evidence on demand.
  await expect(
    page.locator(".chain-position").getByText("300", { exact: true }),
  ).toHaveCount(1);
  await expect(
    page.locator(
      ".pipeline-vitals, .room-hero, .diagnostic-launchers, .provider-totals",
    ),
  ).toHaveCount(0);
  await expect(
    page.getByRole("link", { name: "Database", exact: true }),
  ).not.toBeVisible();
  const directory = process.env.CONSOLE_REVIEW_ARTIFACT_DIR;
  if (directory)
    await page.screenshot({
      path: path.join(directory, "console-desktop-dark.png"),
      fullPage: true,
      animations: "disabled",
    });
  const tools = page.locator(".tools-navigation");
  const toolsToggle = tools.locator("summary");
  await toolsToggle.focus();
  await page.keyboard.press("Enter");
  await expect(tools).toHaveAttribute("open", "");
  await expect(tools.getByRole("link", { name: "Database" })).toBeVisible();
  if (directory)
    await page.screenshot({
      path: path.join(directory, "console-tools-dark.png"),
      animations: "disabled",
    });
  await page.keyboard.press("Escape");
  await expect(tools).not.toHaveAttribute("open");
  await expect(toolsToggle).toBeFocused();
  await page.getByRole("button", { name: "Switch to light theme" }).click();
  expect(
    await page.evaluate(() =>
      getComputedStyle(document.documentElement)
        .getPropertyValue("--accent")
        .trim(),
    ),
  ).toBe("#7c3aed");
  if (directory)
    await page.screenshot({
      path: path.join(directory, "console-desktop-light.png"),
      fullPage: true,
      animations: "disabled",
    });
  await expect(page.locator(".stage-card").first()).toHaveCSS(
    "background-color",
    "rgb(240, 235, 245)",
  );
  for (const width of [320, 360, 699, 700, 701, 768, 1099, 1100, 1101, 1440]) {
    await page.setViewportSize({ width, height: 1000 });
    await expect
      .poll(() =>
        page.evaluate(() => document.documentElement.scrollWidth <= innerWidth),
      )
      .toBe(true);
  }
  await page
    .getByRole("button", { name: "Open Catalog projection branch" })
    .click();
  await expect(
    page.getByRole("heading", { name: "Work hierarchy" }),
  ).toBeFocused();
  await expect(
    page.getByRole("button", { name: "Expand Catalog shard 0", exact: true }),
  ).toBeVisible();
  if (directory)
    await page.screenshot({
      path: path.join(directory, "console-explorer-light.png"),
      fullPage: false,
      animations: "disabled",
    });
  const workbench = page.getByRole("dialog", {
    name: "Catalog projection",
    exact: true,
  });
  await expect(workbench.getByRole("complementary")).toHaveCount(0);
  expect(new URL(page.url()).search).toBe("");
  for (const width of [320, 360, 699, 700, 701, 768, 1099, 1100, 1101, 1440]) {
    await page.setViewportSize({ width, height: 1000 });
    await expect
      .poll(() =>
        workbench.evaluate(
          (element) => element.scrollWidth <= element.clientWidth,
        ),
      )
      .toBe(true);
    if (width === 320 && directory)
      await page.screenshot({
        path: path.join(directory, "console-workbench-mobile-light.png"),
        animations: "disabled",
      });
  }
  await page.getByRole("button", { name: "Close pipeline workbench" }).click();
  await page.getByRole("button", { name: "Switch to dark theme" }).click();
  await expect(page.locator(".stage-card").first()).toHaveCSS(
    "background-color",
    "rgb(21, 16, 29)",
  );
  await page.setViewportSize({ width: 320, height: 1000 });
  await page.evaluate(() => scrollTo(0, 0));
  if (directory)
    await page.screenshot({
      path: path.join(directory, "console-mobile-dark.png"),
      fullPage: true,
      animations: "disabled",
    });
  await page.getByText("Tools", { exact: true }).click();
  await page
    .getByRole("navigation", { name: "Console sections" })
    .getByRole("link", { name: "Database", exact: true })
    .click();
  await expect(
    page.getByRole("heading", { name: "Database & storage", exact: true }),
  ).toBeVisible();
  const filter = page.getByRole("searchbox", {
    name: "Filter Database & storage",
  });
  await filter.fill("catalog");
  await expect(filter).toBeFocused();
  expect(new URL(page.url()).search).toBe("");
  expect(new URL(page.url()).hash).toBe("");
  await expect
    .poll(() =>
      page.evaluate(() => document.documentElement.scrollWidth <= innerWidth),
    )
    .toBe(true);
  await page.getByRole("link", { name: "Close diagnostics" }).click();
  await expect(
    page.getByRole("heading", { name: "Database & storage", exact: true }),
  ).toHaveCount(0);
  expect(errors).toEqual([]);
  expect(requests.every((url) => new URL(url).hostname === "127.0.0.1")).toBe(
    true,
  );
  const history = page.locator(".history-disclosure");
  await history.locator("summary").first().click();
  await history.getByLabel("Range").selectOption("24h");
  expect(new URL(page.url()).search).toBe("");
  await page.reload();
  await expect(page.getByRole("dialog")).toHaveCount(0);
  await expect(history).not.toHaveAttribute("open");
  await history.locator("summary").first().click();
  await expect(history.getByLabel("Range")).toHaveValue("1h");
  await page.getByRole("button", { name: "Sign out" }).click();
});
