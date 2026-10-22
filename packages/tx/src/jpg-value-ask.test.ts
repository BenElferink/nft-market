import { Assets, Data, DatumHash, ScriptHash } from "@evolution-sdk/evolution";
import { describe, expect, it } from "vitest";
import { JPG_V2_HASH, plutusAddress } from "./jpg-market.ts";
import { addressFromPaymentStake, scriptAddressFromHash } from "./scripts.ts";
import { hexToBytes } from "./hex.ts";
import { jpgValueAskPresentation, parseJpgValueAsk, planJpgValueAsk, type JpgValueSource } from "./jpg-value-ask.ts";
const owner = "11".repeat(28), buyer = addressFromPaymentStake("77".repeat(28), "66".repeat(28), "mainnet"), unit = "33".repeat(28) + "44", payment = "aa".repeat(28);
const c = (...fields: Data.Data[]) => new Data.Constr({ index: 0n, fields });
function source(mixed = false, mutate?: (f: Data.Data[]) => void): JpgValueSource {
    const value = (quantity: bigint, ada = 0n) => new Map<Data.Data, Data.Data>([[hexToBytes(payment), c(0n, new Map([[new Uint8Array(), quantity]]))], ...(ada > 0n ? [[new Uint8Array(), c(0n, new Map([[new Uint8Array(), ada]]))] as [
                Data.Data,
                Data.Data
            ]] : [])]);
    const datumFields: Data.Data[] = [hexToBytes(owner), [c(plutusAddress(addressFromPaymentStake(owner, "33".repeat(28), "mainnet")), value(9007199254740993n, mixed ? 7000000n : 0n)), c(plutusAddress(addressFromPaymentStake("22".repeat(28), null, "mainnet")), value(7n))]];
    mutate?.(datumFields);
    const datum = c(...datumFields);
    const raw = Data.toCBORHex(datum);
    return { network: "mainnet", sourceAddress: scriptAddressFromHash(ScriptHash.fromHex(JPG_V2_HASH), "mainnet"), sourceRef: { txHash: "88".repeat(32), index: 1 }, datumType: "hash", datumCbor: raw, datumHash: DatumHash.toHex(Data.toDatumHash(datum)), inputLovelace: 500000n, inputAssets: [{ unit, quantity: "1" }] };
}
describe("JPG V2 exact native/mixed ask", () => {
    it.each([false, true])("retains exact raw prices and separates minimum funding (mixed=%s)", mixed => {
        const input = source(mixed), ask = parseJpgValueAsk(input), plan = planJpgValueAsk(input, buyer, { coinsPerUtxoByte: 4310n } as Parameters<typeof planJpgValueAsk>[2]);
        expect(ask.price).toBe(mixed ? 7000000n : 0n);
        expect(ask.priceAssets).toEqual([{ unit: payment, quantity: "9007199254741000" }]);
        expect(ask.nativePrice !== undefined).toBe(!mixed);
        expect(Assets.getByUnit(plan.nftOutput!.assets, unit)).toBe(1n);
        expect(plan.deposit).toBeGreaterThanOrEqual(input.inputLovelace);
        expect(plan.minimumFunding).toBeGreaterThan(0n);
        expect(plan.funding).toBe(ask.price + plan.minimumFunding + plan.nftDeposit);
        const rows = jpgValueAskPresentation(plan), debits = rows.filter(p => p.side === "debit").reduce((n, p) => n + BigInt(p.lovelace), 0n);
        expect(debits).toBe(plan.funding);
        expect(rows.filter(p => p.assets?.length).flatMap(p => p.assets!)).toEqual(ask.payouts.flatMap(p => p.assets));
    });
    it("allows original inline sources while authenticating hashed preimages", () => { const input = source(); expect(parseJpgValueAsk({ ...input, datumType: "inline", datumHash: undefined }).priceAssets).toEqual(parseJpgValueAsk(input).priceAssets); expect(() => parseJpgValueAsk({ ...input, datumHash: "00".repeat(32) })).toThrow(); });
    it.each(["network", "profile", "ref", "index", "bundle", "quantity", "source-script", "source-ada", "wildcard", "negative", "duplicate", "source-nft", "no-owner"])("rejects %s ambiguity", scenario => {
        let input = source(false, f => {
            const rows = f[1] as Data.Data[], row = rows[0] as Data.Constr, map = row.fields[1] as Map<Data.Data, Data.Data>, tuple = [...map.values()][0] as Data.Constr;
            if (scenario === "wildcard")
                map.set([...map.keys()][0]!, c(1n, tuple.fields[1]!));
            if (scenario === "negative")
                map.set([...map.keys()][0]!, c(0n, new Map([[new Uint8Array(), -1n]])));
            if (scenario === "duplicate")
                map.set(hexToBytes(payment), c(0n, new Map([[new Uint8Array(), 1n]])));
            if (scenario === "source-nft") {
                map.clear();
                map.set(hexToBytes(unit.slice(0, 56)), c(0n, new Map([[hexToBytes(unit.slice(56)), 1n]])));
            }
            if (scenario === "no-owner")
                rows[0] = c(plutusAddress(addressFromPaymentStake("22".repeat(28), null, "mainnet")), row.fields[1]!);
        });
        if (scenario === "network")
            input = { ...input, network: "preprod" };
        if (scenario === "profile")
            input = { ...input, sourceAddress: scriptAddressFromHash(ScriptHash.fromHex("44".repeat(28)), "mainnet") };
        if (scenario === "ref")
            input = { ...input, sourceRef: { ...input.sourceRef, txHash: "wrong" } };
        if (scenario === "index")
            input = { ...input, sourceRef: { ...input.sourceRef, index: 65536 } };
        if (scenario === "bundle")
            input = { ...input, inputAssets: [...input.inputAssets, { unit: payment, quantity: "2" }] };
        if (scenario === "quantity")
            input = { ...input, inputAssets: [{ unit, quantity: "2" }] };
        if (scenario === "source-script")
            input = { ...input, referenceScript: {} };
        if (scenario === "source-ada")
            input = { ...input, inputLovelace: 0n };
        expect(() => parseJpgValueAsk(input)).toThrow();
    });
    it("rejects self buys and buyer payout aliases", () => {
        const input = source();
        for (const key of [owner, "22".repeat(28)])
            expect(() => planJpgValueAsk(input, addressFromPaymentStake(key, null, "mainnet"), { coinsPerUtxoByte: 4310n } as Parameters<typeof planJpgValueAsk>[2])).toThrow();
    });
    it.each([1n, 0x8000000000000000n, 0xffffffffffffffffn])("keeps exact positive uint64 native quantity %s", quantity => {
        const input = source(false, f => { f[1] = [c(plutusAddress(addressFromPaymentStake(owner, "33".repeat(28), "mainnet")), new Map([[hexToBytes(payment), c(0n, new Map([[new Uint8Array(), quantity]]))]]))]; });
        const ask = parseJpgValueAsk(input), plan = planJpgValueAsk(input, buyer, { coinsPerUtxoByte: 4310n } as Parameters<typeof planJpgValueAsk>[2]);
        expect(ask.price).toBe(0n);
        expect(ask.priceAssets).toEqual([{ unit: payment, quantity: quantity.toString() }]);
        expect(ask.nativePrice?.quantity).toBe(quantity.toString());
        expect(Assets.getByUnit(plan.outputs[0]!.assets, payment)).toBe(quantity);
    });
    it.each(["quantity-overflow", "aggregate-overflow", "source-ada-overflow"])("rejects %s before native payment planning", scenario => {
        let input = source(false, f => {
            const value = (q: bigint) => new Map<Data.Data, Data.Data>([[hexToBytes(payment), c(0n, new Map([[new Uint8Array(), q]]))]]);
            const rows: Data.Data[] = [c(plutusAddress(addressFromPaymentStake(owner, null, "mainnet")), value(scenario === "quantity-overflow" ? 1n << 64n : 0xffffffffffffffffn))];
            if (scenario === "aggregate-overflow")
                rows.push(c(plutusAddress(addressFromPaymentStake("22".repeat(28), null, "mainnet")), value(1n)));
            f[1] = rows;
        });
        if (scenario === "source-ada-overflow")
            input = { ...input, inputLovelace: 1n << 64n };
        expect(() => planJpgValueAsk(input, buyer, { coinsPerUtxoByte: 4310n } as Parameters<typeof planJpgValueAsk>[2])).toThrow();
    });
});
