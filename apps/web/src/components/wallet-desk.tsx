"use client";

import { CopyButton } from "@/components/copy-button";
import { BundleMigrationControl } from "./bundle-migration-control";
import { JpgBatchCancelActions } from "./jpg-batch-cancel-actions";
import { walletSessionKey } from "@/lib/wallet-session-key";

import { Button } from "@/components/ui/button";
import { Tag, PackageMinus, Pencil, ShoppingBag, HandCoins } from "lucide-react";

import { Tabs, TabPanel } from "@/components/ui/tabs";

import { publicAPI } from "@/lib/public-api";
import { useEffect, useMemo, useState } from "react";
import Link from "next/link";
import type {
  ChainId,
  CollectionRecord,
  Listing,
  Offer,
  TxIntent,
} from "@aggro/types";
import {
  assetPath,
  assetKindFromQuantity,
  isCatalogNft,
  chainCurrencySymbol,
  chainFromAddress,
  collectionPath,
  defaultCollectionTitle,
  listingHasAsk,
} from "@aggro/types";
import {
  collectionRoyalty,
  compactNumber,
  listIntent,
  offerIntent,
  readAppNetwork,
  unlistIntent,
  updatePriceIntent,
} from "@aggro/tx";
import { TimeAgo } from "@/components/time-ago";
import { AssetCard } from "@/components/asset-card";
import { ListingCardPrice } from "@/components/listing-card";
import { ActivityKindBadge } from "@/components/activity-kind-badge";
import {
  AssetKindBadge,
  ChainBadge,
  VenueBadge,
} from "@/components/venue-badge";
import { PageIntro } from "@/components/page-intro";
import { TxConfirmDrawer } from "@/components/tx-confirm-drawer";
import { StagedMigrationControl } from "@/components/staged-migration-control";
import { WindowFeed } from "@/components/window-feed";
import { latestByKey, useDeskFeed } from "@/lib/use-desk-feed";
import { feedRestoreKey } from "@/lib/scroll-restore";
import { useWalletSession } from "@/components/wallet-session";
import { shortAddr } from "@/lib/address";
import { identitySameAccount, ownsWalletPage, sessionIdentity } from "@/lib/cardano-address";
import { connectedNetworkError, listingAccessForSession } from "@/lib/listing-access";
import { sessionHoldsUnit } from "@/lib/wallet-balance";
import { AddToCart } from "@/lib/cart";
import { parseAdaAmount } from "@/lib/sanitize";
import {
  holdingFromUnit,
  mergeWalletListings,
  walletDiscoveryAddresses,
  walletInventoryListing,
  splitWalletInventory,
  type InventoryItem,
  type WalletHolding,
} from "@/lib/wallet-inventory";

const EMPTY_LISTINGS: Listing[] = [];

const inventoryKey = (item: InventoryItem) =>
  item.status === "listed" ? item.listing.projectionId ?? item.listing.id : item.holding.unit;

const EMPTY_COLLECTIONS: readonly Pick<
  CollectionRecord,
  "policyId" | "title" | "royaltyBps" | "ownerAddress"
>[] = [];

