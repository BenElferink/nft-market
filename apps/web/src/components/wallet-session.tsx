"use client";

import { writeClipboard } from "@/components/copy-button";
/**
 * CIP-30 connect via Weld. Cardano only.
 *
 * Bitcoin / Dogecoin cannot sign through `window.cardano` (Ed25519 vs
 * secp256k1; no PSBT API). Those desks use `connectDrawerMode` + a
 * native connector when they go live.
 */

import dynamic from "next/dynamic";
import type { components } from "@aggro/api";
import type { ChainId, TxIntent } from "@aggro/types";
import {
  DEFAULT_CHAIN,
  MARKET_IS_LIVE,
} from "@aggro/types";
import type { Cip30NetworkId } from "@aggro/tx";
import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useId,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from "react";
import { createPortal } from "react-dom";
import Link from "next/link";
import { WalletGlyphMark } from "@/components/brand-marks";
import { MediaImage } from "@/components/media-image";
import type { DisplayedWallet } from "@/lib/use-displayed-wallets";
import { evaluateSubmit, type SubmitIntentResult, type SubmissionObserver } from "@/lib/submit-intent";
import { shortAddr, walletPath } from "@/lib/address";
import { stakeAddressFrom } from "@/lib/cardano-address";
import { clearHolderBenefits, watchWalletBenefits } from "@/lib/holder-benefits";
import type { HolderHint } from "@/lib/holder-benefits";
import { loyaltyKey } from "@/lib/loyalty";
import { EMPTY_HELD_UNITS } from "@/lib/wallet-balance";

export type WalletSession = {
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
  submitIntent: (intent: TxIntent, observer?: SubmissionObserver) => Promise<SubmitIntentResult>;
  /** Fresh CIP-30 UTxOs; a cached balance cannot establish recovery ownership. */
  refreshUtxos?: () => Promise<string[]>;
  /** Opaque provider/session generation; never persisted as wallet authority. */
  sessionToken?: object;
  submitRegistry: (request: components["schemas"]["RegistryRequest"], reviewedServiceLovelace?: string) => Promise<{ txHash: string; pending?: boolean }>;
  signLoyaltyData?: (address: string, message: string, expectedIdentity?: string) => Promise<{ signature: string; key: string }>;
  canSignData?: boolean;
  discoverHolderHints?: (signal?: AbortSignal) => Promise<HolderHint[]>;
  signPayload: (message: string) => Promise<{ signature: string; key: string }>;
  /** Chain the connect drawer is targeting. CIP-30 list only when this is live Cardano. */
  connectTarget: ChainId;
  setConnectTarget: (chain: ChainId) => void;
};

export const WalletSessionContext = createContext<WalletSession | null>(null);

const emptyDiscovery = async () => [];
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
  submitRegistry: async () => { throw new Error("Connect the operator wallet."); },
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
  submitRegistry,
  signPayload,
  signLoyaltyData,
  discoverHolderHints,
  refreshUtxos,
  children,
}: {
  address?: string | null;
  chain?: ChainId | null;
  networkId?: Cip30NetworkId | null;
  stakeAddress?: string | null;
  addresses?: string[];
  heldUnits?: readonly string[];
  submitIntent?: WalletSession["submitIntent"];
  submitRegistry?: WalletSession["submitRegistry"];
  signLoyaltyData?: WalletSession["signLoyaltyData"];
  signPayload?: WalletSession["signPayload"];
  discoverHolderHints?: WalletSession["discoverHolderHints"];
  refreshUtxos?: WalletSession["refreshUtxos"];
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
        (async (intent, observer) =>
          evaluateSubmit({
            intent,
            connected: Boolean(address),
            address,
            networkId,
            addresses: payment,
            stakeAddress: stake,
            observer,
          })),
      submitRegistry: submitRegistry ?? GUEST.submitRegistry,
      signLoyaltyData,
      canSignData: Boolean(signLoyaltyData),
      discoverHolderHints: discoverHolderHints ?? emptyDiscovery,
      refreshUtxos,
      signPayload:
        signPayload ??
        (async () => {
          throw new Error("Connect the collection owner wallet.");
        }),
    };
  }, [address, addresses, chain, connectTarget, discoverHolderHints, held, networkId, open, signLoyaltyData, signPayload, stakeAddress, submitIntent, submitRegistry, refreshUtxos]);
  return (
    <WalletSessionContext.Provider value={value}>
      {children}
    </WalletSessionContext.Provider>
  );
}

