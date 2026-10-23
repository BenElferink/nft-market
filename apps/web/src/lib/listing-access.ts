import type { ChainId, Listing } from "@aggro/types";
import {
  CHAIN_LABEL,
  DEFAULT_CHAIN,
  VENUE_LABEL,
  assetKindActionReason,
  assetKindFromQuantity,
  chainCanUseCardanoWallet,
  isChainLive,
  listingHasAsk,
  resolveChain,
  venueActionUnavailable,
  venueCan,
  marketOrderCan,
  marketActionReason,
  marketProfileById,
} from "@aggro/types";
import { cardanoBech32ToHex, inferWalletNetwork, readAppNetwork, walletNetworkError, type Cip30NetworkId } from "@aggro/tx";
import { isJpgValueCartListing, marketOrderFitsCart } from "./cart-order";
import { walletOwnerAddress } from "@/lib/asset-owner";
import { sessionHoldsUnit } from "@/lib/wallet-balance";
import { isAggroFeeReceiptUnit } from "@/lib/fee-receipts";
import {
  controlsPayment,
  identityFromAddresses,
  identitySameAccount,
  sameAddress,
  type WalletIdentity,
} from "@/lib/cardano-address";

export type { WalletIdentity };
export { sameAddress };

export type ListingAccess = {
  chain: ChainId;
  isSeller: boolean;
  ownAccount: boolean;
  chainMatch: boolean;
  canBuy: boolean;
  buyDisabledReason?: string;
  canOffer: boolean;
  showOffer: boolean;
  offerDisabledReason?: string;
  canUnlist: boolean;
  canMigrate: boolean;
  /** Separate confirmed recovery and Aggro listing, never an atomic migrate intent. */
  canStagedMigrate: boolean;
  canUpdatePrice: boolean;
  canList: boolean;
  canCart: boolean;
  reason: "guest" | "seller" | "buyer" | "wrong-chain" | "soon";
};

type ListingKey = Pick<Listing, "seller" | "venue"> & {
  marketProfile?: string;
  marketAddress?: string;
  marketOwnerKey?: string;
  chain?: ChainId;
  priceLovelace?: string;
  recoveryOnly?: boolean;
  nativePrice?: Listing["nativePrice"];
  priceAssets?: Listing["priceAssets"];
  marketOrder?: Listing["marketOrder"];
  asset?: Partial<Pick<Listing["asset"], "quantity" | "unit">>;
};

/** Only Wayup's authenticated datum owner can authorize its stake-key recovery. */
function controlsWayupOwner(listing: ListingKey, identity: WalletIdentity): boolean {
  if (listing.venue !== "wayup" || !listing.marketOwnerKey || !/^[0-9a-f]{56}$/.test(listing.marketOwnerKey)) return false;
  const profile = listing.marketProfile ? marketProfileById(listing.marketProfile) : null;
  if (profile?.id !== "wayup-ask" || profile.abi !== "wayup-v2" || profile.venue !== "wayup" || profile.network !== "mainnet" || profile.language !== "PlutusV2") return false;
  try {
    const market = cardanoBech32ToHex(listing.marketAddress ?? ""), header = Number.parseInt(market.slice(0, 2), 16), kind = header >> 4;
    if ((header & 15) !== 1 || ![1, 3, 7].includes(kind) || market.slice(2, 58) !== profile.paymentHash || market.length !== (kind === 7 ? 58 : 114)) return false;
  } catch { return false; }
  return identity.addresses.some(address => {
    try {
      const raw = cardanoBech32ToHex(address), header = Number.parseInt(raw.slice(0, 2), 16), kind = header >> 4;
      if ((header & 15) !== 1 || ![0, 2, 6].includes(kind) || raw.length !== (kind === 6 ? 58 : 114)) return false;
      return raw.slice(2, 58) === listing.marketOwnerKey || (kind === 0 && raw.slice(58) === listing.marketOwnerKey);
    } catch { return false; }
  });
}

