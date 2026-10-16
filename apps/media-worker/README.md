# IPFS preview Worker

This Worker transforms signed public catalog images without uploading or pinning
NFT media. It streams from the fixed Pinata gateway into Cloudflare Images and
uses Cloudflare's transient edge cache. There are no storage buckets, database,
KV, or durable storage bindings. See [media delivery](../../docs/media-delivery.md)
for the API and storefront flow.

## Checks and local development

Use the repository's Node 22 and pnpm versions, then run:

```sh
pnpm install --frozen-lockfile
pnpm media:test
pnpm media:lint
pnpm media:typecheck
pnpm media:build
```

The build is a local Wrangler deployment **dry run**; it does not deploy or prove
Cloudflare transformation, quota, caching, or animation behavior. Its configuration
and logs stay under ignored `.wrangler/`. `pnpm --filter @aggro/media-worker dev`
uses Wrangler's local Images mock, which has reduced fidelity. Unit tests use
mocked origin, Images, and cache APIs to verify authorization and control flow.

## Request and security contract

Only `GET /v1/image?token=<payload>.<signature>&preset=small|large` is accepted.
The payload is UTF-8 JSON `{v:1,kid:string,exp:number,cid:string,path:string}`,
base64url encoded without padding. The signature is HMAC-SHA256 over the raw
payload bytes, also unpadded base64url. `exp` is a Unix timestamp in seconds.
The API issues these descriptors only for validated catalog references.

`MEDIA_DELIVERY_KEYS` is a secret JSON object mapping key IDs to unpadded
base64url keys of at least 32 random bytes. The Worker verifies the HMAC using
WebCrypto before any cache lookup, rejects expired tokens, and shares the
repository CID/path validation. It accepts no arbitrary origin or transformation
parameters. The fixed origin is `https://gateway.pinata.cloud/ipfs/`.

Upstream requests carry only an image Accept header. Cookies, authorization,
range, and visitor headers are never forwarded. Redirects are fetched manually
and rejected with 502, including same-origin directory redirects; upstream
Location is never returned. This is why the Worker uses the Images **binding**
on a fetched stream instead of letting a transformation URL fetch an origin
with potentially unvalidated redirects.

Only JPEG, PNG, GIF, WebP and AVIF input MIME types reach the binding. The
application caps input at 20 MiB using both Content-Length and a streaming byte
counter; this is an application limit, independent of Cloudflare's format limits.
An eight-second deadline covers origin headers, input streaming and image
processing. Provider processing may continue briefly after cancellation; its
result is discarded. Invalid signatures never trigger origin requests.

## Two preview variants and free usage

`small` is 384 px and `large` is 1024 px, both scale-down with aspect ratio
preserved, quality 75, and animation enabled. Explicit WebP clients receive WebP;
other clients get a no-store 307 redirect to the validated original. AVIF output
is deliberately not enabled: fixed output format keeps transformation parameter
sets to two per source. Animated-input support still requires live verification.

Successful variants are cached under content CID/path, preset, output format,
and pipeline version. Signatures and expiry do not fragment this cache. An
expired token cannot read a cached variant. Provider cache TTL is one year;
browser TTL is at most one hour and never exceeds the descriptor's remaining
lifetime. Cache failure remains nonfatal. Error responses and fallback redirects
are `no-store` and never put in the edge cache. The Worker does not pass upstream
cookies or arbitrary response headers to the browser.

Cloudflare [Images Free](https://developers.cloudflare.com/images/pricing/)
currently includes 5,000 unique transformations/month (roughly 2,500 content
references if both sizes are requested). Existing cached variants continue after
quota exhaustion; new transformations fail with 9422. Images binding errors,
unsupported formats, oversize inputs and deadlines redirect to the fixed
original. Browser gateway fallback handles Worker failures and unavailable
originals; it must retain finite attempt budgets.

[Workers Free](https://developers.cloudflare.com/workers/platform/limits/)
currently includes 100,000 requests/day across the account. Requests still invoke
the Worker on cache hits because signature verification must precede cache reads.
The Wrangler file caps CPU at 10 ms and subrequests at five. **These caps do not
select a billing plan.** Cloudflare's account subscription controls billing;
there is no Wrangler setting that guarantees a free account. Keep both Workers
and Images on Free and do not enable automatic upgrades. Deploying this code to
a paid account can incur that account's normal charges.

## Deployment and activation

1. Verify in the Cloudflare dashboard that Workers and Images are both on Free,
   account request/transform allowance is available, and no paid upgrade is set.
2. Authenticate Wrangler for the intended account. Add `MEDIA_DELIVERY_KEYS`
   interactively with `pnpm --filter @aggro/media-worker exec wrangler secret put
   MEDIA_DELIVERY_KEYS`; never put secret values in the Wrangler file or shell
   arguments. Supply the same key ID and key to the backend signer through GKE
   secrets. No Vercel secret or public environment variable is needed.
3. Run the checks above, then deploy with
   `pnpm --filter @aggro/media-worker deploy`. Record the deployed version and
   account in Linear. The initial address is `aggro-media.<account>.workers.dev`;
   custom DNS is optional.
4. Before API activation, test a signed PNG/JPEG, GIF/WebP animation, a CID path,
   both sizes, repeated requests with renewed descriptors, expired/tampered
   tokens, blocked redirects and unsupported inputs. Compare original/preview
   bytes and image completion time. Confirm quota-error behavior using a
   controlled fixture or exhausted Free allowance, without enabling paid usage.
5. Configure the backend delivery origin only after these live checks. Its
   descriptors activate the storefront automatically. Disable backend descriptors
   to roll back; direct IPFS originals remain available.

For rotation, first add the next key to Worker secrets alongside the current key,
then switch the backend signer to the next ID. Retain the old verification key
until all existing descriptors have expired, including API cache lifetimes.
Emergency revocation removes a key immediately and causes affected descriptors
to take the browser fallback path. Changing keys does not invalidate the content
cache. Changing transformation behavior requires bumping `/cache/v1` in code.

Official references: [Images binding and local mock](https://developers.cloudflare.com/images/optimization/binding/),
[Workers configuration](https://developers.cloudflare.com/workers/wrangler/configuration/).
