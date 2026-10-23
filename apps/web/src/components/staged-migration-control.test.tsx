import type { PropsWithChildren } from "react";
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { PublicUTxO } from "@aggro/api";
import { cardanoHexToBech32 } from "@aggro/tx/address";
import { VENUE_ADDRESSES, type Listing, type TxIntent } from "@aggro/types";
import { addressFromPaymentStake } from "@aggro/tx/scripts";
import { listIntent, unlistIntent } from "@aggro/tx";
import { deriveStagedRecoveryProof } from "@aggro/tx/staged-recovery";
import deployments from "../../../../packages/tx/test-fixtures/legacy-deployments.json";
import { stagedC8UI } from "../../../../packages/tx/test-fixtures/staged-c8-ui";
import { mockBaseLoyalty } from "@/test/loyalty-fixtures";
import { clearHolderBenefits } from "@/lib/holder-benefits";
import { publicAPI } from "@/lib/public-api";
import { pendingTransaction, rememberPending } from "@/lib/pending-transaction";
import { createStagedMigration, readStagedMigration, updateStagedMigration } from "@/lib/staged-migration";
import type { SubmissionObserver, SubmitIntentResult } from "@/lib/submit-intent";
import { MockWalletSession, useWalletSession, WalletSessionContext, type WalletSession } from "./wallet-session";
import { ToastProvider } from "./toast";
import { StagedMigrationControl } from "./staged-migration-control";

const key = "11".repeat(28), address = addressFromPaymentStake(key, "77".repeat(28), "mainnet"), otherAddress = addressFromPaymentStake("22".repeat(28), "77".repeat(28), "mainnet");
const unit = "aa".repeat(28) + "41";
const listing: Listing = { id: "legacy-controller", venue: "jpg-v2", chain: "cardano", marketProfile: "jpg-legacy-buysell", marketAddress: VENUE_ADDRESSES["jpg-v2-buysell"], marketOwnerKey: key, seller: address, utxo: { txHash: "cc".repeat(32), index: 0 }, asset: { policyId: unit.slice(0, 56), assetName: unit.slice(56), unit, quantity: "1" }, name: "Staged NFT", image: "", priceLovelace: "42000000", collectionPolicyId: unit.slice(0, 56) };
// Canonical SDK-produced body fixture. Its raw body hash is independently
// checked by the real proof helper in each test; no recovery helper is mocked.
const body = "a500d9010281825820cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc000181825839011111111111111111111111111111111111111111111111111111111177777777777777777777777777777777777777777777777777777777821a002dc6c0a1581caaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa1414101021a00030d40031a000186a00ed9010281581c11111111111111111111111111111111111111111111111111111111";
const recoveryHash = "61a607895fc9b372926204acfdd01c4b44ba51a507de30f182ec928ad7823438";
const program = deployments.profiles.find(profile => profile.id === "jpg-legacy-buysell")!.cbor;
const recoveryCbor = `84${body}a203d901028159${(program.length / 2).toString(16).padStart(4, "0")}${program}05a182000082d87a80820101f5f6`;
const outputCbor = "825839011111111111111111111111111111111111111111111111111111111177777777777777777777777777777777777777777777777777777777821a002dc6c0a1581caaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa1414101";
const ownedCbor = `82825820${recoveryHash}00${outputCbor}`;
const declaredWallet = { changeAddress: address, addresses: [address] };
const recovery = { hash: recoveryHash, cbor: recoveryCbor, wallet: declaredWallet };
const nodeOutput: PublicUTxO = { txHash: recoveryHash, index: 0, address, lovelace: "3000000", assets: [{ unit, quantity: "1" }] };
const secondHash = "ee".repeat(32);
let royalty = "500";
let token: object = {};
const walletSigns = vi.fn();

