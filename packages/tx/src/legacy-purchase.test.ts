import { Data, DatumHash, KeyHash, Address } from "@evolution-sdk/evolution";
import { describe, expect, it } from "vitest";
import historical from "../test-fixtures/legacy-mainnet-witnesses.json";
import { authenticateDatum } from "./datum-witness.ts";
import { hexToBytes } from "./hex.ts";
import { legacyJpgPayoutLabel, legacyMarketRedeemer, parseLegacyJpgOrder, decodeLegacyMarketDatum, parseLegacyMarketDatum, planLegacyBuy, LEGACY_JPG_FEE_KEY, type LegacyMarketProfile, type LegacyRecoveryInput } from "./legacy-market.ts";

const c = (index: number, fields: Data.Data[] = []) => new Data.Constr({ index: BigInt(index), fields });
const key = (byte: string) => byte.repeat(28), owner = key("11"), royalty = key("33"), policy = key("aa"), unit = policy + "41";
const offer = historical.witnesses.find(w => w.profile === "jpg-legacy-offers")!;
function input(w = offer): Omit<LegacyRecoveryInput, "ownerAddress"> {
  return { profile: w.profile as LegacyMarketProfile, sourceAddress: w.source.address, datumType: "hash", datumCbor: w.datumCbor, datumHash: w.datumHash, inputLovelace: BigInt(w.source.lovelace), inputAssets: w.source.assets, network: "mainnet" };
}
function rebind(base: Omit<LegacyRecoveryInput, "ownerAddress">, datum: Data.Data): Omit<LegacyRecoveryInput, "ownerAddress"> {
  return { ...base, datumCbor: Data.toCBORHex(datum), datumHash: DatumHash.toHex(Data.toDatumHash(datum)) };
}
function genesis(ownerKey: string, feeKey: string, royaltyKey: string, royaltyParameter = 200n) {
  return parseLegacyMarketDatum(c(0, [hexToBytes(policy), hexToBytes("41"), 100_000_001n, hexToBytes(ownerKey), 400n, hexToBytes(feeKey), royaltyParameter, hexToBytes(royaltyKey)]), "genesis-v3")!;
}
const plan = (datum: NonNullable<ReturnType<typeof parseLegacyMarketDatum>>) => planLegacyBuy({ datum, inputLovelace: 2_000_000n, inputAssets: [{ unit, quantity: "1" }] });
const ada = (coins: bigint): Data.Data => new Map([[new Uint8Array(), c(0, [0n, new Map([[new Uint8Array(), coins]])])]]);

describe("legacy purchase settlement and strict redeemers", () => {
  it("prices the original Genesis seller-royalty alias once and retains the complete source escrow", () => {
    const w = historical.witnesses.find(w => w.profile === "genesis-v3")!;
    const datum = decodeLegacyMarketDatum(w.datumCbor, "genesis-v3")!;
    const settlement = planLegacyBuy({ datum, inputLovelace: BigInt(w.source.lovelace), inputAssets: w.source.assets });
    expect(datum.owner).toBe(datum.sale!.royaltyKey);
    expect(settlement).toMatchObject({ nominalPrice: 5_000_000n, price: 5_000_000n, validatorSellerMinimum: 4_000_000n, sellerLovelace: 4_000_000n, venueFeeLovelace: 1_000_000n, royaltyLovelace: 0n, depositLovelace: 1_814_813n, requiresSingleSigner: true, requiresSingleScriptInput: true, forbidsInlineDatums: true, forbidsReferenceInputs: true });
    expect(settlement.payouts.map(p => p.label)).toEqual(["Seller", "Venue fee", "Source escrow returned to owner"]);
    expect(settlement.payouts.at(-1)!.lovelace).toBe(BigInt(w.source.lovelace));
  });

  it.each([
    [owner, LEGACY_JPG_FEE_KEY, owner, 97_500_001n, 2_500_000n, 0n],
    [LEGACY_JPG_FEE_KEY, LEGACY_JPG_FEE_KEY, royalty, 95_000_001n, 0n, 5_000_000n],
    [LEGACY_JPG_FEE_KEY, LEGACY_JPG_FEE_KEY, LEGACY_JPG_FEE_KEY, 100_000_001n, 0n, 0n],
    [owner, royalty, royalty, 92_500_001n, 2_500_000n, 5_000_000n],
  ] as const)("preserves Genesis aggregate recipient minima for %s/%s/%s", (seller, feeKey, royaltyKey, sellerPaid, fee, royalties) => {
    const settlement = plan(genesis(seller, feeKey, royaltyKey));
    expect(settlement).toMatchObject({ price: 100_000_001n, sellerLovelace: sellerPaid, venueFeeLovelace: fee, royaltyLovelace: royalties });
    expect(settlement.payouts.filter(p => p.label !== "Source escrow returned to owner").reduce((total, p) => total + p.lovelace, 0n)).toBe(settlement.price);
  });

  it("rejects caller-forged keys, zero denominators, oversized parameters and noncanonical source assets", () => {
    const datum = genesis(owner, LEGACY_JPG_FEE_KEY, royalty);
    for (const sale of [{ ...datum.sale!, feeParameter: 0n }, { ...datum.sale!, royaltyParameter: 1n << 64n }, { ...datum.sale!, feeKey: "aa" }, { ...datum.sale!, price: -1n }]) expect(() => plan({ ...datum, sale })).toThrow(/parameters/);
    expect(() => planLegacyBuy({ datum, inputLovelace: 2_000_000n, inputAssets: [{ unit, quantity: "01" }] })).toThrow(/asset/);
    expect(() => planLegacyBuy({ datum, inputLovelace: 2_000_000n, inputAssets: [{ unit, quantity: "1" }, { unit, quantity: "1" }] })).toThrow(/asset/);
    expect(planLegacyBuy({ datum, inputLovelace: 2_000_000n, inputAssets: [{ unit, quantity: "1" }, { unit: policy + "42", quantity: "1" }] }).price).toBe(plan(datum).price);
  });

  it("emits only the proven versioned purchase constructors with zero fields", () => {
    for (const profile of ["jpg-legacy-buysell", "genesis-v3"] as const) {
      expect(legacyMarketRedeemer(profile, "buy")).toEqual(c(0));
      expect(() => legacyMarketRedeemer(profile, "fill")).toThrow(/unverified/);
      expect(() => legacyMarketRedeemer(profile, "accept")).toThrow(/unverified/);
    }
    for (const action of ["buy", "fill", "accept"] as const) expect(legacyMarketRedeemer("jpg-legacy-offers", action)).toEqual(c(1));
    expect(legacyMarketRedeemer("jpg-legacy-offers", "cancel")).toEqual(c(0));
    for (const profile of ["flipr-v1", "cnft-v2", "cnft-v3-direct"] as const) expect(() => legacyMarketRedeemer(profile, "accept")).toThrow(/unverified/);
  });
});

