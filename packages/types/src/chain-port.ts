import { isChainLive, type ChainId } from "./chains.ts";
import { CONNECTOR_FOR_CHAIN, type WalletConnector } from "./wallets.ts";

/**
 * How a chain groups “this is the same user” without treating every address
 * as independently spendable. Cardano stake keys do **not** map 1:1 onto
 * Bitcoin xpubs - each port implements its own predicate.
 */
export type ChainAccountModel = "cip1852-stake" | "midnight-account";

export type ChainCapabilities = {
  /** CIP-30 `signTx` can submit this chain. True only for Cardano. */
  cardanoWalletCanSign: boolean;
  nativeConnector: WalletConnector;
  accountModel: ChainAccountModel;
};

export const CHAIN_CAPABILITIES: Record<ChainId, ChainCapabilities> = {
  cardano: {
    cardanoWalletCanSign: true,
    nativeConnector: CONNECTOR_FOR_CHAIN.cardano,
    accountModel: "cip1852-stake",
  },
  midnight: {
    cardanoWalletCanSign: false,
    nativeConnector: CONNECTOR_FOR_CHAIN.midnight,
    accountModel: "midnight-account",
  },
};

export function chainCanUseCardanoWallet(chain: ChainId): boolean {
  return CHAIN_CAPABILITIES[chain].cardanoWalletCanSign;
}

/**
 * Connect drawer: CIP-30 list only for live Cardano. Midnight and other
 * Cardano layers stay “soon” until they are live **and** a native connector exists.
 */
export type ConnectDrawerMode = "cip30" | "native-soon" | "chain-soon";

export function connectDrawerMode(chain: ChainId): ConnectDrawerMode {
  if (!isChainLive(chain)) return "chain-soon";
  if (CHAIN_CAPABILITIES[chain].cardanoWalletCanSign) return "cip30";
  return "native-soon";
}

/** Connected wallet as the chain port sees it - fill per connector when a chain goes live. */
export type ChainWalletSession = {
  chain: ChainId;
  connector: WalletConnector;
  /** Preferred receive / change address on this chain. */
  address: string | null;
  /** Spendable payment (or UTXO-owning) addresses the connector actually returned. */
  addresses: string[];
  /**
   * Account grouping id when the chain has one: Cardano stake bech32, etc.
   */
  accountId: string | null;
};

/**
 * Indexer + identity surface each Cardano desk must implement before it is
 * added to `LIVE_CHAINS`. Cardano uses CIP-30 wallets and the backend Ogmios/Kupo/Koios providers;
 * Midnight and other layers stay unimplemented until a native connector and indexer exist.
 */
export type UtxoChainPort = {
  chain: ChainId;
  capabilities: ChainCapabilities;
  parseAddress(value: string): string | null;
  controlsPayment(session: ChainWalletSession, address: string): boolean;
  sameAccount(session: ChainWalletSession, address: string): boolean;
};

export function cardanoChainPort(): Pick<
  UtxoChainPort,
  "chain" | "capabilities"
> {
  return { chain: "cardano", capabilities: CHAIN_CAPABILITIES.cardano };
}
