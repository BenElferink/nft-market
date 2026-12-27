# Asset metadata on the public API

Catalogue assets and resolved listing cards expose optional `metadata`: the
normalized selected asset-level CIP-25 or CIP-68 semantic object. This includes arbitrary
custom strings, numbers, booleans, nulls, maps and arrays. It does not include the
whole transaction metadata envelope or other assets' metadata. Ingestion bounds
the tree to 100,000 serialized JSON bytes, 32 container levels and 4,096 entries
per container; original chain CBOR remains authoritative.

`traits` remains `AssetTrait[]` (`{trait, value: string}`), the display/filter
projection of this tree. The storefront's existing trait component consumes
those rows; it does not render arbitrary objects as strings. Missing metadata
means unknown/unavailable, while a known empty object or empty trait array is
preserved. Publisher keys such as `asset`, `seller`, `quantity` or `priceLovelace`
remain inside `metadata` and cannot override catalogue identity or market data.

Asset pages, batch resolution, collection desks, browse results, recent listing
cards and paginated listing feeds propagate the same asset metadata alongside
their existing descriptive fields. Compact search suggestions remain title/link
records. SQL projections append the subtree separately from `jsonb_strip_nulls`
so nested semantic nulls survive. Catalogue document scans preserve nested JSON
numbers using `json.Number`, including persistence reads before metadata merges;
root-field decoding behavior is unchanged. JavaScript's ordinary JSON parser
can still round numbers outside its safe range; wire preservation is not a
promise that every JavaScript consumer represents every number exactly.

`backend/openapi.json` is the wire schema source. Run `bun run api:generate` to update
`packages/api/src/schema.ts`. The generator uses a named recursive JSON-value
alias for this schema because a recursive indexed-access union is rejected by
TypeScript. Do not replace this bounded semantic subtree with unvalidated raw
transaction metadata or spread it into the surrounding response.
