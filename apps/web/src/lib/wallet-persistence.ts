/** A load hint for Weld, never authentication or permission to trade. Read it
 * during SSR so the client starts consistently without opening the drawer. */
export function hasPersistedWallet(cookie: string): boolean {
  return cookie.split(";").some(part => {
    const [key, ...value] = part.trim().split("=");
    return key === "weld_connected-wallet" && value.join("=").length > 0;
  });
}
