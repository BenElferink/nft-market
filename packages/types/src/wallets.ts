import type { ChainId } from "./chains.ts";

/**
 * How the browser asks a wallet to sign.
 *
 * - `cip30` - Cardano only (`window.cardano`, Weld).
 * - `native` - Reserved for future Cardano layers (e.g. Midnight). Not CIP-30.
 *
 * CIP-30 cannot be reused for native layer connectors.
 * A future wallet may hold both CIP-1852 and BIP-84 keys from one mnemonic;
 * that product still exposes **two** connectors, not one Cardano API.
 */
export type WalletConnector = "cip30" | "native";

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
  midnight: "native",
};
