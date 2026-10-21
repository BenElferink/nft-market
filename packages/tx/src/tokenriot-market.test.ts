import { Data } from "@evolution-sdk/evolution";
import { blake2b } from "@noble/hashes/blake2.js";
import { describe, expect, it } from "vitest";
import fixture from "../test-fixtures/tokenriot-mainnet.json";
import { bytesToHex, hexToBytes } from "./hex.ts";
import {
  TOKENRIOT_CONFIG_HASH, TOKENRIOT_CONFIG_UNIT, TOKENRIOT_MARKET_HASH,
  assertTokenRiotInputComposition, authenticateTokenRiotConfig, authenticateTokenRiotOrder,
  decodeTokenRiotConfig, decodeTokenRiotDatum, decodeTokenRiotRedeemer, parseTokenRiotDatum,
  planTokenRiotAcceptOffer, planTokenRiotBuy, planTokenRiotRemove, tokenRiotAddressMatches,
  tokenRiotOutsideTimeLock, tokenRiotPayToAddress, tokenRiotPayToData, tokenRiotPayToFromAddress, tokenRiotRedeemer,
  type TokenRiotInput, type TokenRiotPayTo,
} from "./tokenriot-market.ts";

const c = (index: number, fields: Data.Data[]) => new Data.Constr({ index: BigInt(index), fields });
const ask = fixture.witnesses[0]!, royaltyAsk = fixture.witnesses[1]!, removal = fixture.witnesses[3]!;
const configuration: TokenRiotInput = fixture.configuration;
const validity = { from: 1_800_000_000_000n, until: 1_800_000_120_000n };
const buyer: TokenRiotPayTo = { payment: "11".repeat(28), stake: "22".repeat(28) };
const buyerAddress = tokenRiotPayToAddress(buyer);
function datum(raw: string): Data.Constr {
  const parsed = Data.fromCBORHex(raw);
  if (!(parsed instanceof Data.Constr)) throw new Error("Expected fixture constructor.");
  return parsed;
}
function rewritten(input: TokenRiotInput, value: Data.Data): TokenRiotInput {
  const { datumHash: _hash, ...rest } = input;
  return { ...rest, datumCbor: Data.toCBORHex(value) };
}
function changedAsk(index: number, value: Data.Data): TokenRiotInput {
  const original = datum(ask.datumCbor);
  return rewritten(ask.input, c(0, original.fields.map((field, i) => i === index ? value : field)));
}
function changedConfig(index: number, value: Data.Data): TokenRiotInput {
  const original = datum(configuration.datumCbor);
  return rewritten(configuration, c(0, original.fields.map((field, i) => i === index ? value : field)));
}
function syntheticOffer(overrides: Partial<TokenRiotInput> = {}, flag = 1n, owner = buyer): TokenRiotInput {
  return { txHash: "ab".repeat(32), index: 1, address: ask.input.address, lovelace: "100000000", assets: [], datumType: "inline", datumCbor: Data.toCBORHex(c(2, [tokenRiotPayToData(owner), c(0, [hexToBytes(ask.input.txHash), BigInt(ask.input.index)]), c(0, [flag]), c(0, [new Uint8Array(), new Uint8Array(), 0n, 0n])])), ...overrides };
}

