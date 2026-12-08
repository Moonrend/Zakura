#!/usr/bin/env bash
# Zakura 一键部署 / 升级脚本（Docker Compose）
#
#   ./scripts/deploy.sh                          # 首次部署：生成 .env + 密钥，拉取镜像并启动
#   ./scripts/deploy.sh --postgres               # 使用内置 Postgres（pgvector）
#   ./scripts/deploy.sh --domain zakura.example.com  # 启用 Caddy 自动 HTTPS
#   ./scripts/deploy.sh upgrade                  # 备份后拉取新镜像并重启
#
# 运行 ./scripts/deploy.sh --help 查看全部命令与参数。
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "${ROOT}"
ENV_FILE="${ROOT}/.env"
HEALTH_TIMEOUT="${ZAKURA_HEALTH_TIMEOUT:-300}"

if [[ -t 1 ]]; then
  C_INFO=$'\033[36m' C_OK=$'\033[32m' C_WARN=$'\033[33m' C_ERR=$'\033[31m' C_OFF=$'\033[0m'
else
  C_INFO="" C_OK="" C_WARN="" C_ERR="" C_OFF=""
fi
info() { printf '%s==>%s %s\n' "${C_INFO}" "${C_OFF}" "$*"; }
ok() { printf '%s✔%s %s\n' "${C_OK}" "${C_OFF}" "$*"; }
warn() { printf '%s!%s %s\n' "${C_WARN}" "${C_OFF}" "$*" >&2; }
die() { printf '%s✘%s %s\n' "${C_ERR}" "${C_OFF}" "$*" >&2; exit 1; }

usage() {
  cat <<'USAGE'
用法: scripts/deploy.sh [命令] [参数]

命令:
  up         （默认）初始化 .env、拉取/构建镜像、启动并等待 server 健康
  upgrade    先备份数据库，再拉取/构建新镜像并重启
  down       停止并移除容器（保留数据卷）
  restart    重启全部服务
  status     查看服务状态
  logs [服务] 跟随日志（默认全部服务）
  backup     备份数据库到 ./backups（SQLite 或内置 Postgres）
  config     应用参数并打印最终生效的 compose 配置（不启动服务）

参数（写入 .env，后续命令沿用；已有的 ZAKURA_SECRET 永不覆盖）:
  --postgres             使用内置 Postgres（pgvector），自动生成数据库密码
  --sqlite               切回默认 SQLite
  --domain DOMAIN        启用 Caddy + Let's Encrypt，Web 使用 DOMAIN
  --api-domain DOMAIN    API 域名（默认 api.<DOMAIN>）
  --no-https             关闭 Caddy HTTPS overlay
  --host HOST            未启用 HTTPS 时的对外主机名/IP（默认 localhost）
  --version TAG          镜像版本（latest 或 Release 版本，如 0.1.0）
  --channel CHANNEL      镜像通道：stable（Release 镜像）或 dev（main 分支 *-dev 镜像）；
                         默认自动检测，stable 尚未发布时回退到 dev
  --build                从当前源码构建镜像，而不是拉取
  --pull                 恢复为拉取预构建镜像
  --no-backup            upgrade 时跳过备份
  --skip-runtime-images  跳过运行时镜像（workspace / ACP sidecar / stdio MCP）的预拉取
  -h, --help             显示帮助

环境变量:
  ZAKURA_HEALTH_TIMEOUT  等待 server 健康的秒数（默认 300）
  ZAKURA_RUNTIME_IMAGES  设为 false 时与 --skip-runtime-images 等效
USAGE
}

# ---------- .env helpers ----------

env_get() {
  [[ -f "${ENV_FILE}" ]] || return 0
  local line
  line="$(grep -E "^[[:space:]]*$1=" "${ENV_FILE}" | tail -n 1 || true)"
  line="${line#*=}"
  line="${line%\"}"; line="${line#\"}"
  printf '%s' "${line}"
}

env_set() {
  local key="$1" value="$2" tmp
  touch "${ENV_FILE}"
  tmp="$(mktemp "${ENV_FILE}.XXXXXX")"
  awk -v k="${key}" -v v="${value}" '
    BEGIN { done = 0 }
    $0 ~ "^[[:space:]]*#?[[:space:]]*" k "=" {
      if (!done) { print k "=" v; done = 1 }
      next
    }
    { print }
    END { if (!done) print k "=" v }
  ' "${ENV_FILE}" >"${tmp}"
  cat "${tmp}" >"${ENV_FILE}"
  rm -f "${tmp}"
}

