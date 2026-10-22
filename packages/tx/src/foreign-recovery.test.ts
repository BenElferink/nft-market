import { Address, Data, KeyHash, ScriptHash } from "@evolution-sdk/evolution";
import { describe, expect, it } from "vitest";
import { parseForeignRecovery } from "./foreign-recovery.ts";
import { plutusAddress } from "./jpg-market.ts";
import { addressFromPaymentStake } from "./scripts.ts";
import { hexToBytes } from "./hex.ts";

const key = "11".repeat(28), address = addressFromPaymentStake(key,"22".repeat(28),"mainnet");
const c = (fields: Data.Data[]) => new Data.Constr({ index: 0n, fields });
describe("minimal authenticated cancellation authority", () => {
  it("does not require economic payout parsing for JPG owner recovery", () => {
    const v2 = parseForeignRecovery(c([hexToBytes(key),[]]),"jpg-v2-swap","mainnet");
    const v3 = parseForeignRecovery(c([[],hexToBytes(key)]),"jpg-v3-ask","mainnet");
    expect(v2?.owner).toBe(key); expect(v2?.redeemer.index).toBe(0n);
    expect(v3?.owner).toBe(key); expect(v3?.redeemer.index).toBe(1n);
  });
  it("preserves JOB authority for typed nonstandard economics and rejects malformed fields", () => {
    const none = new Data.Constr({ index:1n, fields:[] });
    const market = new Data.Constr({ index:1n, fields:[c([hexToBytes("33".repeat(28)),-1n])] });
    const parsed = parseForeignRecovery(c([plutusAddress(address),market,none,-1n,none]),"jab-instant-buy","mainnet");
    expect(parsed?.owner).toBe(key); expect(parsed?.address).toBe(address);
    expect(parsed?.redeemer.index).toBe(1n);
    expect(parseForeignRecovery(c([plutusAddress(address),0n,0n,-1n,0n]),"jab-instant-buy","mainnet")).toBeNull();
    const script = new Address.Address({ networkId:1,paymentCredential:ScriptHash.fromHex(key) });
    expect(parseForeignRecovery(c([plutusAddress(Address.toBech32(script)),market,none,-1n,none]),"jab-instant-buy","mainnet")).toBeNull();
  });
  it("rejects unknown deployment selection, wrong network, missing owner and trailing fields", () => {
    const d=c([hexToBytes(key),[]]);
    expect(parseForeignRecovery(d,"tokhun-v1","mainnet")).toBeNull();
    expect(parseForeignRecovery(d,"jpg-v2-swap","preview")).toBeNull();
    expect(parseForeignRecovery(c([new Uint8Array(27),[]]),"jpg-v2-swap","mainnet")).toBeNull();
    expect(parseForeignRecovery(c([hexToBytes(key),-1n]),"jpg-v2-swap","mainnet")).toBeNull();
    expect(parseForeignRecovery(c([-1n,hexToBytes(key)]),"jpg-v3-ask","mainnet")).toBeNull();
    expect(parseForeignRecovery(c([...d.fields,0n]),"jpg-v2-swap","mainnet")).toBeNull();
  });

  it.each([0n, -1n, 1n << 80n])("recovers Wayup payout economics %s with the authenticated payment or stake owner address", amount => {
    const row = c([plutusAddress(address), amount]);
    for (const owner of [key, "22".repeat(28)]) {
      const data = c([[row], hexToBytes(owner)]);
      const recovered = parseForeignRecovery(data, "wayup-ask", "mainnet");
      expect(recovered).toMatchObject({ owner, address, authority: "payment-or-stake" });
      expect(recovered?.redeemer).toEqual(new Data.Constr({ index: 1n, fields: [] }));
    }
  });

  it.each([0x8000000000000000n, 0xffffffffffffffffn])("keeps typed uint64 datum quantities %s independent of owner recovery authority", quantity => {
    const expected = new Map<Data.Data, Data.Data>([[hexToBytes("cc".repeat(28)), c([0n, new Map<Data.Data, Data.Data>([[new Uint8Array(), quantity]])])]]);
    const v2 = parseForeignRecovery(c([hexToBytes(key), [c([plutusAddress(address), expected])]]), "jpg-v2-swap", "mainnet");
    const v3 = parseForeignRecovery(c([[c([plutusAddress(address), quantity])], hexToBytes(key)]), "jpg-v3-ask", "mainnet");
    expect(v2?.owner).toBe(key); expect(v2?.redeemer).toEqual(new Data.Constr({ index: 0n, fields: [] }));
    expect(v3?.owner).toBe(key); expect(v3?.redeemer).toEqual(new Data.Constr({ index: 1n, fields: [] }));
    expect(parseForeignRecovery(c([hexToBytes(key), [c([plutusAddress(address), expected])]]), "jpg-v2-swap", "preview")).toBeNull();
  });

  it("finds an owner refund after unrelated payouts and preserves the complete full address", () => {
    const unrelated = addressFromPaymentStake("33".repeat(28), "44".repeat(28), "mainnet");
    const recovered = parseForeignRecovery(c([[c([plutusAddress(unrelated), 100n]), c([plutusAddress(address), -1n])], hexToBytes("22".repeat(28))]), "wayup-ask", "mainnet");
    expect(recovered?.address).toBe(address);
    expect(recovered?.owner).toBe("22".repeat(28));
  });

  it("uses a same-payment-key enterprise refund for a typed pointer and never treats pointer data as stake authority", () => {
    const pointer = c([c([hexToBytes(key)]), c([new Data.Constr({ index: 1n, fields: [1n, 2n, 3n] })])]);
    const recovered = parseForeignRecovery(c([[c([pointer, -1n])], hexToBytes(key)]), "wayup-ask", "mainnet");
    expect(recovered?.address).toBe(addressFromPaymentStake(key, null, "mainnet"));
    expect(parseForeignRecovery(c([[c([pointer, -1n])], hexToBytes("22".repeat(28))]), "wayup-ask", "mainnet")).toBeNull();
  });

  it("fails closed when no authenticated key-payment refund is bound to the Wayup owner", () => {
    const keyStake = new Address.Address({ networkId: 1, paymentCredential: ScriptHash.fromHex(key), stakingCredential: KeyHash.fromHex("22".repeat(28)) });
    const scriptStake = new Address.Address({ networkId: 1, paymentCredential: Address.fromBech32(address).paymentCredential, stakingCredential: ScriptHash.fromHex("22".repeat(28)) });
    for (const rows of [[], [c([plutusAddress(addressFromPaymentStake("33".repeat(28), "44".repeat(28), "mainnet")), -1n])], [c([plutusAddress(Address.toBech32(keyStake)), 1n])], [c([plutusAddress(Address.toBech32(scriptStake)), 1n])]]) {
      expect(parseForeignRecovery(c([rows, hexToBytes("22".repeat(28))]), "wayup-ask", "mainnet")).toBeNull();
    }
  });

  it("does not admit malformed typed Wayup payouts, unknown owners, profiles or networks", () => {
    const rows = [c([plutusAddress(address), -1n])], owner = hexToBytes(key);
    const malformed = [c([0n, owner]), c([[0n], owner]), c([[c([0n, 1n])], owner]), c([[c([plutusAddress(address), new Uint8Array()])], owner]), c([[new Data.Constr({ index: 1n, fields: [plutusAddress(address), 1n] })], owner]), c([rows, new Uint8Array(27)]), c([rows, owner, 0n])];
    for (const value of malformed) expect(parseForeignRecovery(value, "wayup-ask", "mainnet")).toBeNull();
    expect(parseForeignRecovery(c([rows, owner]), "wayup-ask", "preview")).toBeNull();
    expect(parseForeignRecovery(c([rows, owner]), "wayup-v2", "mainnet")).toBeNull();
  });
});
