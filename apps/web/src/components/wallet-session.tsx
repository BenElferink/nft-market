"use client";

/**
 * CIP-30 connect via Weld. Cardano only.
 *
 * Bitcoin / Dogecoin cannot sign through `window.cardano` (Ed25519 vs
 * secp256k1; no PSBT API). Those desks use `connectDrawerMode` + a
 * native connector when they go live.
 */

import { useExtensions, useWallet } from "@ada-anvil/weld/react";
import type { ChainId, TxIntent } from "@aggro/types";
import {
  CHAIN_LABEL,
  CONNECTOR_FOR_CHAIN,
  DEFAULT_CHAIN,
  connectDrawerMode,
  isChainLive,
} from "@aggro/types";
import type { Cip30NetworkId } from "@aggro/tx";
import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from "react";
import { createPortal } from "react-dom";
import Link from "next/link";
import { WalletGlyphMark } from "@/components/brand-marks";
import { MediaImage } from "@/components/media-image";
import { Drawer } from "@/components/drawer";
import { ConnectChainPicker } from "@/components/chain-filter";
import {
  useDisplayedWallets,
  type DisplayedWallet,
} from "@/lib/use-displayed-wallets";
import { evaluateSubmit, type SubmitIntentResult } from "@/lib/submit-intent";
import { shortAddr, walletPath } from "@/lib/address";
import { cardanoHexToBech32, stakeAddressFrom } from "@/lib/cardano-address";
import { EMPTY_HELD_UNITS, nftUnitsFromBalance } from "@/lib/wallet-balance";
import { useClientReady } from "@/lib/use-client-ready";

type WalletSession = {
  open: boolean;
  openConnect: (opts?: { chain?: ChainId }) => void;
  closeConnect: () => void;
  connectWallet: (wallet: DisplayedWallet) => Promise<void>;
  isConnected: boolean;
  isConnecting: boolean;
  connectedChain: ChainId | null;
  networkId: Cip30NetworkId | null;
  address: string | null;
  stakeAddress: string | null;
  addresses: string[];
  /** NFT units currently in this CIP-30 balance. Listed NFTs are not included. */
  heldUnits: ReadonlySet<string>;
  displayName: string | null;
  disconnect: () => void;
  submitIntent: (intent: TxIntent) => Promise<SubmitIntentResult>;
  signPayload: (message: string) => Promise<{ signature: string; key: string }>;
  /** Chain the connect drawer is targeting. CIP-30 list only when this is live Cardano. */
  connectTarget: ChainId;
  setConnectTarget: (chain: ChainId) => void;
};

const WalletSessionContext = createContext<WalletSession | null>(null);

const GUEST: WalletSession = {
  open: false,
  openConnect: () => {},
  closeConnect: () => {},
  connectWallet: async () => {},
  isConnected: false,
  isConnecting: false,
  connectedChain: null,
  networkId: null,
  address: null,
  stakeAddress: null,
  addresses: [],
  heldUnits: EMPTY_HELD_UNITS,
  displayName: null,
  disconnect: () => {},
  submitIntent: async () => ({ status: "need-wallet" }),
  signPayload: async () => {
    throw new Error("Connect the collection owner wallet.");
  },
  connectTarget: DEFAULT_CHAIN,
  setConnectTarget: () => {},
};

export function useWalletSession(): WalletSession {
  return useContext(WalletSessionContext) ?? GUEST;
}

export function MockWalletSession({
  address = null,
  chain = null,
  networkId = null,
  stakeAddress = null,
  addresses,
  heldUnits,
  submitIntent,
  signPayload,
  children,
}: {
  address?: string | null;
  chain?: ChainId | null;
  networkId?: Cip30NetworkId | null;
  stakeAddress?: string | null;
  addresses?: string[];
  heldUnits?: readonly string[];
  submitIntent?: WalletSession["submitIntent"];
  signPayload?: WalletSession["signPayload"];
  children: ReactNode;
}) {
  const [open, setOpen] = useState(false);
  const [connectTarget, setConnectTarget] = useState<ChainId>(chain ?? DEFAULT_CHAIN);
  const heldKey = heldUnits?.join("\n") ?? "";
  const held = useMemo(
    () => (heldKey ? new Set(heldKey.split("\n").map((unit) => unit.toLowerCase())) : EMPTY_HELD_UNITS),
    [heldKey],
  );
  const value = useMemo<WalletSession>(() => {
    const payment = addresses ?? (address ? [address] : []);
    const stake = stakeAddress ?? (address ? stakeAddressFrom(address) : null);
    return {
      ...GUEST,
      heldUnits: held,
      open,
      openConnect: (opts) => {
        if (opts?.chain) setConnectTarget(opts.chain);
        setOpen(true);
      },
      closeConnect: () => setOpen(false),
      isConnected: Boolean(address),
      connectedChain: chain,
      networkId,
      address,
      stakeAddress: stake,
      addresses: payment,
      displayName: address ? "Test wallet" : null,
      connectTarget,
      setConnectTarget,
      submitIntent:
        submitIntent ??
        (async (intent) =>
          evaluateSubmit({
            intent,
            connected: Boolean(address),
            address,
            networkId,
            addresses: payment,
            stakeAddress: stake,
          })),
      signPayload:
        signPayload ??
        (async () => {
          throw new Error("Connect the collection owner wallet.");
        }),
    };
  }, [address, addresses, chain, connectTarget, held, networkId, open, signPayload, stakeAddress, submitIntent]);
  return (
    <WalletSessionContext.Provider value={value}>
      {children}
    </WalletSessionContext.Provider>
  );
}

