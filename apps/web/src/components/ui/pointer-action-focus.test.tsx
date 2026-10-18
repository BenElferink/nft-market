import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { PointerActionFocus } from "./pointer-action-focus";

afterEach(cleanup);

describe("PointerActionFocus", () => {
  it("focuses the actual SVG button invoker before its handler without scrolling", () => {
    const activated = vi.fn();
    render(<><PointerActionFocus /><button type="button" onClick={(event) => activated(event.currentTarget === document.activeElement)}><svg><path data-testid="glyph" /></svg>Open</button></>);
    const action = screen.getByRole("button", { name: "Open" });
    const focus = vi.spyOn(action, "focus");
    fireEvent.click(screen.getByTestId("glyph"), { button: 0, detail: 1 });
    expect(focus).toHaveBeenCalledWith({ preventScroll: true });
    expect(action).toHaveFocus();
    expect(activated).toHaveBeenCalledWith(true);
  });

  it("leaves secondary clicks, keyboard clicks and disabled actions alone", () => {
    render(<><PointerActionFocus /><input aria-label="Editing" /><button type="button">Action</button><button type="button" disabled>Disabled</button><button type="button" aria-disabled="true">Unavailable</button><fieldset disabled><button type="button">Fieldset disabled</button></fieldset></>);
    const input = screen.getByRole("textbox");
    input.focus();
    fireEvent.click(screen.getByRole("button", { name: "Action" }), { button: 2, detail: 1 });
    expect(input).toHaveFocus();
    fireEvent.click(screen.getByRole("button", { name: "Action" }), { button: 0, detail: 0 });
    expect(input).toHaveFocus();
    for (const name of ["Disabled", "Unavailable", "Fieldset disabled"]) {
      fireEvent.click(screen.getByRole("button", { name }), { button: 0, detail: 1 });
      expect(input).toHaveFocus();
    }
    fireEvent.click(input, { button: 0, detail: 1 });
    expect(input).toHaveFocus();
  });

  it("focuses submit controls before form submission and cleans up on unmount", () => {
    const submitted = vi.fn();
    const view = render(<><PointerActionFocus /><form onSubmit={(event) => { event.preventDefault(); submitted(document.activeElement?.getAttribute("value")); }}><input type="submit" value="Offer" /></form></>);
    fireEvent.click(screen.getByRole("button", { name: "Offer" }), { button: 0, detail: 1 });
    expect(submitted).toHaveBeenCalledWith("Offer");
    view.unmount();
    render(<button type="button">No listener</button>);
    const action = screen.getByRole("button");
    fireEvent.click(action, { button: 0, detail: 1 });
    expect(action).not.toHaveFocus();
  });
});
