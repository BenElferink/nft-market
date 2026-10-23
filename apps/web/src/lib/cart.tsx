"use client";

import { Badge } from "@/components/badge";
import { RefreshCw, ArrowRight, Wallet, ShoppingBag, LoaderCircle, SearchCheck } from "lucide-react";

import Link from "next/link";
import { Button } from "@/components/ui/button";
import { refreshWalletBenefits, skipHolderBenefits } from "@/lib/holder-benefits";
import { walletSessionKey } from "@/lib/wallet-session-key";
import { useFeeQuote } from "@/lib/use-fee-quote";
import { publicAPI } from "@/lib/public-api";
import {
  createContext,
  useContext,
  useCallback,
  useEffect,
  useLayoutEffect,
  useMemo,
  useState,
  useRef,
  useSyncExternalStore,
  type ReactNode,
} from "react";
import type { CollectionRecord, Listing, TxIntent } from "@aggro/types";
import { BULK_TX_ASSET_CAP, VENUE_LABEL, listingHasAsk, resolveChain } from "@aggro/types";
import { buyIntent, collectionRoyalty, intentHasForeignOrders } from "@aggro/tx";
import { isAggroFeeReceiptUnit } from "@/lib/fee-receipts";
import { CartGlyph } from "@/components/brand-marks";
import { Drawer } from "@/components/drawer";
import { FeeBreakdown } from "@/components/fee-breakdown";
import { FeeReceiptNotice } from "@/components/fee-receipt-notice";
import { ListingCard } from "@/components/listing-card";
import { useToast } from "@/components/toast";
import { useWalletSession } from "@/components/wallet-session";
import { identitySameAccount, sessionIdentity } from "@/lib/cardano-address";
import { connectedNetworkError, listingAccessForSession } from "@/lib/listing-access";
import { isJpgValueCartListing, marketOrderFitsCart } from "./cart-order";
import { useJpgBatchPaymentSelection } from "@/components/jpg-batch-payment-selection";
import { orderSourceKey } from "@/lib/order-source";
import { hideIntentListings } from "@/lib/spent-listings";
import { pendingTransaction, pendingConfirmed, pendingMessage, retryPending, ExpiredSubmissionError, type PendingTransaction } from "@/lib/pending-transaction";
import { useClientReady } from "@/lib/use-client-ready";

export const CART_STORAGE_KEY = "aggro-cart";

type CartState = {
  items: Listing[];
  open: boolean;
  add: (listing: Listing) => void;
  remove: (id: string) => void;
  clear: () => void;
  setOpen: (open: boolean) => void;
};

const CartCtx = createContext<CartState | null>(null);

function isStoredListing(value: unknown): value is Listing {
  if (!value || typeof value !== "object") return false;
  const row = value as Listing;
  if (typeof row.id !== "string" || !row.id) return false;
  if (!(row.venue in VENUE_LABEL)) return false;
  if (typeof row.name !== "string" || typeof row.priceLovelace !== "string")
    return false;
  if (
    typeof row.seller !== "string" ||
    typeof row.collectionPolicyId !== "string"
  )
    return false;
  if (typeof row.image !== "string") return false;
  if (
    !row.utxo ||
    typeof row.utxo.txHash !== "string" ||
    typeof row.utxo.index !== "number"
  )
    return false;
  if (
    !row.asset ||
    typeof row.asset.policyId !== "string" ||
    typeof row.asset.assetName !== "string" ||
    typeof row.asset.unit !== "string"
  ) {
    return false;
  }
  return true;
}

/** JPG Value choices are resolved per original source; other profiles retain their existing price admission. */
export function cartAcceptsListing(listing: Listing): boolean {
  return marketOrderFitsCart(listing) && !listing.recoveryOnly &&
    (isJpgValueCartListing(listing) || !listing.nativePrice &&
      (listing.priceAssets === undefined || Array.isArray(listing.priceAssets) && listing.priceAssets.length === 0) &&
      /^[1-9][0-9]*$/.test(listing.priceLovelace)) && listingHasAsk(listing) &&
    !isAggroFeeReceiptUnit(listing.asset.unit);
}

