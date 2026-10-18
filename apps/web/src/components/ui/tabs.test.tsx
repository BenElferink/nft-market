import { afterEach, describe, expect, it } from "vitest";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { useState } from "react";
import { Tabs, TabPanel } from "./tabs";

afterEach(cleanup);

function Example() {
  const [value, setValue] = useState("assets");
  return (
    <>
      <Tabs
        id="market"
        label="Market view"
        value={value}
        onChange={setValue}
        options={[
          { value: "assets", label: "Assets" },
          { value: "soon", label: "Coming soon", disabled: true },
          { value: "offers", label: "Offers" },
        ]}
      />
      <TabPanel id="market" value="assets" selectedValue={value}>
        Asset content
      </TabPanel>
      <TabPanel id="market" value="offers" selectedValue={value}>
        Offer content
      </TabPanel>
    </>
  );
}

describe("Tabs", () => {
  it("links tabs and panels and keeps a single tab stop", () => {
    render(<Example />);
    const assets = screen.getByRole("tab", { name: "Assets" });
    expect(assets).toHaveAttribute("aria-selected", "true");
    expect(assets).toHaveAttribute("tabindex", "0");
    expect(screen.getByRole("tab", { name: "Offers" })).toHaveAttribute(
      "tabindex",
      "-1",
    );
    expect(screen.getByRole("tabpanel")).toHaveAttribute(
      "aria-labelledby",
      assets.id,
    );
    expect(screen.getByRole("tabpanel").id).toBe(
      assets.getAttribute("aria-controls"),
    );
  });

  it("skips disabled options and supports arrows Home End and wrapping", () => {
    render(<Example />);
    const assets = screen.getByRole("tab", { name: "Assets" });
    const offers = screen.getByRole("tab", { name: "Offers" });
    assets.focus();
    fireEvent.keyDown(assets, { key: "ArrowRight" });
    expect(offers).toHaveFocus();
    expect(offers).toHaveAttribute("aria-selected", "true");
    expect(screen.getByRole("tabpanel")).toHaveTextContent("Offer content");
    fireEvent.keyDown(offers, { key: "ArrowRight" });
    expect(assets).toHaveFocus();
    fireEvent.keyDown(assets, { key: "End" });
    expect(offers).toHaveFocus();
    fireEvent.keyDown(offers, { key: "Home" });
    expect(assets).toHaveFocus();
  });
});