describe("Token Riot pinned deployment and raw mainnet vectors", () => {
  it("matches both deployed program hashes and the immutable source commit", () => {
    expect(fixture.provenance.revision).toBe("9b10c035bd9f672d8a171c3a15b66aecdb6cea84");
    for (const program of Object.values(fixture.programs)) {
      expect(program.language).toBe("PlutusV2");
      expect(bytesToHex(blake2b(Uint8Array.from([2, ...hexToBytes(program.cbor)]), { dkLen: 28 }))).toBe(program.hash);
    }
    expect(fixture.programs.market.hash).toBe(TOKENRIOT_MARKET_HASH);
    expect(fixture.programs.configuration.hash).toBe(TOKENRIOT_CONFIG_HASH);
  });
  it("authenticates exact wire preimages and successful buy/removal redeemers", () => {
    for (const witness of fixture.witnesses) {
      expect(witness.validContract).toBe(true);
      expect(bytesToHex(blake2b(hexToBytes(witness.bodyCbor), { dkLen: 32 }))).toBe(witness.txHash);
      const decoded = authenticateTokenRiotOrder(witness.input);
      expect(decoded.datumCbor).toBe(witness.datumCbor);
      expect(decoded.datumHash).toBe(witness.datumHash);
      expect(decoded.datum.kind).toBe("ask");
      expect(decodeTokenRiotRedeemer(witness.redeemerCbor)?.kind).toBe(witness.kind === "buy" ? "buy" : "remove");
    }
  });
  it("reads the actual NFT-authenticated divisor 52, rather than the stale source 57", () => {
    const result = authenticateTokenRiotConfig(configuration);
    expect(result.datumCbor).toBe(configuration.datumCbor);
    expect(result.config).toMatchObject({ serviceDivisor: 52n, serviceFee: 1_000_000n, cancellationFee: 5_000_000n });
    expect(result.input.assets).toEqual([{ unit: TOKENRIOT_CONFIG_UNIT, quantity: "1" }]);
  });
  it("reproduces historical seller, royalty, fee and complete NFT value obligations", () => {
    for (const witness of fixture.witnesses.filter(row => row.kind === "buy")) {
      const decoded = decodeTokenRiotRedeemer(witness.redeemerCbor);
      if (decoded?.kind !== "buy") throw new Error("Missing recorded buyer.");
      const plan = planTokenRiotBuy({ order: witness.input, configuration, buyerAddress: tokenRiotPayToAddress(decoded.buyer), validity });
      expect(plan.requiredSigner).toBe(decoded.buyer.payment);
      expect(plan.outputs[0]!.exactLovelace).toBe(true);
      expect(plan.configurationRef).toEqual({ txHash: configuration.txHash, index: configuration.index });
      for (const wanted of plan.outputs) {
        const match = witness.outputs.some(output => output.address === wanted.address && (wanted.exactLovelace ? BigInt(output.lovelace) === wanted.lovelace : BigInt(output.lovelace) >= wanted.lovelace) && wanted.assets.every(asset => output.assets.some(actual => actual.unit === asset.unit && BigInt(actual.quantity) >= BigInt(asset.quantity))));
        expect(match, `Historical ${wanted.label} is underpaid`).toBe(true);
      }
    }
  });
});

describe("Token Riot strict decoding and authenticated dependencies", () => {
  it("keeps owner key stakes and enterprise addresses distinct and rejects script stakes", () => {
    expect(tokenRiotPayToFromAddress(buyerAddress)).toEqual(buyer);
    const enterprise = tokenRiotPayToAddress({ ...buyer, stake: "" });
    expect(enterprise).not.toBe(buyerAddress);
    expect(tokenRiotPayToFromAddress(enterprise)).toEqual({ ...buyer, stake: "" });
    expect(() => tokenRiotPayToFromAddress(ask.input.address)).toThrow();
    expect(() => tokenRiotPayToAddress(buyer, "preview")).toThrow(/mainnet/);
    expect(tokenRiotAddressMatches(ask.input.address)).toBe(true);
    expect(tokenRiotAddressMatches(configuration.address)).toBe(false);
  });
  it("rejects wrong network, inline form, raw datum hash, script and duplicate asset inputs", () => {
    expect(() => authenticateTokenRiotOrder(ask.input, "preview")).toThrow();
    for (const patch of [{ datumType: "hash" }, { datumHash: "00".repeat(32) }, { address: configuration.address }, { txHash: "aa" }, { assets: [...ask.input.assets, ...ask.input.assets] }, { assets: [{ ...ask.input.assets[0]!, quantity: "01" }] }]) expect(() => authenticateTokenRiotOrder({ ...ask.input, ...patch })).toThrow();
    expect(() => authenticateTokenRiotOrder({ ...ask.input, datumCbor: ask.datumCbor + "00", datumHash: undefined })).toThrow();
  });
  it("requires one exact configuration NFT, the correct script and valid complete config data", () => {
    for (const assets of [[], [{ unit: TOKENRIOT_CONFIG_UNIT, quantity: "2" }], [{ unit: "aa".repeat(28), quantity: "1" }], [...configuration.assets, ...configuration.assets]]) expect(() => authenticateTokenRiotConfig({ ...configuration, assets })).toThrow();
    expect(() => authenticateTokenRiotConfig({ ...configuration, address: ask.input.address })).toThrow();
    for (const fee of [c(0, [0n, 1n, 1n]), c(0, [52n, -1n, 1n]), c(1, [52n, 1n, 1n])]) expect(() => authenticateTokenRiotConfig(changedConfig(1, fee))).toThrow();
    expect(() => authenticateTokenRiotConfig(changedConfig(2, c(0, [[hexToBytes(buyer.payment)], 2n, hexToBytes(buyer.payment)])))).toThrow();
  });
  it("distinguishes supported asks/offers from auctioning, bidding and malformed royalties", () => {
    expect(decodeTokenRiotDatum(syntheticOffer().datumCbor)?.kind).toBe("offer");
    const original = datum(ask.datumCbor);
    for (const tag of [1, 3, 4]) expect(parseTokenRiotDatum(c(tag, [...original.fields]))).toBeNull();
    expect(decodeTokenRiotDatum(changedAsk(3, c(0, [[tokenRiotPayToData(buyer)], []])).datumCbor)).toBeNull();
    expect(decodeTokenRiotDatum(changedAsk(3, c(0, [[tokenRiotPayToData(buyer), tokenRiotPayToData(buyer)], [1n, 2n]])).datumCbor)).toBeNull();
    expect(decodeTokenRiotDatum(changedAsk(2, c(0, [20n, 10n])).datumCbor)).toBeNull();
    expect(decodeTokenRiotConfig("d87980")).toBeNull();
    expect(decodeTokenRiotDatum(ask.datumCbor + "00")).toBeNull();
    expect(decodeTokenRiotConfig(configuration.datumCbor + "00")).toBeNull();
  });
  it("does not interpret unsupported redeemers as cancellation or buying", () => {
    expect(decodeTokenRiotRedeemer(Data.toCBORHex(c(1, [])))).toBeNull();
    expect(decodeTokenRiotRedeemer(Data.toCBORHex(c(8, [])))).toBeNull();
    const wire = Data.toCBORHex(tokenRiotRedeemer.acceptOffer({ txHash: "ab".repeat(32), index: 2 }));
    expect(wire.startsWith("d90500")).toBe(true);
    expect(decodeTokenRiotRedeemer(wire)).toEqual({ kind: "acceptOffer", offer: { txHash: "ab".repeat(32), index: 2 } });
  });
});

