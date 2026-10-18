# syntax=docker/dockerfile:1.7
FROM --platform=$BUILDPLATFORM golang:1.27.2-bookworm AS build
ARG TARGETOS
ARG TARGETARCH
WORKDIR /src
COPY backend/go.mod backend/go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY backend/ ./
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w" -o /backend ./cmd/backend

FROM scratch AS runtime
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build /backend /backend
USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["/backend"]

FROM runtime AS cardano-chain-indexer
CMD ["chain-indexer"]

FROM runtime AS cardano-market-indexer
CMD ["market-indexer"]

FROM runtime AS public-api
CMD ["api"]

# Only the console target needs Node. Existing service targets keep their Go-only build.
FROM --platform=$BUILDPLATFORM node:24.22.0-bookworm-slim AS console-assets
WORKDIR /src
RUN corepack enable && corepack prepare pnpm@10.17.1 --activate
COPY package.json pnpm-lock.yaml pnpm-workspace.yaml ./
COPY apps/console/package.json apps/console/package.json
RUN pnpm install --frozen-lockfile --filter @aggro/console... --ignore-scripts
COPY apps/console/ apps/console/
COPY tsconfig.base.json ./
RUN pnpm --filter @aggro/console build

FROM runtime AS admin-console
COPY --from=console-assets /src/apps/console/dist /app/console
ENV CONSOLE_ASSET_DIR=/app/console
CMD ["admin"]
