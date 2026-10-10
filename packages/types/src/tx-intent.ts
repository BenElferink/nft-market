import type { ChainId } from "./chains.ts";
import type { Listing, Offer } from "./models.ts";

export type PayoutSide = "debit" | "credit" | "info";

export type Payout = {
  address: string;
  lovelace: string;
  /** Human label for fee previews. Never show a raw policy-owner address as the fee name. */
  label?: string;
  /**
   * How this line counts in checkout Total.
   * debit (default): ADA leaving the signer this tx
   * credit: ADA the signer receives
   * info: shown, not summed (locked ask, refund from a script)
   */
  side?: PayoutSide;
};

export type TxIntentKind =
  | "list"
  | "unlist"
  | "buy"
  | "offer"
  | "cancel-offer"
  | "accept-offer"
  | "reject-offer"
  | "migrate"
  | "registry-update"
  | "update-price";

/** Operand the Evolution builder needs. Fee preview still uses `payouts`. */
export type TxBuildTarget =
  | { kind: "collection"; policyId: string }
  | { kind: "asset"; policyId: string; assetName: string };

export type TxBuildListItem = {
  unit: string;
  priceLovelace: string;
  quantity?: string;
  name?: string;
};

export type TxBuildSpec =
  | { action: "list"; items: TxBuildListItem[] }
  | { action: "buy"; listings: Listing[] }
  | { action: "unlist"; listings: Listing[] }
  | { action: "update-price"; listing: Listing; newPriceLovelace: string }
  | { action: "offer"; amountLovelace: string; target: TxBuildTarget; offeror?: string }
  | { action: "cancel-offer"; offer: Offer }
  | { action: "accept-offer"; offer: Offer; listing?: Listing; assetUnit?: string }
  | { action: "reject-offer"; offer: Offer; listing?: Listing }
  | { action: "migrate"; listing: Listing };

export type TxIntent = {
  kind: TxIntentKind;
  venue: string;
  description: string;
  /**
   * Home chain. Omit = Cardano. Non-Cardano UTXO intents need the chain’s
   * native connector (`psbt`), not CIP-30.
   */
  chain?: ChainId;
  /** True when Aggro validators must receive the service output. */
  aggroService: boolean;
  payouts: Payout[];
  notes: string[];
  /** Evolution builder operands. Omit on preview-only intents. */
  build?: TxBuildSpec;
};
