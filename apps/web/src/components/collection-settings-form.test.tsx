import { createHash, webcrypto } from "node:crypto";
import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { SERVICE_ADDRESS, SERVICE_STAKE_KEY } from "@aggro/types";
import { CollectionSettingsForm } from "./collection-settings-form";
import { MockWalletSession } from "./wallet-session";
import { collectionSettingsMessage, collectionUploadMessage } from "@/lib/collection-messages";

const policy = "a".repeat(56);
const proof = { signature: "owner-signature", key: "owner-key" };
const liveCollection = {
  policyId: policy, chain: "cardano" as const, revision: 4, title: "Current title", description: "A collection",
  ownerStakeKey: SERVICE_STAKE_KEY, ownerAddress: SERVICE_ADDRESS, royaltyBps: 500, logo: "", banner: "", socials: { twitter: "aggro_pro" },
};
const initial = { ...liveCollection, revision: 1, twitter: "aggro_pro" };
function json(value: unknown, status = 200) {
  return new Response(JSON.stringify(value), { status, headers: { "content-type": "application/json" } });
}
function mockAPI(save?: (request: RequestInit | undefined) => Response | Promise<Response>) {
  return vi.fn<typeof fetch>().mockImplementation(async (raw, request) => {
    const url = new URL(String(raw));
    if (url.pathname === "/media/upload") return json({ id: "image-id", url: "https://api.aggro.pro/media/image-id" });
    if (request?.method === "PUT") return save ? save(request) : json({ ...liveCollection, revision: 5 });
    return json(liveCollection);
  });
}
function renderForm(fetcher: typeof fetch, signPayload = vi.fn(async () => proof)) {
  vi.stubGlobal("fetch", fetcher);
  render(<MockWalletSession address={SERVICE_ADDRESS} stakeAddress={SERVICE_STAKE_KEY} chain="cardano" networkId={1} signPayload={signPayload}>
    <CollectionSettingsForm policyId={policy} chain="cardano" initial={initial} />
  </MockWalletSession>);
  return signPayload;
}
afterEach(() => { cleanup(); vi.unstubAllGlobals(); });

