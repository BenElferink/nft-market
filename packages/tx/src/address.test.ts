import { describe, expect, it } from "vitest";
import { SERVICE_ADDRESS, SERVICE_STAKE_KEY } from "@aggro/types";
import { cardanoBech32ToHex, cardanoHexToBech32 } from "./address.ts";

describe("CIP-30 signing address bytes", () => {
  it.each([SERVICE_ADDRESS, SERVICE_STAKE_KEY])("round-trips %s", address => {
    expect(cardanoBech32ToHex(address)).toMatch(/^[0-9a-f]+$/);
    expect(cardanoHexToBech32(cardanoBech32ToHex(address))).toBe(address);
  });
  it.each(["", "addr_invalid", SERVICE_ADDRESS.slice(0,-1) + "x"])("rejects malformed %s", address => expect(() => cardanoBech32ToHex(address)).toThrow(/Invalid Cardano/));
});
