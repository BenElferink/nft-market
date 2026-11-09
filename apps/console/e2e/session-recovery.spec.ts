import { expect, test } from "@playwright/test";

test("pending session and source reads recover from a session outage through keyboard retry", async ({
  page,
}) => {
  await page.setViewportSize({ width: 320, height: 900 });
  let releaseSession!: () => void;
  let releaseSources!: () => void;
  const sessionReady = new Promise<void>((resolve) => {
    releaseSession = resolve;
  });
  const sourcesReady = new Promise<void>((resolve) => {
    releaseSources = resolve;
  });
  let sessionReads = 0;
  let sourceReads = 0;
  const errors: string[] = [];
  page.on("pageerror", (error) => errors.push(error.message));

  await page.route("**/api/v1/session", async (route) => {
    if (route.request().method() !== "GET" || ++sessionReads !== 1) {
      await route.continue();
      return;
    }
    await sessionReady;
    await route.fulfill({
      status: 503,
      json: { error: "local-session-outage" },
    });
  });
  await page.route("**/api/v1/runtime", async (route) => {
    sourceReads++;
    await sourcesReady;
    await route.continue();
  });

  try {
    await page.goto("/providers");
    await expect(
      page.getByText("Checking your private session…", { exact: true }),
    ).toBeVisible();
    await expect(page.getByRole("navigation")).toHaveCount(0);
    await expect(page.getByLabel("Owner password")).toHaveCount(0);
    expect(sessionReads).toBe(1);
    expect(sourceReads).toBe(0);

    releaseSession();
    await expect(page.getByRole("alert")).toContainText(
      "The console could not load this source",
    );
    await expect(page.getByRole("navigation")).toHaveCount(0);
    await expect(page.getByLabel("Owner password")).toHaveCount(0);
    const retry = page.getByRole("button", {
      name: "Check connection",
      exact: true,
    });
    await retry.focus();
    await expect(retry).toBeFocused();
    const denied = page.waitForResponse(
      (response) =>
        new URL(response.url()).pathname === "/api/v1/session" &&
        response.request().method() === "GET" &&
        response.status() === 401,
    );
    await page.keyboard.press("Enter");
    await denied;
    await expect(page.getByLabel("Owner password")).toBeVisible();
    await expect(retry).toHaveCount(0);
    expect(sourceReads).toBe(0);

    await page
      .getByLabel("Owner password")
      .fill("console-browser-only-password");
    await page.getByRole("button", { name: "Enter control room" }).click();
    await expect(page.getByRole("button", { name: "Sign out" })).toBeVisible();
    await expect(
      page.getByRole("heading", { name: "Providers", exact: true }),
    ).toBeVisible();
    await expect(
      page.getByText("Loading provider observations…", { exact: true }),
    ).toBeVisible();
    await expect(
      page.getByRole("table", {
        name: "Shared provider admission",
        exact: true,
      }),
    ).toHaveCount(0);
    expect(sourceReads).toBe(1);

    const loaded = page.waitForResponse(
      (response) =>
        new URL(response.url()).pathname === "/api/v1/runtime" &&
        response.status() === 200,
    );
    releaseSources();
    await loaded;
    await expect(
      page.getByText("Loading provider observations…", { exact: true }),
    ).toHaveCount(0);
    await page
      .getByText("Admission counters & recovery details", { exact: true })
      .click();
    await expect(
      page.getByRole("table", {
        name: "Shared provider admission",
        exact: true,
      }),
    ).toContainText("ogmios");
    await expect(page.getByRole("alert")).toHaveCount(0);
    expect(new URL(page.url()).pathname).toBe("/providers");
    expect(
      await page.evaluate(
        () => document.documentElement.scrollWidth <= innerWidth + 1,
      ),
    ).toBe(true);

    await page.getByRole("button", { name: "Sign out" }).click();
    await expect(page.getByLabel("Owner password")).toBeVisible();
    await expect(
      page.getByRole("table", {
        name: "Shared provider admission",
        exact: true,
      }),
    ).toHaveCount(0);
    expect(
      await page.evaluate(() => ({
        local: localStorage.length,
        session: sessionStorage.length,
      })),
    ).toEqual({ local: 0, session: 0 });
    expect(errors).toEqual([]);
  } finally {
    releaseSession();
    releaseSources();
    await page.unrouteAll({ behavior: "wait" });
  }
});