function parseStoredCart(raw: string | null): Listing[] {
  if (!raw) return [];
  try {
    const parsed: unknown = JSON.parse(raw);
    if (!Array.isArray(parsed)) return [];
    const listings: Listing[] = [];
    const seen = new Set<string>();
    const sources = new Set<string>();
    for (const row of parsed) {
      if (!isStoredListing(row) || !cartAcceptsListing(row) || seen.has(row.id) || sources.has(orderSourceKey(row))) continue;
      seen.add(row.id);
      sources.add(orderSourceKey(row));
      listings.push(row);
      if (listings.length >= BULK_TX_ASSET_CAP) break;
    }
    return listings;
  } catch {
    return [];
  }
}

const EMPTY_CART: Listing[] = [];
const listeners = new Set<() => void>();
let cartCache: Listing[] = EMPTY_CART;
let lastCartRaw: string | null = null;

function sameListings(a: Listing[], b: Listing[]): boolean {
  return JSON.stringify(a) === JSON.stringify(b);
}

function emitCart() {
  for (const listener of listeners) listener();
}

function getCartSnapshot(): Listing[] {
  let raw: string | null = null;
  try {
    raw = localStorage.getItem(CART_STORAGE_KEY);
  } catch {
    return cartCache;
  }
  const key = raw ?? "";
  if (lastCartRaw !== null && key === lastCartRaw) return cartCache;
  lastCartRaw = key;
  cartCache = parseStoredCart(raw);
  return cartCache;
}

function getServerCartSnapshot(): Listing[] {
  return EMPTY_CART;
}

function commitCart(items: Listing[]): void {
  cartCache = items.filter(cartAcceptsListing).slice(0, BULK_TX_ASSET_CAP);
  const next = JSON.stringify(cartCache);
  try {
    if (localStorage.getItem(CART_STORAGE_KEY) !== next) {
      localStorage.setItem(CART_STORAGE_KEY, next);
    }
    lastCartRaw = next;
  } catch {
    /* private mode / quota - keep the in-memory cart */
  }
  emitCart();
}

function onCartStorage(event: StorageEvent) {
  if (event.storageArea && event.storageArea !== localStorage) return;
  if (event.key !== CART_STORAGE_KEY && event.key !== null) return;
  const next =
    event.key === null ? EMPTY_CART : parseStoredCart(event.newValue);
  lastCartRaw = event.key === null ? "" : (event.newValue ?? "");
  if (sameListings(cartCache, next)) return;
  cartCache = next;
  emitCart();
}

function subscribeCart(onStoreChange: () => void) {
  if (listeners.size === 0) {
    window.addEventListener("storage", onCartStorage);
  }
  listeners.add(onStoreChange);
  return () => {
    listeners.delete(onStoreChange);
    if (listeners.size === 0) {
      window.removeEventListener("storage", onCartStorage);
    }
  };
}

type CartCollection = Pick<CollectionRecord, "policyId" | "royaltyBps" | "ownerAddress"> &
  Partial<Pick<CollectionRecord, "chain" | "title">>;

export function CartProvider({
  children,
  collections = [],
}: {
  children: ReactNode;
  collections?: readonly CartCollection[];
}) {
  const toast = useToast();
  const items = useSyncExternalStore(
    subscribeCart,
    getCartSnapshot,
    getServerCartSnapshot,
  );
  const [open, setOpen] = useState(false);

  const value = useMemo<CartState>(
    () => ({
      items,
      open,
      setOpen,
      add: (listing) => {
        const cur = getCartSnapshot();
        if (!cartAcceptsListing(listing)) return;
        if (cur.some((item) => item.id === listing.id || orderSourceKey(item) === orderSourceKey(listing))) return;
        if (cur.length >= BULK_TX_ASSET_CAP) {
          toast.error(`Cart is full (${BULK_TX_ASSET_CAP} orders per transaction)`);
          return;
        }
        commitCart([...cur, listing]);
        toast.ok(`Added ${listing.name} to cart`);
      },
      remove: (id) => {
        const cur = getCartSnapshot();
        const listing = cur.find((item) => item.id === id);
        commitCart(cur.filter((item) => item.id !== id));
        if (listing) toast.ok(`Removed ${listing.name} from cart`);
      },
      clear: () => commitCart([]),
    }),
    [items, open, toast],
  );
  return (
    <CartCtx.Provider value={value}>
      {children}
      <CartDrawer collections={collections} />
    </CartCtx.Provider>
  );
}