describe("Token Riot bounded ADA settlement and time rules", () => {
  it("uses integer division, additional fixed royalties and full source escrow delivery", () => {
    const price = 104_000_053n, input = changedAsk(1, c(0, [new Uint8Array(), new Uint8Array(), price, 0n]));
    const plan = planTokenRiotBuy({ order: input, configuration, buyerAddress, validity });
    expect(plan.price).toBe(price);
    expect(plan.venueFeeLovelace).toBe(2_000_001n);
    expect(plan.outputs[0]).toMatchObject({ lovelace: price, exactLovelace: true });
    expect(plan.outputs[1]).toMatchObject({ lovelace: BigInt(ask.input.lovelace), assets: ask.input.assets });
    const withRoyalty = planTokenRiotBuy({ order: royaltyAsk.input, configuration, buyerAddress, validity });
    expect(withRoyalty.price).toBe(3_868_000n);
    expect(withRoyalty.royaltyLovelace).toBe(132_000n);
    expect(withRoyalty.venueFeeLovelace).toBe(1_000_000n);
  });
  it("rejects token prices, wildcard payment, zero price, bundles and wrong quantity", () => {
    for (const payment of [c(0, [hexToBytes("aa".repeat(28)), new Uint8Array(), 1n, 0n]), c(0, [new Uint8Array(), new Uint8Array(), 1n, 1n]), c(0, [new Uint8Array(), new Uint8Array(), 0n, 0n])]) expect(() => planTokenRiotBuy({ order: changedAsk(1, payment), configuration, buyerAddress, validity })).toThrow();
    for (const assets of [[], [{ ...ask.input.assets[0]!, quantity: "2" }], [...ask.input.assets, { unit: "bb".repeat(28), quantity: "1" }]]) expect(() => planTokenRiotBuy({ order: { ...ask.input, assets }, configuration, buyerAddress, validity })).toThrow();
  });
  it("tests closed lock boundaries against exclusive ledger upper validity", () => {
    const lock = { start: 100n, end: 200n };
    expect(tokenRiotOutsideTimeLock(lock, { from: 1n, until: 100n })).toBe(true);
    expect(tokenRiotOutsideTimeLock(lock, { from: 1n, until: 101n })).toBe(false);
    expect(tokenRiotOutsideTimeLock(lock, { from: 200n, until: 201n })).toBe(false);
    expect(tokenRiotOutsideTimeLock(lock, { from: 201n, until: 202n })).toBe(true);
    expect(() => tokenRiotOutsideTimeLock(lock, { from: 201n, until: 201n })).toThrow();
    const locked = changedAsk(2, c(0, [validity.from - 1n, validity.until + 1n]));
    expect(() => planTokenRiotBuy({ order: locked, configuration, buyerAddress, validity })).toThrow(/timelocked/);
  });
  it("returns the complete removed input to its original full owner address without config fees", () => {
    const owner = authenticateTokenRiotOrder(removal.input).datum.owner;
    const plan = planTokenRiotRemove({ order: removal.input, walletAddress: tokenRiotPayToAddress({ ...owner, stake: "" }), validity });
    expect(plan.configurationRef).toBeNull();
    expect(plan.venueFeeLovelace).toBe(0n);
    expect(plan.outputs).toEqual([{ address: tokenRiotPayToAddress(owner), lovelace: BigInt(removal.input.lovelace), assets: removal.input.assets, label: "Order returned", exactLovelace: false }]);
    expect(() => planTokenRiotRemove({ order: removal.input, walletAddress: buyerAddress, validity })).toThrow(/owner/);
    const seller = tokenRiotPayToAddress(authenticateTokenRiotOrder(ask.input).datum.owner);
    expect(() => planTokenRiotBuy({ order: ask.input, configuration, buyerAddress: seller, validity })).toThrow(/own listing/);
  });
  it("rejects additional wallet inline inputs and different full script staking variants", () => {
    expect(() => assertTokenRiotInputComposition([ask.input, { address: buyerAddress, datumType: "inline" }], ask.input.address, 1)).toThrow();
    expect(() => assertTokenRiotInputComposition([ask.input, { ...ask.input, address: "addr1wyu8w45g3uqpdk7d7ksaw7qk4j58uenqqgr4eu3zrfsje0cu7alse" }], ask.input.address, 2)).toThrow();
    expect(() => assertTokenRiotInputComposition([ask.input, { address: buyerAddress, datumType: "none" }], ask.input.address, 1)).not.toThrow();
  });
});

