import "@testing-library/jest-dom/vitest";
import { cleanup } from "@testing-library/react";
import { afterEach, vi } from "vitest";

class MemoryStorage implements Storage {
  #map = new Map<string, string>();

  get length() {
    return this.#map.size;
  }

  clear() {
    this.#map.clear();
  }

  getItem(key: string) {
    return this.#map.has(key) ? (this.#map.get(key) ?? null) : null;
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

function installStorage(target: object) {
  Object.defineProperty(target, "localStorage", { value: storage, configurable: true });
  Object.defineProperty(target, "sessionStorage", { value: session, configurable: true });
}

installStorage(globalThis);
if (typeof window !== "undefined") installStorage(window);

afterEach(() => {
  cleanup();
  storage.clear();
  session.clear();
  vi.unstubAllGlobals();
  vi.useRealTimers();
});

class ResizeObserverStub {
  observe() {}
  unobserve() {}
  disconnect() {}
}

Object.defineProperty(globalThis, "ResizeObserver", {
  configurable: true,
  writable: true,
  value: ResizeObserverStub,
});