function deferred<T>() { let resolve!: (value: T) => void; const promise = new Promise<T>(done => { resolve = done; }); return { promise, resolve }; }
function ProviderToken({ children }: PropsWithChildren) { const session = useWalletSession(); return <WalletSessionContext.Provider value={{ ...session, sessionToken: token }}>{children}</WalletSessionContext.Provider>; }
function view(submit: WalletSession["submitIntent"], refresh: NonNullable<WalletSession["refreshUtxos"]>, selectedAddress: string | null = address, networkId: 0 | 1 = 1, selectedListing = listing) {
  return <ToastProvider><MockWalletSession address={selectedAddress} addresses={selectedAddress ? [selectedAddress] : []} chain={selectedAddress ? "cardano" : null} networkId={networkId} submitIntent={submit} refreshUtxos={refresh}><ProviderToken><StagedMigrationControl listing={selectedListing} /></ProviderToken></MockWalletSession></ToastProvider>;
}
function saveRecovery(recovered = false) { return updateStagedMigration(createStagedMigration(listing, "mainnet", "42000000"), { recovery, recovered }); }
async function openMigration() { fireEvent.click(await screen.findByRole("button", { name: /(?:Migrate in two steps|Resume Aggro migration)/ })); await screen.findByTestId("staged-migration-drawer"); }
async function reviewRecovery() { await openMigration(); fireEvent.click(await screen.findByRole("button", { name: "Review recovery" })); await waitFor(() => expect(screen.getByTestId("tx-confirm")).toBeEnabled()); }
async function closeReview() { fireEvent.click(screen.getByRole("button", { name: "Close drawer" })); await screen.findByTestId("staged-migration-drawer"); }
function signingSubmit(result: SubmitIntentResult = { status: "pending", hash: recoveryHash, message: "Recovery pending" }) {
  return vi.fn(async (intent: TxIntent, observer?: SubmissionObserver): Promise<SubmitIntentResult> => {
    const signed = { intent, cbor: intent.kind === "list" ? "00" : recoveryCbor, hash: intent.kind === "list" ? secondHash : recoveryHash, wallet: declaredWallet };
    await observer?.beforeSign?.(signed);
    walletSigns(intent);
    rememberPending({ kind: "market", wallet: address, hash: signed.hash, request: { intent, cbor: signed.cbor, bodyHash: signed.hash, wallet: declaredWallet, witnesses: "00" } });
    await observer?.onSigned?.(signed);
    return result;
  });
}

beforeEach(() => {
  token = {}; royalty = "500"; walletSigns.mockReset(); sessionStorage.clear(); clearHolderBenefits(); mockBaseLoyalty();
  vi.spyOn(publicAPI, "prepareTransaction").mockImplementation(async ({ body }) => body.intent.build?.action === "list" ? { ...body.intent, build: { ...body.intent.build, items: body.intent.build.items.map(item => ({ ...item, maxRoyaltyBps: royalty })) } } : body.intent);
  vi.spyOn(publicAPI, "utxos").mockResolvedValue([nodeOutput]);
  vi.spyOn(publicAPI, "transactionStatus").mockResolvedValue({ txHash: recoveryHash, confirmed: false, slot: 0 });
  vi.spyOn(publicAPI, "recoverTransaction").mockImplementation(async ({ path }) => ({ txHash: path.hash, expiredUnspent: false }));
  vi.spyOn(publicAPI, "submitTransaction").mockImplementation(async ({ body }) => { if (!body.bodyHash) throw new Error("Missing saved body hash"); return { txHash: body.bodyHash, pending: true }; });
});
afterEach(() => { cleanup(); vi.restoreAllMocks(); clearHolderBenefits(); sessionStorage.clear(); });

