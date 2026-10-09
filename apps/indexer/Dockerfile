# Build from the repo root:
#   docker build -f apps/indexer/Dockerfile -t aggro-indexer .
# Production images are built with Cloud Build. See docs/gke.md.

FROM node:22-bookworm AS build
WORKDIR /src
RUN corepack enable && corepack prepare pnpm@10.17.1 --activate
COPY package.json pnpm-lock.yaml pnpm-workspace.yaml ./
COPY apps ./apps
COPY packages ./packages
RUN pnpm install --frozen-lockfile
RUN pnpm --filter @aggro/indexer-app build
RUN mkdir -p /out && cp apps/indexer/dist/worker.js apps/indexer/dist/kick.js apps/indexer/dist/migrate.js /out/ && cp -R packages/indexer/migrations /out/migrations

FROM node:22-bookworm-slim
WORKDIR /app
ENV NODE_ENV=production
ENV MIGRATIONS_DIR=/app/migrations
COPY --from=build /out/worker.js /out/kick.js /out/migrate.js /app/
COPY --from=build /out/migrations /app/migrations
RUN npm install --omit=dev pg@8.16.3
USER node
CMD ["node", "worker.js"]
