"use client";
import { Check } from "lucide-react";
import { Badge } from "@/components/badge";
import { useExtensions, useWallet } from "@ada-anvil/weld/react";
import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import { CHAIN_LABEL, DEFAULT_CHAIN, CONNECTOR_FOR_CHAIN, connectDrawerMode, isChainLive, MARKET_IS_LIVE, type ChainId, type TxIntent } from "@aggro/types";
import { discoverConfiguredHolderHints } from "@/lib/configured-holder-discovery";
import type { Cip30NetworkId } from "@aggro/tx";
import { WeldGate } from "@/components/weld-provider";
import { WalletSessionContext, useWalletSession, WalletIcon, type WalletSession } from "@/components/wallet-session";
import { Drawer } from "@/components/drawer";
import { ConnectChainPicker } from "@/components/chain-filter";
import { useDisplayedWallets, type DisplayedWallet } from "@/lib/use-displayed-wallets";
import { submitRegistryTransaction } from "@/lib/registry-submit";
import { evaluateSubmit, type SubmissionObserver } from "@/lib/submit-intent";
import { cardanoBech32ToHex, cardanoHexToBech32, stakeAddressFrom } from "@/lib/cardano-address";
import { EMPTY_HELD_UNITS, nftUnitsFromBalance } from "@/lib/wallet-balance";
import { useClientReady } from "@/lib/use-client-ready";

/** Weld restores the last CIP-30 wallet from these cookies. */
const WELD_WALLET_COOKIES = ["weld_connected-wallet", "weld_connected-change", "weld_connected-stake"] as const;

function releasePersistedWallet(): void {
  if (typeof document === "undefined") return;
  const expired = "Thu, 01 Jan 1970 00:00:00 GMT";
  for (const key of WELD_WALLET_COOKIES) {
    document.cookie = `${key}=; expires=${expired}; path=/`;
  }
}

export default function WalletRuntime(props: { request: { chain: ChainId; id: number }; onSession: (session: WalletSession) => void }) {
  if (!MARKET_IS_LIVE) releasePersistedWallet();
  return <WeldGate><RuntimeSession {...props} /></WeldGate>;
}

