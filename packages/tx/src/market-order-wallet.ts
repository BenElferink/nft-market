import { Address, Assets, CBOR, KeyHash, TransactionHash, TransactionInput, TxOut } from "@evolution-sdk/evolution";
import type { MarketOrderManifest, MarketPaymentSelection } from "@aggro/types";
import { cborForSemanticRead } from "./cbor-slices.ts";
import { resolveMarketOrderPayments } from "./market-order-manifest.ts";
export type MarketOrderWalletValue = {
    lovelace: string;
    assets: Array<{
        unit: string;
        quantity: string;
    }>;
};
const maximum = 0xffffffffffffffffn;
const unitPattern = /^[a-f0-9]{56}(?:[a-f0-9]{2}){0,32}$/;
/** Fresh CIP-30 data is a quantity hint. Source/ownership is resolved again by
 * the normal browser builder and independent private final-body validator. */
export function marketOrderWalletValue(cbors: readonly string[], wallet: {
    changeAddress: string;
    addresses: readonly string[];
}): MarketOrderWalletValue {
    if (!Array.isArray(cbors) || cbors.length > 5000 || wallet.addresses.length > 200)
        throw new Error("Wallet Value response exceeds safe limits.");
    const keys = new Set([wallet.changeAddress, ...wallet.addresses].map(a => {
        const address = Address.fromBech32(a);
        if (address.networkId !== 1 || address.paymentCredential._tag !== "KeyHash")
            throw new Error("A mainnet payment-key wallet is required.");
        return KeyHash.toHex(address.paymentCredential);
    }));
    const quantities = new Map<string, bigint>(), seen = new Set<string>();
    let coins = 0n, bytes = 0;
    for (const hex of cbors) {
        if (typeof hex !== "string" || !hex.length || hex.length > 65536 || hex.length % 2 || !/^[a-f0-9]+$/i.test(hex) || (bytes += hex.length / 2) > 4000000)
            throw new Error("Malformed or oversized wallet UTxO.");
        const pair = CBOR.fromCBORHex(cborForSemanticRead(hex));
        if (!Array.isArray(pair) || pair.length !== 2)
            throw new Error("Malformed wallet UTxO pair.");
        const input = TransactionInput.fromCBORBytes(CBOR.toCBORBytes(pair[0]!)), output = TxOut.fromCBORBytes(CBOR.toCBORBytes(pair[1]!));
        const ref = `${TransactionHash.toHex(input.transactionId)}#${input.index}`;
        if (input.index < 0n || input.index > 65535n || seen.has(ref))
            throw new Error("Duplicate or invalid wallet UTxO reference.");
        seen.add(ref);
        if (output.address.networkId !== 1 || output.address.paymentCredential._tag !== "KeyHash" || !keys.has(KeyHash.toHex(output.address.paymentCredential)) || output.datumOption || output.scriptRef)
            continue;
        const ada = Assets.lovelaceOf(output.assets), units = Assets.getUnits(output.assets).filter(u => u !== "lovelace");
        if (ada <= 0n || ada > maximum || units.length > 256)
            throw new Error("Malformed ordinary wallet Value.");
        coins += ada;
        for (const unit of units) {
            const q = Assets.getByUnit(output.assets, unit);
            if (!unitPattern.test(unit) || q <= 0n || q > maximum)
                throw new Error("Malformed wallet raw quantity.");
            quantities.set(unit, (quantities.get(unit) ?? 0n) + q);
        }
    }
    return { lovelace: coins.toString(), assets: [...quantities].sort(([a], [b]) => a.localeCompare(b)).map(([unit, quantity]) => ({ unit, quantity: quantity.toString() })) };
}
/** Named targets and wildcards across every recipient consume the same wallet
 * balance. Presence alone never proves enough fungible quantity. */
export function marketOrderFundingStatus(order: MarketOrderManifest, selected: readonly MarketPaymentSelection[], value: MarketOrderWalletValue): {
    ready: boolean;
    error?: string;
} {
    try {
        const payments = resolveMarketOrderPayments(order, selected), required = new Map<string, bigint>();
        for (const p of payments)
            for (const a of p.value.assets ?? [])
                required.set(a.unit, (required.get(a.unit) ?? 0n) + BigInt(a.quantity));
        const owned = new Map(value.assets.map(a => [a.unit, BigInt(a.quantity)]));
        if (BigInt(value.lovelace) <= 0n)
            return { ready: false, error: "This wallet has no ordinary ADA funding for network fees and output minimums." };
        if ([...required].some(([unit, q]) => (owned.get(unit) ?? 0n) < q))
            return { ready: false, error: "This wallet does not hold every requested raw quantity, including additional wildcard quantities." };
        return { ready: true };
    }
    catch (error) {
        return { ready: false, error: error instanceof Error ? error.message : "Choose every requested wildcard payment." };
    }
}
