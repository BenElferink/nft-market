export type NetworkId = "mainnet" | "preprod" | "preview";

/** CIP-30 reports 0 for any test network and 1 for mainnet. */
export type Cip30NetworkId = 0 | 1;

export type WalletNetwork = NetworkId | "testnet" | "unknown";

export function blockfrostBaseUrl(network: NetworkId): string {
  if (network === "mainnet") return "https://cardano-mainnet.blockfrost.io/api/v0";
  if (network === "preprod") return "https://cardano-preprod.blockfrost.io/api/v0";
  return "https://cardano-preview.blockfrost.io/api/v0";
}

export function readAppNetwork(value?: string | null): NetworkId {
  const raw = value ?? process.env.NEXT_PUBLIC_NETWORK;
  if (raw === "mainnet" || raw === "preprod" || raw === "preview") return raw;
  // `next build` sets NODE_ENV=production for local and CI builds. Only a
  // Vercel production deploy must refuse an unset network. Indexer pods
  // check the same variable in assertIndexerNetwork.
  if (process.env.VERCEL_ENV === "production") {
    throw new Error("Set NEXT_PUBLIC_NETWORK to mainnet, preprod, or preview before boot.");
  }
  return "preview";
}

type EnvLike = { readonly [key: string]: string | undefined };

/**
 * Blockfrost project id for `network`. Prefers the matching
 * `BLOCKFROST_PROJECT_ID_{MAINNET|PREPROD|PREVIEW}` so a machine that holds
 * both preview and mainnet keys cannot accidentally index the wrong chain.
 * `BLOCKFROST_PROJECT_ID` and `NEXT_PUBLIC_BLOCKFROST_PROJECT_ID` are last-resort
 * fallbacks (the public one belongs in local `.env` only).
 */
export function blockfrostProjectId(network: NetworkId, env: EnvLike = process.env): string | undefined {
  const keyed =
    network === "mainnet"
      ? env.BLOCKFROST_PROJECT_ID_MAINNET
      : network === "preprod"
        ? env.BLOCKFROST_PROJECT_ID_PREPROD
        : env.BLOCKFROST_PROJECT_ID_PREVIEW;
  const named = keyed?.trim();
  if (named) return named;
  const generic = env.BLOCKFROST_PROJECT_ID?.trim();
  if (generic) return generic;
  const pub = env.NEXT_PUBLIC_BLOCKFROST_PROJECT_ID?.trim();
  return pub || undefined;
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
