import { expect, test } from "@playwright/test";

test("retired Redemptions route returns 404 and is absent from public navigation", async ({ request }) => {
  const retired = await request.get("/market/activity-redemption");
  expect(retired.status()).toBe(404);
  expect(await retired.text()).not.toContain("Redeem existing activity for its owners");

  const home = await request.get("/");
  expect(home.status()).toBe(200);
  expect(await home.text()).not.toContain('href="/market/activity-redemption"');
});