env_unset() {
  [[ -f "${ENV_FILE}" ]] || return 0
  local key="$1" tmp
  tmp="$(mktemp "${ENV_FILE}.XXXXXX")"
  grep -vE "^[[:space:]]*$key=" "${ENV_FILE}" >"${tmp}" || true
  cat "${tmp}" >"${ENV_FILE}"
  rm -f "${tmp}"
}

random_hex() {
  if command -v openssl >/dev/null 2>&1; then
    openssl rand -hex "$1"
  else
    od -An -tx1 -N "$1" /dev/urandom | tr -d ' \n'
  fi
}

# ---------- preflight ----------

COMPOSE=()

preflight() {
  command -v docker >/dev/null 2>&1 || die "未找到 docker。安装：curl -fsSL https://get.docker.com | sh"
  docker info >/dev/null 2>&1 || die "无法连接 Docker daemon（是否已启动？当前用户是否在 docker 组？）"
  if docker compose version >/dev/null 2>&1; then
    COMPOSE=(docker compose)
  else
    die "需要 Docker Compose v2（docker compose）。参考 https://docs.docker.com/compose/install/"
  fi
}

compose() { "${COMPOSE[@]}" "$@"; }

# ---------- configuration ----------

OPT_DB=""
OPT_DOMAIN=""
OPT_API_DOMAIN=""
OPT_NO_HTTPS=0
OPT_HOST=""
OPT_VERSION=""
OPT_CHANNEL=""
OPT_BUILD=""
OPT_BACKUP=1
OPT_RUNTIME_IMAGES=1

configure() {
  local created=0
  if [[ ! -f "${ENV_FILE}" ]]; then
    if [[ -f "${ROOT}/.env.example" ]]; then
      cp "${ROOT}/.env.example" "${ENV_FILE}"
    else
      : >"${ENV_FILE}"
    fi
    chmod 600 "${ENV_FILE}"
    created=1
    info "已创建 .env"
  fi

  local secret
  secret="$(env_get ZAKURA_SECRET)"
  if [[ -z "${secret}" ]]; then
    env_set ZAKURA_SECRET "$(random_hex 32)"
    ok "已生成 ZAKURA_SECRET（保存在 .env，请妥善备份，不要更换）"
  elif (( ${#secret} < 32 )); then
    die "ZAKURA_SECRET 少于 32 字节，请在 .env 中修正"
  fi

  [[ -n "${OPT_VERSION}" ]] && env_set ZAKURA_VERSION "${OPT_VERSION}"
  [[ -n "${OPT_BUILD}" ]] && env_set ZAKURA_BUILD_FROM_SOURCE "${OPT_BUILD}"
  case "${OPT_CHANNEL}" in
    stable) env_set ZAKURA_IMAGE_SUFFIX "" ;;
    dev) env_set ZAKURA_IMAGE_SUFFIX "-dev" ;;
    "") ;;
    *) die "--channel 只支持 stable 或 dev" ;;
  esac

  local files="docker-compose.yml"
  local https=0
  if [[ -n "${OPT_DOMAIN}" ]]; then
    env_set ZAKURA_DOMAIN "${OPT_DOMAIN}"
    env_set ZAKURA_API_DOMAIN "${OPT_API_DOMAIN:-api.${OPT_DOMAIN}}"
    https=1
  elif [[ -n "${OPT_API_DOMAIN}" ]]; then
    env_set ZAKURA_API_DOMAIN "${OPT_API_DOMAIN}"
  fi
  if (( OPT_NO_HTTPS )); then
    https=0
  elif [[ -z "${OPT_DOMAIN}" && "$(env_get COMPOSE_FILE)" == *docker-compose.https.yml* ]]; then
    https=1
  fi

  if (( https )); then
    local web_domain api_domain
    web_domain="$(env_get ZAKURA_DOMAIN)"
    api_domain="$(env_get ZAKURA_API_DOMAIN)"
    [[ -n "${web_domain}" && -n "${api_domain}" ]] || die "HTTPS 模式需要 ZAKURA_DOMAIN / ZAKURA_API_DOMAIN"
    files+=":docker-compose.https.yml"
    env_set PUBLIC_BASE_URL "https://${api_domain}"
    env_set WEB_PUBLIC_URL "https://${web_domain}"
    env_set ZAKURA_BIND_ADDR "127.0.0.1"
  else
    if (( OPT_NO_HTTPS )); then
      env_set ZAKURA_BIND_ADDR "0.0.0.0"
    fi
    if [[ -n "${OPT_HOST}" ]] || (( OPT_NO_HTTPS )); then
      local host="${OPT_HOST:-localhost}"
      env_set PUBLIC_BASE_URL "http://${host}:$(env_get ZAKURA_SERVER_PORT | grep . || echo 8787)"
      env_set WEB_PUBLIC_URL "http://${host}:$(env_get ZAKURA_WEB_PORT | grep . || echo 3001)"
    fi
  fi
  if [[ "$(env_get ZAKURA_BUILD_FROM_SOURCE)" == "true" ]]; then
    files+=":docker-compose.build.yml"
  fi
  env_set COMPOSE_FILE "${files}"
  env_set COMPOSE_PATH_SEPARATOR ":"

  case "${OPT_DB}" in
    postgres)
      if ! uses_postgres && compose_volume_exists zakura-data; then
        warn "从 SQLite 切换到 Postgres 不会迁移现有数据；如需保留请先 backup"
      fi
      local pg_pass
      pg_pass="$(env_get POSTGRES_PASSWORD)"
      if [[ -z "${pg_pass}" ]]; then
        if compose_volume_exists postgres-data; then
          pg_pass="zakura"
          warn "检测到已有 Postgres 数据卷，沿用默认密码 zakura"
        else
          pg_pass="$(random_hex 16)"
        fi
        env_set POSTGRES_PASSWORD "${pg_pass}"
      fi
      env_set COMPOSE_PROFILES "postgres"
      env_set DATABASE_URL "postgresql://zakura:${pg_pass}@postgres:5432/zakura?sslmode=disable"
      ;;
    sqlite)
      env_unset COMPOSE_PROFILES
      env_set DATABASE_URL "file:/data/zakura.db"
      ;;
  esac

  resolve_channel

  if (( created )); then
    info "配置已写入 .env，可随时编辑后重新运行本脚本"
  fi
}

