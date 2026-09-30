import { describe, expect, it } from "vitest";
import { render, screen } from "@testing-library/react";
import { HeroBand } from "./hero-band";

describe("HeroBand", () => {
  it("wraps hero content in a section", () => {
    const { container } = render(
      <HeroBand>
        <h1>One feed.</h1>
      </HeroBand>,
    );
    expect(container.querySelector("section")).toBeInTheDocument();
    expect(screen.getByRole("heading", { name: "One feed." })).toBeInTheDocument();
  });
});