function RuntimeSession({ request, onSession }: { request: { chain: ChainId; id: number }; onSession: (session: WalletSession) => void }) {
  const cardano = useWallet();
  const clientReady = useClientReady();
  const [open, setOpen] = useState(request.id > 0);
  const [connectTarget, setConnectTarget] = useState<ChainId>(request.chain);
  const [cip30Addresses, setCip30Addresses] = useState<{ change: string; addresses: string[]; error?: string } | null>(null);
  const [requestId, setRequestId] = useState(request.id);
  if (requestId !== request.id) { setRequestId(request.id); setConnectTarget(request.chain); setOpen(true); }

  const openConnect = useCallback((opts?: { chain?: ChainId }) => {
    setConnectTarget(opts?.chain ?? DEFAULT_CHAIN);
    setOpen(true);
  }, []);

  const closeConnect = useCallback(() => setOpen(false), []);

  const disconnect = useCallback(() => {
    cardano.disconnect();
  }, [cardano]);

  const connectWallet = useCallback(
    async (wallet: DisplayedWallet) => {
      if (!MARKET_IS_LIVE || !isChainLive(wallet.chain) || wallet.connector !== "cip30") return;
      await cardano.connect(wallet.key);
      closeConnect();
    },
    [cardano, closeConnect],
  );

  useEffect(() => {
    if (MARKET_IS_LIVE) return;
    if (!cardano.isConnected && !cardano.isConnecting) return;
    void cardano.disconnect();
  }, [cardano]);

  useEffect(() => {
    if (!MARKET_IS_LIVE || !cardano.isConnected) return;
    const change = cardano.changeAddressBech32;
    const api = cardano.handler?.enabledApi;
    if (!change) return;
    let cancelled = false;
    void (async () => {
      const found = new Set<string>([change]);
      try {
        if (api) {
          const used = await api.getUsedAddresses();
          let unused: string[] = [];
          try {
            unused = await api.getUnusedAddresses();
          } catch {
            unused = [];
          }
          if (used.length + unused.length + 1 > 200) throw new Error("Wallet address limit exceeded.");
          for (const hex of [...used, ...unused]) {
            const bech = cardanoHexToBech32(hex);
            if (bech && !bech.startsWith("stake")) found.add(bech);
          }
        }
      } catch {
        if (!cancelled) setCip30Addresses({ change, addresses: [], error: "Wallet addresses could not be loaded. Reconnect and try again." });
        return;
      }
      if (!cancelled) setCip30Addresses({ change, addresses: [...found] });
    })();
    return () => {
      cancelled = true;
    };
  }, [cardano.isConnected, cardano.changeAddressBech32, cardano.handler]);

  const sessionSlice = useMemo(() => {
    if (MARKET_IS_LIVE && clientReady && cardano.isConnected) {
      const address = cardano.changeAddressBech32;
      const stakeAddress = cardano.stakeAddressBech32 || stakeAddressFrom(address);
      const extra =
        address && cip30Addresses?.change === address ? cip30Addresses.addresses : [];
      const addresses = [...new Set([address, ...extra].filter(Boolean) as string[])];
      return {
        isConnected: true,
        connectedChain: DEFAULT_CHAIN,
        networkId: (cardano.networkId ?? null) as Cip30NetworkId | null,
        address,
        stakeAddress,
        addresses,
        heldUnits: EMPTY_HELD_UNITS,
        displayName: cardano.displayName,
      };
    }
    return {
      isConnected: false,
      connectedChain: null,
      networkId: null,
      address: null,
      stakeAddress: null,
      addresses: [] as string[],
      heldUnits: EMPTY_HELD_UNITS,
      displayName: null,
    };
  }, [cardano, cip30Addresses, clientReady]);
  const heldUnits = useMemo(
    () => (sessionSlice.isConnected ? nftUnitsFromBalance(cardano.balanceDecoded) : EMPTY_HELD_UNITS),
    [sessionSlice.isConnected, cardano.balanceDecoded],
  );

  const walletApi = cardano.handler?.enabledApi;
  const submissionScope = JSON.stringify([sessionSlice.isConnected, sessionSlice.connectedChain, sessionSlice.networkId, sessionSlice.address, sessionSlice.stakeAddress, sessionSlice.addresses]);
  const sessionToken = useMemo(() => ({ scope: submissionScope, api: walletApi }), [submissionScope, walletApi]);
  const liveSubmission = useRef<{ scope: string; api: typeof walletApi } | null>(null);
  useLayoutEffect(() => {
    liveSubmission.current = { scope: submissionScope, api: walletApi };
    return () => { liveSubmission.current = null; };
  }, [submissionScope, walletApi]);

  const submitIntent = useCallback(
    async (intent: TxIntent, observer?: SubmissionObserver) => {
      const api = walletApi;
      const active = liveSubmission.current;
      if (!active || active.scope !== submissionScope || active.api !== api) return { status: "error" as const, message: "The wallet session changed. Review this action again." };
      if (!cip30Addresses || cip30Addresses.change !== sessionSlice.address || cip30Addresses.error) {
        return { status: "error" as const, message: cip30Addresses?.error ?? "Wallet addresses are still loading. Try again shortly." };
      }
      return evaluateSubmit({
        intent,
        connected: sessionSlice.isConnected,
        address: sessionSlice.address,
        networkId: sessionSlice.networkId,
        addresses: sessionSlice.addresses,
        stakeAddress: sessionSlice.stakeAddress,
        isCurrent: () => liveSubmission.current === active,
        observer,
        walletApi: api
          ? {
              signTx: (tx, partial) => api.signTx(tx, partial ?? true),
            }
          : null,
      });
    },
    [walletApi, submissionScope, sessionSlice, cip30Addresses],
  );

  const refreshUtxos = useCallback(async () => {
    const active = liveSubmission.current;
    if (!active || active.scope !== submissionScope || active.api !== walletApi || !walletApi) throw new Error("Reconnect the original wallet to refresh ownership.");
    const rows = await walletApi.getUtxos();
    if (liveSubmission.current !== active) throw new Error("The wallet changed during ownership refresh. Review this action again.");
    return rows ?? [];
  }, [submissionScope, walletApi]);

  const submitRegistry = useCallback<WalletSession["submitRegistry"]>(async (request, reviewedServiceLovelace) => {
    const api = cardano.handler?.enabledApi;
    if (!sessionSlice.isConnected || !api || !cip30Addresses || cip30Addresses.change !== sessionSlice.address || cip30Addresses.error) throw new Error(cip30Addresses?.error ?? "Connect the operator wallet and wait for its addresses to load.");
    return submitRegistryTransaction({ request, reviewedServiceLovelace, ...sessionSlice, signTx: (cbor, partial) => api.signTx(cbor, partial) });
  }, [cardano.handler, sessionSlice, cip30Addresses]);

  const signPayload = useCallback(
    async (message: string) => {
      const api = cardano.handler?.enabledApi as
        | { signData?: (address: string, payload: string) => Promise<{ signature: string; key: string }> }
        | undefined;
      const address = sessionSlice.stakeAddress || sessionSlice.address;
      if (!api?.signData || !address) {
        throw new Error("Connect the collection owner wallet.");
      }
      const payload = [...new TextEncoder().encode(message)]
        .map((byte) => byte.toString(16).padStart(2, "0"))
        .join("");
      return api.signData(address, payload);
    },
    [cardano.handler, sessionSlice.address, sessionSlice.stakeAddress],
  );

  const signLoyaltyData = useCallback(async (address: string, message: string) => {
    const api = cardano.handler?.enabledApi as { signData?: (address: string, payload: string) => Promise<{ signature: string; key: string }> } | undefined;
    if (!api?.signData) throw new Error("This wallet does not support identity proofs. Base fees remain available.");
    const payload = Array.from(new TextEncoder().encode(message), byte => byte.toString(16).padStart(2, "0")).join("");
    return api.signData(cardanoBech32ToHex(address), payload);
  }, [cardano.handler]);
  const discoverHolderHints = useCallback(async (signal?: AbortSignal) => {
    const api = cardano.handler?.enabledApi;
    if (!sessionSlice.isConnected || !api) throw new Error("Connect your wallet to verify holdings.");
    return discoverConfiguredHolderHints(() => api.getUtxos(), signal);
  }, [cardano.handler, sessionSlice.isConnected]);
  const canSignData = Boolean((cardano.handler?.enabledApi as { signData?: unknown } | undefined)?.signData);

  const value = useMemo<WalletSession>(
    () => ({
      open,
      openConnect,
      closeConnect,
      connectWallet,
      isConnecting: clientReady && Boolean(cardano.isConnecting),
      disconnect,
      submitIntent,
      submitRegistry,
      signPayload,
      signLoyaltyData,
      canSignData,
      discoverHolderHints,
      refreshUtxos,
      sessionToken,
      connectTarget,
      setConnectTarget,
      ...sessionSlice,
      heldUnits,
    }),
    [
      open,
      openConnect,
      closeConnect,
      connectWallet,
      clientReady,
      cardano.isConnecting,
      disconnect,
      submitIntent,
      submitRegistry,
      signPayload,
      signLoyaltyData,
      canSignData,
      discoverHolderHints,
      refreshUtxos,
      sessionToken,
      connectTarget,
      setConnectTarget,
      sessionSlice,
      heldUnits,
    ],
  );

  useEffect(() => { onSession(value); }, [value, onSession]);
  return <WalletSessionContext.Provider value={value}><WalletConnectDrawer /></WalletSessionContext.Provider>;
}

