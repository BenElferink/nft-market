/** Facts shown on both legal pages. Aggro has no registered legal entity. */
export const LEGAL = {
  /** The operator as named in both documents: the app and its contributors. */
  operator: "Aggro",
  effectiveDate: "25 November 2026",
  lastUpdated: "25 November 2026",
} as const;

export const LEGAL_LINKS = [
  { href: "/privacy", label: "Privacy policy" },
  { href: "/terms", label: "Terms of service" },
] as const;
