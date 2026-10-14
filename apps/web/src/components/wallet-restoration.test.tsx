import { afterEach, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
const market=vi.hoisted(()=>({live:false}));
vi.mock("@aggro/types",async importOriginal=>({...await importOriginal<typeof import("@aggro/types")>(),get MARKET_IS_LIVE(){return market.live;}}));
vi.mock("next/dynamic",()=>({default:()=>function RuntimeStub({request}:{request:{id:number}}){return <div data-testid="wallet-runtime-id">{request.id}</div>;}}));
import {hasPersistedWallet} from "@/lib/wallet-persistence";
import { WalletSessionProvider, WalletButton } from "./wallet-session";
afterEach(()=>{cleanup();market.live=false;document.cookie="weld_connected-wallet=; Max-Age=0; path=/";});
function view(){return render(<WalletSessionProvider restoreWallet={hasPersistedWallet(document.cookie)}><WalletButton/></WalletSessionProvider>);}
it("lazily restores a persisted live-market session without an open-drawer request",async()=>{
 market.live=true;document.cookie="weld_connected-wallet=eternl; path=/";
 view();await waitFor(()=>expect(screen.getByTestId("wallet-runtime-id")).toHaveTextContent("0"));
 fireEvent.click(screen.getByTestId("wallet-button"));
 expect(screen.getByTestId("wallet-runtime-id")).toHaveTextContent("1");
});
it("does not load a wallet runtime for a live-market guest",()=>{
 market.live=true;view();expect(screen.queryByTestId("wallet-runtime-id")).not.toBeInTheDocument();
});
it("never restores a cookie while the market is disabled",()=>{
 document.cookie="weld_connected-wallet=eternl; path=/";view();
 expect(screen.queryByTestId("wallet-runtime-id")).not.toBeInTheDocument();
});