export function useCart(): CartState {
  const ctx = useContext(CartCtx);
  if (!ctx) throw new Error("CartProvider missing");
  return ctx;
}

export function AddToCart({
  listing,
  size = "card",
  disabled = false,
  iconOnly = false,
}: {
  listing: Listing;
  size?: "card" | "desk";
  disabled?: boolean;
  iconOnly?: boolean;
}) {
  const cart = useCart();
  const ready = useClientReady();
  const selected = cart.items.find(i=>orderSourceKey(i)===orderSourceKey(listing));
  const inCart = selected !== undefined;
  const desk = size === "desk";
  const label = inCart ? "Remove from cart" : "Add to cart";
  return (
    <Button
      type="button"
      data-testid="add-to-cart"
      data-ready={ready ? "true" : "false"}
      className={`${inCart ? "btn-ghost-invert" : ""} ${iconOnly ? "size-11 shrink-0 p-0" : desk ? "px-4 py-2.5 text-sm" : "px-2.5 py-1 text-xs"}`}
      aria-label={iconOnly ? label : undefined}
      aria-pressed={inCart}
      title={iconOnly ? label : undefined}
      disabled={disabled || !ready || !cartAcceptsListing(listing)}
      onClick={() => (inCart ? cart.remove(selected!.id) : cart.add(listing))}
    >
      <CartGlyph className={desk ? "h-4 w-4" : "h-3.5 w-3.5"} />
      {iconOnly ? null : label}
    </Button>
  );
}

export function CartLink({ onOpen }: { onOpen?: () => void } = {}) {
  const cart = useCart();
  return (
    <Button
      type="button"
      className="header-control relative inline-flex size-11 items-center justify-center rounded-[var(--radius-control)] p-0"
      aria-label={
        cart.items.length ? `Cart, ${cart.items.length} items` : "Cart"
      }
      onClick={() => {
        cart.setOpen(true);
        onOpen?.();
      }}
    >
      <CartGlyph className="h-4 w-4" />
      {cart.items.length ? (
        <Badge size="s" variant="accent" className="badge-count absolute -right-0.5 -top-0.5 tabular" aria-hidden="true">{cart.items.length}</Badge>
      ) : null}
    </Button>
  );
}

