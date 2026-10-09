import { SERVICE_ADDRESS } from "@aggro/types";
import { describe, expect, it } from "vitest";
import { shortAddr, walletPath } from "./address";

describe("shortAddr", () => {
  it("keeps short strings and truncates Cardano addresses like the wallet button", () => {
    expect(shortAddr("addr_offeror")).toBe("addr_offeror");
    expect(shortAddr(SERVICE_ADDRESS)).toBe("addr1q9k…lm56p9");
    expect(walletPath(SERVICE_ADDRESS)).toBe(`/wallet/cardano/${SERVICE_ADDRESS}`);
    expect(shortAddr("")).toBe("");
    expect(shortAddr("15-char-address")).toBe("15-char-address");
    expect(shortAddr("16-char-address!")).toBe("16-char-…dress!");
    expect(walletPath("addr/odd?x")).toBe("/wallet/cardano/addr%2Fodd%3Fx");
  });
});
