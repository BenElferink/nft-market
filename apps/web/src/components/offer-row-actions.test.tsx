import { afterEach, describe, expect, it } from "vitest";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { OfferRowActions } from "./offer-row-actions";

afterEach(cleanup);

describe("OfferRowActions", () => {
  it("keeps the venue badge farthest right of accept and reject", () => {
    const onAccept = () => undefined;
    render(<OfferRowActions venue="aggro" onAccept={onAccept} onReject={onAccept} />);
    const actions = screen.getByTestId("offer-row-actions");
    expect(actions.lastElementChild).toHaveAttribute("data-testid", "venue-badge");
    expect(screen.getByRole("button", { name: "Accept" })).toHaveClass("btn-up");
    expect(screen.getByRole("button", { name: "Reject" })).toHaveClass("btn-down");
  });

  it("paints cancel down and still ends with the badge", () => {
    const onCancel = () => undefined;
    render(<OfferRowActions venue="jpg-v3" onCancel={onCancel} />);
    expect(screen.getByRole("button", { name: "Cancel" })).toHaveClass("btn-down");
    expect(screen.getByTestId("offer-row-actions").lastElementChild).toHaveAttribute(
      "data-testid",
      "venue-badge",
    );
    fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
  });
});