function CartDrawer({
  collections,
}: {
  collections: readonly CartCollection[];
}) {
  const cart = useCart();
  const session = useWalletSession();
  const toast = useToast();
  const [submitError, setSubmitError] = useState<string | null>(null);
  const [submitting, setSubmitting] = useState(false);
  const attempt = useRef(false);
  const walletScope = walletSessionKey(session);
  const liveIdentity = useRef({ wallet: session.address, generation: 0 });
  useLayoutEffect(() => {
    liveIdentity.current = { wallet: session.address, generation: liveIdentity.current.generation + 1 };
    return () => { liveIdentity.current.generation += 1; };
  }, [walletScope, session.address]);
  const [pendingNotice, setPendingNotice] = useState<{ wallet: string; message: string; intent?: TxIntent } | null>(null);
  const [seenIdentity, setSeenIdentity] = useState(walletScope);
  if (seenIdentity !== walletScope) {
    setSeenIdentity(walletScope);
    setPendingNotice(null);
    setSubmitError(null);
  }
  const pending = pendingNotice?.wallet === session.address ? pendingNotice.message : null;
  const pendingIntent = pending && pendingNotice?.intent?.build?.action === "buy" ? pendingNotice.intent : null;
  const [selection, setSelection] = useState<{ open: boolean; keys: string[] }>({ open: false, keys: [] });
  if (selection.open !== cart.open) {
    setSelection({ open: cart.open, keys: cart.open ? cart.items.map(orderSourceKey) : [] });
  }
  const selected = useMemo(() => cart.items.filter(item => selection.keys.includes(orderSourceKey(item))), [cart.items, selection.keys]);
  const staleSelection = selection.keys.some(key => !cart.items.some(item => orderSourceKey(item) === key));
  const [royaltyError, setRoyaltyError] = useState<string | null>(null);
  const [extra, setExtra] = useState<
    readonly CartCollection[]
  >([]);
  const royaltyCollections = useMemo(() => {
    const map = new Map(collections.map((row) => [row.policyId, row]));
    for (const row of extra) {
      if (!map.has(row.policyId)) map.set(row.policyId, row);
    }
    return [...map.values()];
  }, [collections, extra]);
  const cardCollections = useMemo(() => [...collections, ...extra], [collections, extra]);
  const missingPolicies = useMemo(() => {
    const known = new Set(royaltyCollections.map((row) => row.policyId.toLowerCase()));
    return [
      ...new Set(selected.filter(item => item.venue === "aggro").map((item) => item.collectionPolicyId.toLowerCase())),
    ].filter((id) => /^[0-9a-f]{56}$/.test(id) && !known.has(id));
  }, [selected, royaltyCollections]);
  useEffect(() => {
    if (missingPolicies.length === 0) return;
    let cancelled = false;
    void publicAPI.collectionBatch({ body: { policyIds: missingPolicies } })
      .then((body: { collections?: CollectionRecord[] }) => {
        if (cancelled) return;
        if (!Array.isArray(body.collections) || missingPolicies.some((policy) => !body.collections!.some((row) => row.policyId.toLowerCase() === policy))) {
          throw new Error("Could not resolve every cart royalty. Try again shortly.");
        }
        setRoyaltyError(null);
        setExtra((current) => {
          const map = new Map(current.map((row) => [row.policyId, row]));
          for (const row of body.collections!) map.set(row.policyId, row);
          return [...map.values()];
        });
      })
      .catch((error: unknown) => {
        if (!cancelled) setRoyaltyError(error instanceof Error ? error.message : "Could not load cart royalties.");
      });
    return () => {
      cancelled = true;
    };
  }, [missingPolicies]);
  const unavailableSelection = selected.some(item => !cartAcceptsListing(item) || !listingAccessForSession(item, session).canCart);
  const batchPayments = useJpgBatchPaymentSelection(selected, cart.open && !pending);
  let intent: ReturnType<typeof buyIntent> | null = null;
  let intentError: string | null = null;
  if (selected.length > 0 && !staleSelection && !unavailableSelection && missingPolicies.length === 0 && batchPayments.ready) {
    try {
      intent = buyIntent(selected, (listing) =>
        collectionRoyalty(listing, royaltyCollections),
      );
      if (intent.build?.action === "buy" && batchPayments.selections.length) intent = { ...intent, build: { ...intent.build, selectedPayments: batchPayments.selections } };
    } catch (error) {
      intentError = error instanceof Error ? error.message : "This cart cannot be signed.";
    }
  }
  const fee = useFeeQuote(intent, cart.open && !pending);
  const reviewed = pendingIntent ?? (!pending ? fee.intent : null);
  const identity = sessionIdentity(session);
  const ownItem = selected.some((item) =>
    identitySameAccount(identity, item.seller),
  );
  const networkError = connectedNetworkError(session);
  const activeRoyaltyError = missingPolicies.length > 0 ? royaltyError : null;
  const canSign =
    session.isConnected &&
    !networkError &&
    session.connectedChain === "cardano" &&
    !ownItem &&
    selected.length > 0 &&
    !staleSelection &&
    !unavailableSelection && batchPayments.ready &&
    !intentError && !activeRoyaltyError && missingPolicies.length === 0 &&
    selected.every((item) => (item.chain ?? "cardano") === "cardano");

  const finishPurchase = useCallback((signedIntent: TxIntent, message: string) => {
    if (signedIntent.build?.action !== "buy" || !Array.isArray(signedIntent.build.listings)) {
      setSubmitError("Previous transaction completed. Review your cart again.");
      return;
    }
    const purchased = new Set(signedIntent.build.listings.map(orderSourceKey));
    const current = getCartSnapshot();
    // A reused display ID must not hide a different current output.
    hideIntentListings({ ...signedIntent, build: { ...signedIntent.build, listings: signedIntent.build.listings.filter(source => !current.some(item => item.id === source.id && orderSourceKey(item) !== orderSourceKey(source))) } });
    const remaining = current.filter((listing) => !purchased.has(orderSourceKey(listing)));
    commitCart(remaining);
    setSelection(current => ({ ...current, keys: [] }));
    toast.ok(message);
    refreshWalletBenefits(session);
    if (remaining.length === 0) cart.setOpen(false);
  }, [cart, session, toast]);

  const finishPending = useCallback((entry: PendingTransaction, generation: number) => {
    if (entry.wallet !== liveIdentity.current.wallet || generation !== liveIdentity.current.generation) return;
    setPendingNotice(null);
    const signedIntent = (entry.request as { intent?: TxIntent }).intent;
    if (entry.kind === "market" && signedIntent?.build?.action === "buy") {
      finishPurchase(signedIntent, `Transaction confirmed (${entry.hash}).`);
    } else setSubmitError("Previous transaction confirmed. Review your cart again.");
  }, [finishPurchase]);

  // Restore saved recovery when the cart is reopened or the active wallet changes.
  useEffect(() => {
    if (!cart.open || !session.address) return;
    let cancelled = false;
    const wallet = session.address;
    const generation = liveIdentity.current.generation;
    void Promise.resolve().then(() => {
      if (cancelled || generation !== liveIdentity.current.generation) return;
      try {
        const entry = pendingTransaction(wallet);
        if (entry) setPendingNotice({ wallet, message: pendingMessage(entry.hash), intent: entry.kind === "market" ? (entry.request as { intent?: TxIntent }).intent : undefined });
        else setPendingNotice(null);
      } catch (cause) {
        setSubmitError(cause instanceof Error ? cause.message : "Transaction recovery is unavailable.");
      }
    });
    return () => { cancelled = true; };
  }, [cart.open, walletScope, session.address]);

  useEffect(() => {
    if (!pending || submitting || !cart.open || !session.address) return;
    let cancelled = false;
    let timer: ReturnType<typeof setTimeout>;
    const wallet = session.address;
    const generation = liveIdentity.current.generation;
    async function poll() {
      try {
        const entry = pendingTransaction(wallet);
        if (entry && await pendingConfirmed(entry) && !cancelled) { finishPending(entry, generation); return; }
      } catch (cause) {
        if (cause instanceof ExpiredSubmissionError && !cancelled && generation === liveIdentity.current.generation) {
          setPendingNotice(null); setSubmitError(cause.message); return;
        }
      }
      if (!cancelled) timer = setTimeout(() => void poll(), 5000);
    }
    timer = setTimeout(() => void poll(), 5000);
    return () => { cancelled = true; clearTimeout(timer); };
  }, [pending, submitting, cart.open, walletScope, session.address, finishPending]);

  async function recoverSigned(resend: boolean) {
    if (attempt.current || !session.address) return;
    const wallet = session.address;
    const generation = liveIdentity.current.generation;
    attempt.current = true; setSubmitting(true); setSubmitError(null);
    try {
      const entry = pendingTransaction(wallet);
      if (!entry) throw new Error("Recovery record is unavailable. Check the transaction hash before another signature.");
      if (resend) {
        const message = await retryPending(entry);
        if (generation === liveIdentity.current.generation) setPendingNotice({ wallet, message, intent: entry.kind === "market" ? (entry.request as { intent?: TxIntent }).intent : undefined });
      } else if (await pendingConfirmed(entry)) finishPending(entry, generation);
    } catch (cause) {
      if (generation !== liveIdentity.current.generation) return;
      if (cause instanceof ExpiredSubmissionError) setPendingNotice(null);
      setSubmitError(cause instanceof Error ? cause.message : "Transaction recovery is unavailable.");
    } finally { attempt.current = false; setSubmitting(false); }
  }

  return (
    <Drawer
      open={cart.open}
      onClose={() => cart.setOpen(false)}
      title="Cart"
      testId="cart-drawer"
    >
      {cart.items.length === 0 ? (
        <p className="text-sm text-muted">
          Nothing here yet. Add listings from the market.
        </p>
      ) : (
        <div className="grid min-w-0 gap-3">
          <p className="text-sm text-muted">Select the sources to purchase in one transaction. Unselected items stay in your cart. Up to {BULK_TX_ASSET_CAP} assets may fit; each contract can have a lower limit.</p>
          {cart.items.map((listing) => {
            const source = orderSourceKey(listing);
            const checked = selection.keys.includes(source);
            const access = listingAccessForSession(listing, session);
            return <div key={`${listing.id}:${source}`} className="min-w-0 space-y-2 [&>.asset-card]:h-auto" data-testid="cart-source">
              <label className="flex min-h-11 cursor-pointer items-center gap-2 text-sm">
                <input type="checkbox" className="size-4 shrink-0" checked={checked} disabled={Boolean(pending) || submitting || !checked && !access.canCart} onChange={() => {
                  setSubmitError(null);
                  setSelection(current => ({ ...current, keys: [...current.keys.filter(key => key !== source && cart.items.some(item => orderSourceKey(item) === key)), ...(!checked ? [source] : [])] }));
                }} />
                <span className="min-w-0 break-words">Select {listing.name}</span>
              </label>
              <ListingCard listing={listing} collectionTitle={cardCollections.find(row => row.policyId.toLowerCase() === listing.collectionPolicyId.toLowerCase() && resolveChain(row.chain) === resolveChain(listing.chain))?.title} />
              {!access.canCart ? <p className="break-words text-xs text-muted">{access.ownAccount ? "This is your own listing." : access.buyDisabledReason ?? "This source is unavailable for this wallet or network."}</p> : null}
            </div>;
          })}
          {!pending ? <p role="status" data-testid="cart-selection" className="text-sm">{selected.length} of {cart.items.length} sources selected for one review.{staleSelection ? " A selected source changed or was removed. Change the selection or reopen the cart to review its current outputs." : ""}</p> : null}
        </div>
      )}
      {cart.items.length > 0 || pending ? (
        <div className="mt-4 space-y-3">
          {pending ? <>
            <p role="status" data-testid="cart-pending" className="break-all text-sm text-muted">{pending}</p>
            <Button type="button" className="w-full px-4 py-2 text-sm" disabled={submitting} onClick={() => void recoverSigned(true)}><RefreshCw className="size-4 shrink-0" aria-hidden="true" />Retry previous signed transaction</Button>
          </> : null}
          {!pending ? batchPayments.control : null}
          {!pending && fee.needsWallet ? <p className="text-sm text-muted">Connect your wallet to load current transaction terms.</p> : reviewed ? (
          <><FeeBreakdown intent={reviewed} collapsible={false} combine /><FeeReceiptNotice intent={reviewed} /></>
          ) : null}
          {missingPolicies.length > 0 && !activeRoyaltyError ? <p role="status" className="text-sm text-muted">Loading cart royalties…</p> : null}
          {fee.error || submitError && reviewed?.feeQuote ? <Button type="button" className="px-3 py-2 text-sm" onClick={()=>{setSubmitError(null);refreshWalletBenefits(session);fee.refresh();}}><RefreshCw className="size-4 shrink-0" aria-hidden="true" />{intent && intentHasForeignOrders(intent) ? "Refresh transaction and review again" : "Refresh service fee and review again"}</Button> : null}
          {fee.error && fee.errorStage !== "terms" && session.address ? <Link className="inline-block text-sm underline" href="/discounts" onClick={() => cart.setOpen(false)}>Manage fee verification and holder benefits</Link> : null}
          {fee.error && fee.errorStage !== "terms" ? <Button type="button" className="px-3 py-2 text-sm" onClick={() => { skipHolderBenefits(session); setSubmitError(null); fee.refresh(); }}><ArrowRight className="size-4 shrink-0" aria-hidden="true" />Continue at loyalty fee without holder benefit</Button> : null}
          {fee.loading ? <p role="status" className="text-sm text-muted">{intent && intentHasForeignOrders(intent) ? "Checking current transaction terms…" : "Checking your current service fee…"}</p> : null}
          {reviewed?.feeQuote ? <p className="text-sm text-muted">Current fee tier: {reviewed.feeQuote.tier}. {reviewed.feeQuote.holderCategories?.length ? `Holder benefits applied: ${reviewed.feeQuote.holderCategories.join(", ")}. ` : ""}An expired quote requires a fresh fee review.</p> : null}
          {networkError || activeRoyaltyError || intentError || submitError || fee.error ? (
            <p role="alert" className="rounded-xl border border-danger/30 bg-danger/10 px-3 py-2 text-sm text-danger">
              {networkError ?? activeRoyaltyError ?? intentError ?? submitError ?? fee.error}
            </p>
          ) : null}
          <Button
            type="button"
            data-testid="cart-sign"
            variant="primary"
            className="w-full rounded-[var(--radius-control)] px-4 py-2 text-sm"
            disabled={submitting || (!pending && (selected.length === 0 || staleSelection || !batchPayments.ready || fee.loading || Boolean(fee.error) || missingPolicies.length > 0 || Boolean(activeRoyaltyError) || Boolean(intentError) || Boolean(networkError) || ownItem || unavailableSelection))}
            onClick={() => {
              if (pending) { void recoverSigned(false); return; }
              if (attempt.current || staleSelection || unavailableSelection || !batchPayments.ready || missingPolicies.length > 0 || activeRoyaltyError || networkError) return;
              const generation = liveIdentity.current.generation;
              attempt.current = true;
              void (async () => {
                setSubmitting(true);
                setSubmitError(null);
                try {
                  if (ownItem) {
                    setSubmitError("Remove your own listings from the cart first.");
                    return;
                  }
                  if (!reviewed) return;
                  const result = await session.submitIntent(reviewed);
                  if (generation !== liveIdentity.current.generation) return;
                  if (result.status === "need-wallet") {
                    session.openConnect({ chain: "cardano" });
                    return;
                  }
                  if (result.status === "error") {
                    setSubmitError(result.message);
                    return;
                  }
                  if (result.status === "pending") {
                    if (session.address) {
                      const entry = pendingTransaction(session.address);
                      setPendingNotice({
                        wallet: session.address,
                        message: entry && entry.hash !== result.hash ? pendingMessage(entry.hash) : result.message,
                        intent: entry?.kind === "market" ? (entry.request as { intent?: TxIntent }).intent : undefined,
                      });
                    }
                    return;
                  }
                  finishPurchase(reviewed, result.message);
                } catch (cause) {
                  if (generation !== liveIdentity.current.generation) return;
                  setSubmitError(cause instanceof Error ? cause.message : "Checkout failed.");
                } finally {
                  attempt.current = false;
                  setSubmitting(false);
                }
              })();
            }}
          >
            {submitting ? <LoaderCircle className="size-4 shrink-0" aria-hidden="true" /> : pending ? <SearchCheck className="size-4 shrink-0" aria-hidden="true" /> : canSign ? <ShoppingBag className="size-4 shrink-0" aria-hidden="true" /> : <Wallet className="size-4 shrink-0" aria-hidden="true" />}
            {submitting
              ? "Signing…"
              : pending
                ? "Check transaction status"
              : staleSelection
                ? "Select current sources again"
              : selected.length === 0
                ? "Select sources to review"
              : networkError
                ? "Wrong network"
              : intentError
                ? "Choose compatible sources"
                : canSign
                  ? "Sign bulk buy"
                  : ownItem
                    ? "Remove your own listings"
                    : "Connect Cardano wallet"}
          </Button>
        </div>
      ) : null}
    </Drawer>
  );
}
