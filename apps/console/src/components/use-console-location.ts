"use client";

import { useEffect, useState } from "react";

export function useConsoleLocation(): { pathname: string; search: string } | null {
  const [location, setLocation] = useState<{ pathname: string; search: string } | null>(null);

  useEffect(() => {
    const read = () => setLocation({ pathname: window.location.pathname, search: window.location.search });
    read();
    window.addEventListener("popstate", read);
    return () => window.removeEventListener("popstate", read);
  }, []);

  return location;
}