compose_volume_exists() {
  [[ -n "$(docker volume ls -q --filter "label=com.docker.compose.volume=$1" 2>/dev/null)" ]]
}

env_has() { [[ -f "${ENV_FILE}" ]] && grep -qE "^[[:space:]]*$1=" "${ENV_FILE}"; }

# 查询 Docker Hub 上的镜像标签：0 存在，1 不存在，2 无法判断
hub_tag_status() {
  command -v curl >/dev/null 2>&1 || return 2
  local code
  code="$(curl -fsS -o /dev/null -w '%{http_code}' --max-time 10 \
    "https://hub.docker.com/v2/repositories/$1/tags/$2" 2>/dev/null || true)"
  case "${code}" in
    200) return 0 ;;
    404) return 1 ;;
    *) return 2 ;;
  esac
}

# 未指定通道时自动选择：stable 镜像尚未发布则回退到 *-dev
resolve_channel() {
  is_build_mode && return 0
  env_has ZAKURA_IMAGE_SUFFIX && return 0
  [[ -n "$(env_get ZAKURA_SERVER_IMAGE)" ]] && return 0
  local version status=0
  version="$(env_get ZAKURA_VERSION | grep . || echo latest)"
  hub_tag_status "sunwuyuan/zakura-server" "${version}" || status=$?
  case "${status}" in
    0) env_set ZAKURA_IMAGE_SUFFIX "" ;;
    1)
      if [[ "${version}" != "latest" ]]; then
        die "未找到镜像 sunwuyuan/zakura-server:${version}，请检查 --version 或改用 --build"
      fi
      warn "Release 镜像尚未发布，改用 main 分支构建的 *-dev 镜像（--channel stable 可切回）"
      env_set ZAKURA_IMAGE_SUFFIX "-dev"
      ;;
  esac
  if [[ "$(env_get ZAKURA_IMAGE_SUFFIX)" == "-dev" ]]; then
    case "$(uname -m)" in
      x86_64|amd64) ;;
      *) warn "*-dev 镜像仅提供 linux/amd64；当前架构 $(uname -m) 建议使用 --build" ;;
    esac
  fi
}

is_build_mode() { [[ "$(env_get ZAKURA_BUILD_FROM_SOURCE)" == "true" ]]; }

uses_postgres() { [[ "$(env_get DATABASE_URL)" == postgres* ]]; }

# ---------- actions ----------

