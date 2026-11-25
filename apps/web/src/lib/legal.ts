/**
 * Facts the operator must supply before the legal pages can be relied on.
 * Every value is a visible placeholder until filled in; the pages render these
 * strings verbatim, wrapped in a highlighted marker while they start with "[".
 */
export const LEGAL = {
  entity: "[LEGAL ENTITY NAME]",
  contactEmail: "[CONTACT EMAIL]",
  governingLaw: "[GOVERNING LAW AND JURISDICTION]",
  effectiveDate: "[EFFECTIVE DATE]",
  /** The date the wording last changed in this repository. */
  lastUpdated: "25 November 2026",
} as const;

export const LEGAL_LINKS = [
  { href: "/privacy", label: "Privacy policy" },
  { href: "/terms", label: "Terms of service" },
] as const;

export const isPlaceholder = (value: string): boolean => value.startsWith("[");
