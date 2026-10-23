import { jpgCancelSourceIdentity } from "./jpg-owner-cancel-review";
import { rawPeerIdentity } from "./tokenriot-raw-peer-review";
import type { Validation } from "@aggro/api";
import { publicAPI } from "./public-api";
import { cnftExchangeCounterIdentity } from "./cnft-exchange-review";
import { pendingTransaction, rememberPending, forgetPending, pendingConfirmed, definitiveRejection, pendingMessage, type RecoveryLookup } from "./pending-transaction";
import { CHAIN_LABEL, CONNECTOR_FOR_CHAIN, resolveChain, type TxIntent } from "@aggro/types";
import {
  cip30CanSignIntent,
  inferWalletNetwork,
  readAppNetwork,
  escrowContribution,
  intentSettlementAmounts,
  walletNetworkError,
  type Cip30NetworkId,
  type NetworkId,
} from "@aggro/tx";

export type SubmitIntentResult =
  | { status: "need-wallet" }
  | { status: "error"; message: string }
  | { status: "pending"; hash: string; message: string }
  | { status: "ok"; message: string; hash?: string };

export type Cip30SignApi = {
  signTx: (txCborHex: string, partialSign?: boolean) => Promise<string>;
  submitTx?: (txCborHex: string) => Promise<string>;
};

/** Persist workflow progress after signing, before any network submission. */
export type ObservedIntentSubmission = { intent: TxIntent; cbor: string; hash: string; wallet: ValidationInput["wallet"] };
export type SubmissionObserver = {
  beforeSign?: (submission: ObservedIntentSubmission) => void | Promise<void>;
  onSigned?: (submission: ObservedIntentSubmission) => void | Promise<void>;
};

export type SubmitHooks = {
  validateUnsigned?: (input: ValidationInput) => Promise<Validation>;
  buildUnsigned?: (input: {
    intent: TxIntent;
    changeAddress: string;
    addresses: string[];
    stakeAddress?: string | null;
  }) => Promise<{ cbor: string; hash?: string }>;
  submitSigned?: (input: {
    unsignedCbor: string;
    witnessCbor: string;
    request: ValidationInput;
  }) => Promise<{ hash: string; pending?: boolean }>;
  transactionStatus?: (hash: string) => Promise<{ confirmed: boolean }>;
  recoverPending?: RecoveryLookup;
};

type ValidationInput = { feeQuoteId?: string; cbor: string; bodyHash: string; intent: TxIntent; wallet: { changeAddress: string; addresses: string[]; stakeAddress?: string | null } };

async function defaultBuild(input: { intent: TxIntent; changeAddress: string; addresses: string[]; stakeAddress?: string | null }) {
  return (await import("./browser-tx")).buildBrowserTransaction(input);
}
async function defaultSubmit(input: { unsignedCbor: string; witnessCbor: string; request: ValidationInput }) {
  const row = await publicAPI.submitTransaction({ body: { ...input.request, witnesses: input.witnessCbor }, deadlineMs: 35_000 });
  if (row.txHash !== input.request.bodyHash) throw new Error("Submitted transaction body hash changed.");
  return { hash: row.txHash, ...(row.pending ? { pending: true } : {}) };
}

