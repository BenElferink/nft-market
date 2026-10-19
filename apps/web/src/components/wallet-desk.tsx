"use client";

import { Button } from "@/components/ui/button";
import { Tag, PackageMinus, Pencil, ArrowRightLeft, ShoppingBag, HandCoins } from "lucide-react";

import { Tabs, TabPanel } from "@/components/ui/tabs";

import { publicAPI } from "@/lib/public-api";
import { useEffect, useMemo, useState } from "react";
import Link from "next/link";
import type {
  ChainId,
  CollectionRecord,
  Listing,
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
  formatAda,
  listIntent,
  migrateIntent,
  offerIntent,
  unlistIntent,
  updatePriceIntent,
} from "@aggro/tx";
import { Badge } from "@/components/badge";
import { MediaWell, NftMedia } from "@/components/nft-media";
import {
  AssetKindBadge,
  ChainBadge,
  ListingBadges,
} from "@/components/venue-badge";
import { PageIntro } from "@/components/page-intro";
import { TxConfirmDrawer } from "@/components/tx-confirm-drawer";
import { VirtualGrid } from "@/components/virtual-grid";
import { useWalletSession } from "@/components/wallet-session";
import { shortAddr } from "@/lib/address";
import { identitySameAccount, ownsWalletPage, sessionIdentity } from "@/lib/cardano-address";
import { connectedNetworkError, listingAccessForSession, migrateHint } from "@/lib/listing-access";
import { sessionHoldsUnit } from "@/lib/wallet-balance";
import { AddToCart } from "@/lib/cart";
import { parseAdaAmount } from "@/lib/sanitize";
import {
  holdingFromUnit,
  splitWalletInventory,
  type InventoryItem,
  type WalletHolding,
} from "@/lib/wallet-inventory";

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
  const inventory = useMemo(() => {
    const nftListings = listings.filter((listing) => isCatalogNft(listing.asset));
    const nftHoldings = holdings.filter((holding) =>
      isCatalogNft({ quantity: holding.quantity, assetName: holding.assetName }),
    );
    return splitWalletInventory(
      nftListings,
      { address, addresses: pageAddresses, stakeAddress: pageStake },
      nftHoldings,
    );
  }, [listings, address, pageAddresses, pageStake, holdings]);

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
      <p className="break-all font-mono text-xs text-muted" title={address}>
        {address}
      </p>
      <Tabs id="wallet-inventory" label="Wallet inventory" value={tab} onChange={setTab} className="seg" options={[
        { value: "listed", label: `Listed ${compactNumber(inventory.listed.length)}` },
        { value: "unlisted", label: `Unlisted ${compactNumber(inventory.unlisted.length)}` },
      ]} />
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
      <VirtualGrid
        items={rows}
        getKey={(item) =>
          item.status === "listed" ? item.listing.id : item.holding.unit
        }
        estimateRowHeight={380}
        columns={{ min: 2, mid: 3, max: 4 }}
        empty={lookup && lookup !== "loading" ? null :
          <p className="text-sm text-muted">
            {lookup === "loading"
              ? "Loading wallet…"
              : tab === "listed"
                ? "No open asks from this wallet."
                : "No unlisted NFTs found in this wallet."}
          </p>
        }
        render={(item) => (
          <WalletAsset
            item={item}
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
  const assetHref = assetPath(holding.unit, deskChain);
  const collection = collections.find(
    (row) => row.policyId.toLowerCase() === holding.policyId.toLowerCase(),
  );
  const collectionHref = collectionPath(holding.policyId, deskChain);
  const collectionLabel =
    collection?.title ?? defaultCollectionTitle(holding.policyId);
  const access = listing ? listingAccessForSession(listing, session) : null;
  const networkError = connectedNetworkError(session);
  const canUnlist = Boolean(ownPage && listing && access?.canUnlist);
  const canUpdatePrice = Boolean(ownPage && listing && access?.canUpdatePrice);
  const canMigrate = Boolean(ownPage && listing && access?.canMigrate);
  const canList =
    ownPage &&
    !networkError &&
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
  const showPrice = canUnlist || canUpdatePrice || canList || canOfferUnlisted;
  const currencyChain = listing?.chain ?? session.connectedChain ?? undefined;
  const [ada, setAda] = useState(listing ? adaAmount(listing.priceLovelace) : "");
  const [pending, setPending] = useState<TxIntent | null>(null);
  const parsed = parseAdaAmount(ada);
  const canPrice = "lovelace" in parsed;
  const confirmLabel =
    pending?.kind === "unlist"
      ? "Confirm unlist"
      : pending?.kind === "list"
        ? "Confirm list"
        : pending?.kind === "offer"
          ? "Confirm offer"
          : pending?.kind === "migrate"
            ? "Confirm migrate"
            : "Confirm price";

  return (
    <article
      data-testid="wallet-asset"
      className="market-card flex h-full min-w-0 flex-col overflow-hidden"
    >
      <Link href={assetHref} className="block">
        <MediaWell>
          <NftMedia
            seed={holding.unit}
            name={holding.name}
            image={holding.image}
            sizes="(max-width: 639px) 50vw, (max-width: 1023px) 33vw, 25vw"
          />
        </MediaWell>
      </Link>
      <div className="flex flex-1 flex-col gap-2 p-3">
        <div className="flex min-w-0 flex-wrap items-start justify-between gap-2">
          <Link
            href={assetHref}
            className="min-w-0 max-w-full truncate text-sm font-semibold tracking-tight"
          >
            {holding.name}
          </Link>
          {listing ? (
            <ListingBadges
              venue={listing.venue}
              quantity={listing.asset.quantity}
              chain={listing.chain}
            />
          ) : (
            <span className="badge-row justify-end gap-1.5">
              <Badge size="s" variant="down" icon={<PackageMinus className="size-3.5" />}>Unlisted</Badge>
              <AssetKindBadge quantity={holding.quantity} />
            </span>
          )}
        </div>
        <Link href={collectionHref} className="truncate text-xs tracking-tight">
          {collectionLabel}
        </Link>
        {listing && listingHasAsk(listing) ? (
          <p className="tabular text-sm text-muted">
            {formatAda(listing.priceLovelace, listing.chain)}
          </p>
        ) : null}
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
        <div className="mt-auto flex flex-wrap gap-1.5">
          {canList ? (
            <Button variant="primary"
              type="button"
              className="max-w-full whitespace-normal px-2.5 py-1 text-xs"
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
              className="max-w-full whitespace-normal px-2.5 py-1 text-xs"
              onClick={() => setPending(unlistIntent([listing]))}
            >
              <PackageMinus className="size-3.5 shrink-0" aria-hidden="true" />Unlist
            </Button>
          ) : null}
          {canUpdatePrice && listing ? (
            <Button variant="primary"
              type="button"
              className="max-w-full whitespace-normal px-2.5 py-1 text-xs"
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
          {canMigrate && listing ? (
            <Button variant="primary"
              type="button"
              className="max-w-full whitespace-normal px-2.5 py-1 text-xs"
              title={migrateHint(listing.venue)}
              onClick={() => setPending(migrateIntent(listing))}
            >
              <ArrowRightLeft className="size-3.5 shrink-0" aria-hidden="true" />Migrate to Aggro
            </Button>
          ) : null}
          {canBuy && listing ? (
            <>
              <Link
                href={assetHref}
                className="btn-primary max-w-full whitespace-normal px-2.5 py-1 text-xs"
              >
                <ShoppingBag className="size-3.5 shrink-0" aria-hidden="true" />Buy
              </Link>
              <AddToCart listing={listing} />
            </>
          ) : null}
          {canOfferUnlisted ? (
            <Button variant="primary"
              type="button"
              className="max-w-full whitespace-normal px-2.5 py-1 text-xs"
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
              {session.isConnected ? "Offer" : "Connect to offer"}
            </Button>
          ) : null}
        </div>
      </div>
      <TxConfirmDrawer
        open={pending !== null}
        onClose={() => setPending(null)}
        intent={pending}
        confirmLabel={confirmLabel}
      />
    </article>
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
