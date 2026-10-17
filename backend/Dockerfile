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
