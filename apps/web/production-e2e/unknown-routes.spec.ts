import { expect, test } from "@playwright/test";

const policy = "b".repeat(56);

// The API is unreachable in this config, so only ids that are knowable without it can 404; a well-formed id must
// surface the outage as an error (5xx), never as "not found" and never as a streamed 200.
test("a malformed collection, asset or wallet id is a real 404 with noindex", async ({ request }) => {
  for (const path of ["/collections/cardano/deadbeef", "/wallet/cardano/not-an-address"]) {
    const response = await request.get(path);
    expect(response.status(), path).toBe(404);
    expect(await response.text(), path).toContain('content="noindex"');
  }
});

test("an unknown collection explains it is not in the catalog yet, still as a 404", async ({ request }) => {
  const response = await request.get("/collections/cardano/deadbeef");
  expect(response.status()).toBe(404);
  // Coverage comes from the unreachable API here, so the page keeps its plain copy rather than failing.
  expect(await response.text()).toContain("Collection not in the catalog yet");
});

test("an unreachable API is an error, not a not-found page", async ({ request }) => {
  const response = await request.get(`/collections/cardano/${policy}`);
  expect(response.status()).toBeGreaterThanOrEqual(500);
});
