import { afterEach, describe, expect, it } from "vitest";
import { cleanup, render, screen } from "@testing-library/react";
import { Badge, badgeClassName } from "./badge";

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
});
