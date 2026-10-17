/** Only application scripts and the configured public API may execute/connect.
 * Media remains open to HTTPS because NFT metadata supplies its origins. */
export function contentSecurityPolicy(nonce: string, api: string, development = false): string {
  if (!/^[A-Za-z0-9+/=_-]+$/.test(nonce)) throw new Error("Invalid CSP nonce.");
  const origin = new URL(api);
  if (origin.protocol !== "https:" && !(origin.protocol === "http:" && ["localhost", "127.0.0.1", "[::1]"].includes(origin.hostname))) throw new Error("Invalid CSP API origin.");
  return [
    "default-src 'self'",
    `script-src 'self' 'nonce-${nonce}' 'strict-dynamic'${development ? " 'unsafe-eval'" : ""}`,
    // Existing React layouts use inline style attributes; script execution is
    // still nonce-only. Avoid a style nonce overriding the required attribute rule.
    "style-src 'self' 'unsafe-inline'",
    `connect-src 'self' ${origin.origin}${development ? " ws://localhost:* ws://127.0.0.1:*" : ""}`,
    `img-src 'self' https: data: blob: ${origin.origin}`, `media-src 'self' https: blob: ${origin.origin}`,
    `frame-src 'self' ${origin.origin}`,
    "font-src 'self'", "object-src 'none'", "base-uri 'self'",
    "form-action 'self'", "frame-ancestors 'none'",
    ...(development ? [] : ["upgrade-insecure-requests"]),
  ].join("; ");
}
