import { SERVICE_ADDRESS } from "@aggro/types";
import { describe, expect, it } from "vitest";
import { aggroScripts, aggroWatchAddresses, paymentKeyHashHex } from "./scripts.ts";

describe("parameterized Aggro scripts", () => {
  it("derives Ask/Bid/registry enterprise addresses for preview and mainnet", () => {
    const preview = aggroScripts("preview");
    const mainnet = aggroScripts("mainnet");
    expect(preview.askAddress.startsWith("addr_test")).toBe(true);
    expect(preview.bidAddress.startsWith("addr_test")).toBe(true);
    expect(mainnet.askAddress.startsWith("addr1")).toBe(true);
    expect(mainnet.bidAddress).not.toBe(mainnet.askAddress);
    expect(aggroWatchAddresses("preview")).toHaveLength(3);
    expect(paymentKeyHashHex(SERVICE_ADDRESS)).toHaveLength(56);
  }, 20_000);
});
