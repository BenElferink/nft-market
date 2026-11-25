import { describe, expect, it } from "vitest";
import { isEmptyTraitValue, traitLabel, traitRows } from "./trait-display";

describe("traitLabel", () => {
  it("drops array indexes and parent path segments", () => {
    expect(traitLabel("LINKS[0].DISCORD")).toBe("Discord");
    expect(traitLabel("TRAITS[0].ALIEN")).toBe("Alien");
    expect(traitLabel("attributes.Background")).toBe("Background");
    expect(traitLabel("a[2].b[10].hair_colour")).toBe("Hair Colour");
  });

  it("title-cases shouted, snake, kebab and camel case words", () => {
    expect(traitLabel("MEDIA TYPE")).toBe("Media Type");
    expect(traitLabel("eye_color")).toBe("Eye Color");
    expect(traitLabel("hat-style")).toBe("Hat Style");
    expect(traitLabel("mediaType")).toBe("Media Type");
  });

  it("keeps the casing of mixed-case words and plain labels", () => {
    expect(traitLabel("Policy")).toBe("Policy");
    expect(traitLabel("DNA Strand")).toBe("DNA Strand");
  });

  it("falls back to the raw key when nothing readable is left", () => {
    expect(traitLabel("[0]")).toBe("[0]");
    expect(traitLabel("")).toBe("");
  });
});

describe("isEmptyTraitValue", () => {
  it("treats None, null, undefined and blanks as empty regardless of case", () => {
    for (const value of ["", "  ", "None", "none", "NONE", "null", "undefined"]) expect(isEmptyTraitValue(value)).toBe(true);
    for (const value of ["Nonesuch", "0", "No", "None of them"]) expect(isEmptyTraitValue(value)).toBe(false);
  });
});

describe("traitRows", () => {
  it("hides empty values, cleans labels and keeps the raw key for the tooltip", () => {
    expect(traitRows([
      { trait: "TRAITS[0].ALIEN", value: "None" },
      { trait: "TRAITS[1].BACKGROUND", value: "Sunset" },
      { trait: "LINKS[0].DISCORD", value: "https://discord.gg/example" },
      { trait: "LINKS[1].WEBSITE", value: "" },
    ])).toEqual([
      { key: "TRAITS[1].BACKGROUND", label: "Background", value: "Sunset" },
      { key: "LINKS[0].DISCORD", label: "Discord", value: "https://discord.gg/example" },
    ]);
  });

  it("collapses rows that clean up to the same label and value", () => {
    const rows = traitRows([
      { trait: "TRAITS[0].HAT", value: "Helmet" },
      { trait: "TRAITS[3].HAT", value: "Helmet" },
      { trait: "TRAITS[4].HAT", value: "Crown" },
    ]);
    expect(rows.map((row) => [row.label, row.value])).toEqual([["Hat", "Helmet"], ["Hat", "Crown"]]);
  });

  it("returns nothing for missing or all-empty metadata", () => {
    expect(traitRows(undefined)).toEqual([]);
    expect(traitRows([{ trait: "TRAITS[0].ALIEN", value: "None" }])).toEqual([]);
  });
});
