# syntax=docker/dockerfile:1.7
FROM --platform=$BUILDPLATFORM golang:1.27.3-bookworm AS build
ARG TARGETOS
ARG TARGETARCH
ENV GOTOOLCHAIN=local GOWORK=off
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

# The bridge is a separate module and executable; never combine the Go graphs.
FROM --platform=$BUILDPLATFORM golang:1.27.3-bookworm AS adder-build
ARG TARGETOS
ARG TARGETARCH
ENV GOTOOLCHAIN=local GOWORK=off
WORKDIR /compat/adder
COPY backend/compat/adder/go.mod backend/compat/adder/go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY backend/compat/adder/ ./
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -mod=readonly -trimpath -ldflags="-s -w" -o /aggro-adder ./cmd/aggro-adder

FROM runtime AS continuous-worker
COPY --from=adder-build /aggro-adder /aggro-adder
ENV ADDER_BRIDGE_PATH=/aggro-adder
CMD ["worker"]

FROM runtime AS private-fee-authorizer
CMD ["fee-authorizer"]

# Separate executable uses the backend graph; request services keep their existing image.
FROM build AS capacity-controller-build
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -mod=readonly -trimpath -ldflags="-s -w" -o /capacity-controller ./cmd/capacity-controller

FROM scratch AS capacity-controller
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=capacity-controller-build /capacity-controller /capacity-controller
USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["/capacity-controller"]

# Only the console target needs Node. Existing service targets keep their Go-only build.
FROM --platform=$BUILDPLATFORM node:24.22.0-bookworm-slim AS console-assets
WORKDIR /src
RUN corepack enable && corepack prepare pnpm@10.17.1 --activate
COPY package.json pnpm-lock.yaml pnpm-workspace.yaml ./
COPY patches/ patches/
COPY apps/console/package.json apps/console/package.json
RUN pnpm install --frozen-lockfile --filter @aggro/console... --ignore-scripts
COPY apps/console/ apps/console/
COPY tsconfig.base.json ./
RUN pnpm --filter @aggro/console build

FROM runtime AS admin-console
COPY --from=console-assets /src/apps/console/dist /app/console
ENV CONSOLE_ASSET_DIR=/app/console
CMD ["admin"]