fetch_images() {
  if is_build_mode; then
    info "从源码构建镜像（首次可能需要较长时间）"
    compose build --pull
  else
    local channel=stable
    [[ "$(env_get ZAKURA_IMAGE_SUFFIX)" == "-dev" ]] && channel=dev
    info "拉取镜像（版本：$(env_get ZAKURA_VERSION | grep . || echo latest)，通道：${channel}）"
    if ! compose pull --ignore-buildable; then
      local img missing=0
      while read -r img; do
        [[ -n "${img}" ]] || continue
        docker image inspect "${img}" >/dev/null 2>&1 || missing=1
      done < <(compose config --images)
      (( missing )) && die "镜像拉取失败（网络或 Docker Hub 限流），可稍后重试或使用 --build"
      warn "镜像拉取失败，继续使用本地已有镜像"
    fi
  fi
}

wait_healthy() {
  local id status elapsed=0
  id="$(compose ps -q server)"
  [[ -n "${id}" ]] || die "server 容器未启动，查看日志：scripts/deploy.sh logs server"
  info "等待 server 健康检查（最长 ${HEALTH_TIMEOUT}s）"
  while (( elapsed < HEALTH_TIMEOUT )); do
    status="$(docker inspect -f '{{if .State.Health}}{{.State.Health.Status}}{{else}}{{.State.Status}}{{end}}' "${id}" 2>/dev/null || echo missing)"
    case "${status}" in
      healthy) ok "server 已就绪"; return 0 ;;
      exited|dead|missing)
        compose logs --tail 50 server >&2 || true
        die "server 已退出（${status}）" ;;
    esac
    sleep 3
    elapsed=$((elapsed + 3))
  done
  compose logs --tail 50 server >&2 || true
  die "server 在 ${HEALTH_TIMEOUT}s 内未就绪"
}

summary() {
  echo
  ok "Zakura 已启动"
  printf '  Web 控制台: %s\n' "$(env_get WEB_PUBLIC_URL | grep . || echo http://localhost:3001)"
  printf '  API:        %s\n' "$(env_get PUBLIC_BASE_URL | grep . || echo http://localhost:8787)"
  echo "  首次访问 Web 完成管理员初始化后，node 会自动登记。"
  echo "  查看状态: scripts/deploy.sh status    日志: scripts/deploy.sh logs"
}

# ---------- runtime images ----------

# server 按需在 node 上启动这些容器；提前准备好，首次创建工作区 / ACP / stdio MCP
# 时就不必等待拉取。格式：镜像|Dockerfile|构建上下文|target（无 Dockerfile 则只拉取）。
runtime_images() {
  local stdio="apps/server/Dockerfile.stdio|."
  printf '%s\n' \
    "sunwuyuan/zakura-workspace-dev:latest|||" \
    "sunwuyuan/zakura-acp-sidecar-dev:latest|docker/acp-sidecar/Dockerfile|docker/acp-sidecar|" \
    "$(stdio_image NODE node)|${stdio}|npm" \
    "$(stdio_image PYTHON python)|${stdio}|pypi" \
    "$(stdio_image OCI oci)|${stdio}|oci" \
    "$(stdio_image BINARY binary)|${stdio}|binary"
}

stdio_image() { env_get "ZAKURA_STDIO_${1}_IMAGE" | grep . || echo "sunwuyuan/zakura-stdio-${2}-dev:latest"; }

