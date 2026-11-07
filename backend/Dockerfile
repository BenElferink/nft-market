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

# One immutable Linux image supplies every Render role. PostgreSQL's official
# image supplies matching dump/restore clients and their native libraries; its
# server entrypoint is never invoked. Runtime SQL identities cannot start or
# administer the managed database.
FROM build AS render-backup-build
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -mod=readonly -trimpath -ldflags="-s -w" -o /dbbackup ./cmd/dbbackup
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -mod=readonly -trimpath -ldflags="-s -w" -o /runtimecheck ./cmd/runtimecheck

FROM postgres:18.4-bookworm AS render-runtime
# AWS and provider HTTPS clients need public trust roots in addition to the
# separately mounted private-service CA. The PostgreSQL base omits this bundle.
RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates \
    && rm -rf /var/lib/apt/lists/*
# Render's managed shell requires a named nonroot user, a login shell and a
# private .ssh directory. No SSH daemon or authorized keys are baked in.
RUN groupadd --gid 1000 aggro \
    && useradd --uid 65532 --gid 1000 --no-create-home --no-log-init --home-dir /home/aggro --shell /bin/sh aggro \
    && install -d -m 0700 -o 65532 -g 1000 /home/aggro /home/aggro/.ssh
COPY --from=build /backend /app/backend
COPY --from=render-backup-build /dbbackup /app/dbbackup
COPY --from=render-backup-build /runtimecheck /app/runtimecheck
COPY --from=adder-build /aggro-adder /app/aggro-adder
COPY --from=console-assets /src/apps/console/dist /app/console
COPY --chmod=0555 deploy/render/entrypoint.sh /app/entrypoint
COPY --chmod=0555 scripts/render-broker-qualification-remote.sh /app/qualify-broker
COPY --chmod=0555 scripts/render-broker-backfill-remote.sh /app/backfill-broker
ENV RUNTIME_PLATFORM=render DATABASE_CONNECTION_MODE=render-private-tls \
    MARKET_IS_LIVE=false ADDER_BRIDGE_PATH=/app/aggro-adder \
    CONSOLE_ASSET_DIR=/app/console HOME=/home/aggro
# Render runtime secret files are readable by group 1000. Keep the application
# unprivileged while admitting only that secret-file group.
USER 65532:1000
EXPOSE 10000
ENTRYPOINT ["/app/entrypoint"]
CMD ["api"]
