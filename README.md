# Aggro

> **Status: discontinued.** Aggro is no longer developed or hosted; aggro.pro and its API are offline. The source stays available as a reference.

Cardano NFT marketplace, formerly at aggro.pro, with a Next.js storefront on Vercel and a Go backend on Render. Wallet transaction construction uses Evolution; CIP-30 signing stays in the wallet. Mainnet trading requires the separate [operator activation gate](docs/market-activation.md).

The backend uses one private immutable image for the API, provider broker/indexer, fee authorizer and daily backup job. PostgreSQL 18 owns durable state; scoped AWS KMS and versioned S3 support authorization and recovery. Blink Labs components supply chain interfaces, with Maestro designs informing Aggro's own projections. See the [architecture and data contract](docs/market-projection-contract.md) and [Render runtime](docs/render-runtime.md).

## Screenshots

The storefront running locally against the repository's fixture API, with real Cardano NFTs: SpaceBudz, Clay Nation and Chilled Kongs assets with their on-chain CIP-25 names, traits and IPFS artwork. Prices, sales and activity are illustrative, not market data.

| Market | Collection |
| --- | --- |
| ![Market home, dark theme](docs/screenshots/home-dark.png) | ![SpaceBudz collection page, dark theme](docs/screenshots/collection-dark.png) |
| ![Market home, light theme](docs/screenshots/home-light.png) | ![Clay Nation collection page, light theme](docs/screenshots/collection-light.png) |

| Asset | Collections |
| --- | --- |
| ![SpaceBud #0 asset page with its current ask, dark theme](docs/screenshots/asset-dark.png) | ![Collections leaderboard and directory, dark theme](docs/screenshots/collections-dark.png) |

| Mobile market | Mobile asset |
| --- | --- |
| <img src="docs/screenshots/mobile-home-dark.png" alt="Market home on a phone, dark theme" width="320"> | <img src="docs/screenshots/mobile-asset-light.png" alt="Chilled Kong asset page on a phone, light theme" width="320"> |

## Workspace

| Path | Responsibility |
| --- | --- |
| `apps/web` | Storefront, public reads, wallet connection and signing |
| `backend` | REST API, indexing, persistence, queues, media and transaction validation |
| `backend/baseline` | PostgreSQL schemas, restricted roles and admission checks |
| `packages/api` | Generated OpenAPI TypeScript contracts and client |
| `packages/types` | Shared domain and presentation helpers |
| `packages/tx` | Browser transaction builders and immutable release verification |
| `packages/contracts` | Aiken validators and release manifests |
| `deploy/render` | Shared image entrypoint and role configuration |

## Development

Use Node 24.21.0 or a later Node 24 release, pnpm 10.17.1, Go 1.27.3, Aiken 1.1.23 and Docker with Buildx. Copy `.env.example` to the storefront environment file. The storefront needs exactly two user-managed variables:

```dotenv
NEXT_PUBLIC_NETWORK=mainnet
NEXT_PUBLIC_API_URL=https://api.aggro.pro
```

```sh
pnpm install --frozen-lockfile
pnpm dev
```

Provider, database and signing credentials belong to the backend roles. The storefront always reads the API, including locally; it has no seed-catalogue fallback. Request-time outages show unavailable states, and a production build can run without a reachable API.

[Development guidance](docs/development.md) covers architecture boundaries, wallet identity, focused verification commands and review standards. [CI operation](docs/ci.md) describes workflow selection, database fixtures, browser suites and caching. Tests that reset schemas must use the documented isolated loopback databases. Local tests and fixtures do not prove production readiness or ledger settlement.

## Technical references

- [Catalogue, metadata, NFT supply and owner reads](docs/catalogue-api.md), [activity API](docs/activity-api.md) and [public read caching](docs/public-read-cache.md)
- [Indexing pipelines](docs/indexer-pipelines.md), [provider evidence](docs/chain-provider-evidence.md) and [recovery](docs/indexer-recovery.md)
- [Venue capabilities and protocol limits](docs/third-party-venues.md), [service fees](docs/service-fees.md) and [contract releases](packages/contracts/README.md)
- [Storefront design](docs/storefront-design.md)
- [Storefront deployment](docs/deploy.md), [Render operations](docs/render-runtime.md), [database qualification](docs/render-database-baseline.md) and [backups](docs/render-backups.md)

Source, tests, architecture and operator runbooks live here. Plans, progress, audit evidence and handoffs live in GitHub Issues in this repository; older records are in the private archive ([project directory](https://github.com/BenElferink/linear-archive/blob/main/export/documents/5530c931d106.md), [engineering evidence index](https://github.com/BenElferink/linear-archive/blob/main/export/documents/284651b93400.md)).

## License

[MIT](LICENSE)
