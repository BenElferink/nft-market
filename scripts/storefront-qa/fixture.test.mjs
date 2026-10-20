import test from "node:test";
import assert from "node:assert/strict";
import http from "node:http";
import { createQAAPI, QA_HASH } from "./fixture.mjs";
test("QA fixture never forwards chain writes and explicitly simulates status/retry", async () => {
  const forwarded = [];
  const upstream = http.createServer((req, res) => {
    forwarded.push(req.url);
    res.setHeader("content-type", "application/json");
    res.end(JSON.stringify({ tradingAvailable: false, release: null }));
  });
  await new Promise((resolve) => upstream.listen(0, "127.0.0.1", resolve));
  const api = await createQAAPI({
    port: 0,
    sourceURL: `http://127.0.0.1:${upstream.address().port}`,
  });
  const url = `http://127.0.0.1:${api.address().port}`;
  const post = (path, body = {}) =>
    fetch(url + path, {
      method: "POST",
      headers: { "content-type": "application/json" },
      body: JSON.stringify(body),
    });
  try {
    assert.equal((await post("/transactions/validate")).status, 503);
    assert.equal((await post("/registry/submit")).status, 503);
    assert.equal((await post("/chain/submit")).status, 503);
    assert.equal((await post("/collections/unsafe-write")).status, 503);
    assert.equal(forwarded.length, 0);
    assert.equal(
      (await (await fetch(url + "/config")).json()).tradingAvailable,
      false,
    );
    assert.deepEqual(forwarded, ["/config"]);
    await post("/__qa/scenario", { outcome: "pending" });
    assert.equal(
      (await (await post("/__qa/submit", { action: "buy" })).json()).status,
      "pending",
    );
    assert.equal(
      (await (await fetch(url + `/chain/transactions/${QA_HASH}`)).json())
        .confirmed,
      false,
    );
    assert.equal(
      (await (await post(`/chain/transactions/${QA_HASH}/recovery`)).json())
        .expiredUnspent,
      false,
    );
    assert.equal(
      (await (await post("/transactions/submit", { cbor: "00" })).json())
        .txHash,
      QA_HASH,
    );
    assert.deepEqual(
      (await (await fetch(url + "/__qa/events")).json()).map((row) => row.kind),
      ["fake-submit", "fake-retry"],
    );
    assert.deepEqual(forwarded, ["/config"]);
  } finally {
    api.closeAllConnections();
    upstream.closeAllConnections();
    await Promise.all([
      new Promise((resolve) => api.close(resolve)),
      new Promise((resolve) => upstream.close(resolve)),
    ]);
  }
});
test("QA fee tiers and unhealthy/error scenarios use authoritative fixture state", async () => {
  const api = await createQAAPI({ port: 0, sourceURL: "http://127.0.0.1:1" }),
    url = `http://127.0.0.1:${api.address().port}`;
  const post = (path, body = {}) =>
    fetch(url + path, {
      method: "POST",
      headers: { "content-type": "application/json" },
      body: JSON.stringify(body),
    });
  try {
    for (const count of [99, 100, 199, 200, 299, 300]) {
      await post("/__qa/scenario", { count, holder: "eligible" });
      const summary = await (await post("/loyalty/summary", { wallet: { changeAddress: "addr1qa", stakeAddress: "stake1qa" } })).json();
      assert.equal(summary.tier, Math.min(3, Math.floor(count / 100)));
      assert.equal(summary.confirmedCount, count);
      assert.equal(summary.pendingCount, 2);
      assert.equal(
        summary.currentFeeLovelace,
        String((4 - summary.tier) * 1e6),
      );
    }
    await post("/__qa/scenario", { health: "suspended", count: 300 });
    assert.equal(
      (await (await post("/loyalty/summary")).json()).health,
      "suspended",
    );
    await post("/__qa/scenario", { loyaltyError: true });
    assert.equal((await post("/loyalty/summary")).status, 503);
    await post("/__qa/scenario", { quoteError: true });
    assert.equal((await post("/loyalty/quote")).status, 409);
  } finally {
    api.closeAllConnections();
    await new Promise((resolve) => api.close(resolve));
  }
});

test("QA forwarding rejects host overrides and never follows upstream redirects", async () => {
  let trapRequests = 0;
  const forwarded = [];
  const trap = http.createServer((req, res) => {
    trapRequests++;
    res.end("{}");
  });
  await new Promise(resolve => trap.listen(0, "127.0.0.1", resolve));
  const trapURL = `http://127.0.0.1:${trap.address().port}`;
  const upstream = http.createServer((req, res) => {
    forwarded.push(req.url);
    if (req.url === "/redirect") {
      res.writeHead(302, { location: trapURL + "/search" });
      res.end();
    } else {
      res.setHeader("content-type", "application/json");
      res.end("{}");
    }
  });
  await new Promise(resolve => upstream.listen(0, "127.0.0.1", resolve));
  const api = await createQAAPI({ port: 0, sourceURL: `http://127.0.0.1:${upstream.address().port}` });
  const apiURL = `http://127.0.0.1:${api.address().port}`;
  const request = (path, method = "GET") => new Promise((resolve, reject) => {
    const req = http.request(apiURL, { path, method }, res => {
      res.resume();
      res.on("end", () => resolve(res.statusCode));
    });
    req.on("error", reject);
    req.end();
  });
  try {
    for (const path of [trapURL + "/search", `//127.0.0.1:${trap.address().port}/search`, `/\\127.0.0.1:${trap.address().port}/search`])
      assert.equal(await request(path), 400);
    assert.equal(await request(trapURL + "/assets/batch", "POST"), 400);
    assert.equal(await request("/redirect"), 400);
    assert.equal(await request("/config"), 200);
    assert.deepEqual(forwarded, ["/redirect", "/config"]);
    assert.equal(trapRequests, 0);
  } finally {
    for (const server of [api, upstream, trap]) server.closeAllConnections();
    await Promise.all([api, upstream, trap].map(server => new Promise(resolve => server.close(resolve))));
  }
});


test("QA activity pages preserve cursor shape for empty and outage scenarios", async () => {
  const upstream = http.createServer((_req, res) => {
    res.setHeader("content-type", "application/json");
    res.end(JSON.stringify({ items: [{ id: "history-event" }], nextCursor: "next-page" }));
  });
  await new Promise(resolve => upstream.listen(0, "127.0.0.1", resolve));
  const api = await createQAAPI({ port: 0, sourceURL: `http://127.0.0.1:${upstream.address().port}` });
  const origin = `http://127.0.0.1:${api.address().port}`;
  const scenario = data => fetch(`${origin}/__qa/scenario`, { method: "POST", headers: { "content-type": "application/json" }, body: JSON.stringify({ data }) });
  try {
    assert.deepEqual(await (await fetch(`${origin}/activity/page?limit=36`)).json(), { items: [{ id: "history-event" }], nextCursor: "next-page" });
    await scenario("empty");
    assert.deepEqual(await (await fetch(`${origin}/activity/page?limit=36`)).json(), { items: [], nextCursor: null });
    await scenario("error");
    assert.equal((await fetch(`${origin}/activity/page?limit=36`)).status, 503);
  } finally {
    for (const server of [api, upstream]) server.closeAllConnections();
    await Promise.all([api, upstream].map(server => new Promise(resolve => server.close(resolve))));
  }
});
