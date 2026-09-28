import { describe, expect, it } from "vitest";
import { cip30CanSignIntent, signConnectorFor } from "./sign-port.ts";

describe("sign ports", () => {
  it("routes Cardano intents through CIP-30 and other UTXO chains through native APIs", () => {
    expect(signConnectorFor(undefined)).toBe("cip30");
    expect(signConnectorFor("cardano")).toBe("cip30");
    expect(signConnectorFor("midnight")).toBe("native");
    expect(signConnectorFor("midnight")).toBe("native");
    expect(cip30CanSignIntent({})).toBe(true);
    expect(cip30CanSignIntent({ chain: "cardano" })).toBe(true);
    expect(cip30CanSignIntent({ chain: "midnight" })).toBe(false);
  });
});