export function WalletDesk({
  address,
  chain,
  listings,
  collections = EMPTY_COLLECTIONS,
}: {
  address: string;
  chain?: ChainId;
  listings: Listing[];
  collections?: readonly Pick<
    CollectionRecord,
    "policyId" | "title" | "royaltyBps" | "ownerAddress"
  >[];
}) {
  const session = useWalletSession();
  const networkError = connectedNetworkError(session);
  const connected = sessionIdentity(session);
  const ownPage = ownsWalletPage(connected, address);
  const deskChain = chain ?? chainFromAddress(address);
  const [tab, setTab] = useState<"listed" | "unlisted">("listed");
  const [holdings, setHoldings] = useState<WalletHolding[]>([]);
  const [royaltyCollections, setRoyaltyCollections] = useState(collections);
  const [pageAddresses, setPageAddresses] = useState<string[]>([]);
  const [pageStake, setPageStake] = useState<string | null>(null);
  const [lookup, setLookup] = useState<string | null>("loading");
  const requestKey = `${deskChain}:${address}`;
  const [activeKey, setActiveKey] = useState(requestKey);
  if (activeKey !== requestKey) {
    setActiveKey(requestKey);
    setLookup("loading");
    setHoldings([]);
    setRoyaltyCollections(collections);
    setPageAddresses([]);
    setPageStake(null);
  }
  const [discovery, setDiscovery] = useState<{ key: string; rows: Listing[]; error?: string } | null>(null);
  // CIP-30 addresses supplement discovery only on the connected wallet's own
  // page. Public holdings remain useful on every page and never grant control.
  const discoveryAddresses = useMemo(() => walletDiscoveryAddresses([
    ...(ownPage && !networkError && session.connectedChain === deskChain ? [...session.addresses, session.address ?? ""] : []),
    address,
    ...pageAddresses,
  ], readAppNetwork() === "mainnet" ? 1 : 0), [ownPage, networkError, session.connectedChain, session.addresses, session.address, deskChain, address, pageAddresses]);
  const discoveryCSV = discoveryAddresses.addresses.join(",");
  const discoveryKey = `${requestKey}:${discoveryCSV}`;
  const freshListings = discovery?.key === discoveryKey ? discovery.rows : EMPTY_LISTINGS;
  const offerScopeKey=JSON.stringify([walletSessionKey(session),discoveryKey,ownPage]),[offerBinding,setOfferBinding]=useState({key:offerScopeKey,epoch:0});
  if(offerBinding.key!==offerScopeKey)setOfferBinding({key:offerScopeKey,epoch:offerBinding.epoch+1});
  const offerKey=JSON.stringify([offerBinding.key,offerBinding.epoch]),[offerDiscovery,setOfferDiscovery]=useState<{key:string;rows:Offer[];error?:string}|null>(null);
  const ownerOffers=offerDiscovery?.key===offerKey?offerDiscovery.rows:[];
  useEffect(()=>{
    if(!ownPage||networkError||deskChain!=="cardano"||!discoveryCSV)return;
    const controller=new AbortController();
    void publicAPI.walletOffers({path:{chain:deskChain},query:{address,paymentAddresses:discoveryCSV.split(",")},signal:controller.signal}).then(rows=>{
      if(controller.signal.aborted)return;if(!Array.isArray(rows))throw new Error("Invalid wallet offer response.");setOfferDiscovery({key:offerKey,rows});
    }).catch(()=>{if(!controller.signal.aborted)setOfferDiscovery({key:offerKey,rows:[],error:"Owned offer lookup failed. Refresh this wallet to try again."});});
    return()=>controller.abort();
  },[address,deskChain,discoveryCSV,offerKey,ownPage,networkError]);
  const inventory = useMemo(() => {
    const nftListings = mergeWalletListings(listings, freshListings).filter(walletInventoryListing);
    const nftHoldings = holdings.filter((holding) =>
      isCatalogNft({ quantity: holding.quantity, assetName: holding.assetName }),
    );
    return splitWalletInventory(
      nftListings,
      { address, addresses: [...pageAddresses, ...discoveryAddresses.addresses], stakeAddress: pageStake },
      nftHoldings,
    );
  }, [listings, freshListings, address, pageAddresses, pageStake, holdings, discoveryAddresses.addresses]);

  useEffect(() => {
    let cancelled = false;
    void publicAPI.holdings({ path: { chain: deskChain }, query: { address } })
      .then((json) => {
        if (cancelled) return;
        setHoldings((json.assets ?? []).map(row => ({ ...row, name: row.name || holdingFromUnit(row.unit).name })));
        setPageAddresses(
          json.addresses?.length
            ? json.addresses
            : /^(addr1|addr_test1)/i.test(address)
              ? [address]
              : [],
        );
        setPageStake(json.stakeAddress ?? null);
        setLookup(json.error ?? json.reason ?? null);
      })
      .catch(() => {
        if (!cancelled) {
          setHoldings([]);
          setLookup("Wallet lookup failed.");
        }
      });
    return () => {
      cancelled = true;
    };
  }, [address, deskChain]);

  useEffect(() => {
    if (deskChain !== "cardano" || !discoveryCSV) return;
    const controller = new AbortController();
    void publicAPI.walletListings({ path: { chain: deskChain }, query: { address, paymentAddresses: discoveryCSV.split(",") }, signal: controller.signal })
      .then((rows) => {
        if (controller.signal.aborted) return;
        if (!Array.isArray(rows)) throw new Error("Invalid wallet listing response.");
        setDiscovery({ key: discoveryKey, rows });
      })
      .catch(() => { if (!controller.signal.aborted) setDiscovery({ key: discoveryKey, rows: [], error: "Owner recovery lookup failed. Refresh this wallet to try again." }); });
    return () => controller.abort();
  }, [address, deskChain, discoveryKey, discoveryCSV]);

  useEffect(() => {
    const have = new Set(
      royaltyCollections.map((row) => row.policyId.toLowerCase()),
    );
    const needed = [
      ...new Set(
        holdings
          .map((row) => row.policyId.toLowerCase())
          .filter((id) => /^[0-9a-f]{56}$/.test(id) && !have.has(id)),
      ),
    ].slice(0, 240);
    if (needed.length === 0) return;
    let cancelled = false;
    void publicAPI.collectionBatch({ body: { policyIds: needed } })
      .then((body: { collections?: CollectionRecord[] } | null) => {
        if (cancelled || !body?.collections?.length) return;
        setRoyaltyCollections((current) => {
          const map = new Map(current.map((row) => [row.policyId, row]));
          for (const row of body.collections!) map.set(row.policyId, row);
          return [...map.values()];
        });
      })
      .catch(() => {});
    return () => {
      cancelled = true;
    };
  }, [holdings, royaltyCollections]);

  const rows = tab === "listed" ? inventory.listed : inventory.unlisted;
  // The held list is complete in memory (the owner lookup stays bounded), so it is a single local page.
  // It changes while discovery settles: the rows' keys and asks identify it.
  const rowsSignature = rows.map(item => `${inventoryKey(item)}${item.status === "listed" ? `@${item.listing.priceLovelace}` : ""}`).join("|");
  const feed = useDeskFeed({
    infinite: false, queryKey: `${requestKey}:${tab}`, seedKey: "", seed: [], seedHasMore: false,
    local: rows, localSignature: rowsSignature, getKey: inventoryKey, label: "Assets", estimatedItemHeight: 380,
  });
  const current = latestByKey(rows, inventoryKey);
  const payoutAddress = pageAddresses.find((value) => /^(addr1|addr_test1)/i.test(value)) ?? "";

  return (
    <div className="space-y-4">
      <PageIntro
        title={shortAddr(address)}
        badge={<ChainBadge chain={deskChain} />}
      >
        {ownPage
          ? "Listed and unlisted assets in this wallet."
          : "Public listed and unlisted assets for this wallet."}
      </PageIntro>
      <div className="flex min-w-0 items-center gap-1">
        <p className="min-w-0 break-all font-mono text-xs text-muted" title={address}>
          {address}
        </p>
        <CopyButton iconOnly value={address} ariaLabel="Copy address" />
      </div>
      {ownPage && deskChain === "cardano" ? <JpgBatchCancelActions listings={mergeWalletListings(listings, freshListings)} offers={ownerOffers} /> : null}
      {ownPage && !networkError && deskChain === "cardano" && discoveryCSV && offerDiscovery?.key !== offerKey ? <p role="status" className="text-sm text-muted">Loading existing owned offers…</p> : null}
      {ownPage && offerDiscovery?.key === offerKey && offerDiscovery.error ? <p role="status" className="break-words text-sm text-danger">{offerDiscovery.error}</p> : null}
      <Tabs id="wallet-inventory" label="Wallet inventory" value={tab} onChange={setTab} className="seg" options={[
        { value: "listed", label: `Listed ${compactNumber(inventory.listed.length)}` },
        { value: "unlisted", label: `Unlisted ${compactNumber(inventory.unlisted.length)}` },
      ]} />
      {discovery?.key === discoveryKey && discovery.error ? <p role="status" className="break-words text-sm text-danger">{discovery.error}</p> : null}
      {discoveryAddresses.truncated ? <p role="status" className="text-sm text-muted">Owner lookup covers the first 200 payment addresses.</p> : null}
      {(["listed", "unlisted"] as const).map((panel) => <TabPanel key={panel} id="wallet-inventory" value={panel} selectedValue={tab}>
      {panel === tab ? <>
      {networkError ? <p className="text-sm text-danger">{networkError}</p> : null}
      {lookup === "no-indexer" || lookup === "chain-soon" ? (
        tab === "unlisted" ? (
          <p className="text-sm text-muted">Couldn’t load unlisted holdings.</p>
        ) : null
      ) : lookup && lookup !== "loading" ? (
        <p className="text-sm text-danger">{lookup}</p>
      ) : null}
      <WindowFeed
        feed={feed}
        label={tab === "listed" ? "Listed assets" : "Unlisted assets"}
        noun="assets"
        restoreKey={feedRestoreKey(`/wallet/${deskChain}/${address}`, { tab })}
        testId="wallet-feed"
        loadMoreTestId="wallet-load-more"
        estimateRowHeight={380}
        empty={lookup && lookup !== "loading" ? null :
          <p className="text-sm text-muted">
            {lookup === "loading"
              ? "Loading wallet…"
              : tab === "listed"
                ? "No open asks from this wallet."
                : "No unlisted NFTs found in this wallet."}
          </p>
        }
        renderItem={(row) => (
          <WalletAsset
            item={current(row)}
            ownPage={ownPage}
            pageAddress={payoutAddress}
            collections={royaltyCollections}
            chain={deskChain}
          />
        )}
      />
      </> : null}
      </TabPanel>)}
    </div>
  );
}