const WalletRuntime = dynamic(() => import("@/components/wallet-runtime"), { ssr: false });

export function WalletSessionProvider({ children, restoreWallet = false }: { children: ReactNode; restoreWallet?: boolean }) {
  const [request, setRequest] = useState<{ chain: ChainId; id: number } | null>(() => MARKET_IS_LIVE && restoreWallet ? { chain: DEFAULT_CHAIN, id: 0 } : null);
  const [runtime, setRuntime] = useState<WalletSession | null>(null);
  const live = useRef<WalletSession | null>(null);
  const onSession = useCallback((next: WalletSession) => {
    if (!live.current || loyaltyKey(live.current) !== loyaltyKey(next)) clearHolderBenefits();
    live.current = next;
    setRuntime((current) => current && ["open", "isConnected", "isConnecting", "connectedChain", "networkId", "address", "stakeAddress", "displayName", "connectTarget", "canSignData", "sessionToken"].every((key) => current[key as keyof WalletSession] === next[key as keyof WalletSession]) && current.addresses.join("|") === next.addresses.join("|") && [...current.heldUnits].join("|") === [...next.heldUnits].join("|") ? current : next);
  }, []);
  const submitAttempt = useRef(false);
  const submitIntent = useCallback(async (intent: TxIntent, observer?: SubmissionObserver): Promise<SubmitIntentResult> => {
    if (submitAttempt.current) return { status: "error", message: "A transaction is already awaiting wallet confirmation." };
    submitAttempt.current = true;
    try { const active = live.current ?? GUEST; const result = observer ? await active.submitIntent(intent, observer) : await active.submitIntent(intent); if ((result.status === "ok" || result.status === "pending") && result.hash && live.current && loyaltyKey(live.current) === loyaltyKey(active)) watchWalletBenefits(active, result.hash, intent.build?.action === "buy" ? intent.build.listings.map(row => row.asset.policyId) : []); return result; }
    finally { submitAttempt.current = false; }
  }, []);
  const refreshUtxos = useCallback(async () => {
    const active = live.current;
    if (!active?.refreshUtxos) throw new Error("Reconnect your wallet to refresh the recovered output.");
    const rows = await active.refreshUtxos();
    if (!live.current || live.current.sessionToken !== active.sessionToken || loyaltyKey(live.current) !== loyaltyKey(active)) throw new Error("The wallet changed during ownership refresh. Review this action again.");
    return rows;
  }, []);
  const submitRegistry = useCallback(async (request: components["schemas"]["RegistryRequest"], reviewedServiceLovelace?: string) => {
    if (submitAttempt.current) throw new Error("A signature is already awaiting wallet confirmation.");
    submitAttempt.current = true;
    try { const active = live.current ?? GUEST; const result = await active.submitRegistry(request, reviewedServiceLovelace); if (live.current && loyaltyKey(live.current) === loyaltyKey(active)) watchWalletBenefits(active, result.txHash); return result; }
    finally { submitAttempt.current = false; }
  }, []);
  const signPayload = useCallback(async (message: string) => {
    if (submitAttempt.current) throw new Error("A signature is already awaiting wallet confirmation.");
    submitAttempt.current = true;
    try { return await (live.current?.signPayload(message) ?? GUEST.signPayload(message)); }
    finally { submitAttempt.current = false; }
  }, []);
  const signLoyaltyData = useCallback(async (address: string, message: string, expectedIdentity?: string) => {
    if (submitAttempt.current) throw new Error("A signature is already awaiting wallet confirmation.");
    submitAttempt.current = true;
    try {
      if (!live.current?.signLoyaltyData) throw new Error("This wallet does not support identity proofs.");
      if (expectedIdentity && loyaltyKey(live.current) !== expectedIdentity) throw new Error("The wallet changed. Verify the current wallet again.");
      return await live.current.signLoyaltyData(address, message, expectedIdentity);
    } finally { submitAttempt.current = false; }
  }, []);
  const openConnect = useCallback((opts?: { chain?: ChainId }) => {
    setRequest((current) => ({ chain: opts?.chain ?? DEFAULT_CHAIN, id: (current?.id ?? 0) + 1 }));
  }, []);
  const closeConnect = useCallback(() => (live.current ?? GUEST).closeConnect(), []);
  const connectWallet = useCallback((wallet: DisplayedWallet) => (live.current ?? GUEST).connectWallet(wallet), []);
  const disconnect = useCallback(() => { clearHolderBenefits(); (live.current ?? GUEST).disconnect(); }, []);
  const setConnectTarget = useCallback((chain: ChainId) => (live.current ?? GUEST).setConnectTarget(chain), []);
  const value = useMemo<WalletSession>(() => ({ ...(runtime ?? GUEST), openConnect, closeConnect, connectWallet, disconnect, setConnectTarget, submitIntent, submitRegistry, signPayload, signLoyaltyData, refreshUtxos }), [runtime, openConnect, closeConnect, connectWallet, disconnect, setConnectTarget, submitIntent, submitRegistry, signPayload, signLoyaltyData, refreshUtxos]);
  return <WalletSessionContext.Provider value={value}>
    {children}
    {request ? <WalletRuntime request={request} onSession={onSession} /> : null}
  </WalletSessionContext.Provider>;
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

export function WalletButton({ compact = false }: { compact?: boolean } = {}) {
  const session = useWalletSession();
  const [menu, setMenu] = useState(false);
  const wrapRef = useRef<HTMLDivElement>(null);
  const triggerRef = useRef<HTMLButtonElement>(null);
  const initialFocus = useRef<"first" | "last">("first");
  const menuId = useId();
  const menuRef = useRef<HTMLDivElement>(null);
  const [menuPos, setMenuPos] = useState<{ top: number; right: number; container: Element } | null>(null);

  const placeMenu = useCallback(() => {
    const node = wrapRef.current;
    if (!node) return;
    const box = node.getBoundingClientRect();
    // Mobile navigation traps focus in a dialog. Keep the menu in that scope;
    // its backdrop filter also makes fixed positioning relative to the dialog.
    const container = node.closest('[role="dialog"]') ?? document.body;
    const dialog = container === document.body ? null : container.getBoundingClientRect();
    setMenuPos({
      container,
      top: box.bottom - (dialog?.top ?? 0) + 6,
      right: Math.max(8, (dialog?.right ?? window.innerWidth) - box.right),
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
      if (event.key !== "Escape") return;
      event.preventDefault();
      event.stopPropagation();
      setMenu(false);
      triggerRef.current?.focus();
    };
    document.addEventListener("mousedown", onDoc);
    window.addEventListener("keydown", onKey, true);
    window.addEventListener("resize", placeMenu);
    window.addEventListener("scroll", placeMenu, true);
    return () => {
      document.removeEventListener("mousedown", onDoc);
      window.removeEventListener("keydown", onKey, true);
      window.removeEventListener("resize", placeMenu);
      window.removeEventListener("scroll", placeMenu, true);
    };
  }, [menu, placeMenu]);

  useEffect(() => {
    if (!menu) return;
    const items = menuRef.current?.querySelectorAll<HTMLElement>('[role="menuitem"]');
    if (items?.length) items[initialFocus.current === "last" ? items.length - 1 : 0].focus();
  }, [menu]);

  if (session.isConnected) {
    return (
      <div ref={wrapRef} className="relative z-[1]">
        <button
          type="button"
          ref={triggerRef}
          data-testid="wallet-button"
          className="header-control btn-ghost min-h-11 rounded-[var(--radius-control)] px-3 text-sm"
          aria-expanded={menu}
          aria-haspopup="menu"
          aria-controls={menu ? menuId : undefined}
          onKeyDown={(event) => {
            if (event.key !== "ArrowDown" && event.key !== "ArrowUp") return;
            event.preventDefault();
            initialFocus.current = event.key === "ArrowUp" ? "last" : "first";
            placeMenu();
            setMenu(true);
          }}
          aria-label={compact ? `Wallet: ${session.displayName ?? "Connected"}, ${shortAddr(session.address ?? "")}` : undefined}
          data-compact={compact || undefined}
          onClick={() => {
            if (menu) {
              setMenu(false);
              return;
            }
            initialFocus.current = "first";
            placeMenu();
            setMenu(true);
          }}
        >
          <span className="header-wallet-dot inline-block h-2 w-2 rounded-full bg-cardano pulse-dot" />
          <span className={compact ? "header-wallet-label" : undefined}>{session.displayName} • {shortAddr(session.address ?? "")}</span>
          {compact ? <WalletGlyphMark className="header-wallet-icon size-4" /> : null}
        </button>
        {menu && menuPos
          ? createPortal(
              <div
                ref={menuRef}
                data-testid="wallet-menu"
                id={menuId}
                role="menu"
                aria-label="Wallet"
                onBlur={(event) => {
                  if (!event.currentTarget.contains(event.relatedTarget as Node | null) && !wrapRef.current?.contains(event.relatedTarget as Node | null)) setMenu(false);
                }}
                onKeyDown={(event) => {
                  if (event.key === "Tab") { setMenu(false); triggerRef.current?.focus(); return; }
                  if (!["ArrowDown", "ArrowUp", "Home", "End"].includes(event.key)) return;
                  event.preventDefault();
                  const items = [...event.currentTarget.querySelectorAll<HTMLElement>('[role="menuitem"]')];
                  const index = items.indexOf(document.activeElement as HTMLElement);
                  const next = event.key === "Home" ? 0 : event.key === "End" ? items.length - 1 : (index + (event.key === "ArrowDown" ? 1 : -1) + items.length) % items.length;
                  items[next]?.focus();
                }}
                style={{ top: menuPos.top, right: menuPos.right }}
                className="glass-strong fixed z-[90] min-w-[11rem] overflow-hidden rounded-[var(--radius-control)] py-1 shadow-lg"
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
                    tabIndex={-1}
                    className="flex min-h-11 items-center px-3 py-2 text-sm hover:bg-background/60"
                    onClick={() => setMenu(false)}
                  >
                    Inventory
                  </Link>
                  <Link
                    href="/favorites"
                    role="menuitem"
                    tabIndex={-1}
                    className="flex min-h-11 items-center px-3 py-2 text-sm hover:bg-background/60"
                    onClick={() => setMenu(false)}
                  >
                    Favorites
                  </Link>
                  <Link
                    href="/discounts"
                    role="menuitem"
                    tabIndex={-1}
                    className="flex min-h-11 items-center px-3 py-2 text-sm hover:bg-background/60"
                    onClick={() => setMenu(false)}
                  >
                    Discounts
                  </Link>
                  {session.address ? (
                    <button
                      type="button"
                      role="menuitem"
                      tabIndex={-1}
                      title={session.address}
                      className="flex min-h-11 w-full items-center px-3 py-2 text-left text-sm hover:bg-background/60"
                      onClick={() => {
                        setMenu(false);
                        void writeClipboard(session.address ?? "");
                      }}
                    >
                      Copy address
                    </button>
                  ) : null}
                  <button
                    type="button"
                    role="menuitem"
                    tabIndex={-1}
                    className="flex min-h-11 w-full items-center px-3 py-2 text-left text-sm hover:bg-background/60"
                    onClick={() => {
                      setMenu(false);
                      session.disconnect();
                    }}
                  >
                    Disconnect
                  </button>
                </div>
              </div>,
              menuPos.container,
            )
          : null}
      </div>
    );
  }

  return (
    <button
      type="button"
      data-testid="wallet-button"
      data-compact={compact || undefined}
      aria-label={compact ? "Connect wallet" : undefined}
      className="header-control btn-primary min-h-11 rounded-[var(--radius-control)] px-3.5 text-sm"
      onClick={() => session.openConnect()}
      disabled={session.isConnecting ? true : undefined}
    >
      <WalletGlyphMark />
      <span className={compact ? "header-wallet-label" : undefined}>Connect</span>
    </button>
  );
}
