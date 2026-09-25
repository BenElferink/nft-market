import {
  chainCanUseCardanoWallet,
  isChainLive,
  resolveChain,
  type ChainId,
} from "@aggro/types";
import { walletOwnerAddress } from "@/lib/asset-owner";
import { controlsPayment, type WalletIdentity } from "@/lib/cardano-address";

/**
 * Aggro Bid datum has no seller. John lists → NFT sits on the Ask script,
 * John still owns it. Alex buys → listing is consumed, Alex owns it, and the
 * bid stays live for Alex to accept or reject.
 */
export function sessionCanFillOffer(opts: {
  identity: WalletIdentity;
  connectedChain?: ChainId | null;
  chain?: ChainId;
  /** Ask datum seller while listed. Ignored when it is a script. */
  listingSeller?: string | null;
  /** Connected wallet holds this NFT unlisted (after a buy or transfer). */
  holdsAsset?: boolean;
}): boolean {
  const chain = resolveChain(opts.chain);
  if (!isChainLive(chain) || !chainCanUseCardanoWallet(chain)) return false;
  if (opts.connectedChain && opts.connectedChain !== chain) return false;
  const connected = Boolean(
    opts.connectedChain && (opts.identity.address || opts.identity.addresses.length > 0),
  );
  if (!connected) return false;
  if (opts.holdsAsset) return true;
  const owner = walletOwnerAddress(opts.listingSeller);
  return Boolean(owner && controlsPayment(opts.identity, owner));
}

export function offerFillPayoutAddress(opts: {
  identity: WalletIdentity;
  listingSeller?: string | null;
  holdsAsset?: boolean;
}): string {
  if (opts.holdsAsset) {
    return walletOwnerAddress(opts.identity.address) ?? "";
  }
  return walletOwnerAddress(opts.listingSeller) ?? "";
}