function WalletConnectDrawer() {
  const session = useWalletSession();
  const extensions = useExtensions("supportedMap", "isLoading");
  const isLoading = Boolean(extensions.isLoading);
  const installed = useMemo(
    () => new Set([...(extensions.supportedMap ?? new Map()).keys()]),
    [extensions.supportedMap],
  );
  const wallets = useDisplayedWallets(installed);
  const target = session.connectTarget;
  const mode = connectDrawerMode(target);
  const chainLabel = CHAIN_LABEL[target];

  return (
    <Drawer
      open={session.open}
      onClose={session.closeConnect}
      title="Connect wallet"
      testId="wallet-modal"
      elevated
    >
      <ConnectChainPicker target={target} onSelect={session.setConnectTarget} />
      {mode !== "cip30" ? (
        <p data-testid="wallet-native-needed" className="text-sm text-muted">
          {mode === "chain-soon"
            ? `${chainLabel} trading is coming soon.`
            : `${chainLabel} needs a native ${CONNECTOR_FOR_CHAIN[target]} wallet. A Cardano CIP-30 wallet cannot sign that chain.`}
        </p>
      ) : (
        <ul className="space-y-0.5">
          {wallets.map((info) => {
          const checking = isLoading;
          const present = !checking && info.present;
          const connectClosed = !MARKET_IS_LIVE;
          const rowClass =
            "flex min-h-11 w-full items-center gap-3 rounded-[var(--radius-control)] px-3 py-2.5 text-left transition-colors hover:bg-background/50";
          const glyph = <WalletIcon src={info.icon} />;
          const status = checking ? (
            <span className="text-xs text-muted">Checking</span>
          ) : present ? (
            <Badge size="s" variant="accent" icon={<Check className="size-3.5" />}
              data-testid="wallet-detected"
            >
              Detected
            </Badge>
          ) : (
            <span data-testid="wallet-install" className="text-xs">
              Install
            </span>
          );
          if (present) {
            return (
              <li key={info.key}>
                <button
                  type="button"
                  className={`${rowClass} disabled:cursor-not-allowed disabled:opacity-[0.42] disabled:hover:bg-transparent`}
                  disabled={connectClosed}
                  onClick={() => {
                    if (connectClosed) return;
                    void session.connectWallet(info);
                  }}
                >
                  {glyph}
                  <span className="flex-1 font-medium">{info.displayName}</span>
                  {status}
                </button>
              </li>
            );
          }
          return (
            <li key={info.key}>
              {checking ? (
                <div className={`${rowClass} text-muted`}>
                  {glyph}
                  <span className="flex-1">{info.displayName}</span>
                  {status}
                </div>
              ) : (
                <a
                  className={`${rowClass} text-muted`}
                  href={info.website}
                  target="_blank"
                  rel="noreferrer"
                >
                  {glyph}
                  <span className="flex-1">{info.displayName}</span>
                  {status}
                </a>
              )}
            </li>
          );
        })}
        </ul>
      )}
    </Drawer>
  );
}