describe("two separate wallet confirmations", () => {
  it("captures the exact locked recovery receipt before signing and restores it without a current config lookup", async () => {
    const f = stagedC8UI();
    vi.mocked(publicAPI.prepareTransaction).mockResolvedValue(f.intent);
    vi.mocked(publicAPI.utxos).mockResolvedValue([f.nodeOutput]);
    const submit = vi.fn(async (intent: TxIntent, observer?: SubmissionObserver): Promise<SubmitIntentResult> => {
      const observed = { intent, ...f.recovery };
      await observer?.beforeSign?.(observed);
      walletSigns(intent);
      rememberPending({ kind: "market", wallet: f.address, hash: f.recovery.hash, request: { intent, ...f.recovery, bodyHash: f.recovery.hash, witnesses: "00" } });
      await observer?.onSigned?.(observed);
      return { status: "pending", hash: f.recovery.hash, message: "Locked recovery pending" };
    });
    const first = render(view(submit, vi.fn(async () => [f.ownedCbor]), f.address, 1, f.listing));
    await reviewRecovery();
    expect(walletSigns).not.toHaveBeenCalled();
    fireEvent.click(screen.getByTestId("tx-confirm"));
    await screen.findByText("Locked recovery pending");
    expect(readStagedMigration(unit, "mainnet")?.recovery).toEqual({ ...f.recovery, recoveryReview: f.recoveryReview });
    expect(walletSigns).toHaveBeenCalledTimes(1);
    first.unmount();
    render(view(submit, vi.fn(async () => [f.ownedCbor]), f.address, 1, f.listing));
    await openMigration();
    expect(await screen.findByRole("button", { name: "Review Aggro listing" })).toBeEnabled();
    expect(readStagedMigration(unit, "mainnet")).toMatchObject({ recovered: true, recovery: { recoveryReview: f.recoveryReview } });
    expect(vi.mocked(publicAPI.utxos).mock.calls.every(([request]) => request.body.refs?.every(ref => ref.txHash === f.recovery.hash))).toBe(true);
    expect(submit).toHaveBeenCalledTimes(1);
    expect(walletSigns).toHaveBeenCalledTimes(1);
  });
  it("reconstructs a locked recovery receipt from interrupted pending intent before resuming", async () => {
    const f = stagedC8UI();
    createStagedMigration(f.listing, "mainnet", "100000000");
    rememberPending({ kind: "market", wallet: f.address, hash: f.recovery.hash, request: { intent: f.intent, ...f.recovery, bodyHash: f.recovery.hash, witnesses: "00" } });
    vi.mocked(publicAPI.utxos).mockResolvedValue([f.nodeOutput]);
    const submit = vi.fn<WalletSession["submitIntent"]>();
    render(view(submit, vi.fn(async () => [f.ownedCbor]), f.address, 1, f.listing));
    await openMigration();
    expect(await screen.findByRole("button", { name: "Review Aggro listing" })).toBeEnabled();
    expect(readStagedMigration(unit, "mainnet")).toMatchObject({ recovered: true, recovery: { cbor: f.recovery.cbor, hash: f.recovery.hash, recoveryReview: f.recoveryReview } });
    expect(pendingTransaction(f.address)).toBeNull();
    expect(submit).not.toHaveBeenCalled();
    expect(walletSigns).not.toHaveBeenCalled();
  });
  it("rejects a changed prepared locked-recovery fee before signing or persisting a receipt", async () => {
    const f = stagedC8UI();
    const changed = structuredClone(f.intent);
    if (changed.build?.action !== "unlist") throw new Error("Expected unlist.");
    changed.build.listings[0]!.marketTerms!.payouts[0]!.lovelace = "1000001";
    vi.mocked(publicAPI.prepareTransaction).mockResolvedValue(changed);
    const submit = vi.fn(async (intent: TxIntent, observer?: SubmissionObserver): Promise<SubmitIntentResult> => {
      await observer?.beforeSign?.({ intent, ...f.recovery });
      walletSigns(intent);
      return { status: "error", message: "unreachable" };
    });
    render(view(submit, vi.fn(async () => [f.ownedCbor]), f.address, 1, f.listing));
    await reviewRecovery();
    fireEvent.click(screen.getByTestId("tx-confirm"));
    expect(await screen.findByTestId("tx-confirm-error")).toHaveTextContent(/cashier|review|funding/i);
    expect(readStagedMigration(unit, "mainnet")?.recovery).toBeUndefined();
    expect(walletSigns).not.toHaveBeenCalled();
    expect(pendingTransaction(f.address)).toBeNull();
  });

  it("retains complete source metadata across reload and the recovery preparation boundary", async () => {
    const manifest: NonNullable<Listing["marketOrder"]> = {
      version: 1, orderId: `jpg-legacy-buysell:${listing.utxo.txHash}#0`, network: "mainnet", profile: "jpg-legacy-buysell",
      source: { ref: listing.utxo, address: listing.marketAddress!, datumHash: "ab".repeat(32), value: { lovelace: "3000000", assets: [{ unit: "00".repeat(28), quantity: "17" }, { unit, quantity: "1" }] } },
      makerAuthority: key, refundAddress: address, offered: [{ unit, quantity: "1" }],
      obligations: [{ payoutIndex: 0, address, exact: { lovelace: listing.priceLovelace } }],
    };
    const completeSource: Listing = { ...listing, id: manifest.orderId, marketOrder: manifest, recoveryOnly: false };
    const submit = vi.fn<WalletSession["submitIntent"]>();
    const first = render(view(submit, vi.fn(async () => [ownedCbor]), address, 1, completeSource));
    await openMigration();
    expect(readStagedMigration(unit, "mainnet")?.source.marketOrder).toEqual(manifest);
    first.unmount();
    render(view(submit, vi.fn(async () => [ownedCbor]), address, 1, completeSource));
    await openMigration();
    fireEvent.click(screen.getByRole("button", { name: "Review recovery" }));
    await waitFor(() => expect(screen.getByTestId("tx-confirm")).toBeEnabled());
    expect(vi.mocked(publicAPI.prepareTransaction).mock.calls.at(-1)?.[0].body.intent.build).toMatchObject({ action: "unlist", listings: [{ marketOrder: manifest, recoveryOnly: false }] });
    expect(submit).not.toHaveBeenCalled();
  });
  it("requires an explicit Aggro ADA price for native-priced recovery and preserves the blank draft on reload", async () => {
    const nativeSource: Listing = { ...listing, venue: "flipr", marketProfile: "flipr-v2", marketAddress: VENUE_ADDRESSES["flipr-v2"], priceLovelace: "0", nativePrice: { policyId: "ef".repeat(28), assetName: "41", quantity: "17", anyToken: false } };
    const submit = vi.fn<WalletSession["submitIntent"]>();
    const first = render(view(submit, vi.fn(async () => [ownedCbor]), address, 1, nativeSource));
    await openMigration();
    expect(screen.getByLabelText("New Aggro price (ADA)")).toHaveValue("");
    expect(screen.getByRole("button", { name: "Review recovery" })).toBeDisabled();
    expect(readStagedMigration(unit, "mainnet")).toMatchObject({ source: { priceLovelace: "0", nativePrice: nativeSource.nativePrice }, priceLovelace: "" });
    first.unmount();
    render(view(submit, vi.fn(async () => [ownedCbor]), address, 1, nativeSource));
    await openMigration();
    expect(screen.getByLabelText("New Aggro price (ADA)")).toHaveValue("");
    fireEvent.change(screen.getByLabelText("New Aggro price (ADA)"), { target: { value: "0" } });
    expect(screen.getByRole("button", { name: "Review recovery" })).toBeDisabled();
    fireEvent.change(screen.getByLabelText("New Aggro price (ADA)"), { target: { value: "72.500001" } });
    fireEvent.click(screen.getByRole("button", { name: "Review recovery" }));
    await waitFor(() => expect(screen.getByTestId("tx-confirm")).toBeEnabled());
    expect(readStagedMigration(unit, "mainnet")?.priceLovelace).toBe("72500001");
    expect(vi.mocked(publicAPI.prepareTransaction).mock.calls.at(-1)?.[0].body.intent.build).toMatchObject({ action: "unlist", listings: [{ nativePrice: nativeSource.nativePrice, priceLovelace: "0" }] });
    expect(submit).not.toHaveBeenCalled();
    expect(walletSigns).not.toHaveBeenCalled();
  });
  it("resumes confirmed recovery from a payment-key pointer address without another recovery signature", async () => {
    saveRecovery(true);
    const pointer = cardanoHexToBech32("41" + key + "000000")!;
    const submit = vi.fn<WalletSession["submitIntent"]>();
    render(view(submit, vi.fn(async () => [ownedCbor]), pointer));
    await openMigration();
    expect(await screen.findByRole("button", { name: "Review Aggro listing" })).toBeEnabled();
    expect(readStagedMigration(unit, "mainnet")?.recovery).toEqual(recovery);
    expect(submit).not.toHaveBeenCalled();
    expect(walletSigns).not.toHaveBeenCalled();
  });

  it("opens recovery without signing and leaves no signed journal after the first wallet rejection", async () => {
    const submit = vi.fn(async (): Promise<SubmitIntentResult> => ({ status: "error", message: "Wallet rejected recovery" }));
    render(view(submit, vi.fn(async () => [ownedCbor])));
    await reviewRecovery();
    expect(submit).not.toHaveBeenCalled();
    expect(publicAPI.loyaltyQuote).not.toHaveBeenCalled();
    fireEvent.click(screen.getByTestId("tx-confirm"));
    expect(await screen.findByTestId("tx-confirm-error")).toHaveTextContent("Wallet rejected recovery");
    expect(readStagedMigration(unit, "mainnet")?.recovery).toBeUndefined();
    expect(pendingTransaction(address)).toBeNull();
    expect(submit).toHaveBeenCalledTimes(1);
  });
  it("preserves pending recovery through closing, timeout, reload and explicit same-body retry", async () => {
    vi.mocked(publicAPI.utxos).mockResolvedValue([]);
    const submit = signingSubmit(), refresh = vi.fn(async () => [ownedCbor]);
    const first = render(view(submit, refresh));
    await reviewRecovery(); fireEvent.click(screen.getByTestId("tx-confirm"));
    await screen.findByText("Recovery pending");
    expect(readStagedMigration(unit, "mainnet")?.recovery).toEqual(recovery);
    await closeReview();
    expect(await screen.findByRole("button", { name: "Check recovery and wallet" })).toBeEnabled();
    first.unmount();
    render(view(submit, refresh));
    await openMigration();
    await screen.findByText(/another recovery will not be signed/);
    expect(screen.queryByRole("button", { name: "Review recovery" })).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Retry saved signed transaction" }));
    await waitFor(() => expect(publicAPI.submitTransaction).toHaveBeenCalledTimes(1));
    expect(vi.mocked(publicAPI.submitTransaction).mock.calls[0]![0].body).toMatchObject({ cbor: recoveryCbor, bodyHash: recoveryHash, witnesses: "00" });
    expect(submit).toHaveBeenCalledTimes(1); expect(walletSigns).toHaveBeenCalledTimes(1); expect(refresh).not.toHaveBeenCalled();
  });
  it("reattaches a pending signed recovery after interruption before workflow persistence, without signing again", async () => {
    createStagedMigration(listing, "mainnet", "42000000");
    rememberPending({ kind: "market", hash: recoveryHash, wallet: address, request: { intent: unlistIntent([listing]), bodyHash: recoveryHash, cbor: recoveryCbor, wallet: declaredWallet, witnesses: "00" } });
    vi.mocked(publicAPI.utxos).mockResolvedValue([]);
    const submit = signingSubmit(); render(view(submit, vi.fn(async () => [ownedCbor])));
    await openMigration(); await screen.findByText(/another recovery will not be signed/);
    expect(readStagedMigration(unit, "mainnet")?.recovery).toEqual(recovery);
    expect(screen.queryByRole("button", { name: "Review recovery" })).not.toBeInTheDocument();
    expect(submit).not.toHaveBeenCalled(); expect(walletSigns).not.toHaveBeenCalled();
  });
  it("offers another recovery only after exact expiry/unspent proof and explicit fresh review", async () => {
    saveRecovery();
    rememberPending({ kind: "market", hash: recoveryHash, wallet: address, request: { intent: unlistIntent([listing]), bodyHash: recoveryHash, cbor: recoveryCbor, wallet: declaredWallet, witnesses: "00" } });
    vi.mocked(publicAPI.utxos).mockResolvedValue([]);
    vi.mocked(publicAPI.recoverTransaction).mockResolvedValue({ txHash: recoveryHash, expiredUnspent: true });
    const submit = signingSubmit(); render(view(submit, vi.fn(async () => [ownedCbor])));
    await openMigration(); await screen.findByText(/recovery expired without spending its inputs/);
    expect(readStagedMigration(unit, "mainnet")?.recovery).toBeUndefined();
    expect(pendingTransaction(address)).toBeNull();
    expect(screen.getByRole("button", { name: "Review recovery" })).toBeEnabled();
    expect(submit).not.toHaveBeenCalled(); expect(walletSigns).not.toHaveBeenCalled();
  });
  it("uses a fresh exact node output even when Kupo transaction status is false, and requires a separate Aggro review", async () => {
    saveRecovery();
    const submit = signingSubmit(), refresh = vi.fn(async () => [ownedCbor]);
    render(view(submit, refresh));
    await openMigration();
    await screen.findByRole("button", { name: "Review Aggro listing" });
    expect(deriveStagedRecoveryProof({ cbor: recoveryCbor, hash: recoveryHash, listing, wallet: declaredWallet, network: "mainnet" }).returnedUtxo).toEqual({ txHash: recoveryHash, index: 0 });
    expect(publicAPI.transactionStatus).not.toHaveBeenCalled();
    expect(refresh).toHaveBeenCalledTimes(1);
    expect(submit).not.toHaveBeenCalled(); expect(walletSigns).not.toHaveBeenCalled();
    expect(publicAPI.loyaltyQuote).not.toHaveBeenCalled();
    fireEvent.change(screen.getByLabelText("New Aggro price (ADA)"), { target: { value: "72.500001" } });
    fireEvent.click(screen.getByRole("button", { name: "Review Aggro listing" }));
    await waitFor(() => expect(screen.getByTestId("tx-confirm")).toBeEnabled());
    expect(screen.getByTestId("tx-confirm")).toHaveTextContent("Confirm Aggro listing");
    expect(screen.getByTestId("staged-list-terms")).toHaveTextContent(`${recoveryHash}#0`);
    expect(screen.getByTestId("staged-list-terms")).toHaveTextContent("5%");
    expect(publicAPI.loyaltyQuote).toHaveBeenCalledTimes(1);
    expect(vi.mocked(publicAPI.loyaltyQuote).mock.calls[0]![0].body.intent).toMatchObject({ kind: "list", venue: "aggro", build: { action: "list", items: [{ priceLovelace: "72500001", sourceUtxo: { txHash: recoveryHash, index: 0 }, maxRoyaltyBps: "500" }] } });
    expect(submit).not.toHaveBeenCalled();
  });
  it("retains completed recovery after rejecting the second signature and reloads current royalty/fee terms on another explicit review", async () => {
    saveRecovery(true);
    const submit = vi.fn<WalletSession["submitIntent"]>(async (): Promise<SubmitIntentResult> => ({ status: "error", message: "Listing signature rejected" })), refresh = vi.fn(async () => [ownedCbor]);
    render(view(submit, refresh));
    await openMigration(); fireEvent.click(await screen.findByRole("button", { name: "Review Aggro listing" }));
    await waitFor(() => expect(screen.getByTestId("tx-confirm")).toBeEnabled());
    fireEvent.click(screen.getByTestId("tx-confirm"));
    expect(await screen.findByTestId("tx-confirm-error")).toHaveTextContent("Listing signature rejected");
    expect(readStagedMigration(unit, "mainnet")).toMatchObject({ recovery, recovered: true, complete: false });
    expect(readStagedMigration(unit, "mainnet")?.listing).toBeUndefined();
    await closeReview(); royalty = "750";
    fireEvent.click(await screen.findByRole("button", { name: "Review Aggro listing" }));
    await waitFor(() => expect(screen.getByTestId("staged-list-terms")).toHaveTextContent("7.5%"));
    expect(publicAPI.loyaltyQuote).toHaveBeenCalledTimes(2);
    expect(submit).toHaveBeenCalledTimes(1);
    expect(submit.mock.calls[0]?.[0]).toMatchObject({ kind: "list", venue: "aggro" });
    expect(screen.queryByRole("button", { name: "Review recovery" })).not.toBeInTheDocument();
  });
  it("keeps a pending second listing recoverable without offering recovery or a replacement signature", async () => {
    saveRecovery(true);
    const submit = signingSubmit({ status: "pending", hash: secondHash, message: "Aggro listing pending" });
    render(view(submit, vi.fn(async () => [ownedCbor])));
    await openMigration(); fireEvent.click(await screen.findByRole("button", { name: "Review Aggro listing" }));
    await waitFor(() => expect(screen.getByTestId("tx-confirm")).toBeEnabled()); fireEvent.click(screen.getByTestId("tx-confirm"));
    await screen.findByText("Aggro listing pending"); await closeReview();
    expect(await screen.findByRole("button", { name: "Check Aggro listing" })).toBeEnabled();
    expect(readStagedMigration(unit, "mainnet")).toMatchObject({ recovery, recovered: true, listing: { hash: secondHash }, complete: false });
    expect(screen.queryByRole("button", { name: "Review Aggro listing" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Review recovery" })).not.toBeInTheDocument();
    expect(walletSigns).toHaveBeenCalledTimes(1);
  });
  it("reattaches a stranded second listing journal while preserving recovery and its chosen price", async () => {
    saveRecovery(true);
    const intent = listIntent([{ name: listing.name, unit, quantity: "1", chain: "cardano", priceLovelace: "65000001", sourceUtxo: { txHash: recoveryHash, index: 0 } }]);
    rememberPending({ kind: "market", wallet: address, hash: secondHash, request: { intent, bodyHash: secondHash, cbor: "00", wallet: declaredWallet, witnesses: "00" } });
    const submit = signingSubmit(); render(view(submit, vi.fn(async () => [ownedCbor])));
    await openMigration(); await screen.findByRole("button", { name: "Check Aggro listing" });
    expect(readStagedMigration(unit, "mainnet")).toMatchObject({ recovery, recovered: true, listing: { hash: secondHash }, priceLovelace: "65000001" });
    expect(screen.queryByRole("button", { name: "Review recovery" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Review Aggro listing" })).not.toBeInTheDocument();
    expect(submit).not.toHaveBeenCalled(); expect(walletSigns).not.toHaveBeenCalled();
  });
  it("rejects a stranded listing journal bound to a different recovery output index", async () => {
    saveRecovery(true);
    const intent = listIntent([{ name: listing.name, unit, quantity: "1", chain: "cardano", priceLovelace: "65000001", sourceUtxo: { txHash: recoveryHash, index: 1 } }]);
    rememberPending({ kind: "market", wallet: address, hash: secondHash, request: { intent, bodyHash: secondHash, cbor: "00", wallet: declaredWallet, witnesses: "00" } });
    const submit = signingSubmit(); render(view(submit, vi.fn(async () => [ownedCbor])));
    await openMigration(); expect(await screen.findByRole("alert")).toHaveTextContent(/exact recovered output/);
    expect(readStagedMigration(unit, "mainnet")?.listing).toBeUndefined();
    expect(readStagedMigration(unit, "mainnet")?.recovery).toEqual(recovery);
    expect(submit).not.toHaveBeenCalled(); expect(walletSigns).not.toHaveBeenCalled();
  });
  it("does not sign when the recovery source changes before the wallet boundary", async () => {
    const submit = vi.fn(async (intent: TxIntent, observer?: SubmissionObserver): Promise<SubmitIntentResult> => {
      await observer?.beforeSign?.({ intent: unlistIntent([{ ...listing, utxo: { ...listing.utxo, index: 1 } }]), cbor: recoveryCbor, hash: recoveryHash, wallet: declaredWallet });
      walletSigns(intent);
      return { status: "error", message: "unreachable" };
    });
    render(view(submit, vi.fn(async () => [ownedCbor]))); await reviewRecovery();
    fireEvent.click(screen.getByTestId("tx-confirm"));
    expect(await screen.findByTestId("tx-confirm-error")).toHaveTextContent(/differs from the saved source/);
    expect(walletSigns).not.toHaveBeenCalled(); expect(pendingTransaction(address)).toBeNull();
  });
  it("rejects a stale Aggro price at beforeSign without losing the confirmed recovery", async () => {
    saveRecovery(true); const submit = signingSubmit();
    render(view(submit, vi.fn(async () => [ownedCbor]))); await openMigration();
    fireEvent.click(await screen.findByRole("button", { name: "Review Aggro listing" }));
    await waitFor(() => expect(screen.getByTestId("tx-confirm")).toBeEnabled());
    act(() => { const current = readStagedMigration(unit, "mainnet")!; updateStagedMigration(current, { priceLovelace: "43000000" }); });
    fireEvent.click(screen.getByTestId("tx-confirm"));
    expect(await screen.findByTestId("tx-confirm-error")).toHaveTextContent(/differs from the separate Aggro review/);
    expect(walletSigns).not.toHaveBeenCalled(); expect(pendingTransaction(address)).toBeNull();
    expect(readStagedMigration(unit, "mainnet")?.recovery).toEqual(recovery);
  });
  it("finishes only the separately confirmed Aggro listing", async () => {
    saveRecovery(true); const submit = signingSubmit({ status: "ok", hash: secondHash, message: "Listing confirmed" });
    render(view(submit, vi.fn(async () => [ownedCbor]))); await openMigration();
    fireEvent.click(await screen.findByRole("button", { name: "Review Aggro listing" }));
    await waitFor(() => expect(screen.getByTestId("tx-confirm")).toBeEnabled()); fireEvent.click(screen.getByTestId("tx-confirm"));
    await screen.findByText("Your separate Aggro listing is confirmed.");
    expect(readStagedMigration(unit, "mainnet")).toMatchObject({ recovery, recovered: true, listing: { hash: secondHash }, complete: true });
    expect(walletSigns).toHaveBeenCalledTimes(1);
    fireEvent.click(screen.getByRole("button", { name: "Done" }));
    expect(readStagedMigration(unit, "mainnet")).toBeNull();
  });
});

describe("fresh ownership and session fences", () => {
  it.each(["missing", "replacement", "wrong-value", "datum"])("blocks the second review when fresh CIP-30 output is %s", async failure => {
    saveRecovery(true);
    const owned = failure === "missing" ? [] : failure === "replacement" ? [ownedCbor.replace(recoveryHash, "dd".repeat(32))] : failure === "wrong-value" ? [ownedCbor.replace("1a002dc6c0", "1a002dc6c1")] : [ownedCbor.replace("825839", "835839") + "5820" + "ff".repeat(32)];
    const submit = signingSubmit(); render(view(submit, vi.fn(async () => owned)));
    await openMigration(); await screen.findByRole("alert");
    expect(screen.queryByRole("button", { name: "Review Aggro listing" })).not.toBeInTheDocument();
    expect(readStagedMigration(unit, "mainnet")?.recovery).toEqual(recovery);
    expect(submit).not.toHaveBeenCalled(); expect(walletSigns).not.toHaveBeenCalled(); expect(publicAPI.loyaltyQuote).not.toHaveBeenCalled();
  });
  it.each(["missing", "replacement", "wrong-value"])("blocks the second review when the node output is %s without erasing recovery", async failure => {
    saveRecovery(true);
    vi.mocked(publicAPI.utxos).mockResolvedValue(failure === "missing" ? [] : [{ ...nodeOutput, ...(failure === "replacement" ? { txHash: "dd".repeat(32) } : { lovelace: "3000001" }) }]);
    const submit = signingSubmit(), refresh = vi.fn(async () => [ownedCbor]); render(view(submit, refresh));
    await openMigration();
    if (failure === "missing") await screen.findByText(/recovered output is no longer available/);
    else await screen.findByRole("alert");
    expect(readStagedMigration(unit, "mainnet")?.recovery).toEqual(recovery);
    expect(screen.queryByRole("button", { name: "Review Aggro listing" })).not.toBeInTheDocument();
    expect(refresh).not.toHaveBeenCalled(); expect(submit).not.toHaveBeenCalled();
  });
  it.each(["provider", "away-and-back", "network"])("ignores late ownership verification after a %s session change", async mode => {
    saveRecovery(); const owned = deferred<string[]>(), submit = signingSubmit(), refresh = vi.fn(() => owned.promise);
    const mounted = render(view(submit, refresh)); await openMigration(); await waitFor(() => expect(refresh).toHaveBeenCalledTimes(1));
    if (mode === "provider") { token = {}; mounted.rerender(view(submit, refresh)); }
    else if (mode === "away-and-back") { mounted.rerender(view(submit, refresh, otherAddress)); mounted.rerender(view(submit, refresh)); }
    else mounted.rerender(view(submit, refresh, addressFromPaymentStake(key, "77".repeat(28), "preview"), 0));
    await act(async () => { owned.resolve([ownedCbor]); });
    expect(readStagedMigration(unit, "mainnet")?.recovered).toBe(false);
    expect(screen.queryByRole("button", { name: "Review Aggro listing" })).not.toBeInTheDocument();
    expect(submit).not.toHaveBeenCalled(); expect(walletSigns).not.toHaveBeenCalled();
  });
  it("rejects a delayed ownership update after another operation revision changed its chosen price", async () => {
    saveRecovery(); const owned = deferred<string[]>(), submit = signingSubmit(), refresh = vi.fn(() => owned.promise);
    render(view(submit, refresh)); await openMigration(); await waitFor(() => expect(refresh).toHaveBeenCalledTimes(1));
    act(() => { const current = readStagedMigration(unit, "mainnet")!; updateStagedMigration(current, { priceLovelace: "57000000" }); });
    await act(async () => { owned.resolve([ownedCbor]); });
    expect(await screen.findByRole("alert")).toHaveTextContent(/Saved migration changed/);
    expect(readStagedMigration(unit, "mainnet")).toMatchObject({ priceLovelace: "57000000", recovered: false, recovery });
    expect(screen.queryByRole("button", { name: "Review Aggro listing" })).not.toBeInTheDocument();
    expect(submit).not.toHaveBeenCalled(); expect(walletSigns).not.toHaveBeenCalled();
  });
  it("does not resume another wallet's journal or replace corrupt saved progress", async () => {
    saveRecovery(); const submit = signingSubmit();
    const mounted = render(view(submit, vi.fn(async () => [ownedCbor]), otherAddress));
    expect(screen.queryByTestId("staged-migration-control")).not.toBeInTheDocument();
    mounted.unmount(); sessionStorage.setItem(`aggro.staged-migration.v1:mainnet:${unit}`, "corrupt-json");
    render(view(submit, vi.fn(async () => [ownedCbor])));
    await screen.findByRole("alert");
    await openMigration(); await screen.findByRole("alert");
    expect(screen.getByRole("button", { name: "Review recovery" })).toBeDisabled();
    expect(submit).not.toHaveBeenCalled(); expect(walletSigns).not.toHaveBeenCalled();
    expect(sessionStorage.getItem(`aggro.staged-migration.v1:mainnet:${unit}`)).toBe("corrupt-json");
  });
});