describe("Token Riot source-defined existing offer pairs (capability remains separately gated)", () => {
  it("binds both outrefs, returns both complete values and charges only the config flat fee", () => {
    const offer = syntheticOffer(), seller = authenticateTokenRiotOrder(ask.input).datum.owner;
    const plan = planTokenRiotAcceptOffer({ ask: ask.input, offer, configuration, walletAddress: tokenRiotPayToAddress(seller), validity });
    expect(plan.spends.map(spend => spend.redeemer.index)).toEqual([7n, 4n]);
    expect(plan.outputs[0]!.lovelace).toBe(100_000_000n);
    expect(plan.outputs[1]).toMatchObject({ address: buyerAddress, lovelace: BigInt(ask.input.lovelace), assets: ask.input.assets });
    expect(plan.venueFeeLovelace).toBe(1_000_000n);
    expect(plan.royaltyLovelace).toBe(0n);
  });
  it("rejects stale target, stay-in-contract flag, signer, address, self-fill and asset-bearing forms", () => {
    const seller = authenticateTokenRiotOrder(ask.input).datum.owner, walletAddress = tokenRiotPayToAddress(seller), offer = syntheticOffer();
    for (const invalid of [syntheticOffer({}, 0n), syntheticOffer({}, 1n, seller), { ...offer, address: "addr1wyu8w45g3uqpdk7d7ksaw7qk4j58uenqqgr4eu3zrfsje0cu7alse" }, { ...offer, assets: ask.input.assets }]) expect(() => planTokenRiotAcceptOffer({ ask: ask.input, offer: invalid, configuration, walletAddress, validity })).toThrow();
    expect(() => planTokenRiotAcceptOffer({ ask: { ...ask.input, index: ask.input.index + 1 }, offer, configuration, walletAddress, validity })).toThrow(/exact live ask/);
    expect(() => planTokenRiotAcceptOffer({ ask: ask.input, offer, configuration, walletAddress: buyerAddress, validity })).toThrow(/signature/);
  });
  it("cancels only an existing owner's ADA Offering with the full escrow refund", () => {
    const offer = syntheticOffer(), plan = planTokenRiotRemove({ order: offer, walletAddress: buyerAddress, validity });
    expect(plan.kind).toBe("cancelOffer");
    expect(plan.outputs[0]).toMatchObject({ address: buyerAddress, lovelace: 100_000_000n });
    expect(plan.spends[0]!.redeemer.index).toBe(0n);
    expect(plan.configurationRef).toBeNull();
  });
});