# Docker Hub 限流或不可达时回退到 CI 同步推送的 GHCR 镜像。
pull_runtime_image() {
  local image="$1" mirror
  docker pull -q "${image}" </dev/null >/dev/null 2>&1 && return 0
  [[ "${image}" == sunwuyuan/* ]] || return 1
  mirror="ghcr.io/moonrend/${image#sunwuyuan/}"
  docker pull -q "${mirror}" </dev/null >/dev/null 2>&1 && docker tag "${mirror}" "${image}"
}

prepare_runtime_images() {
  if (( ! OPT_RUNTIME_IMAGES )) || [[ "$(env_get ZAKURA_RUNTIME_IMAGES)" == "false" ]]; then
    return 0
  fi
  info "准备运行时镜像（workspace / ACP sidecar / stdio MCP）"
  local image file ctx target missing=0
  while IFS='|' read -r image file ctx target; do
    if ! is_build_mode || [[ -z "${file}" ]]; then
      if pull_runtime_image "${image}"; then
        ok "${image}"
        continue
      fi
    fi
    if [[ -n "${file}" && -f "${ROOT}/${file}" ]]; then
      info "从源码构建 ${image}"
      if docker build ${target:+--target "${target}"} -f "${ROOT}/${file}" -t "${image}" "${ROOT}/${ctx}" </dev/null; then
        ok "${image}"
        continue
      fi
    elif docker image inspect "${image}" >/dev/null 2>&1; then
      warn "拉取 ${image} 失败，沿用本地已有版本"
      continue
    fi
    warn "${image} 不可用，相关功能首次使用时会再次尝试拉取"
    missing=1
  done < <(runtime_images)
  (( missing )) || ok "运行时镜像已就绪"
}

do_up() {
  configure
  fetch_images
  info "启动服务"
  compose up -d --remove-orphans || die "启动失败（如端口被占用），修正 .env 后重新运行；日志：scripts/deploy.sh logs"
  wait_healthy
  prepare_runtime_images
  summary
}

do_backup() {
  mkdir -p "${ROOT}/backups"
  local ts out
  ts="$(date -u +%Y%m%dT%H%M%SZ)"
  if uses_postgres; then
    if [[ -z "$(compose ps -q postgres 2>/dev/null)" ]]; then
      warn "未检测到运行中的内置 Postgres，跳过备份（外部数据库请使用 pg_dump 自行备份）"
      return 0
    fi
    out="${ROOT}/backups/zakura-${ts}.dump"
    info "备份 Postgres 到 ${out}"
    compose exec -T postgres pg_dump --format=custom --no-owner -U zakura zakura >"${out}"
  else
    if [[ -z "$(compose ps -q server 2>/dev/null)" ]]; then
      warn "server 未运行，跳过备份"
      return 0
    fi
    out="${ROOT}/backups/zakura-${ts}.db"
    info "备份 SQLite 到 ${out}"
    compose exec -T server zakura-db backup -out "/data/backup-${ts}.db" >/dev/null
    compose exec -T server zakura-db verify -file "/data/backup-${ts}.db" >/dev/null
    compose cp "server:/data/backup-${ts}.db" "${out}"
    compose exec -T server rm -f "/data/backup-${ts}.db"
  fi
  ok "备份完成：${out}"
}

do_upgrade() {
  configure
  if (( OPT_BACKUP )); then
    do_backup
  fi
  fetch_images
  info "重建并重启服务"
  compose up -d --remove-orphans || die "启动失败（如端口被占用），修正 .env 后重新运行；日志：scripts/deploy.sh logs"
  wait_healthy
  prepare_runtime_images
  docker image prune -f >/dev/null 2>&1 || true
  summary
}

# ---------- main ----------

CMD="up"
ARGS=()
if [[ $# -gt 0 && "$1" != -* ]]; then
  CMD="$1"
  shift
fi
while [[ $# -gt 0 ]]; do
  case "$1" in
    --postgres) OPT_DB="postgres" ;;
    --sqlite) OPT_DB="sqlite" ;;
    --domain) OPT_DOMAIN="${2:?--domain 需要参数}"; shift ;;
    --domain=*) OPT_DOMAIN="${1#*=}" ;;
    --api-domain) OPT_API_DOMAIN="${2:?--api-domain 需要参数}"; shift ;;
    --api-domain=*) OPT_API_DOMAIN="${1#*=}" ;;
    --no-https) OPT_NO_HTTPS=1 ;;
    --host) OPT_HOST="${2:?--host 需要参数}"; shift ;;
    --host=*) OPT_HOST="${1#*=}" ;;
    --version) OPT_VERSION="${2:?--version 需要参数}"; OPT_VERSION="${OPT_VERSION#v}"; shift ;;
    --version=*) OPT_VERSION="${1#*=}"; OPT_VERSION="${OPT_VERSION#v}" ;;
    --channel) OPT_CHANNEL="${2:?--channel 需要参数}"; shift ;;
    --channel=*) OPT_CHANNEL="${1#*=}" ;;
    --build) OPT_BUILD="true" ;;
    --pull) OPT_BUILD="false" ;;
    --no-backup) OPT_BACKUP=0 ;;
    --skip-runtime-images) OPT_RUNTIME_IMAGES=0 ;;
    -h|--help) usage; exit 0 ;;
    -*) die "未知参数：$1（--help 查看用法）" ;;
    *) ARGS+=("$1") ;;
  esac
  shift
done

preflight

case "${CMD}" in
  up|install|deploy) do_up ;;
  upgrade|update) do_upgrade ;;
  down|stop) compose down ;;
  restart) compose restart ;;
  status|ps) compose ps ;;
  logs) compose logs -f --tail 200 "${ARGS[@]}" ;;
  backup) do_backup ;;
  config) configure; compose config ;;
  help) usage ;;
  *) usage; exit 2 ;;
esac
