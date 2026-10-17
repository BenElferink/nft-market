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

# Static console UI is baked into the admin binary. The three service targets
# above do not build this stage, so a release without apps/console still builds.
FROM --platform=$BUILDPLATFORM node:22.22.1-bookworm AS console-web
WORKDIR /src
COPY package.json pnpm-lock.yaml pnpm-workspace.yaml ./
COPY apps/console/package.json ./apps/console/package.json
COPY apps/web/package.json ./apps/web/package.json
COPY packages/api/package.json ./packages/api/package.json
COPY packages/tx/package.json ./packages/tx/package.json
COPY packages/types/package.json ./packages/types/package.json
COPY packages/contracts/package.json ./packages/contracts/package.json
RUN corepack enable && corepack prepare pnpm@10.17.1 --activate \
 && pnpm install --frozen-lockfile --filter "./apps/console..."
COPY apps/console ./apps/console
RUN pnpm --filter "./apps/console" build \
 && test -d apps/console/out

FROM --platform=$BUILDPLATFORM golang:1.27.2-bookworm AS admin-build
ARG TARGETOS
ARG TARGETARCH
WORKDIR /src
COPY backend/go.mod backend/go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY backend/ ./
COPY --from=console-web /src/apps/console/out/ ./internal/admin/webdist/
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w" -o /backend ./cmd/backend

FROM scratch AS admin-console
COPY --from=admin-build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=admin-build /backend /backend
USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["/backend"]
CMD ["admin"]