function adaAmount(lovelace: string): string {
  const n = BigInt(lovelace);
  const whole = n / 1_000_000n;
  const frac = n % 1_000_000n;
  if (frac === 0n) return whole.toString();
  return `${whole}.${frac.toString().padStart(6, "0").replace(/0+$/, "")}`;
}

function WalletAsset({
  item,
  ownPage,
  pageAddress,
  collections,
  chain,
}: {
  item: InventoryItem;
  ownPage: boolean;
  pageAddress: string;
  collections: readonly Pick<
    CollectionRecord,
    "policyId" | "title" | "royaltyBps" | "ownerAddress"
  >[];
  chain?: ChainId;
}) {
  const session = useWalletSession();
  const listing = item.status === "listed" ? item.listing : null;
  const holding =
    item.status === "unlisted" ? item.holding : listingToHolding(item.listing);
  const deskChain = listing?.chain ?? chain;
  // An unlisted holding carries display identity only. The staged controller
  // resumes its saved source by unit; this stub cannot authorize recovery.
  const stagedListing: Listing = listing ?? {
    id: `holding:${holding.unit}`,
    venue: "aggro",
    chain: deskChain,
    utxo: { txHash: "", index: 0 },
    asset: { unit: holding.unit, policyId: holding.policyId, assetName: holding.assetName, quantity: holding.quantity },
    name: holding.name,
    image: holding.image ?? "",
    priceLovelace: "0",
    seller: pageAddress,
    collectionPolicyId: holding.policyId,
  };
  const assetHref = assetPath(holding.unit, deskChain);
  const collection = collections.find(
    (row) => row.policyId.toLowerCase() === holding.policyId.toLowerCase(),
  );
  const collectionHref = collectionPath(holding.policyId, deskChain);
  const collectionLabel =
    collection?.title ?? defaultCollectionTitle(holding.policyId);
  const access = listing ? listingAccessForSession(listing, session) : null;
  const networkError = connectedNetworkError(session);
  const [stagedActive, setStagedActive] = useState(false);
  const canUnlist = Boolean(ownPage && listing && access?.canUnlist);
  const canUpdatePrice = Boolean(ownPage && listing && access?.canUpdatePrice);
  const canMigrate = Boolean(ownPage && listing && access?.canMigrate);
  const canList =
    ownPage &&
    !networkError &&
    !stagedActive &&
    item.status === "unlisted" &&
    assetKindFromQuantity(holding.quantity) !== "burned" &&
    sessionHoldsUnit(session.heldUnits, holding.unit);
  const canBuy = Boolean(listing && access?.canBuy);
  const canOfferUnlisted =
    !ownPage &&
    !identitySameAccount(sessionIdentity(session), pageAddress) &&
    !networkError &&
    item.status === "unlisted";
  const offerUnlistedOk =
    canOfferUnlisted && assetKindFromQuantity(holding.quantity) === "nft" && Boolean(pageAddress);
  const showPrice = !listing?.recoveryOnly && (canUpdatePrice || canList || canOfferUnlisted);
  const currencyChain = listing?.chain ?? session.connectedChain ?? undefined;
  const [ada, setAda] = useState(listing ? adaAmount(listing.priceLovelace) : "");
  const [pending, setPending] = useState<TxIntent | null>(null);
  const parsed = parseAdaAmount(ada);
  const canPrice = "lovelace" in parsed;
  const confirmLabel =
    pending?.kind === "unlist"
      ? listing?.recoveryOnly ? "Confirm recovery" : "Confirm unlist"
      : pending?.kind === "list"
        ? "Confirm list"
        : pending?.kind === "offer"
          ? "Confirm offer"
          : pending?.kind === "migrate"
            ? "Confirm migrate"
            : "Confirm price";

  const listedAt = listing?.listedAt ? Date.parse(listing.listedAt) : NaN;
  const listed = Boolean(listing && listingHasAsk(listing));
  const age = listed && Number.isFinite(listedAt)
    ? <time className="tabular" dateTime={listing?.listedAt} data-testid="wallet-listed-ago"><TimeAgo at={listedAt} /></time>
    : undefined;
  // A card with an ask keeps the action row from first paint; any other card has one only when it holds a button.
  const hasActions = listed || canList || canUnlist || canUpdatePrice || canBuy || canOfferUnlisted || Boolean(listing?.auction);

  return (
    <>
      <AssetCard
        data-testid="wallet-asset"
        title={holding.name}
        href={assetHref}
        mediaSeed={holding.unit}
        image={holding.image}
        unit={holding.unit}
        badge={<ActivityKindBadge kind={listing && listingHasAsk(listing) ? "list" : "unlist"} size="s" data-testid="wallet-asset-status" />}
        cornerBadge={<AssetKindBadge quantity={holding.quantity} truncate />}
        subtitle={<Link href={collectionHref} className="block truncate tracking-tight" title={collectionLabel}>{collectionLabel}</Link>}
        aside={listed && listing ? <VenueBadge venue={listing.venue} chain={listing.chain} size="s" /> : undefined}
        quote={listing?.recoveryOnly ? <p className="text-xs text-muted">Owner recovery{age ? <><span aria-hidden="true"> · </span>{age}</> : null}</p>
          : listed && listing ? <ListingCardPrice listing={listing} age={age} /> : undefined}
        fields={ownPage || showPrice ? <div className="flex min-w-0 flex-col gap-2 empty:hidden">
          {ownPage ? <StagedMigrationControl listing={stagedListing} compact onActiveChange={setStagedActive} /> : null}
          {canMigrate && listing ? <BundleMigrationControl listing={listing} compact/> : null}
          {showPrice ? (
            <label className="text-xs text-muted flex flex-wrap items-center gap-1">
              {chainCurrencySymbol(currencyChain)}
              <input
                className="w-full min-w-0 min-h-11 rounded-xl border border-border bg-background px-3 py-2 text-sm text-foreground"
                value={ada}
                onChange={(event) => setAda(event.target.value)}
                inputMode="decimal"
              />
            </label>
          ) : null}
          {"error" in parsed && showPrice ? (
            <p className="text-xs text-danger">{parsed.error}</p>
          ) : null}
        </div> : undefined}
        actions={hasActions ? <div data-testid="wallet-asset-actions" className="relative z-[1] flex min-h-[var(--card-actions-height)] flex-wrap items-center gap-1.5 text-sm">
          {canList ? (
            <Button variant="primary"
              type="button"
              className="btn-card"
              disabled={!canPrice}
              onClick={() => {
                if (!canPrice) return;
                setPending(
                  listIntent([
                    {
                      name: holding.name,
                      priceLovelace: parsed.lovelace.toString(),
                      quantity: holding.quantity,
                      chain: currencyChain,
                      unit: holding.unit,
                    },
                  ]),
                );
              }}
            >
              <Tag className="size-3.5 shrink-0" aria-hidden="true" />List
            </Button>
          ) : null}
          {canUnlist && listing ? (
            <Button
              type="button"
              className="btn-card"
              onClick={() => setPending(unlistIntent([listing]))}
            >
              <PackageMinus className="size-3.5 shrink-0" aria-hidden="true" />{listing.recoveryOnly ? "Recover assets" : "Unlist"}
            </Button>
          ) : null}
          {canUpdatePrice && listing ? (
            <Button variant="primary"
              type="button"
              className="btn-card"
              disabled={!canPrice}
              onClick={() => {
                if (!canPrice) return;
                setPending(
                  updatePriceIntent(listing, parsed.lovelace.toString()),
                );
              }}
            >
              <Pencil className="size-3.5 shrink-0" aria-hidden="true" />Update price
            </Button>
          ) : null}
          {listing?.auction ? <Link href={assetHref} className="btn-primary btn-card">View auction</Link> : null}
          {canBuy && listing ? (
            <>
              <Link
                href={assetHref}
                className="btn-primary btn-card"
              >
                <ShoppingBag className="size-3.5 shrink-0" aria-hidden="true" />Buy
              </Link>
              <AddToCart listing={listing} disabled={!access?.canCart} iconOnly />
            </>
          ) : null}
          {canOfferUnlisted ? (
            <Button variant="primary"
              type="button"
              className="btn-card min-w-0 max-w-full"
              disabled={!offerUnlistedOk || (session.isConnected && !canPrice)}
              title={
                offerUnlistedOk
                  ? undefined
                  : assetKindFromQuantity(holding.quantity) === "burned"
                    ? "This asset is burned"
                    : "Offers are NFT-only (quantity 1)"
              }
              onClick={() => {
                if (!offerUnlistedOk) return;
                if (!session.isConnected) {
                  session.openConnect();
                  return;
                }
                if (!canPrice) return;
                setPending(
                  offerIntent(
                    parsed.lovelace.toString(),
                    {
                      kind: "asset",
                      policyId: holding.policyId,
                      assetName: holding.assetName,
                      name: holding.name,
                    },
                    {
                      offeror: session.address ?? undefined,
                      ownerAddress: pageAddress,
                      sellerAddress: pageAddress,
                      quantity: holding.quantity,
                      chain: currencyChain,
                      royalty: collectionRoyalty(
                        {
                          collectionPolicyId: holding.policyId,
                          seller: pageAddress,
                        },
                        collections,
                      ),
                    },
                  ),
                );
              }}
            >
              <HandCoins className="size-3.5 shrink-0" aria-hidden="true" />
              <span className="truncate">{session.isConnected ? "Offer" : "Connect to offer"}</span>
            </Button>
          ) : null}
        </div> : undefined}
      />
      <TxConfirmDrawer
        open={pending !== null}
        onClose={() => setPending(null)}
        intent={pending}
        confirmLabel={confirmLabel}
      />
    </>
  );
}

function listingToHolding(listing: Listing): WalletHolding {
  return {
    unit: listing.asset.unit,
    policyId: listing.asset.policyId,
    assetName: listing.asset.assetName,
    name: listing.name,
    image: listing.image,
    quantity: listing.asset.quantity,
  };
}
