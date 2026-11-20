/** Fails the build when provider or secret-looking variables could reach the browser bundle. */
const FORBIDDEN = [/NFTCDN/i, /^NEXT_PUBLIC_.*(KEY|TOKEN|SECRET)/];

export function forbiddenEnvNames(env) {
  return Object.keys(env).filter(name => FORBIDDEN.some(pattern => pattern.test(name)));
}

export function assertSafeEnv(env = process.env) {
  const names = forbiddenEnvNames(env);
  if (names.length) {
    throw new Error(`Forbidden storefront environment variable(s): ${names.join(", ")}. Provider credentials stay in the backend; never configure NFTCDN or secret-like NEXT_PUBLIC_* variables on Vercel.`);
  }
}
