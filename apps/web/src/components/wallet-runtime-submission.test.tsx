import { afterEach, expect, it, vi } from "vitest";
import { act, cleanup, render, waitFor } from "@testing-library/react";
import type { WalletSession } from "./wallet-session";
import type { TxIntent } from "@aggro/types";

const mocks = vi.hoisted(() => ({
  build: vi.fn(), validate: vi.fn(), submit: vi.fn(),
  api: { getUsedAddresses: vi.fn(async () => []), getUnusedAddresses: vi.fn(async () => []), getUtxos: vi.fn(async (): Promise<string[]> => []), signTx: vi.fn(async () => "aabb") },
  wallet: { isConnected: true, isConnecting: false, changeAddressBech32: "addr1test", stakeAddressBech32: "stake1test", networkId: 1, handler: null as null | { enabledApi: unknown }, disconnect: vi.fn(), balanceDecoded: null },
}));
vi.mock("@aggro/types", async original => ({ ...await original<typeof import("@aggro/types")>(), MARKET_IS_LIVE: true }));
vi.mock("@/components/weld-provider", () => ({ WeldGate: ({ children }: { children: unknown }) => children }));
vi.mock("@ada-anvil/weld/react", () => ({ useWallet: () => ({ ...mocks.wallet }), useExtensions: () => ({ supportedMap: new Map(), isLoading: false }) }));
vi.mock("@/lib/browser-tx", () => ({ buildBrowserTransaction: mocks.build }));
vi.mock("@/lib/public-api", () => ({ publicAPI: { validateTransaction: mocks.validate, submitTransaction: mocks.submit } }));
import WalletRuntime from "./wallet-runtime";

afterEach(() => { cleanup(); sessionStorage.clear(); vi.clearAllMocks(); });

it.each(["disconnect", "network", "provider", "away-and-back", "unmount"])("cancels a real runtime submission after %s during building", async change => {
  mocks.wallet.isConnected = true;
  mocks.wallet.networkId = 1;
  mocks.wallet.handler = { enabledApi: mocks.api };
  mocks.build.mockReset();
  let finishBuild!: (value: { cbor: string; hash: string }) => void;
  mocks.build.mockImplementationOnce(() => new Promise(resolve => { finishBuild = resolve; }));
  let session: WalletSession | undefined;
  const onSession = (value: WalletSession) => { session = value; };
  const node = () => <WalletRuntime request={{ chain: "cardano", id: 0 }} onSession={onSession} />;
  const view = render(node());
  await waitFor(() => expect(mocks.api.getUnusedAddresses).toHaveBeenCalled());
  await act(async () => { await mocks.api.getUnusedAddresses.mock.results.at(-1)?.value; });
  expect(session?.addresses.length).toBeGreaterThan(0);
  const originalSubmit = session!.submitIntent;
  const intent: TxIntent = { kind: "buy", chain: "cardano", venue: "aggro", description: "Buy test", aggroService: false, payouts: [], notes: [] };
  const result = originalSubmit(intent);
  await waitFor(() => expect(mocks.build).toHaveBeenCalledOnce());
  if (change === "unmount") view.unmount();
  else {
    if (change === "disconnect" || change === "away-and-back") mocks.wallet.isConnected = false;
    if (change === "network") mocks.wallet.networkId = 0;
    if (change === "provider") mocks.wallet.handler = { enabledApi: { ...mocks.api } };
    view.rerender(node());
    if (change === "away-and-back") {
      mocks.wallet.isConnected = true;
      view.rerender(node());
    }
  }
  let outcome: Awaited<ReturnType<WalletSession["submitIntent"]>> | undefined;
  await act(async () => { finishBuild({ cbor: "deadbeef", hash: "11".repeat(32) }); outcome = await result; });
  expect(outcome).toMatchObject({ status: "error", message: expect.stringMatching(/session changed/) });
  expect(mocks.validate).not.toHaveBeenCalled();
  expect(mocks.api.signTx).not.toHaveBeenCalled();
  expect(mocks.submit).not.toHaveBeenCalled();
  // Even a stale callback invoked later must not adopt the new session token.
  if (change !== "away-and-back") expect(await originalSubmit(intent)).toMatchObject({ status: "error" });
});

it.each(["provider", "network", "away-and-back"])("fences fresh recovery ownership after %s during CIP-30 refresh", async change => {
  mocks.wallet.isConnected=true;mocks.wallet.networkId=1;mocks.wallet.handler={enabledApi:mocks.api};
  let finish!: (rows:string[])=>void;
  mocks.api.getUtxos.mockImplementationOnce(()=>new Promise(resolve=>{finish=resolve;}));
  let session:WalletSession|undefined;
  const onSession=(value:WalletSession)=>{session=value;};
  const node=()=> <WalletRuntime request={{chain:"cardano",id:0}} onSession={onSession}/>;
  const view=render(node());
  await waitFor(()=>expect(session?.isConnected).toBe(true));
  const originalToken=session!.sessionToken;
  const result=session!.refreshUtxos!();
  if(change==="provider")mocks.wallet.handler={enabledApi:{...mocks.api}};
  if(change==="network")mocks.wallet.networkId=0;
  if(change==="away-and-back")mocks.wallet.isConnected=false;
  view.rerender(node());
  if(change==="away-and-back"){mocks.wallet.isConnected=true;view.rerender(node());}
  expect(session?.sessionToken).not.toBe(originalToken);
  const rejected=expect(result).rejects.toThrow(/wallet changed/);
  await act(async()=>{finish(["aabb"]);await rejected;});
  expect(mocks.api.signTx).not.toHaveBeenCalled();expect(mocks.submit).not.toHaveBeenCalled();
});
