import type { ChainId } from "./chains.ts";

/**
 * How the browser asks a wallet to sign.
 *
 * - `cip30` - Cardano only (`window.cardano`, Weld).
 * - `psbt` - Bitcoin / Dogecoin (BIP-174 PSBT, BIP-322 message). Not CIP-30.
 *
 * CIP-30 cannot be reused for `psbt`: different curves and tx encodings.
 * A future wallet may hold both CIP-1852 and BIP-84 keys from one mnemonic;
 * that product still exposes **two** connectors, not one Cardano API.
 */
export type WalletConnector = "cip30" | "psbt";

/** Display row for the connect drawer. Cardano lists come from Weld CIP-30. */
export type CatalogWallet = {
  key: string;
  displayName: string;
  website: string;
  chain: ChainId;
  connector: WalletConnector;
  /** True when Aggro can actually connect this wallet today. */
  live: boolean;
  icon?: string;
};

export const CONNECTOR_FOR_CHAIN: Record<ChainId, WalletConnector> = {
  cardano: "cip30",
  bitcoin: "psbt",
  dogecoin: "psbt",
};
