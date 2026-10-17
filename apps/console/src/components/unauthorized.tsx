"use client";

import { createContext, useContext, type ReactNode } from "react";

const UnauthorizedContext = createContext<() => void>(() => {});

export function UnauthorizedProvider({ value, children }: { value: () => void; children: ReactNode }) {
  return <UnauthorizedContext.Provider value={value}>{children}</UnauthorizedContext.Provider>;
}

export function useUnauthorized(): () => void {
  return useContext(UnauthorizedContext);
}