/** Check the server's independently resolved amounts before opening CIP-30. */
function assertConfirmation(intent: TxIntent, builtHash: string, result: Validation) {
  if (!/^[a-f0-9]{64}$/.test(builtHash) || result.bodyHash !== builtHash) throw new Error("Validated transaction body hash differs from the browser transaction.");
  if (!/^[0-9]+$/.test(result.expiresAtSlot) || !result.requiredKeys.length) throw new Error("Invalid transaction validation context.");
  const shown = (...labels: string[]) => intent.payouts.reduce((sum, row) => sum + (row.label && labels.includes(row.label) ? BigInt(row.lovelace) : 0n), 0n);
  const checkAmount = (field: keyof Validation["confirmation"], expected: bigint) => {
    if (BigInt(result.confirmation[field] ?? "0") !== expected) throw new Error("Validated confirmation amounts changed. Refresh and confirm again.");
  };
  const check = (field: keyof Validation["confirmation"], ...labels: string[]) => checkAmount(field, shown(...labels));
  check("serviceLovelace", "Aggro service fee");
  if (["buy", "accept-offer", "offer"].includes(intent.kind)) {
    const amounts = intentSettlementAmounts(intent);
    checkAmount("sellerLovelace", amounts.seller);
    checkAmount("royaltyLovelace", amounts.royalty);
    checkAmount("venueFeeLovelace", amounts.venueFee);
    if (intent.kind !== "offer") checkAmount("nftDepositLovelace", amounts.nftDeposit);
  }
  if (BigInt(result.confirmation.escrowContributionLovelace ?? "0") !== escrowContribution(intent)) throw new Error("Validated order funding changed. Refresh and confirm again.");
  if (["list", "unlist", "update-price", "migrate"].includes(intent.kind)) check("askLovelace", "Ask", "Asks", "New ask");
  if (["cancel-offer", "reject-offer"].includes(intent.kind)) check("bidLovelace", "Returned to you", "Returned to offeror");
}

