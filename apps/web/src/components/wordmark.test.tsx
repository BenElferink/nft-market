import { afterEach, describe, expect, it } from "vitest";
import { cleanup, render, screen } from "@testing-library/react";
import { Wordmark } from "./wordmark";

afterEach(cleanup);

describe("Wordmark", () => {
  it("shows Aggro with a PRO tag", () => {
    const { container } = render(<Wordmark />);
    expect(screen.getByText("Aggro")).toBeInTheDocument();
    expect(screen.getByText("PRO")).toBeInTheDocument();
    expect(container).toHaveTextContent("Aggro PRO");
  });
});
