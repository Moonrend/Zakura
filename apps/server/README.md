# Zakura Go backend

Native Go rewrite of the Zakura server, derived from Moonrend/Zakura and
licensed under AGPL-3.0. The existing Zakura frontend can use this server
without a TypeScript backend process.

The published Go module path is
`github.com/Moonrend/Zakura/apps/server`.

The production backend image contains no Node.js runtime or TypeScript server
artifact. Node/pnpm appears only in the optional preserved-frontend browser CI
job; user-configured stdio MCP commands remain external component processes.

## Run locally

From the repository root (or via pnpm from any workspace):

```sh
pnpm --filter @zakura/server dev
```

The dev launcher loads `data/dev.env` when present (process env wins), generates
and persists a `ZAKURA_SECRET` if missing, builds `bin/zakura-server` and starts
it with SQLite defaults (`PUBLIC_BASE_URL=http://localhost:8787`,
`WEB_PUBLIC_URL=http://localhost:3001`). Equivalent manual invocation:

```sh
export ZAKURA_SECRET="$(openssl rand -hex 32)"
export DATABASE_URL='file:./data/zakura.db'
export DATA_DIR='./data'
export ZAKURA_DEV_HTTP=1
export LISTEN_ADDR='127.0.0.1:8787'
export CORS_ALLOWED_ORIGINS='http://127.0.0.1:3001'
export PUBLIC_BASE_URL='http://localhost:8787'
export WEB_PUBLIC_URL='http://localhost:3001'
go run ./cmd/zakura-server
```

`DATABASE_URL` accepts a SQLite file URL or a PostgreSQL URL. Ordered,
transactional migrations run on startup unless `AUTO_MIGRATE=false`. The
server fails closed when its session secret or URLs are invalid.

For the preserved frontend, configure its API/server URL to
`PUBLIC_BASE_URL`. Public HTTP paths, bearer-session authentication, tenant
scoping, OAuth 2.1 endpoints, SSE streams and JSON response envelopes are kept
compatible with the pinned Zakura contract.

## Validate

```sh
make test
make race
make vet
make build
# Requires Docker; builds the Node, Python/uv, OCI and binary stdio sidecars.
make stdio-images
```

Run the real PostgreSQL wire/transaction workflow locally with Docker Compose:

```sh
./scripts/test-postgres.sh
```

Route/protocol parity evidence gathered during the Node-to-Go migration is
archived in `docs/ROUTE_PARITY.md` and `docs/PROTOCOL_PARITY.md`; the
`route-inventory` generator was removed together with the legacy Node server.

`./.github/workflows/ci.yml` is the publication template. GitHub discovers
workflows only at the repository root, so an authorized integration of this
subfolder must copy it to root `.github/workflows/go-backend-ci.yml`
without changing its `apps/server` working directory. The template runs
real PostgreSQL/pgvector upgrades, the expanded preserved-frontend browser
flow, race/vet/build, and all native stdio sidecar image builds.

## Production configuration

- Use PostgreSQL for multi-replica SaaS installations
- Generate a high-entropy `ZAKURA_SECRET` and deliver it through the platform's
  secret manager
- Set the canonical HTTPS `PUBLIC_BASE_URL` and `WEB_PUBLIC_URL`
- Keep migrations enabled for a single release task, or run them once before
  rolling out application replicas
- Supply `ZAKURA_TLS_CERT_FILE` and `ZAKURA_TLS_KEY_FILE` for HTTPS on 8787.
  Set `ZAKURA_RUNNER_CA_FILE` and `ZAKURA_RUNNER_URL` for the separate mTLS
  listener on 8788. With `ZAKURA_RUNNER_URL=https://server:8788`, automatic
  devices connect through `/api/runtime-nodes/tunnel` on the public HTTPS
  origin. Enable WebSocket upgrades and verify the API certificate. Keep 8788
  internal. An explicitly advertised external Runner host still uses direct
  mTLS or TCP passthrough. Only trust proxy CIDRs that overwrite `X-Real-IP`.
- For automatic device installation, expose a system-trusted HTTPS API for
  downloads and CSR exchange. Set `ZAKURA_RUNNER_ISSUER_FILE` to a dedicated
  clientAuth-only CA with its key. Set `ZAKURA_RUNNER_SERVER_CA_FILE` to the
  public CA bundle for the advertised Runner host if it uses private PKI.
  Compose provisions both files. Keep the Compose root key offline. See the
  [external installation checklist](../../docs/transport-security.md#自托管和-hk1-部署).
- Require `sslmode=verify-full` for PostgreSQL over TCP. Follow the
  [transport and migration guide](../../docs/transport-security.md) for CA
  distribution, certificate renewal, enrollment, upgrade order and rollback.
- Use `/api/livez` for liveness and `/api/health` for database readiness
- Back up the database and any runtime workspace volumes together

No deployment, external provider credential use or paid provider call is part
of the local test workflow.