describe("legacy JPG expected-value reuse", () => {
  it("retains every original full payout address, exact NFT map and the legacy venue fee", () => {
    const order = parseLegacyJpgOrder(input());
    expect(authenticateDatum(offer.datumCbor, offer.datumHash).cbor).toBe(offer.datumCbor);
    expect(order.kind).toBe("offer");
    expect(order.payouts.map(p => legacyJpgPayoutLabel(p.address, order.owner))).toEqual(["Collection royalties", "Venue fee", "Seller"]);
    expect(order.payouts[1]!.lovelace).toBe(990_000n);
    const fee = Address.fromBech32(order.payouts[1]!.address);
    if (fee.paymentCredential._tag !== "KeyHash") throw new Error("Original fee recipient must be a payment key.");
    expect(KeyHash.toHex(fee.paymentCredential)).toBe(LEGACY_JPG_FEE_KEY);
    expect(fee.stakingCredential).toBeDefined();
    expect(order.payouts[2]!.tokens).toEqual(new Map([["6d97a40d6bd2b11d6d5d6fea11aec2a2c73af8a43c0021885923b4e041424853784a6f736570684d6972616e64615469657243303733", 1n]]));
    if (order.kind !== "offer") throw new Error("wrong order");
    expect(order).toMatchObject({ amount: 30_000_000n, sellerLovelace: 27_510_000n });
  });

  it("recognizes an ADA ask and collection wildcard using the same original full payout addresses", () => {
    const original = Data.fromCBORHex(offer.datumCbor) as Data.Constr, rows = original.fields[1] as Data.Constr[], originalOrder = parseLegacyJpgOrder(input());
    if (originalOrder.kind !== "offer") throw new Error("wrong order");
    const replace = (expected: Data.Data) => c(0, [original.fields[0]!, rows.map((row, i) => i === 2 ? c(0, [row.fields[0]!, expected]) : row)]);
    const ask = parseLegacyJpgOrder({ ...rebind(input(), replace(ada(100_000_000n))), inputLovelace: 2_000_000n, inputAssets: [{ unit: originalOrder.target.policyId + (originalOrder.target.kind === "asset" ? originalOrder.target.assetName : "42"), quantity: "1" }] });
    expect(ask).toMatchObject({ kind: "ask", price: 102_490_000n, deposit: 2_000_000n });
    expect(ask.payouts.map(p => p.address)).toEqual(originalOrder.payouts.map(p => p.address));
    const wildcard = new Map([[hexToBytes(originalOrder.target.policyId), c(0, [1n, new Map()])]]);
    const collection = parseLegacyJpgOrder(rebind(input(), replace(wildcard)));
    expect(collection).toMatchObject({ kind: "offer", target: { kind: "collection", policyId: originalOrder.target.policyId } });
    expect(collection.payouts[2]!.wildcards.get(originalOrder.target.policyId)).toBe(1n);
  });

  it("rejects changed preimages, inline sources, wrong deployments, networks and NFT bundles", () => {
    const original = input();
    expect(() => parseLegacyJpgOrder({ ...original, datumHash: "00".repeat(32) })).toThrow(/hash/);
    expect(() => parseLegacyJpgOrder({ ...original, datumType: "inline" as "hash" })).toThrow(/hash-datum/);
    expect(() => parseLegacyJpgOrder({ ...original, network: "preprod" })).toThrow(/deployment/);
    expect(() => parseLegacyJpgOrder({ ...original, profile: "genesis-v3" })).toThrow(/deployment/);
    expect(() => parseLegacyJpgOrder({ ...original, inputAssets: [{ unit, quantity: "1" }] })).toThrow(/Unsupported/);
  });
});