function tradeFlags(listing: ListingKey) {
  const kind = assetKindFromQuantity(listing.asset?.quantity);
  const burned = kind === "burned";
  const nft = kind === "nft";
  const buyOk = marketOrderCan(listing, "buy") && !burned;
  const offerOk = venueCan("aggro", "offer") && nft && !listing.recoveryOnly;
  return {
    kind,
    burned,
    nft,
    buyOk,
    offerOk,
    buyDisabledReason: burned
      ? "This asset is burned"
      : !marketOrderCan(listing, "buy")
        ? marketActionReason(listing, "buy") ?? venueActionUnavailable(listing.venue, "buy")
        : undefined,
    offerDisabledReason: assetKindActionReason(kind, "offer") ?? undefined,
  };
}

export function listingAccess(opts: {
  listing: ListingKey;
  connectedAddress?: string | null;
  connectedStake?: string | null;
  connectedAddresses?: string[];
  connectedChain?: ChainId | null;
  identity?: WalletIdentity;
  /** Connected CIP-30 wallet currently holds this NFT (quantity 1). */
  holdsAsset?: boolean;
  /** Set when the connected wallet is on a different Cardano network than the app. */
  networkError?: string | null;
}): ListingAccess {
  const chain = resolveChain(opts.listing.chain);
  // Cardano identity (stake + CIP-30 payment set) does not apply to other UTXO
  // chains. Keep those desks `soon` until a `UtxoChainPort` is wired here.
  if (!isChainLive(chain) || !chainCanUseCardanoWallet(chain)) {
    return {
      chain,
      isSeller: false,
      ownAccount: false,
      chainMatch: false,
      canBuy: false,
      canOffer: false,
      showOffer: false,
      canUnlist: false,
      canMigrate: false,
      canStagedMigrate: false,
      canUpdatePrice: false,
      canList: false,
      canCart: false,
      reason: "soon",
    };
  }
  const identity =
    opts.identity ??
    identityFromAddresses({
      address: opts.connectedAddress,
      stakeAddress: opts.connectedStake,
      addresses: opts.connectedAddresses,
    });
  const connected = Boolean((identity.address || identity.addresses.length > 0) && opts.connectedChain);
  const chainMatch = !opts.connectedChain || opts.connectedChain === chain;
  const owner = walletOwnerAddress(opts.listing.seller);
  const wayupOwner = controlsWayupOwner(opts.listing, identity);
  const ownAccount = Boolean(connected && chainMatch && (wayupOwner || (owner && identitySameAccount(identity, owner))));
  const isSeller = Boolean(connected && chainMatch && (opts.listing.venue === "wayup" ? wayupOwner : owner && controlsPayment(identity, owner)));
  const flags = tradeFlags(opts.listing);
  const listed = listingHasAsk(opts.listing);
  const profile = opts.listing.marketProfile ? marketProfileById(opts.listing.marketProfile) : null;

  if (isAggroFeeReceiptUnit(opts.listing.asset?.unit)) {
    return {
      chain, isSeller: false, ownAccount, chainMatch,
      canBuy: false, canOffer: false, showOffer: false,
      canUnlist: !opts.networkError && listed && isSeller && marketOrderCan(opts.listing, "unlist"),
      canMigrate: false, canStagedMigrate: false, canUpdatePrice: false, canList: false, canCart: false,
      reason: ownAccount ? "seller" : connected ? "buyer" : "guest",
    };
  }

  if (opts.networkError) {
    return {
      chain,
      isSeller: false,
      ownAccount: false,
      chainMatch: true,
      canBuy: false,
      buyDisabledReason: opts.networkError,
      canOffer: false,
      showOffer: true,
      offerDisabledReason: opts.networkError,
      canUnlist: false,
      canMigrate: false,
      canStagedMigrate: false,
      canUpdatePrice: false,
      canList: false,
      canCart: false,
      reason: "buyer",
    };
  }

  if (opts.connectedChain && !chainMatch) {
    return {
      chain,
      isSeller: false,
      ownAccount: false,
      chainMatch: false,
      canBuy: false,
      canOffer: false,
      showOffer: false,
      canUnlist: false,
      canMigrate: false,
      canStagedMigrate: false,
      canUpdatePrice: false,
      canList: false,
      canCart: false,
      reason: "wrong-chain",
    };
  }

  if (connected && chainMatch && opts.holdsAsset) {
    return {
      chain,
      isSeller: false,
      ownAccount: true,
      chainMatch: true,
      canBuy: false,
      canOffer: false,
      showOffer: false,
      canUnlist: false,
      canMigrate: false,
      canStagedMigrate: false,
      canUpdatePrice: false,
      canList: !flags.burned,
      canCart: false,
      reason: "seller",
    };
  }

  if (ownAccount) {
    return {
      chain,
      isSeller,
      ownAccount: true,
      chainMatch: true,
      canBuy: false,
      canOffer: false,
      showOffer: false,
      canUnlist: listed && isSeller && marketOrderCan(opts.listing, "unlist"),
      canMigrate: listed && isSeller && marketOrderCan(opts.listing, "migrate") && !flags.burned,
      canStagedMigrate: listed && isSeller && flags.nft && !opts.listing.recoveryOnly && opts.listing.venue !== "aggro" && profile?.migration === "staged" && marketOrderCan(opts.listing, "unlist"),
      canUpdatePrice: listed && isSeller && venueCan(opts.listing.venue, "updatePrice") && !flags.burned,
      canList: false,
      canCart: false,
      reason: "seller",
    };
  }

  if (!connected) {
    return {
      chain,
      isSeller: false,
      ownAccount: false,
      chainMatch: true,
      canBuy: listed && flags.buyOk,
      buyDisabledReason: listed ? flags.buyDisabledReason : undefined,
      canOffer: flags.offerOk,
      showOffer: true,
      offerDisabledReason: flags.offerDisabledReason,
      canUnlist: false,
      canMigrate: false,
      canStagedMigrate: false,
      canUpdatePrice: false,
      canList: false,
      canCart: listed && flags.buyOk && marketOrderFitsCart(opts.listing) && (isJpgValueCartListing(opts.listing) || !opts.listing.nativePrice && !opts.listing.priceAssets?.length),
      reason: "guest",
    };
  }

  return {
    chain,
    isSeller: false,
    ownAccount: false,
    chainMatch: true,
    canBuy: listed && flags.buyOk,
    buyDisabledReason: listed ? flags.buyDisabledReason : undefined,
    canOffer: flags.offerOk,
    showOffer: true,
    offerDisabledReason: flags.offerDisabledReason,
    canUnlist: false,
    canMigrate: false,
    canStagedMigrate: false,
    canUpdatePrice: false,
    canList: false,
    canCart: listed && flags.buyOk && marketOrderFitsCart(opts.listing) && (isJpgValueCartListing(opts.listing) || !opts.listing.nativePrice && !opts.listing.priceAssets?.length),
    reason: "buyer",
  };
}