export function WalletSessionProvider({ children }: { children: ReactNode }) {
  const cardano = useWallet();
  const clientReady = useClientReady();
  const [open, setOpen] = useState(false);
  const [connectTarget, setConnectTarget] = useState<ChainId>(DEFAULT_CHAIN);
  const [cip30Addresses, setCip30Addresses] = useState<{ change: string; addresses: string[] } | null>(null);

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
      if (!isChainLive(wallet.chain) || wallet.connector !== "cip30") return;
      await cardano.connect(wallet.key);
      closeConnect();
    },
    [cardano, closeConnect],
  );

  useEffect(() => {
    if (!cardano.isConnected) return;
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
          for (const hex of [...used, ...unused].slice(0, 200)) {
            const bech = cardanoHexToBech32(hex);
            if (bech && !bech.startsWith("stake")) found.add(bech);
          }
        }
      } catch {
        // Keep the change address. Unused HD addresses are infinite; CIP-30 is the only safe set.
      }
      if (!cancelled) setCip30Addresses({ change, addresses: [...found] });
    })();
    return () => {
      cancelled = true;
    };
  }, [cardano.isConnected, cardano.changeAddressBech32, cardano.handler]);

  const sessionSlice = useMemo(() => {
    if (clientReady && cardano.isConnected) {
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

  const submitIntent = useCallback(
    async (intent: TxIntent) => {
      const api = cardano.handler?.enabledApi;
      return evaluateSubmit({
        intent,
        connected: sessionSlice.isConnected,
        address: sessionSlice.address,
        networkId: sessionSlice.networkId,
        addresses: sessionSlice.addresses,
        stakeAddress: sessionSlice.stakeAddress,
        walletApi: api
          ? {
              signTx: (tx, partial) => api.signTx(tx, partial ?? true),
              submitTx: (tx) => api.submitTx(tx),
            }
          : null,
      });
    },
    [cardano.handler, sessionSlice],
  );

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

  const value = useMemo<WalletSession>(
    () => ({
      open,
      openConnect,
      closeConnect,
      connectWallet,
      isConnecting: clientReady && Boolean(cardano.isConnecting),
      disconnect,
      submitIntent,
      signPayload,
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
      signPayload,
      connectTarget,
      setConnectTarget,
      sessionSlice,
      heldUnits,
    ],
  );

  return (
    <WalletSessionContext.Provider value={value}>
      {children}
      <WalletConnectDrawer />
    </WalletSessionContext.Provider>
  );
}

export function WalletIcon({ src }: { src?: string }) {
  const [failed, setFailed] = useState(false);
  const box =
    "relative h-10 w-10 shrink-0 overflow-hidden rounded-xl border border-border bg-background";
  if (!src || failed) {
    return (
      <span className={`flex items-center justify-center ${box}`}>
        <WalletGlyphMark className="h-6 w-6" />
      </span>
    );
  }
  return (
    <span data-testid="wallet-icon" className={box}>
      <MediaImage src={src} alt="" className="h-full w-full object-cover" onError={() => setFailed(true)} />
    </span>
  );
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
  const kicker = CHAIN_LABEL[target];

  return (
    <Drawer
      open={session.open}
      onClose={session.closeConnect}
      title="Connect wallet"
      kicker={kicker}
      testId="wallet-modal"
      elevated
    >
      <ConnectChainPicker target={target} onSelect={session.setConnectTarget} />
      {mode !== "cip30" ? (
        <p data-testid="wallet-native-needed" className="text-sm text-muted">
          {mode === "chain-soon"
            ? `${kicker} trading is coming soon.`
            : `${kicker} needs a native ${CONNECTOR_FOR_CHAIN[target]} wallet. A Cardano CIP-30 wallet cannot sign that chain.`}
        </p>
      ) : (
        <ul className="space-y-0.5">
          {wallets.map((info) => {
          const checking = isLoading;
          const present = !checking && info.present;
          const rowClass =
            "flex w-full items-center gap-3 rounded-xl px-3 py-2.5 text-left transition-colors hover:bg-background";
          const glyph = <WalletIcon src={info.icon} />;
          const status = checking ? (
            <span className="text-xs text-muted">Checking</span>
          ) : present ? (
            <span
              data-testid="wallet-detected"
              className="rounded-full bg-accent px-2 py-0.5 text-xs font-medium text-accent-ink"
            >
              Detected
            </span>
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
                  className={rowClass}
                  onClick={() => {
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

export function WalletButton() {
  const session = useWalletSession();
  const [menu, setMenu] = useState(false);
  const wrapRef = useRef<HTMLDivElement>(null);
  const menuRef = useRef<HTMLDivElement>(null);
  const [menuPos, setMenuPos] = useState<{ top: number; right: number } | null>(null);

  const placeMenu = useCallback(() => {
    const node = wrapRef.current;
    if (!node) return;
    const box = node.getBoundingClientRect();
    setMenuPos({
      top: box.bottom + 6,
      right: Math.max(8, window.innerWidth - box.right),
    });
  }, []);

  useEffect(() => {
    if (!menu) return;
    placeMenu();
    const onDoc = (event: MouseEvent) => {
      const target = event.target as Node;
      if (wrapRef.current?.contains(target) || menuRef.current?.contains(target)) return;
      setMenu(false);
    };
    const onKey = (event: KeyboardEvent) => {
      if (event.key === "Escape") setMenu(false);
    };
    document.addEventListener("mousedown", onDoc);
    window.addEventListener("keydown", onKey);
    window.addEventListener("resize", placeMenu);
    window.addEventListener("scroll", placeMenu, true);
    return () => {
      document.removeEventListener("mousedown", onDoc);
      window.removeEventListener("keydown", onKey);
      window.removeEventListener("resize", placeMenu);
      window.removeEventListener("scroll", placeMenu, true);
    };
  }, [menu, placeMenu]);

  if (session.isConnected) {
    return (
      <div ref={wrapRef} className="relative z-[1]">
        <button
          type="button"
          data-testid="wallet-button"
          className="header-control btn-ghost h-9 rounded-full px-3 text-sm"
          aria-expanded={menu}
          aria-haspopup="menu"
          onClick={() => {
            if (menu) {
              setMenu(false);
              return;
            }
            placeMenu();
            setMenu(true);
          }}
        >
          <span className="header-wallet-dot inline-block h-2 w-2 rounded-full bg-cardano pulse-dot" />
          {session.displayName} • {shortAddr(session.address ?? "")}
        </button>
        {menu && menuPos
          ? createPortal(
              <div
                ref={menuRef}
                data-testid="wallet-menu"
                role="menu"
                style={{ top: menuPos.top, right: menuPos.right }}
                className="glass-strong fixed z-[90] min-w-[11rem] overflow-hidden rounded-2xl py-1 shadow-lg"
              >
                <div className="animate-pop">
                  <Link
                    href={
                      session.stakeAddress
                        ? walletPath(session.stakeAddress)
                        : session.address
                          ? walletPath(session.address)
                          : "/inventory"
                    }
                    role="menuitem"
                    className="block px-3 py-2 text-sm hover:bg-background/60"
                    onClick={() => setMenu(false)}
                  >
                    Inventory
                  </Link>
                  <Link
                    href="/favorites"
                    role="menuitem"
                    className="block px-3 py-2 text-sm hover:bg-background/60"
                    onClick={() => setMenu(false)}
                  >
                    Favorites
                  </Link>
                  <button
                    type="button"
                    role="menuitem"
                    className="block w-full px-3 py-2 text-left text-sm hover:bg-background/60"
                    onClick={() => {
                      setMenu(false);
                      session.disconnect();
                    }}
                  >
                    Disconnect
                  </button>
                </div>
              </div>,
              document.body,
            )
          : null}
      </div>
    );
  }

  return (
    <button
      type="button"
      data-testid="wallet-button"
      className="header-control btn-primary h-9 rounded-full px-3.5 text-sm"
      onClick={() => session.openConnect()}
      disabled={session.isConnecting ? true : undefined}
    >
      <WalletGlyphMark />
      <span>Connect</span>
    </button>
  );
}