describe("collection owner public API writes", () => {
  it("loads live authority before showing the form and signs the current revision", async () => {
    const fetcher = mockAPI();
    const signPayload = renderForm(fetcher);
    expect(screen.getByRole("status")).toHaveTextContent("Loading current collection ownership…");
    await screen.findByRole("button", { name: "Save collection" });
    expect(new URL(String(fetcher.mock.calls[0][0])).searchParams.get("ownership")).toBe("live");
    fireEvent.change(screen.getByLabelText("Title"), { target: { value: "Updated title" } });
    fireEvent.change(screen.getByLabelText("Description"), { target: { value: "Unicode 龍\nA:B" } });
    fireEvent.click(screen.getByRole("button", { name: "Save collection" }));
    expect(await screen.findByText("Saved.")).toBeInTheDocument();
    const call = fetcher.mock.calls.find(([, request]) => request?.method === "PUT")!;
    expect(new URL(String(call[0])).pathname).toBe(`/collections/cardano/${policy}`);
    const body = JSON.parse(String(call[1]?.body));
    expect(body).toMatchObject({ revision: 4, title: "Updated title", description: "Unicode 龍\nA:B", ...proof });
    expect(Number.isSafeInteger(body.timestamp)).toBe(true);
    expect(signPayload).toHaveBeenCalledWith(collectionSettingsMessage({ ...body, chain: "cardano", policyId: policy }));
    fireEvent.click(screen.getByRole("button", { name: "Save collection" }));
    await waitFor(() => expect(fetcher.mock.calls.filter(([, request]) => request?.method === "PUT")).toHaveLength(2));
    const second = fetcher.mock.calls.filter(([, request]) => request?.method === "PUT")[1];
    expect(JSON.parse(String(second[1]?.body)).revision).toBe(5);
  });

  it("retains signed uploaded media in the subsequent settings payload", async () => {
    vi.stubGlobal("crypto", webcrypto);
    const fetcher = mockAPI();
    const signPayload = renderForm(fetcher);
    await screen.findByRole("button", { name: "Save collection" });
    const bytes = new Uint8Array([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0, 0, 0, 0]);
    const file = new File([bytes], "logo.png", { type: "image/png" });
    Object.defineProperty(file, "arrayBuffer", { value: async () => bytes.slice().buffer });
    fireEvent.change(screen.getByLabelText(/^Logo/), { target: { files: [file] } });
    await waitFor(() => expect(fetcher.mock.calls.some(([url]) => new URL(String(url)).pathname === "/media/upload")).toBe(true));
    await waitFor(() => expect(screen.getByLabelText(/^Logo/)).toBeEnabled());
    const upload = fetcher.mock.calls.find(([url]) => new URL(String(url)).pathname === "/media/upload")!;
    const headers = new Headers(upload[1]?.headers);
    const hash = createHash("sha256").update(bytes).digest("hex");
    expect(headers.get("x-upload-hash")).toBe(hash);
    expect(headers.get("x-upload-signature")).toBe(proof.signature);
    expect(signPayload).toHaveBeenCalledWith(collectionUploadMessage("cardano", policy, "logo", hash, Number(headers.get("x-upload-timestamp"))));
    fireEvent.click(screen.getByRole("button", { name: "Save collection" }));
    await screen.findByText("Saved.");
    const save = fetcher.mock.calls.find(([, request]) => request?.method === "PUT")!;
    expect(JSON.parse(String(save[1]?.body)).logo).toBe("https://api.aggro.pro/media/image-id");
  });

  it("shows the API save rejection without claiming success", async () => {
    const fetcher = mockAPI(() => json({ error: "Collection changed; refresh and sign again." }, 409));
    renderForm(fetcher);
    fireEvent.click(await screen.findByRole("button", { name: "Save collection" }));
    expect(await screen.findByText("Collection changed; refresh and sign again.")).toBeInTheDocument();
    expect(screen.queryByText("Saved.")).not.toBeInTheDocument();
  });

  it("does not write when the wallet rejects the ownership signature", async () => {
    const fetcher = mockAPI();
    renderForm(fetcher, vi.fn(async () => { throw new Error("User declined signing."); }));
    fireEvent.click(await screen.findByRole("button", { name: "Save collection" }));
    expect(await screen.findByText("User declined signing.")).toBeInTheDocument();
    expect(fetcher.mock.calls.some(([, request]) => request?.method === "PUT")).toBe(false);
  });

  it("keeps writes unavailable when current ownership cannot be verified", async () => {
    const fetcher = vi.fn<typeof fetch>().mockImplementation(async () => json({ error: "Ownership is unavailable." }, 503));
    renderForm(fetcher);
    expect(await screen.findByRole("alert")).toHaveTextContent("Ownership is unavailable.");
    expect(screen.queryByTestId("collection-settings")).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Try again" })).toBeInTheDocument();
  });

  it("starts only one wallet signing request when Save is clicked twice", async () => {
    const fetcher = mockAPI();
    const signPayload = vi.fn(() => new Promise<typeof proof>(() => {}));
    renderForm(fetcher, signPayload);
    const save = await screen.findByRole("button", { name: "Save collection" });
    fireEvent.click(save);
    fireEvent.click(save);
    expect(signPayload).toHaveBeenCalledOnce();
  });

  it("waits for the new policy authority before reusing an open settings form", async () => {
    const fetcher = vi.fn<typeof fetch>()
      .mockImplementationOnce(async () => json(liveCollection))
      .mockImplementationOnce(() => new Promise<Response>(() => {}));
    vi.stubGlobal("fetch", fetcher);
    const signPayload = vi.fn(async () => proof);
    const form = (policyId: string) => <MockWalletSession address={SERVICE_ADDRESS} stakeAddress={SERVICE_STAKE_KEY} chain="cardano" networkId={1} signPayload={signPayload}>
      <CollectionSettingsForm policyId={policyId} chain="cardano" initial={initial} />
    </MockWalletSession>;
    const { rerender } = render(form(policy));
    await screen.findByRole("button", { name: "Save collection" });
    rerender(form("b".repeat(56)));
    expect(screen.queryByRole("button", { name: "Save collection" })).not.toBeInTheDocument();
    expect(screen.getByRole("status")).toHaveTextContent("Loading current collection ownership…");
    expect(signPayload).not.toHaveBeenCalled();
  });
});
