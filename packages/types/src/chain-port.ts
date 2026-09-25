import { isChainLive, type ChainId } from "./chains.ts";
import { CONNECTOR_FOR_CHAIN, type WalletConnector } from "./wallets.ts";

/**
 * How a chain groups “this is the same user” without treating every address
 * as independently spendable. Cardano stake keys do **not** map 1:1 onto
 * Bitcoin xpubs - each port implements its own predicate.
 */
export type ChainAccountModel = "cip1852-stake" | "bip32-account";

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
  bitcoin: {
    cardanoWalletCanSign: false,
    nativeConnector: CONNECTOR_FOR_CHAIN.bitcoin,
    accountModel: "bip32-account",
  },
  dogecoin: {
    cardanoWalletCanSign: false,
    nativeConnector: CONNECTOR_FOR_CHAIN.dogecoin,
    accountModel: "bip32-account",
  },
};

export function chainCanUseCardanoWallet(chain: ChainId): boolean {
  return CHAIN_CAPABILITIES[chain].cardanoWalletCanSign;
}

/**
 * Connect drawer: CIP-30 list only for live Cardano. Other reserved UTXO
 * desks stay “soon” until they are live **and** a native connector exists.
 * Never fall back to `window.cardano` for Bitcoin / Dogecoin.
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
   * Account grouping id when the chain has one: Cardano stake bech32, Bitcoin
   * account xpub fingerprint.
   */
  accountId: string | null;
};

/**
 * Indexer + identity surface each UTXO chain must implement before it is
 * added to `LIVE_CHAINS`. Cardano is wired through CIP-30 + Blockfrost today;
 * other ports stay unimplemented until a native connector and an indexer exist.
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
