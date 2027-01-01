# syntax=docker/dockerfile:1.7

FROM --platform=$BUILDPLATFORM golang:1.27.5-bookworm AS agent
WORKDIR /src
ARG ZAKURA_AGENT_VERSION=dev
ENV ZAKURA_AGENT_VERSION=$ZAKURA_AGENT_VERSION
COPY apps/agent/ ./
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build bash scripts/pack.sh

FROM golang:1.27.5-bookworm AS build
WORKDIR /src/apps/server
COPY apps/server/go.mod apps/server/go.sum ./
COPY apps/agent/go.mod apps/agent/go.sum ../agent/
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY apps/server/ ./
COPY apps/agent/ ../agent/
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build CGO_ENABLED=1 go build -buildvcs=false -trimpath -ldflags='-s -w' -o /out/zakura-server ./cmd/zakura-server && \
    CGO_ENABLED=1 go build -buildvcs=false -trimpath -ldflags='-s -w' -o /out/zakura-db ./cmd/zakura-db && \
    CGO_ENABLED=1 go build -buildvcs=false -trimpath -ldflags='-s -w' -o /out/zakura-stdio-bridge ./cmd/zakura-stdio-bridge

FROM node:24-bookworm-slim AS cursor
WORKDIR /app/cursor
RUN npm install --no-audit --no-fund --ignore-scripts --no-save @cursor/sdk@1.7.0
COPY docker/server/cursor.mjs ./index.mjs

FROM debian:bookworm-slim
COPY --from=cursor /usr/local/bin/node /usr/local/bin/node
COPY --from=cursor /app/cursor /app/cursor
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates curl libsqlite3-0 tzdata && rm -rf /var/lib/apt/lists/*
RUN useradd --system --uid 10001 --create-home zakura && mkdir -p /data /app /node-bootstrap && chown zakura:zakura /data /app /node-bootstrap && chmod 0700 /node-bootstrap
RUN mkdir -p /pki/issuer /pki/server /pki/web /pki/node /pki/postgres /pki/redis && chown -R 10001:10001 /pki && chmod 0700 /pki/issuer /pki/node /pki/server /pki/postgres /pki/redis
COPY --from=build /out/zakura-server /usr/local/bin/zakura-server
COPY --from=build /out/zakura-db /usr/local/bin/zakura-db
COPY --from=build /out/zakura-stdio-bridge /usr/local/bin/zakura-stdio-bridge
COPY --from=agent /src/dist /app/apps/agent/dist
USER zakura
WORKDIR /data
ENV LISTEN_ADDR=:8787 \
    DATABASE_URL=file:/data/zakura.db \
    DATA_DIR=/data \
    ZAKURA_AGENT_BINARIES_DIR=/app/apps/agent/dist
EXPOSE 8787 8788
ENTRYPOINT ["/usr/local/bin/zakura-server"]
