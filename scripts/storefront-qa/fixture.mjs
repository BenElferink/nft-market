/** Test-only API scenarios. No chain SDK, credentials, upstream writes or funds. */
import http from "node:http";
import { readFile } from "node:fs/promises";
function canonicalArt(value) {
  if (Array.isArray(value)) return value.map(canonicalArt);
  if (value && typeof value === "object")
    return Object.fromEntries(
      Object.entries(value).map(([key, item]) => [key, canonicalArt(item)]),
    );
  if (typeof value === "string" && value.startsWith("/api/art/")) {
    const kind = new URL(value, "http://qa.local").searchParams.get("kind");
    return `/art/${["logo", "banner"].includes(kind) ? kind : "token"}.svg`;
  }
  return value;
}
function longLabels(value) {
  if(Array.isArray(value))return value.map(longLabels);
  if(value&&typeof value==="object")return Object.fromEntries(Object.entries(value).map(([key,item])=>[key,["name","title"].includes(key)&&typeof item==="string"?`${item} ${"A long collectible title ".repeat(12)}`:longLabels(item)]));
  return value;
}
const capture = canonicalArt(
  JSON.parse(
    await readFile(
      new URL(
        "../../apps/web/e2e/fixtures/public-catalog.json",
        import.meta.url,
      ),
      "utf8",
    ),
  ),
);
export const QA_HASH = "7".repeat(64);
export async function createQAAPI({ port, sourceURL }) {
  const source = new URL(sourceURL);
  if (source.hostname !== "127.0.0.1" || source.protocol !== "http:" || source.username || source.password)
    throw Error("QA upstream must be loopback.");
  let scenario = {},
    events = [];
  const send = (res, status, value) => {
    res.writeHead(status, {
      "content-type": "application/json",
      "cache-control": "no-store",
    });
    res.end(JSON.stringify(value));
  };
  const server = http.createServer(async (req, res) => {
    res.setHeader("Access-Control-Allow-Origin", req.headers.origin ?? "*");
    res.setHeader("Access-Control-Allow-Methods", "GET,POST,OPTIONS");
    res.setHeader("Access-Control-Allow-Headers", "Content-Type,Accept");
    if (req.method === "OPTIONS") {
      res.writeHead(204);
      res.end();
      return;
    }
    try {
      // Origin-form only: URL resolution must never replace the fixture origin.
      if (!req.url?.startsWith("/") || req.url.startsWith("//") || req.url.includes("\\"))
        return send(res, 400, { error: "Only origin-form QA paths are allowed." });
      const url = new URL(req.url, source);
      if (url.origin !== source.origin)
        return send(res, 400, { error: "QA requests must stay on the fixture origin." });
      const path = url.pathname;
      let raw = "";
      for await (const chunk of req) {
        raw += chunk;
        if (raw.length > 1000000) throw Error("QA input too large.");
      }
      const input = raw ? JSON.parse(raw) : {};
      if (path === "/__qa/scenario" && req.method === "POST") {
        scenario = input;
        events = [];
        return send(res, 200, { scenario });
      }
      if (path === "/__qa/events") return send(res, 200, events);
      if (path === "/__qa/submit") {
        events.push({ kind: "fake-submit", action: input.action });
        if (scenario.outcome === "error")
          return send(res, 200, {
            status: "error",
            message: "QA wallet rejected the request.",
          });
        return send(
          res,
          200,
          scenario.outcome === "pending"
            ? {
                status: "pending",
                hash: QA_HASH,
                message: `Signed transaction pending (${QA_HASH}). Checking ledger status; do not sign a replacement.`,
              }
            : {
                status: "ok",
                message:
                  "QA transaction confirmed. No blockchain request was sent.",
              },
        );
      }
      if (path === "/__qa/proof") {
        events.push({ kind: "fake-proof" });
        return send(res, 200, { signature: "qa-proof", key: "qa-public-key" });
      }
      // Only these exact transaction paths are simulated. Any other chain/write
      // request fails closed and is recorded for the test's safety assertion.
      if (path === `/chain/transactions/${QA_HASH}`)
        return send(res, 200, {
          txHash: QA_HASH,
          confirmed: scenario.confirmed === true,
        });
      if (path === `/chain/transactions/${QA_HASH}/recovery`)
        return send(res, 200, {
          txHash: QA_HASH,
          expiredUnspent: scenario.expired === true,
        });
      if (path === "/transactions/submit" && req.method === "POST") {
        events.push({ kind: "fake-retry", cbor: input.cbor });
        return send(res, 200, { txHash: QA_HASH, pending: true });
      }
      if (/^\/(chain|registry|transactions)(\/|$)/.test(path)) {
        events.push({ kind: "blocked-network-write", path });
        return send(res, 503, {
          error: "Chain traffic is forbidden in storefront QA.",
        });
      }
      if (path.startsWith("/loyalty/")) {
        if (scenario.delayMs)
          await new Promise((resolve) =>
            setTimeout(resolve, Math.min(5000, scenario.delayMs)),
          );
        if (scenario.loyaltyError)
          return send(res, 503, { error: "QA fee history unavailable." });
        const count = scenario.verified === false ? 0 : scenario.count ?? 99,
          tier = Math.min(3, Math.floor(count / 100)),
          eligible =
            scenario.holder === "eligible" && scenario.verified !== false && scenario.health !== "suspended" && Boolean(input.wallet?.stakeAddress) && !input.wallet?.holderOptOut,
          discount = eligible ? 1 : 0;
        const tiers = [0, 1, 2, 3].map((index) => ({
          tier: index,
          minimumConfirmedCount: index * 100,
          singleLovelace: String((5 - index - discount) * 1e6),
          batchLovelace: String((25 - index * 5 - discount * 5) * 1e6),
        }));
        const policy =
          "8804474d85430846883b804375b26b17c563df2338ea9b46652c3164";
        const category = {
          id: "bad-fox-3d",
          policyId: policy,
          title: "Bad Fox 3D",
          eligibility: eligible
            ? "eligible"
            : scenario.health === "suspended"
              ? "unavailable"
              : scenario.holder === "ineligible"
                ? "ineligible"
                : "unverified",
          listingAvailability: scenario.listingUnavailable
            ? "unavailable"
            : "available",
        };
        if (!scenario.soldOut && !scenario.listingUnavailable)
          category.listing = {
            ...capture.catalog.listings.find((row) => row.venue === "aggro"),
            id: "qa-holder-listing",
            name: "QA holder benefit NFT",
            seller: scenario.selfListing
              ? input.wallet?.changeAddress
              : "addr1qa-seller",
            asset: {
              policyId: policy,
              assetName: "01",
              unit: policy + "01",
              quantity: "1",
            },
            collectionPolicyId: policy,
            priceLovelace: "42000000",
          };
        if (path === "/loyalty/summary")
          return send(res, 200, {
            network: "mainnet",
            programId: "qa-program",
            identityVerified: scenario.verified ?? true,
            confirmedCount: count,
            pendingCount: 2,
            tier,
            currentFeeLovelace: tiers[tier].singleLovelace,
            currentBatchFeeLovelace: tiers[tier].batchLovelace,
            nextTier: tier < 3 ? tier + 1 : null,
            nextFeeLovelace: tiers[Math.min(3, tier + 1)].singleLovelace,
            nextBatchFeeLovelace: tiers[Math.min(3, tier + 1)].batchLovelace,
            remainingToNextTier: tier === 3 ? 0 : 100 - (count % 100),
            health: scenario.health ?? "healthy",
            stableThroughSlot: "1000000",
            stableThroughHash: "a".repeat(64),
            tiers,
            benefitCategories: [category],
            holderEligibility: category.eligibility,
            holderCategories: eligible ? ["bad-fox-3d"] : [],
            holderEvidence: [],
            baseFeeLovelace: "5000000",
            baseBatchFeeLovelace: "25000000",
            holderDiscountLovelace: String(discount * 1e6),
            holderBatchDiscountLovelace: String(discount * 5e6),
          });
        if (path === "/loyalty/quote") {
          if (scenario.quoteError)
            return send(res, 409, {
              error: "QA fee quote expired. Review again.",
            });
          const action =
            input.intent?.build?.action ?? input.operation?.action ?? "buy";
          const assetCount =
            action === "list"
              ? input.intent.build.items.length
              : ["buy", "unlist"].includes(action)
                ? input.intent.build.listings.length
                : 1;
          const holderEvidence = eligible ? [{ categoryId: "bad-fox-3d", policyId: policy, unit: policy + "01", outRef: { txHash: QA_HASH, index: 0 }, holderPaymentKey: "12".repeat(28), holderAddress: input.wallet.changeAddress }] : [];
          return send(res, 200, {
            id: "qa-quote",
            network: "mainnet",
            programId: "qa-program",
            releaseId: "qa-release",
            changeAddress: input.wallet?.changeAddress,
            action,
            assetCount,
            confirmedCount: count,
            tier,
            serviceLovelace:
              assetCount > 1
                ? tiers[tier].batchLovelace
                : tiers[tier].singleLovelace,
            baseServiceLovelace: String((assetCount > 1 ? 25 - tier * 5 : 5 - tier) * 1e6),
            holderDiscountLovelace: String(discount * (assetCount > 1 ? 5 : 1) * 1e6),
            holderCategories: eligible ? ["bad-fox-3d"] : [],
            holderEvidence,
            benefitsConfigVersion: "qa-benefits-v1",
            ...(eligible ? { feeAuthorizationKeyHash: "56".repeat(28) } : {}),
            expiresAt: new Date(
              Date.now() + (scenario.quoteExpired ? -1000 : 300000),
            ).toISOString(),
            expiresAtSlot: "999999999",
            identityVerified: scenario.verified ?? true,
          });
        }
        if (path.endsWith("/challenge"))
          return send(res, 200, {
            challengeId: "qa-challenge",
            address:
              input.address ??
              input.wallet?.stakeAddress ??
              input.wallet?.changeAddress,
            message: "Local QA ownership proof. No blockchain action.",
            expiresAt: new Date(Date.now() + 300000).toISOString(),
          });
        if (path === "/loyalty/verify")
          return send(res, 200, {
            sessionToken: "qa-session",
            expiresAt: new Date(Date.now() + 3600000).toISOString(),
          });
        if (path.endsWith("/verify")) {
          scenario.holder = "eligible";
          return send(res, 200, {
            receiptId: "qa-receipt",
            expiresAt: new Date(Date.now() + 3600000).toISOString(),
          });
        }
        return send(res, 404, { error: "Unknown QA loyalty route." });
      }
      if (
        scenario.data === "error" &&
        /^\/(home|collections|assets|activity|search|wallet)/.test(path)
      )
        return send(res, 503, { error: "QA catalog temporarily unavailable." });
      if (scenario.data === "slow")
        await new Promise((resolve) => setTimeout(resolve, 800));
      if (
        req.method !== "GET" &&
        !["/collections/batch", "/assets/batch"].includes(path)
      ) {
        events.push({ kind: "blocked-network-write", path });
        return send(res, 503, {
          error: "Writes are forbidden in storefront QA.",
        });
      }
      const response = await fetch(url, {
        redirect: "error",
        method: req.method,
        headers: { "content-type": "application/json" },
        ...(raw ? { body: raw } : {}),
      });
      let value = canonicalArt(await response.json());
      if(scenario.longLabels)value=longLabels(value);
      if (scenario.data === "empty") {
        if (Array.isArray(value)) value = [];
        else if (path === "/activity/page")
          value = { items: [], nextCursor: null };
        else if (path === "/home")
          value = { listings: [], offers: [], collections: [], sales: [] };
        else if (path.endsWith("/assets") || path.endsWith("/offers"))
          value = { ...value, listings: [], offers: [] };
      }
      return send(res, response.status, value);
    } catch (error) {
      return send(res, 400, { error: error.message });
    }
  });
  await new Promise((resolve) => server.listen(port, "127.0.0.1", resolve));
  return server;
}
