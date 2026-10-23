import { Address, Assets, Data, DatumHash, KeyHash, PlutusV2, ScriptHash } from "@evolution-sdk/evolution";
import { describe, expect, it } from "vitest";
import deployment from "../test-fixtures/wayup-deployment.json";
import witnesses from "../test-fixtures/wayup-mainnet-witnesses.json";
import { bytesToHex, hexToBytes } from "./hex.ts";
import { addressFromPaymentStake, scriptAddressFromHash } from "./scripts.ts";
import { plutusAddress } from "./jpg-market.ts";
import { WAYUP_FEE_ADDRESS, WAYUP_HASH, WAYUP_MAX_ORDERS, classifyWayupOrder, decodeWayupDatum, parseWayupDatum, wayupBuyOutputsSatisfied, wayupCancellationAuthority, wayupMarketplaceFee, wayupOrderAddressMatches, wayupPayments, wayupPayoutTag, wayupRedeemer, type WayupBuyOutput, type WayupDatum } from "./wayup-market.ts";

const owner = "22".repeat(28), payment = "11".repeat(28), policy = "ab".repeat(28);
const seller = addressFromPaymentStake(payment, owner, "mainnet");
const c = (index: number, fields: Data.Data[]) => new Data.Constr({ index: BigInt(index), fields });
const datum = (amount = 49_000_000n): WayupDatum => ({ owner, payouts: [{ address: seller, lovelace: amount }] });
const data = () => c(0, [[c(0, [plutusAddress(seller), 49_000_000n])], hexToBytes(owner)]);

