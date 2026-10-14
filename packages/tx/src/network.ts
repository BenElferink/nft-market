export type NetworkId = "mainnet" | "preprod" | "preview";

/** CIP-30 reports 0 for any test network and 1 for mainnet. */
export type Cip30NetworkId = 0 | 1;

export type WalletNetwork = NetworkId | "testnet" | "unknown";

export function readAppNetwork(value?: string | null): NetworkId {
  const raw = value ?? process.env.NEXT_PUBLIC_NETWORK;
  if (raw === "mainnet" || raw === "preprod" || raw === "preview") {
    if (process.env.VERCEL_ENV === "production" && raw !== "mainnet") {
      throw new Error("Production must use Cardano mainnet.");
    }
    return raw;
  }
  // Every environment must select its chain explicitly. Indexer pods also
  // enforce their deployment policy in assertIndexerNetwork.
  throw new Error("Set NEXT_PUBLIC_NETWORK to mainnet, preprod, or preview before boot.");
}

export function networkLabel(network: WalletNetwork): string {
  if (network === "testnet") return "a Cardano test network";
  if (network === "unknown") return "an unknown network";
  return `Cardano ${network}`;
}

export function inferWalletNetwork(
  address?: string | null,
  cip30NetworkId?: Cip30NetworkId | null,
): WalletNetwork {
  const addr = address?.trim() ?? "";
  if (addr.startsWith("addr1")) return "mainnet";
  if (addr.startsWith("addr_test1")) return "testnet";
  if (cip30NetworkId === 1) return "mainnet";
  if (cip30NetworkId === 0) return "testnet";
  return "unknown";
}

export function walletMatchesApp(wallet: WalletNetwork, app: NetworkId): boolean {
  if (wallet === "unknown") return false;
  if (app === "mainnet") return wallet === "mainnet";
  return wallet === "testnet" || wallet === app;
}

export function walletNetworkError(
  wallet: WalletNetwork,
  app: NetworkId,
): string | null {
  if (walletMatchesApp(wallet, app)) return null;
  if (wallet === "unknown") {
    return `Could not detect the wallet network. This market is on ${networkLabel(app)}.`;
  }
  return `This market is on ${networkLabel(app)}. Your wallet is on ${networkLabel(wallet)}. Switch the wallet to ${app} and try again.`;
}
