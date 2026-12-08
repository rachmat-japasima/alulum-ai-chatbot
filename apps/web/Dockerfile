# syntax=docker/dockerfile:1.7
FROM node:22.23.5-bookworm-slim AS base
ENV NEXT_TELEMETRY_DISABLED=1
WORKDIR /app

FROM base AS deps
COPY package.json package-lock.json ./
RUN npm ci

FROM deps AS builder
ENV NODE_OPTIONS=--max-old-space-size=2048
COPY . .
RUN npm run build

# Auth migration and local seed need the Better Auth scripts, not just the
# traced Next standalone server.
FROM base AS tools
ENV NODE_ENV=production
COPY --from=deps /app/node_modules ./node_modules
COPY package.json ./
COPY scripts ./scripts
COPY lib ./lib
RUN groupadd --system --gid 1001 app \
    && useradd --system --uid 1001 --gid app app \
    && chown -R app:app /app
USER app
CMD ["node", "--experimental-strip-types", "scripts/auth-migrate.ts"]

FROM base AS runner
ENV NODE_ENV=production \
    PORT=3000 \
    HOSTNAME=0.0.0.0
RUN groupadd --system --gid 1001 app \
    && useradd --system --uid 1001 --gid app app
COPY --from=builder --chown=app:app /app/.next/standalone ./
COPY --from=builder --chown=app:app /app/.next/static ./.next/static
COPY --from=builder --chown=app:app /app/public ./public
RUN mkdir -p .next/cache && chown -R app:app .next
USER app
EXPOSE 3000
CMD ["node", "server.js"]
