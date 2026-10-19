import { afterEach, describe, expect, it } from "vitest";
import { cleanup, render, screen } from "@testing-library/react";
import { Badge, badgeClassName, badgeIconClass } from "./badge";

afterEach(cleanup);

describe("Badge", () => {
  it("applies size and variant classes with legacy chip aliases", () => {
    expect(badgeClassName({ size: "s", variant: "accent" })).toBe(
      "badge chip badge-s badge-accent chip-accent",
    );
    render(
      <Badge size="m" variant="cardano" data-testid="badge">
        Cardano
      </Badge>,
    );
    const badge = screen.getByTestId("badge");
    expect(badge).toHaveClass("badge-m", "badge-cardano", "chip-cardano");
    expect(badge).toHaveTextContent("Cardano");
  });
  it("keeps decorative icons out of the accessible label and forwards native attributes", () => {
    render(<Badge size="s" icon={<svg data-testid="badge-glyph" />} title="Recorded offer">Offer placed</Badge>);
    const badge = screen.getByTitle("Recorded offer");
    expect(badge).toHaveTextContent("Offer placed");
    expect(screen.getByTestId("badge-glyph").closest("[aria-hidden=true]")).not.toBeNull();
    expect(badge).not.toHaveAttribute("icon");
    expect(badgeIconClass("s")).toBe("h-3.5 w-3.5");
    expect(badgeIconClass("m")).toBe("h-3.5 w-3.5");
    expect(badgeIconClass("l")).toBe("h-4 w-4");
  });
});
