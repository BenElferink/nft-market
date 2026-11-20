import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { cleanup, render, screen } from "@testing-library/react";
import ProtocolPage, { generateMetadata } from "./page";

const io = vi.hoisted(() => ({ load: vi.fn() }));
vi.mock("@/lib/protocol-loader", () => ({ loadProtocolPage: io.load }));
vi.mock("@/components/ui/unavailable-state", () => ({ UnavailableState: ({ title }: { title: string }) => <p role="alert">{title}</p> }));
vi.mock("@/components/protocol-desk", () => ({ ProtocolDesk: ({ release }: { release: unknown }) => <div data-testid="desk" data-release={String(release)} /> }));

beforeEach(() => vi.clearAllMocks());
afterEach(cleanup);

it("renders the unavailable state, not an error, when a read fails", async () => {
  io.load.mockResolvedValue(null);
  render(await ProtocolPage());
  expect(screen.getByRole("alert")).toHaveTextContent("Protocol facts could not be loaded");
});
it("passes the overview and the config release to the desk", async () => {
  io.load.mockResolvedValue({ overview: { generatedAt: "", chains: [] }, config: { release: null } });
  render(await ProtocolPage());
  expect(screen.getByTestId("desk")).toHaveAttribute("data-release", "null");
});
it("is indexable with a canonical URL", async () => {
  const metadata = await generateMetadata();
  expect(metadata.title).toBe("Protocol");
  expect(metadata.robots).toBeUndefined();
  expect(metadata.alternates?.canonical).toBe("https://aggro.pro/protocol");
});
