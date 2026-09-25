import { CHAIN_LABEL, CONNECTOR_FOR_CHAIN, resolveChain, type TxIntent } from "@aggro/types";
import {
  cip30CanSignIntent,
  inferWalletNetwork,
  readAppNetwork,
  walletNetworkError,
  type Cip30NetworkId,
  type NetworkId,
} from "@aggro/tx";

export type SubmitIntentResult =
  | { status: "need-wallet" }
  | { status: "error"; message: string }
  | { status: "ok"; message: string };

export type Cip30SignApi = {
  signTx: (txCborHex: string, partialSign?: boolean) => Promise<string>;
  submitTx?: (txCborHex: string) => Promise<string>;
};

export type SubmitHooks = {
  buildUnsigned?: (input: {
    intent: TxIntent;
    changeAddress: string;
    addresses: string[];
    stakeAddress?: string | null;
  }) => Promise<{ cbor: string; hash?: string }>;
  submitSigned?: (input: {
    unsignedCbor: string;
    witnessCbor: string;
  }) => Promise<{ hash: string }>;
};

async function defaultBuild(input: {
  intent: TxIntent;
  changeAddress: string;
  addresses: string[];
  stakeAddress?: string | null;
}): Promise<{ cbor: string; hash?: string }> {
  const res = await fetch("/api/tx/build", {
    method: "POST",
    headers: { "content-type": "application/json" },
    body: JSON.stringify(input),
  });
  const body = (await res.json().catch(() => ({}))) as { cbor?: string; hash?: string; error?: string };
  if (!res.ok || !body.cbor) {
    throw new Error(body.error || `Could not build the ${input.intent.kind} transaction.`);
  }
  return { cbor: body.cbor, hash: body.hash };
}

async function defaultSubmit(input: {
  unsignedCbor: string;
  witnessCbor: string;
}): Promise<{ hash: string; cbor?: string }> {
  const res = await fetch("/api/tx/submit", {
    method: "POST",
    headers: { "content-type": "application/json" },
    body: JSON.stringify(input),
  });
  const body = (await res.json().catch(() => ({}))) as { hash?: string; cbor?: string; error?: string };
  if (!res.ok || !body.hash) {
    throw new Error(body.error || "The network rejected the transaction.");
  }
  return { hash: body.hash, cbor: body.cbor };
}

function shortHash(hash: string): string {
  const raw = hash.trim();
  if (raw.length <= 16) return raw;
  return `${raw.slice(0, 8)}…${raw.slice(-6)}`;
}

export async function evaluateSubmit(opts: {
  intent: TxIntent;
  connected: boolean;
  address?: string | null;
  networkId?: Cip30NetworkId | null;
  appNetwork?: NetworkId;
  addresses?: string[];
  stakeAddress?: string | null;
  walletApi?: Cip30SignApi | null;
  hooks?: SubmitHooks;
}): Promise<SubmitIntentResult> {
  if (!opts.connected) return { status: "need-wallet" };
  if (!cip30CanSignIntent(opts.intent)) {
    const chain = resolveChain(opts.intent.chain);
    return {
      status: "error",
      message: `${CHAIN_LABEL[chain]} needs a ${CONNECTOR_FOR_CHAIN[chain]} wallet. A Cardano CIP-30 wallet cannot sign that chain.`,
    };
  }
  const app = opts.appNetwork ?? readAppNetwork(process.env.NEXT_PUBLIC_NETWORK);
  const mismatch = walletNetworkError(inferWalletNetwork(opts.address, opts.networkId), app);
  if (mismatch) return { status: "error", message: mismatch };
  const changeAddress = opts.address?.trim();
  if (!changeAddress) {
    return { status: "error", message: "Connect a Cardano wallet to sign this transaction." };
  }
  if (!opts.walletApi?.signTx && !opts.hooks?.buildUnsigned) {
    return {
      status: "error",
      message: "The connected wallet cannot sign this transaction. Reconnect and try again.",
    };
  }
  try {
    const built = await (opts.hooks?.buildUnsigned ?? defaultBuild)({
      intent: opts.intent,
      changeAddress,
      addresses: opts.addresses?.length ? opts.addresses : [changeAddress],
      stakeAddress: opts.stakeAddress,
    });
    if (!opts.walletApi?.signTx) {
      return {
        status: "error",
        message: "The connected wallet cannot sign this transaction. Reconnect and try again.",
      };
    }
    const witness = await opts.walletApi.signTx(built.cbor, true);
    const submitted = await (opts.hooks?.submitSigned ?? defaultSubmit)({
      unsignedCbor: built.cbor,
      witnessCbor: witness,
    });
    return {
      status: "ok",
      message: `${opts.intent.description} submitted (${shortHash(submitted.hash || built.hash || "")}).`,
    };
  } catch (error) {
    const message = error instanceof Error ? error.message : "Signing failed.";
    return { status: "error", message };
  }
}