export function connectedNetworkError(session: {
  address?: string | null;
  networkId?: Cip30NetworkId | null;
  connectedChain?: ChainId | null;
  isConnected?: boolean;
}): string | null {
  const connected = Boolean(session.isConnected || session.address || session.connectedChain);
  if (!connected) return null;
  const wallet = inferWalletNetwork(session.address, session.networkId ?? null);
  if (wallet === "unknown") return null;
  return walletNetworkError(wallet, readAppNetwork());
}

export function listingAccessForSession(
  listing: ListingKey,
  session: {
    address?: string | null;
    stakeAddress?: string | null;
    addresses?: string[];
    connectedChain?: ChainId | null;
    networkId?: Cip30NetworkId | null;
    isConnected?: boolean;
    heldUnits?: ReadonlySet<string>;
  },
): ListingAccess {
  return listingAccess({
    listing,
    connectedAddress: session.address,
    connectedStake: session.stakeAddress,
    connectedAddresses: session.addresses,
    connectedChain: session.connectedChain,
    holdsAsset: sessionHoldsUnit(session.heldUnits, listing.asset?.unit),
    networkError: connectedNetworkError(session),
  });
}

export function chainConnectHint(chain: ChainId = DEFAULT_CHAIN): string {
  if (!isChainLive(chain) || !chainCanUseCardanoWallet(chain)) {
    return `${CHAIN_LABEL[chain]} trading is coming soon.`;
  }
  const names: Record<ChainId, string> = {
    cardano: "a Cardano wallet",
    midnight: "a Midnight wallet",
  };
  return `Connect ${names[chain]} to trade this NFT.`;
}

export function migrateHint(venue: Listing["venue"], staged = false): string {
  return staged
    ? `Recover from ${VENUE_LABEL[venue]}, then review a separate Aggro listing`
    : `Migrate from ${VENUE_LABEL[venue]} onto Aggro`;
}
