import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";

afterEach(cleanup);
import { PageIntro } from "@/components/page-intro";
import { PageShell } from "@/components/page-shell";

describe("PageShell", () => {
  it("is wide by default and uses one section rhythm", () => {
    render(<PageShell data-testid="p">x</PageShell>);
    const el = screen.getByTestId("p");
    expect(el).toHaveAttribute("data-width", "wide");
    expect(el.className).toContain("space-y-6");
    expect(el.className).not.toContain("mx-auto");
  });

  it("reading width is capped and never centred", () => {
    render(<PageShell width="reading" data-testid="p">x</PageShell>);
    const el = screen.getByTestId("p");
    expect(el.className).toContain("max-w-3xl");
    expect(el.className).not.toContain("mx-auto");
  });
});

describe("PageIntro", () => {
  it("renders one h1 with badge, description and actions", () => {
    render(<PageIntro title="Favorites" badge={<span>Cardano</span>} actions={<button>Copy</button>}>Saved assets</PageIntro>);
    expect(screen.getAllByRole("heading", { level: 1 })).toHaveLength(1);
    expect(screen.getByText("Cardano")).toBeInTheDocument();
    expect(screen.getByText("Saved assets")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Copy" })).toBeInTheDocument();
  });
});