describe("byte-proven Wayup normal settlement and owner recovery", () => {
  it("pins the exact deployed mainnet program independently of its venue label", () => {
    const script = new PlutusV2.PlutusV2({ bytes: hexToBytes(deployment.cbor) });
    expect(ScriptHash.toHex(ScriptHash.fromScript(script))).toBe(WAYUP_HASH);
    expect(wayupOrderAddressMatches(scriptAddressFromHash(ScriptHash.fromHex(WAYUP_HASH), "mainnet"))).toBe(true);
    expect(wayupOrderAddressMatches(scriptAddressFromHash(ScriptHash.fromHex(WAYUP_HASH), "preview"))).toBe(false);
    expect(wayupOrderAddressMatches(scriptAddressFromHash(ScriptHash.fromHex("33".repeat(28)), "mainnet"))).toBe(false);
    expect(WAYUP_MAX_ORDERS).toBe(10);
  });

  it("authenticates retained raw mainnet datum witnesses and recognizes the stake owner", () => {
    for (const witness of witnesses.witnesses) {
      expect(witness.validContract).toBe(true);
      const raw = Data.fromCBORHex(witness.datumCBOR), decoded = decodeWayupDatum(witness.datumCBOR)!;
      expect(DatumHash.toHex(Data.toDatumHash(raw))).toBe(witness.datumHash);
      expect(decoded).not.toBeNull();
      expect(wayupOrderAddressMatches(witness.input.address)).toBe(true);
      expect(wayupCancellationAuthority(decoded, decoded.payouts[0]!.address)).toEqual({ kind: "stake", keyHash: decoded.owner });
      let assets = Assets.fromLovelace(BigInt(witness.input.lovelace));
      for (const asset of witness.input.assets) assets = Assets.merge(assets, Assets.fromHexStrings(asset.unit.slice(0, 56), asset.unit.slice(56), BigInt(asset.quantity), 0n));
      expect(classifyWayupOrder(decoded, assets)).toMatchObject({ kind: "ask", sellerAddress: decoded.payouts[0]!.address });
    }
  });

  it.each([
    [1n, 1_000_000n], [49_000_000n, 1_000_000n], [49_000_048n, 1_000_000n],
    [49_000_049n, 1_000_001n], [489_999_999n, 9_999_999n], [490_000_000n, 10_000_000n], [1_000_000_000n, 10_000_000n],
  ])("uses exact integer rounding and the fee thresholds for %s", (amount, fee) => {
    expect(wayupMarketplaceFee(datum(amount))).toBe(fee);
  });

  it("matches payment and stake key authority without coercing a script stake to a key", () => {
    expect(wayupCancellationAuthority(datum(), seller)).toEqual({ kind: "stake", keyHash: owner });
    expect(wayupCancellationAuthority({ ...datum(), owner: payment }, seller)).toEqual({ kind: "payment", keyHash: payment });
    expect(wayupCancellationAuthority(datum(), addressFromPaymentStake(payment, "33".repeat(28), "mainnet"))).toBeNull();
    expect(wayupCancellationAuthority(datum(), addressFromPaymentStake(payment, undefined, "mainnet"))).toBeNull();
    expect(wayupCancellationAuthority(datum(), addressFromPaymentStake(payment, owner, "preview"))).toBeNull();
    const scriptStake = Address.toBech32(new Address.Address({ networkId: 1, paymentCredential: KeyHash.fromHex(payment), stakingCredential: ScriptHash.fromHex(owner) }));
    expect(wayupCancellationAuthority(datum(), scriptStake)).toBeNull();
  });

  it("strictly refuses malformed fields, unsupported networks and payout bounds", () => {
    const good = data(), rows = good.fields[0]!;
    const malformed: Data.Data[] = [
      c(1, [...good.fields]), c(0, [rows]), c(0, [...good.fields, 0n]), c(0, [rows, new Uint8Array(27)]),
      c(0, [[], hexToBytes(owner)]), c(0, [Array.from({ length: 33 }, () => c(0, [plutusAddress(seller), 1n])), hexToBytes(owner)]),
      ...[0n, -1n, 0x10000000000000000n].map(amount => c(0, [[c(0, [plutusAddress(seller), amount])], hexToBytes(owner)])),
      c(0, [[c(1, [plutusAddress(seller), 1n])], hexToBytes(owner)]),
    ];
    expect(parseWayupDatum(good)).not.toBeNull();
    const pointer = c(0, [[c(0, [c(0, [c(0, [hexToBytes(payment)]), c(0, [c(1, [0n, 0n, 0n])])]), 1n])], hexToBytes(owner)]);
    expect(parseWayupDatum(pointer)?.payouts[0]?.address).toBe(Address.toBech32(new Address.Address({networkId:1,paymentCredential:KeyHash.fromHex(payment),pointer:{slot:0,txIndex:0,certIndex:0}})));
    for (const value of malformed) expect(parseWayupDatum(value)).toBeNull();
    expect(parseWayupDatum(good, "preview")).toBeNull();
    expect(decodeWayupDatum("ff")).toBeNull();
    expect(decodeWayupDatum(Data.toCBORHex(good) + "00")).toBeNull();
    expect(() => wayupMarketplaceFee(datum(-1n))).toThrow();
  });

  it("classifies empty-name NFTs and rejects bundles, quantities, unknown sellers and overflows", () => {
    expect(classifyWayupOrder(datum(), Assets.fromHexStrings(policy, "", 1n, 2_000_000n))).toMatchObject({ unit: policy, price: 50_000_000n, deposit: 2_000_000n });
    expect(classifyWayupOrder(datum(), Assets.fromHexStrings(policy, "", 2n, 2_000_000n))).toBeNull();
    expect(classifyWayupOrder(datum(), Assets.merge(Assets.fromHexStrings(policy, "", 1n, 2_000_000n), Assets.fromHexStrings(policy, "01", 1n, 0n)))).toBeNull();
    expect(classifyWayupOrder({ ...datum(), owner: "44".repeat(28) }, Assets.fromHexStrings(policy, "", 1n, 2_000_000n))).toBeNull();
    expect(classifyWayupOrder(datum(0xffffffffffffffffn), Assets.fromHexStrings(policy, "", 1n, 2_000_000n))).toBeNull();
  });

  it("binds the historical marker to the exact outref and keeps duplicate payouts distinct", () => {
    const w = witnesses.witnesses[0]!, d = decodeWayupDatum(w.datumCBOR)!;
    expect(bytesToHex(wayupPayoutTag(w.spentOutput))).toBe("b0dd061fadfdc7e5e2c4bf9f37ca138369683538bac96d71931832b9ce2fafe7");
    expect(wayupPayments(d)).toEqual([{ address: WAYUP_FEE_ADDRESS, lovelace: 1_000_000n, label: "Venue fee" }, ...d.payouts.map(p => ({ ...p, label: "Seller" }))]);
    expect(d.payouts[0]!.address).toBe(d.payouts[1]!.address);
    expect(wayupRedeemer.buy(4)).toEqual(c(0, [4n]));
    expect(wayupRedeemer.cancel()).toEqual(c(1, []));
    for (const invalid of [-1, 1.5, Number.NaN, 65536]) expect(() => wayupRedeemer.buy(invalid)).toThrow();
    expect(() => wayupPayoutTag({ txHash: "00", index: 0 })).toThrow();
  });

  it("checks the exact indexed full addresses, marker, ADA-only outputs and NoDatum payouts", () => {
    const w = witnesses.witnesses[0]!, d = decodeWayupDatum(w.datumCBOR)!;
    const outputs: WayupBuyOutput[] = w.outputs.map(output => {
      let assets = Assets.fromLovelace(BigInt(output.lovelace));
      for (const asset of output.assets) assets = Assets.merge(assets, Assets.fromHexStrings(asset.unit.slice(0, 56), asset.unit.slice(56), BigInt(asset.quantity), 0n));
      return { address: output.address, assets, ...(output.inlineDatum ? { datum: hexToBytes(output.inlineDatum.bytes) } : {}) };
    });
    expect(wayupBuyOutputsSatisfied(d, w.spentOutput, 0, outputs)).toBe(true);
    const invalid = (index: number, change: Partial<WayupBuyOutput>) => outputs.map((o, i) => i === index ? { ...o, ...change } : o);
    expect(wayupBuyOutputsSatisfied(d, { ...w.spentOutput, index: 1 }, 0, outputs)).toBe(false);
    expect(wayupBuyOutputsSatisfied(d, w.spentOutput, 1, outputs)).toBe(false);
    expect(wayupBuyOutputsSatisfied(d, w.spentOutput, 0, invalid(0, { datum: new Uint8Array(32) }))).toBe(false);
    expect(wayupBuyOutputsSatisfied(d, w.spentOutput, 0, invalid(0, { address: addressFromPaymentStake("5f08a64f580e581735070e1b1d2ce29ae6942ab45ccff5a1747d2283", undefined, "mainnet") }))).toBe(false);
    expect(wayupBuyOutputsSatisfied(d, w.spentOutput, 0, invalid(0, { assets: Assets.fromLovelace(999_999n) }))).toBe(false);
    expect(wayupBuyOutputsSatisfied(d, w.spentOutput, 0, invalid(1, { assets: Assets.fromLovelace(7_999_999n) }))).toBe(false);
    expect(wayupBuyOutputsSatisfied(d, w.spentOutput, 0, invalid(1, { datum: c(0, []) }))).toBe(false);
    for (const index of [0, 1]) expect(wayupBuyOutputsSatisfied(d, w.spentOutput, 0, invalid(index, { assets: Assets.merge(outputs[index]!.assets, Assets.fromHexStrings(policy, "", 1n, 0n)) }))).toBe(false);
  });
});
