# syntax=docker/dockerfile:1.7

FROM node:22-bookworm-slim AS deps
WORKDIR /app
RUN corepack enable
COPY package.json pnpm-workspace.yaml pnpm-lock.yaml ./
COPY apps/web/package.json apps/web/
COPY packages/shared/package.json packages/shared/
RUN --mount=type=cache,id=pnpm,target=/root/.local/share/pnpm/store pnpm install --frozen-lockfile

FROM deps AS build
WORKDIR /app
COPY . .
ARG VITE_API_BASE_URL=""
ARG NEXT_PUBLIC_API_BASE_URL=""
ENV VITE_API_BASE_URL=$VITE_API_BASE_URL \
    NEXT_PUBLIC_API_BASE_URL=$NEXT_PUBLIC_API_BASE_URL
RUN pnpm --filter @zakura/shared build \
 && pnpm --filter @zakura/web build

FROM nginx:1.27-alpine AS runner
ARG ZAKURA_API_URL=https://server:8787
ENV PORT=3001 \
    ZAKURA_API_URL=$ZAKURA_API_URL \
    ZAKURA_PUBLIC_API_URL=""
RUN sed -i 's|/var/run/nginx.pid|/tmp/nginx.pid|g; s|/run/nginx.pid|/tmp/nginx.pid|g' /etc/nginx/nginx.conf \
 && rm -f /etc/nginx/conf.d/default.conf
COPY --from=build /app/apps/web/dist /usr/share/nginx/html
COPY docker/web/docker-entrypoint.sh /usr/local/bin/zakura-web-entrypoint.sh
RUN chmod +x /usr/local/bin/zakura-web-entrypoint.sh \
 && chown -R nginx:nginx /usr/share/nginx/html /var/cache/nginx /var/log/nginx /etc/nginx/conf.d
USER nginx
EXPOSE 3001
ENTRYPOINT ["/usr/local/bin/zakura-web-entrypoint.sh"]
