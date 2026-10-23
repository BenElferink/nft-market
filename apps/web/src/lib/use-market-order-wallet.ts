"use client";
import { useCallback, useLayoutEffect, useRef, useState } from "react";
import { marketOrderWalletValue, type MarketOrderWalletValue } from "@aggro/tx";
import { useWalletSession } from "@/components/wallet-session";
import { connectedNetworkError } from "./listing-access";
import { walletSessionKey } from "./wallet-session-key";
type Snapshot = {
    scope: string;
    sequence: number;
    busy: boolean;
    value: MarketOrderWalletValue | null;
    error?: string;
};
/** Full fresh ordinary CIP-30 quantities for generic payment selection. Each
 * source/provider generation and refresh invalidates previous selections. */
export function useMarketOrderWallet(sourceKey: string) {
    const session = useWalletSession(), key = JSON.stringify([walletSessionKey(session), sourceKey]);
    const [binding, setBinding] = useState({ key, epoch: 0 });
    if (binding.key !== key)
        setBinding({ key, epoch: binding.epoch + 1 });
    const scope = JSON.stringify([binding.key, binding.epoch]), active = useRef("");
    const pending = useRef<{
        scope: string;
        sequence: number;
    } | null>(null), counter = useRef(0);
    const [snapshot, setSnapshot] = useState<Snapshot>({ scope: "", sequence: 0, busy: false, value: null });
    useLayoutEffect(() => { active.current = scope; return () => { active.current = ""; }; }, [scope]);
    const refresh = useCallback(async () => {
        if (pending.current?.scope === scope || !session.isConnected || session.connectedChain !== "cardano" || !session.address || connectedNetworkError(session))
            return;
        const sequence = ++counter.current;
        pending.current = { scope, sequence };
        setSnapshot({ scope, sequence, busy: true, value: null });
        try {
            if (!session.refreshUtxos)
                throw new Error("Reconnect your wallet to load fresh ordinary funding quantities.");
            const rows = await session.refreshUtxos();
            if (active.current !== scope)
                return;
            const value = marketOrderWalletValue(rows, { changeAddress: session.address, addresses: session.addresses });
            setSnapshot({ scope, sequence, busy: false, value });
        }
        catch (cause) {
            if (active.current === scope)
                setSnapshot({ scope, sequence, busy: false, value: null, error: cause instanceof Error ? cause.message : "Wallet quantities could not be loaded." });
        }
        finally {
            if (pending.current?.sequence === sequence)
                pending.current = null;
        }
    }, [scope, session]);
    const current = snapshot.scope === scope;
    return { scope: JSON.stringify([scope, current ? snapshot.sequence : 0]), value: current ? snapshot.value : null, error: current ? snapshot.error : undefined, busy: current && snapshot.busy, refresh };
}
