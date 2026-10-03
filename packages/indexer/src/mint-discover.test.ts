import { describe, expect, it } from "vitest";
import {
  discoverStateFromJob,
  emptyMintDiscoverState,
  mintDiscoverCursorKey,
  MINT_DISCOVER_PAGE,
  applyMintDiscoverProposal,
  jumpMintDiscoverToHighWater,
  mintDiscoverBelowHighWater,
  mintDiscoverJobIsStale,
  mintDiscoverWriteAllowed,
  nextMintDiscoverState,
  policiesFromScriptList,
  shouldSelfChainDiscover,
} from "./mint-discover.ts";

describe("policiesFromScriptList", () => {
  it("extracts unique policy ids from Koios script_list rows", () => {
    const policy = "ab".repeat(28);
    expect(
      policiesFromScriptList([
        { script_hash: policy, creation_tx_hash: "tx1" },
        { script_hash: policy, creation_tx_hash: "tx2" },
        { script_hash: "x", creation_tx_hash: "tx3" },
      ]),
    ).toEqual([policy]);
  });

  it("rejects invalid script hashes", () => {
    expect(policiesFromScriptList([{ script_hash: "abc" }])).toEqual([]);
  });
});

describe("discoverStateFromJob", () => {
  it("reads explicit phase and offsets", () => {
    expect(
      discoverStateFromJob({ phase: "plutus", nativeOffset: 10, plutusOffset: 20 }),
    ).toEqual({ phase: "plutus", nativeOffset: 10, plutusOffset: 20 });
  });

  it("maps legacy offset to native phase", () => {
    expect(discoverStateFromJob({ offset: 5000 })).toEqual({
      phase: "native",
      nativeOffset: 5000,
      plutusOffset: 0,
    });
  });
});

describe("nextMintDiscoverState", () => {
  it("advances native offset on a full page", () => {
    expect(
      nextMintDiscoverState({ phase: "native", nativeOffset: 1000, plutusOffset: 0 }, 1000),
    ).toEqual({ phase: "native", nativeOffset: 2000, plutusOffset: 0 });
  });

  it("moves native to plutus when native list is empty", () => {
    expect(
      nextMintDiscoverState({ phase: "native", nativeOffset: 5000, plutusOffset: 0 }, 0),
    ).toEqual({ phase: "plutus", nativeOffset: 5000, plutusOffset: 0 });
  });

  it("wraps to native when plutus list is empty", () => {
    expect(
      nextMintDiscoverState({ phase: "plutus", nativeOffset: 5000, plutusOffset: 9000 }, 0),
    ).toEqual(emptyMintDiscoverState());
  });

  it("advances plutus offset on a full page", () => {
    expect(
      nextMintDiscoverState({ phase: "plutus", nativeOffset: 0, plutusOffset: 2000 }, 1000),
    ).toEqual({ phase: "plutus", nativeOffset: 0, plutusOffset: 3000 });
  });
});

describe("mint discover cursor", () => {
  const base = { phase: "native" as const, nativeOffset: 1000, plutusOffset: 0 };

  it("rejects a rewind and accepts a forward step", () => {
    expect(mintDiscoverWriteAllowed(base, { ...base, nativeOffset: 500 })).toBe(false);
    expect(mintDiscoverWriteAllowed(base, { ...base, nativeOffset: 1500 })).toBe(true);
  });

  it("records high water when plutus wraps, without dropping it", () => {
    const stored = {
      phase: "plutus" as const,
      nativeOffset: 170_000,
      plutusOffset: 40_000,
    };
    const next = applyMintDiscoverProposal(stored, emptyMintDiscoverState());
    expect(next).toMatchObject({
      phase: "native",
      nativeOffset: 0,
      plutusOffset: 0,
      nativeHighWater: 170_000,
      plutusHighWater: 40_000,
    });
  });

  it("treats an older in-flight page as stale", () => {
    expect(
      mintDiscoverJobIsStale(
        { phase: "native", nativeOffset: 170_000, plutusOffset: 0 },
        { phase: "native", nativeOffset: 40_000, plutusOffset: 0 },
      ),
    ).toBe(true);
  });

  it("jumps a wrapped cursor to the high water", () => {
    const state = {
      phase: "native" as const,
      nativeOffset: 0,
      plutusOffset: 0,
      nativeHighWater: 170_000,
      plutusHighWater: 40_000,
    };
    expect(mintDiscoverBelowHighWater(state)).toBe(true);
    expect(jumpMintDiscoverToHighWater(state).nativeOffset).toBe(170_000);
  });
});

describe("shouldSelfChainDiscover", () => {
  it("self-chains only when the page is full", () => {
    expect(shouldSelfChainDiscover(MINT_DISCOVER_PAGE)).toBe(true);
    expect(shouldSelfChainDiscover(MINT_DISCOVER_PAGE - 1)).toBe(false);
    expect(shouldSelfChainDiscover(0)).toBe(false);
  });
});

describe("mintDiscoverCursorKey", () => {
  it("keys native and plutus cursors separately", () => {
    expect(mintDiscoverCursorKey({ phase: "native", nativeOffset: 42, plutusOffset: 0 })).toBe(
      "native:42",
    );
    expect(mintDiscoverCursorKey({ phase: "plutus", nativeOffset: 42, plutusOffset: 7 })).toBe(
      "plutus:7",
    );
  });
});
