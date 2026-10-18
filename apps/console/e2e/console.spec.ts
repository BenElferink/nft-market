import { expect, test } from "@playwright/test";
import path from "node:path";
const reviewDirectory = process.env.CONSOLE_REVIEW_ARTIFACT_DIR;

async function signIn(page: import("@playwright/test").Page) {
  await page.getByLabel("Owner password").fill("console-browser-only-password");
  await page.getByRole("button", { name: "Enter control room" }).click();
  await expect(page.getByRole("button", { name: "Sign out" })).toBeVisible();
}
for (const width of [320, 768, 1440]) {
  test(`six screens render without page overflow at ${width}px`, async ({
    page,
  }) => {
    await page.setViewportSize({ width, height: 1000 });
    await page.goto("/overview");
    await signIn(page);
    for (const [route, title] of [
      ["overview", "System overview"],
      ["infrastructure", "Infrastructure"],
      ["indexers", "Indexer observatory"],
      ["database", "Database & storage"],
      ["failures", "Failures & evidence"],
      ["sources", "Sources & coverage"],
    ]) {
      await page
        .getByRole("navigation", { name: "Console sections" })
        .getByRole("link", {
          name:
            route === "overview"
              ? "Overview"
              : route === "indexers"
                ? "Indexers"
                : route === "database"
                  ? "Database"
                  : route === "failures"
                    ? "Failures"
                    : route === "sources"
                      ? "Sources"
                      : "Infrastructure",
          exact: true,
        })
        .click();
      await expect(
        page.getByRole("heading", { name: title, exact: true }),
      ).toBeVisible();
      await expect(page.getByRole("searchbox")).toBeVisible();
      await expect
        .poll(() =>
          page.evaluate(
            () => document.documentElement.scrollWidth <= window.innerWidth,
          ),
        )
        .toBe(true);
      await expect(page.getByText("Loading source evidence…")).toHaveCount(0);
      if (reviewDirectory && width === 1440 && route === "overview") {
        await expect(page.getByText(/Accessible sample table/)).toBeVisible();
        await page.screenshot({
          path: path.join(reviewDirectory, "aggro-control-room-desktop.png"),
          fullPage: true,
        });
      }
      if (reviewDirectory && width === 320 && route === "sources") {
        await page.goto(
          "/sources?detail=workloads&entity=cardano%2FDeployment%2Fchain-indexer",
        );
        await expect(
          page.getByRole("heading", { name: "Workloads / evidence" }),
        ).toBeVisible();
        await expect(
          page.getByRole("heading", {
            name: "History coverage / retained samples",
          }),
        ).toBeVisible();
        await expect(page.getByText("Loading selected evidence…")).toHaveCount(
          0,
        );
        await page.evaluate(() => window.scrollTo(0, 0));
        await page.screenshot({
          path: path.join(reviewDirectory, "aggro-control-room-mobile.png"),
          fullPage: true,
        });
      }
    }
  });
}
test("deep links survive refresh, keyboard navigation, and back/forward", async ({
  page,
}) => {
  await page.goto(
    "/infrastructure?q=chain&detail=workloads&entity=chain-indexer",
  );
  await signIn(page);
  await expect(page.getByRole("searchbox")).toHaveValue("chain");
  await expect(
    page.getByRole("complementary", { name: "Selected resource details" }),
  ).toBeVisible();
  await page.reload();
  await expect(page.getByRole("searchbox")).toHaveValue("chain");
  await expect(
    page.getByRole("heading", { name: "Workloads / evidence" }),
  ).toBeFocused();
  await page.keyboard.press("Escape");
  await expect(
    page.getByRole("complementary", { name: "Selected resource details" }),
  ).toHaveCount(0);
  await page.goBack();
  await expect(
    page.getByRole("complementary", { name: "Selected resource details" }),
  ).toBeVisible();
  await page.goForward();
  await expect(
    page.getByRole("complementary", { name: "Selected resource details" }),
  ).toHaveCount(0);
  await page
    .getByRole("navigation")
    .getByRole("link", { name: "Indexers", exact: true })
    .focus();
  await page.keyboard.press("Enter");
  await expect(
    page.getByRole("heading", { name: "Indexer observatory" }),
  ).toBeVisible();
});
test("revoked sessions remove private evidence and retain the requested route", async ({
  page,
}) => {
  await page.goto("/sources");
  await signIn(page);
  await expect(
    page.getByRole("heading", { name: "Sources & coverage" }),
  ).toBeVisible();
  await page.request.post("/__test/expire");
  await page.reload();
  await expect(page.getByLabel("Owner password")).toBeVisible();
  await expect(page.getByRole("navigation")).toHaveCount(0);
  expect(new URL(page.url()).pathname).toBe("/sources");
  await signIn(page);
  await expect(
    page.getByRole("heading", { name: "Sources & coverage" }),
  ).toBeVisible();
  expect(
    await page.evaluate(() => ({
      local: localStorage.length,
      session: sessionStorage.length,
    })),
  ).toEqual({ local: 0, session: 0 });
  await page.getByRole("button", { name: "Sign out" }).click();
  await expect(page.getByLabel("Owner password")).toBeVisible();
});
test("chart has an accessible evidence table and gaps do not become zero", async ({
  page,
}) => {
  await page.goto("/overview");
  await signIn(page);
  await page.getByText(/Accessible sample table/).click();
  await expect(
    page.getByRole("region", { name: /history samples table/ }),
  ).toBeVisible();
  await expect(
    page.getByText("Gaps & counter resets remain visible"),
  ).toBeVisible();
});
