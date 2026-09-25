import { describe, expect, it } from "vitest";
import { scanUpload } from "./upload-scan";

const png = Uint8Array.from([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0, 0, 0, 0]);

describe("scanUpload", () => {
  it("accepts a PNG", () => {
    const file = new File([png], "logo.png", { type: "image/png" });
    const scanned = scanUpload(file, png, "logo");
    expect(scanned.contentType).toBe("image/png");
  });

  it("rejects HTML disguised as an image", () => {
    const bytes = new TextEncoder().encode("<script>alert(1)</script>");
    const file = new File([bytes], "x.png", { type: "image/png" });
    expect(() => scanUpload(file, bytes, "logo")).toThrow(/only png/i);
  });

  it("rejects SVG with script", () => {
    const bytes = new TextEncoder().encode('<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>');
    const file = new File([bytes], "x.svg", { type: "image/svg+xml" });
    expect(() => scanUpload(file, bytes, "logo")).toThrow(/disallowed/i);
  });
});
