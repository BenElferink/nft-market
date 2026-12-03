import "@testing-library/jest-dom/vitest";
import { afterEach, vi } from "vitest";

// Tests use synthetic immutable scripts independently of canonical operator pins.
process.env.NEXT_PUBLIC_NETWORK = "mainnet";
// Media URL expectations use the default API origin, whatever the shell or CI exports.
process.env.NEXT_PUBLIC_API_URL = "https://api.aggro.pro";
vi.mock("./packages/tx/src/approved-release.ts", async importOriginal => {
  const actual = await importOriginal<typeof import("./packages/tx/src/approved-release.ts")>();
  const { default: approvedReleases } = await import("./packages/tx/test-fixtures/releases.json");
  return { ...actual, approvedReleases, approvedFeeAuthorizationKeys: (network: string, release = approvedReleases[network as keyof typeof approvedReleases]) => actual.approvedFeeAuthorizationKeys(network, release) };
});

class MemoryStorage implements Storage {
  #map = new Map<string, string>();
  get length() {
    return this.#map.size;
  }
  clear() {
    this.#map.clear();
  }
  getItem(key: string) {
    return this.#map.has(key) ? this.#map.get(key)! : null;
  }
  key(index: number) {
    return [...this.#map.keys()][index] ?? null;
  }
  removeItem(key: string) {
    this.#map.delete(key);
  }
  setItem(key: string, value: string) {
    this.#map.set(key, value);
  }
}

const storage = new MemoryStorage();
const session = new MemoryStorage();
Object.defineProperty(globalThis, "localStorage", { value: storage, configurable: true });
Object.defineProperty(globalThis, "sessionStorage", { value: session, configurable: true });
if (typeof window !== "undefined") {
  Object.defineProperty(window, "localStorage", { value: storage, configurable: true });
  Object.defineProperty(window, "sessionStorage", { value: session, configurable: true });
  window.scrollTo = () => {};
}

if (typeof window !== "undefined") Object.defineProperty(window, "matchMedia", {
  writable: true,
  configurable: true,
  value: (query: string) => ({
    matches: query.includes("dark"),
    media: query,
    onchange: null,
    addListener: () => {},
    removeListener: () => {},
    addEventListener: () => {},
    removeEventListener: () => {},
    dispatchEvent: () => false,
  }),
});

class MockResizeObserver {
  observe() {}
  unobserve() {}
  disconnect() {}
}
Object.defineProperty(globalThis, "ResizeObserver", {
  configurable: true,
  writable: true,
  value: MockResizeObserver,
});

afterEach(() => {
  session.clear();
  storage.clear();
});
