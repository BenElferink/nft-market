import { describe, expect, it } from "vitest";
import { intersectionPoints, ogmiosWsUrl, parseChainBlock, parseOgmiosEnvelope } from "./ogmios-chain.ts";
import { BLOCK_CURSOR_ORIGIN } from "./block-discover.ts";

const HASH = "ab".repeat(32);
const POLICY = "12".repeat(28);

describe("ogmiosWsUrl", () => {
  it("turns an https Demeter URL into a websocket URL", () => {
    expect(ogmiosWsUrl("https://mainnet.ogmios.example/")).toBe("wss://mainnet.ogmios.example");
    expect(ogmiosWsUrl("wss://mainnet.ogmios.example")).toBe("wss://mainnet.ogmios.example");
  });
});

describe("intersectionPoints", () => {
  it("asks for origin only when nothing has been committed", () => {
    expect(intersectionPoints(BLOCK_CURSOR_ORIGIN)).toEqual(["origin"]);
  });

  it("does not include origin once a block hash is stored", () => {
    expect(intersectionPoints({ height: 4, slot: 40, blockHash: HASH })).toEqual([{ slot: 40, id: HASH }]);
  });
});

describe("parseChainBlock", () => {
  it("reads the mint map from each transaction", () => {
    const parsed = parseChainBlock({
      id: HASH,
      height: 8,
      slot: 80,
      transactions: [
        { id: "tx1" },
        {
          id: "tx2",
          mint: { [POLICY]: { "": 1, "0A": -2 } },
        },
      ],
    });
    expect(parsed.ok).toBe(true);
    if (!parsed.ok) return;
    expect(parsed.block.transactions[1]?.mints).toEqual([
      { policyId: POLICY, assetName: "", quantity: 1n },
      { policyId: POLICY, assetName: "0a", quantity: -2n },
    ]);
  });

  it("rejects a short transaction list and a malformed mint", () => {
    expect(
      parseChainBlock({
        id: HASH,
        height: 1,
        slot: 1,
        transactionCount: 2,
        transactions: [{ id: "only-one" }],
      }),
    ).toEqual({ ok: false, reason: "short tx list" });
    expect(
      parseChainBlock({
        id: HASH,
        height: 1,
        slot: 1,
        transactions: [{ id: "tx", mint: { [POLICY]: { zz: 1 } } }],
      }),
    ).toEqual({ ok: false, reason: "parse error" });
  });
});

describe("parseOgmiosEnvelope", () => {
  it("reports an intersection miss and a rollback without a block", () => {
    expect(parseOgmiosEnvelope({ error: { code: 1000, message: "Intersection not found" } })).toEqual({
      type: "intersection-miss",
    });
    expect(
      parseOgmiosEnvelope({
        result: {
          direction: "backward",
          point: { slot: 10, id: HASH },
          tip: { slot: 99, id: "cd".repeat(32) },
        },
      }).type,
    ).toBe("backward");
  });

  it("turns a forward block into a pull event and fails closed on a short list", () => {
    const forward = parseOgmiosEnvelope({
      result: {
        direction: "forward",
        block: { id: HASH, height: 3, slot: 30, transactions: [] },
        tip: { slot: 100, id: "cd".repeat(32) },
      },
    });
    expect(forward.type).toBe("forward");
    const short = parseOgmiosEnvelope({
      result: {
        direction: "forward",
        block: { id: HASH, height: 3, slot: 30, txCount: 4, transactions: [] },
        tip: { slot: 100, id: "cd".repeat(32) },
      },
    });
    expect(short).toEqual({ type: "error", message: "short tx list" });
  });
});