/** Quotes and displayed prices can change while the submitted action stays identical. */
export function sameIntentAction(a: TxIntent | undefined, b: TxIntent | null | undefined): boolean {
  if (!a || !b) return false;
  const identity = (intent: TxIntent): unknown => {
    const spec = intent.build;
    if (!spec) return intent.description;
    const order = (row: { utxo: { txHash: string; index: number }; venue: string; marketProfile?: string }) => [row.venue, row.marketProfile, row.utxo.txHash, row.utxo.index];
    if (spec.action === "buy") return [spec.action, spec.listings.map(order), spec.selectedPaymentUnit ?? "", spec.selectedPayments ?? [], spec.selectedReceives ?? null];
    if (spec.action === "unlist") return [spec.action,spec.listings.map(order),spec.cnftAction];
    if (spec.action === "migrate") return [spec.action, order(spec.listing),spec.items?.map(item=>[item.unit,item.quantity??"1",item.priceLovelace,item.sourceUtxo])];
    if (spec.action === "redeem-activity") return [spec.action,spec.escrows.map(order),cnftExchangeCounterIdentity(spec.exchangeCounter)];
    if (spec.action === "settle-auction") return [spec.action,order(spec.auction),spec.auctionAction,spec.bids?.map(order)??[]];
    if (spec.action === "cancel-offer") return [spec.action, order(spec.offer),spec.offers?.map(order),spec.cnftAction,jpgCancelSourceIdentity(spec.jpgCancelSource)];
    if (spec.action === "accept-offer" || spec.action === "reject-offer") return [spec.action, order(spec.offer), spec.listing ? order(spec.listing) : null, spec.action === "accept-offer" ? [spec.assetUnit,spec.selectedPayments??[],spec.selectedReceives??null,rawPeerIdentity(spec.sourceOrder)] : undefined];
    return spec;
  };
  return JSON.stringify([a.kind,a.chain,a.venue,identity(a)]) === JSON.stringify([b.kind,b.chain,b.venue,identity(b)]);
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
  /** Fences every asynchronous step to the wallet session that began review. */
  isCurrent?: () => boolean;
  observer?: SubmissionObserver;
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
    const assertCurrent = () => { if (opts.isCurrent?.() === false) throw new Error("The wallet session changed. Review this action again before signing."); };
    assertCurrent();
    const pending = pendingTransaction(changeAddress);
    if (pending) {
      const confirmed = await pendingConfirmed(pending, opts.hooks?.transactionStatus,opts.hooks?.recoverPending);
      assertCurrent();
      if (confirmed) {
        const request = pending.request as { intent?: TxIntent };
        if (pending.kind==="market" && sameIntentAction(request.intent,opts.intent)) return { status: "ok", hash: pending.hash, message: `${opts.intent.description} confirmed (${shortHash(pending.hash)}).` };
        return {status:"error",message:"The previous transaction is confirmed. Review this action again."};
      }
      return {status:"pending",hash:pending.hash,message:pendingMessage(pending.hash)};
    }
    if (!opts.hooks?.buildUnsigned && opts.intent.aggroService && (!opts.intent.feeQuote || Date.parse(opts.intent.feeQuote.expiresAt) <= Date.now())) throw new Error("Your service fee quote expired or is missing. Close and review this action again.");
    const built = await (opts.hooks?.buildUnsigned ?? defaultBuild)({
      intent: opts.intent,
      changeAddress,
      addresses: opts.addresses?.length ? opts.addresses : [changeAddress],
      stakeAddress: opts.stakeAddress,
    });
    assertCurrent();
    if (!opts.walletApi?.signTx) {
      return {
        status: "error",
        message: "The connected wallet cannot sign this transaction. Reconnect and try again.",
      };
    }
    if (!built.hash) throw new Error("The browser builder did not return a transaction body hash.");
    const request: ValidationInput = { feeQuoteId: opts.intent.feeQuote?.id, cbor: built.cbor, bodyHash: built.hash, intent: opts.intent, wallet: {
      changeAddress, addresses: opts.addresses?.length ? opts.addresses : [changeAddress], stakeAddress: opts.stakeAddress,
    } };
    const validation = await (opts.hooks?.validateUnsigned ?? (input => publicAPI.validateTransaction({ body: input })))(request);
    assertCurrent();
    assertConfirmation(opts.intent, built.hash, validation);
    await opts.observer?.beforeSign?.({ intent: opts.intent, cbor: built.cbor, hash: built.hash, wallet: request.wallet });
    assertCurrent();
    const witness = await opts.walletApi.signTx(built.cbor, true);
    const entry = { kind: "market" as const, hash: built.hash, wallet: changeAddress, request: { ...request, witnesses: witness } };
    rememberPending(entry);
    await opts.observer?.onSigned?.({ intent: opts.intent, cbor: built.cbor, hash: built.hash, wallet: request.wallet });
    // A wallet may change while its signature prompt is open. Preserve that
    // exact signed body for explicit recovery, without sending it automatically.
    if (opts.isCurrent?.() === false) return { status: "pending", hash: built.hash, message: pendingMessage(built.hash) };
    let submitted: { hash: string; pending?: boolean };
    try { submitted = await (opts.hooks?.submitSigned ?? defaultSubmit)({
      unsignedCbor: built.cbor,
      witnessCbor: witness,
      request,
    }); } catch (error) {
      if (definitiveRejection(error)) { forgetPending(changeAddress,entry.hash); throw error; }
      if (error instanceof Error && /body hash changed/.test(error.message)) throw error;
      if (await pendingConfirmed(entry,opts.hooks?.transactionStatus,opts.hooks?.recoverPending)) return {status:"ok",hash:built.hash,message:`${opts.intent.description} confirmed (${shortHash(built.hash)}).`};
      return {status:"pending",hash:built.hash,message:pendingMessage(built.hash)};
    }
    if (submitted.hash!==built.hash) throw new Error("Submitted transaction body hash changed.");
    // A matching provider acknowledgement is not ledger settlement. Keep the
    // original signed body recoverable until its confirmation is observed.
    const confirmed = await pendingConfirmed(entry,opts.hooks?.transactionStatus,opts.hooks?.recoverPending);
    assertCurrent();
    if (!confirmed) return {status:"pending",hash:built.hash,message:pendingMessage(built.hash)};
    forgetPending(changeAddress,entry.hash);
    return {
      status: "ok",
      hash: built.hash,
      message: `${opts.intent.description} confirmed (${shortHash(built.hash)}).`,
    };
  } catch (error) {
    const message = error instanceof Error ? error.message : "Signing failed.";
    return { status: "error", message };
  }
}
