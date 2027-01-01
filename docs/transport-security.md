# 传输安全、部署与升级

新安装先看[本机 Compose](#本机-compose)。已有部署先做[备份和版本切换](#备份和版本切换)，尤其要保留原来的 `ZAKURA_SECRET`、安装材料、节点状态和工作区卷。远程设备可复用[公开 HTTPS 和 WSS 入口](#自托管和-hk1-部署)。设备页的一行命令已包含一次性授权，证书由 Agent 自动申请。

## 连接在哪里解密

Zakura 采用逐段 TLS。浏览器到代理、代理到 API 是两条独立连接。TLS 终止点可以读取本段的明文，因此系统不提供浏览器到 Runner 或模型提供商的端到端加密。

| 连接 | 校验与授权 | 可以读取本段内容的一方 |
| --- | --- | --- |
| 浏览器 → Web 或公共 API | HTTPS、WSS，浏览器校验证书和域名。Socket.IO 的 polling 同样走 HTTPS，会话通过握手认证数据提交 | 终止 TLS 的网关、Web 代理和处理请求的 API |
| 反向代理 → `web:3001` 或 `server:8787` | 独立 HTTPS 连接，验证 CA、SNI 与证书 SAN。保留 WebSocket Upgrade 和流式响应 | 代理与对应的上游服务 |
| Runner → `server:8788` | 直连或通过公开 API 的 WSS 隧道进行 TLS 1.3 双向验证。登记校验安装密钥，Hub 校验节点令牌、证书身份和当前登记。控制、心跳、取消、文件流、终端和远程 ACP RPC 复用一条 WSS | Runner 和 API。外层代理可见隧道握手和设备 ID，内部 TLS 保护运行令牌和 RPC 内容 |
| 安装或更新 → 公共 API 或内部 `server:8787` | HTTPS 校验站点身份。手工安装用请求头，内置更新用绑定系统和架构的 15 分钟签名票据 | 下载站点和终止 HTTPS 的代理 |
| API → 模型上游，ACP 适配器 → `/v1`、`/mcp` | HTTPS 校验各自的目标。模型网关保留地址过滤、DNS 校验和同源重定向限制 | 实际处理请求的网关、适配器和所选提供商 |
| API → 原生 stdio MCP 容器的 TCP 端口 | TLS 1.3。通过已授权的 Runner RPC 取得容器公开证书，固定目标 IP 并校验 IP SAN，再发送桥接令牌 | API 和该桥接进程 |
| API → PostgreSQL | TCP 使用 `sslmode=verify-full`。内置 PostgreSQL 16 要求 TLS 1.3 并拒绝非 TLS TCP | API 和数据库 |
| API → 可选 Redis | `rediss://` 校验证书和主机名，内置服务只接受 TLS 1.3 和独立密码 | API 和缓存服务 |

同机 stdio、进程管道、SQLite 文件、Unix socket 和 Docker socket 依赖本机权限。容器之间的 TCP 仍然穿过网络。能使用宿主 Docker socket 的 Runner 具有很高的宿主权限，须限定主机、操作人员和可运行的镜像。独立 Headscale/Headplane、第三方命令自行发起的连接和外部可观测性服务需单独配置和审计。

## 本机 Compose

以下命令均在仓库根目录执行。选择同一发行版的 server、node、web 镜像，固定版本或摘要。源码构建可使用 `docker compose -f docker-compose.yml -f docker-compose.build.yml build`。`tls-init` 使用与 server 相同的镜像。**仅首次新建环境**时生成随机密钥，保存到访问受限的部署配置，之后始终复用。

```sh
export ZAKURA_SECRET="$(openssl rand -hex 32)"
docker compose config -q
docker compose up -d
```

`tls-init` 在禁网的一次性容器里初始化安装身份和私有 CA，再为各服务签发独立证书。它正常退出后才启动服务。默认宿主端口仅绑定 `127.0.0.1`。首次管理员初始化完成前，受管 Runner 等待登记。此时以 API 的存活和就绪状态判断能否进入安装向导。

在有权限的 Docker 主机上将**公开** CA 取到仓库外。以下命令不导出服务密钥。

```sh
trust_dir="$(mktemp -d)"
docker compose cp server:/pki/server/ca.pem "$trust_dir/ca.pem"
openssl x509 -in "$trust_dir/ca.pem" -noout -fingerprint -sha256 -dates
curl --fail --cacert "$trust_dir/ca.pem" https://localhost:8787/livez
curl --fail --cacert "$trust_dir/ca.pem" https://localhost:8787/readyz
curl --fail --cacert "$trust_dir/ca.pem" https://localhost:3001/ -o /dev/null
```

经已认证的管理通道分发 `ca.pem`，接收方通过另一可信渠道核对 SHA-256 指纹。优先使用专用客户端信任库或已受浏览器信任的外层 HTTPS 域名。浏览器信任该站点后打开 `https://localhost:3001` 完成管理员设置，确认只有预期节点且状态为在线、可执行。不要从首次未认证的连接学习 CA，不要忽略证书警告、使用 `curl -k` 或全局禁用 TLS 校验。

| 卷 | 使用范围与备份 |
| --- | --- |
| `tls-issuer` | `authority.pem` 含 CA 私钥，只挂给 `tls-init`。离线加密备份，禁止交给常驻服务或节点 |
| `tls-server`、`tls-web`、`tls-node`、`tls-postgres` | 分别只读挂给对应运行进程。`identity.pem` 含证书和私钥，`ca.pem` 只含公开根。禁止复制整个卷作为信任包 |
| `node-bootstrap` | 安装 ID 和首次登记密钥。受管节点只读，服务端和初始化任务使用同一份材料 |
| `node-state`、`workspace-data` | 已登记凭据与原设备存储身份。和服务器数据库、`zakura-data` 及 `ZAKURA_SECRET` 配套恢复 |

保留相同 Compose 项目名和卷名。不要把密钥、完整 `docker compose config`、环境文件、下载票据或含身份材料的文件放入仓库或工单。

### 使用 PostgreSQL

只在选用内置数据库时启用 `--profile postgres`。新库设置独立强随机 `POSTGRES_PASSWORD`。已有库沿用有效凭据，修改环境变量不会修改已初始化的数据库角色。以下示例假设环境中是 URL 安全的十六进制密码，其他密码须先对 URL 用户信息部分做百分号编码。

```sh
export DATABASE_URL="postgresql://zakura:${POSTGRES_PASSWORD:?}@postgres:5432/zakura?sslmode=verify-full&sslrootcert=/pki/server/ca.pem"
docker compose --profile postgres up -d
docker compose exec -T postgres psql -X -U zakura -d zakura -c \
  'SELECT ssl, version, cipher, count(*) FROM pg_stat_ssl JOIN pg_stat_activity USING (pid) WHERE client_addr IS NOT NULL GROUP BY ssl, version, cipher'
```

内置证书的 DNS SAN 是 `postgres`。外部数据库使用匹配其 SAN 的主机名和该数据库的可信 CA。`sslmode=require` 无法满足主机身份要求。PostgreSQL 16+ 的启动脚本把服务端密钥复制到受限 tmpfs，在原有 `pg_hba.conf` 前加入 `hostnossl` 拒绝规则，不覆盖历史配置。`pg_isready` 检查本机存活，另查 `pg_stat_ssl` 确认应用的 TCP 连接。切换数据库类型涉及独立的数据迁移，不要在传输升级中顺便切库。

### 使用可选 Redis 缓存

默认不启用 Redis。如果平台已配置 `infra.redis_url`，服务端会在启动时读取。升级前将外部缓存改为有可信证书、匹配主机名的 `rediss://`，配置 `ZAKURA_REDIS_CA_FILE` 指向可信 CA 文件，显式留空使用系统根。旧的远程明文地址或关闭证书验证的选项会使缓存停用，原配置保留，服务继续用现有无缓存路径。

内置 Redis 7 使用 `--profile redis`。在受保护环境中为 server 和 redis 配置同一个独立的 `ZAKURA_REDIS_PASSWORD`，例如由 `openssl rand -hex 32` 生成。至少 32 个字符，仅使用英文字母、数字、下划线和连字符。将平台缓存地址设为 `rediss://redis:6379` 并重启 API。这个地址使用内置私有 CA、TLS 1.3 和单独的密码，不需要在地址中填写密码。签发任务在 `tls-redis` 卷中维护 Redis 专用证书，启动时复制到 tmpfs。换证后和内置数据库一样，先重建缓存并确认健康，再重建 API。已有使用该 profile 的客户端也必须切换至 TLS 和密码认证。

## 外部入口与反向代理

* `PUBLIC_BASE_URL` 是浏览器、安装器和需要回调的适配器能访问的 HTTPS API 基址，`WEB_PUBLIC_URL` 是实际页面来源。同源 Web 通过 `ZAKURA_API_URL=https://server:8787` 回源。分域时另设 `ZAKURA_PUBLIC_API_URL` 指向公开 API。`CORS_ALLOWED_ORIGINS` 仅添加确需使用的完整来源，含协议和非默认端口。
* Go 服务的 `LISTEN_ADDR` 默认为 `:8787`，`ZAKURA_TLS_CERT_FILE` 和 `ZAKURA_TLS_KEY_FILE` 指向证书链和私钥。设置 `ZAKURA_RUNNER_CA_FILE` 和 `ZAKURA_RUNNER_URL` 启用第二个监听器，`ZAKURA_RUNNER_LISTEN_ADDR` 默认为 `:8788`。两个入口使用同一服务端证书，Runner 入口另校验客户端证书。仅启用普通 HTTPS 时不能接入 Runner。
* 对外 Runner 地址例如 `https://runner.example.org:8788`。以直连或四层 TCP 透传送到 8788。普通 HTTPS 入口不承接登记、注册、心跳和 Hub，Runner 入口也不提供普通 API。`TRUSTED_PROXY_CIDRS` 仅用于从已知代理获取客户端 IP，代理要覆盖 `X-Real-IP`。不使用 `Host`、`X-Forwarded-Proto` 或转发的客户端证书头认定节点身份。
* `tls-init` 从 `ZAKURA_RUNNER_URL` 读取外部主机名，在原服务端证书缺少该 SAN 时换发，保留本机、`server` 和 `host.docker.internal`。修改域名后要重新执行初始化并重启 API。自备证书也要覆盖外部 Runner 域名、内部 `server` 和健康检查地址，或相应调整内部 DNS、检查目标和信任库。通过单独的只读挂载和 Compose override 指定外部证书，避免初始化任务覆盖。内部 Web、受管节点和健康检查也必须信任新证书。只开放必要端口，公网不要直接暴露数据库。
* [Nginx 同源模板](../docker/nginx/preview.conf)和[分域模板](../docker/nginx/split-domains.conf)使用 `/etc/nginx/certs/ca.pem` 校验回源。[Caddy 示例](../docker/caddy/Caddyfile)使用 `/etc/caddy/ca.pem`。外层可为兼容客户端提供 TLS 1.2 和 1.3，内部自有入口最低 TLS 1.3。核对 SNI、上游 SAN、Upgrade、长读超时和流式响应，禁止缓存带授权的响应。

浏览器 WebSocket 在消费票据前检查 `Origin`。同源 polling GET 可以没有 `Origin`。终端和桌面只用指定路径上的一次性 `token`，通常有效 45 秒，ACP 登录票据最长约一分钟，原会话或授权失效会提前限制使用。票据不能指定其他连接主机。代理访问日志只记脱敏路径、方法、状态和耗时。外层 CDN、错误日志和跟踪系统也要排除查询串、请求头、会话、邀请及共享链接中的秘密，排障时不要复制完整请求。

## 设备页自动安装

在设备页新建设备，或打开没有活动连接的设备，选择 Linux/macOS 或 Windows，复制整行命令到对应的终端或 PowerShell 执行。命令内含一次性安装令牌，可能留在剪贴板或终端历史中。请仅在可信终端执行，用后清理，不要发到聊天、日志或工单。下载通过 HTTPS 请求头传递授权，不在 URL 中附带令牌。macOS 使用登录用户的 LaunchAgent，Linux 使用系统或用户 systemd，Windows 管理员使用系统服务，普通用户使用登录计划任务。用户级服务依赖对应的登录环境。

* 安装授权有效 15 分钟，绑定租户、设备、类型、共享状态和当前授权版本。有效期内可以重试下载，第一次成功签发就原子消费授权。持码者可以抢先登记，须在可信终端使用。
* Agent 在设备上生成独立 P-256 密钥和随机运行令牌。公开 HTTPS 入口接收签名 CSR、设备类型和令牌摘要。服务端校验授权与归属，指定唯一的 `spiffe://zakura/node/<节点ID>` 身份并返回客户端证书和公开信任材料。注册、心跳、WSS Hub 和续签均经专用 mTLS 入口，校验证书、当前绑定和运行令牌。Compose 仍使用独立的安装身份和登记流程。
* `setup.sh` 和 `setup.ps1` 是公开入口，只包含下载逻辑和安装地址。完整安装脚本和二进制需要请求头授权。安装前核对控制面和 Runner 地址，尤其在使用设备隧道或独立端口时。
* **Docker 服务器**用于容器工作区和临时电脑。同一台机器可以安装多个服务器节点，包括同一控制面下的不同节点。新安装按类型、控制面主机、非默认端口、路径和节点 ID 区分服务、程序、身份和数据目录。服务名含可读地址和摘要，例如 `zakura-agent-server-api.example.org-<摘要>`。容器名称和 `zakura.runner-instance` 标签用于区分不同实例的工作负载。它们仍共用 Docker 引擎、镜像缓存和宿主机资源，互不信任的控制面应使用不同主机。旧安装保留原有目录和容器命名。
* **直连电脑**以运行 Agent 的账户直接执行主机命令。默认向同一租户所有已有和新建空间开放。请在连接前通过安装面板关闭不受信任的空间，并在新建空间时复核[直连电脑访问权限](workspace-desktop.md#直连电脑)。请使用普通用户终端，Linux 默认安装用户级 systemd 服务，Mac 使用登录用户的 LaunchAgent。新直连节点确认身份并连上 Hub 后，自动移除同一账户和安装权限范围内能核实归属的旧直连服务、程序和本机身份。保留工作区数据、服务器实例和独立手动安装。连接失败时旧服务继续保留，解决问题后重新运行安装流程。Mac 的桌面授权可跳过。
* Unix 身份位于 `/etc/zakura/zakura-agent-<实例>/device` 或 `~/.config/zakura/zakura-agent-<实例>/device`，目录 `0700`、`identity.json` 为 `0600`。Windows 在 `ProgramData` 或 `LocalAppData` 下的 `zakura\bin-<实例>\device` 使用受限 ACL。不要复制身份文件到工作区。安装协议不上传私钥，操作系统管理员和以服务账户运行的代码仍可能读取它。
* 安装器核对旧版单实例服务的本机凭据与目标设备是否匹配。匹配时沿用旧工作区数据路径，新服务启动后移除旧服务和程序。无法确认归属的服务会保留。
* 自动更新默认开启。所属租户中有设备管理权限的平台管理员可在设备详情调整。云端在设备上线、策略变更时及每隔 15 分钟检查随附版本，向支持自更新的实例发起升级。Mac 直连用户也可在本机暂停。菜单栏手动检查只请求当前控制面为本机提供的版本，不改变自动更新策略。服务环境设置 `ZAKURA_DISABLE_SELF_UPDATE=1` 会同时禁用手动与自动自更新。Compose 继续按镜像部署。
* 更新时校验下载文件的 SHA-256、程序和目标平台。Mac 直连应用使用每个安装实例独立生成的本机自签名证书，更新前核对应用标识和签名证书，严格验签通过后再替换，重启后云端核对签名后可执行文件的摘要。旧更新器首次装入新版时，云端会在确认摘要后让新版重新校验并签署同一发布包，最多一次。
* 本机签名用于保持 macOS 桌面授权身份，不提供 Developer ID 身份或 Apple 公证。证书和私钥保存在应用包同级的 `.runner-signing.json`，权限为 `0600`，卸载时删除。同一登录用户下能读取该文件的进程也能使用此身份，请勿将该文件放进工作区、共享或上传。签名文件丢失或身份不匹配时更新会停止并保留原应用。详见[菜单栏管理](workspace-desktop.md#从菜单栏管理-mac-直连)。
* 断网时服务自动重试。签发成功但响应丢失时，设备凭本地运行凭据派生的证明取回已绑定的公开证书。设备证书有效 30 天，剩余 10 天内通过原 mTLS 身份和同一密钥续签。长期离线或授权过期后可重新打开原设备获取命令。查看命令保留原凭据，成功换发时才替换。旧设备抢先重连会使该命令失效。已撤销的身份应隔离处理。

## 自托管和 hk1 部署

设备页自动安装只需公开 API 的 HTTPS/WSS 443 入口。下面以同源 Web 和 API 为例。分域部署沿用已有 API 域名。签发和隧道均由同一个 `zakura-server` 进程处理。`tls-init` 只在初始化和维护时运行。

```dotenv
PUBLIC_BASE_URL=https://app.example.org
WEB_PUBLIC_URL=https://app.example.org
ZAKURA_RUNNER_URL=https://server:8788
ZAKURA_BIND_HOST=127.0.0.1
ZAKURA_RUNNER_BIND_HOST=127.0.0.1
```

1. 让公网 443 使用新设备系统已信任的证书和完整链，回源时校验内部 HTTPS。将 `/api/` 转给 API，保留请求体、`Authorization` 和 `X-Zakura-Node`。脚本、二进制、`/api/runtime-nodes/{id}/certificate` 的 POST 和恢复 GET 均不能重定向、缓存或记录凭据。分域时将 `PUBLIC_BASE_URL` 和 `ZAKURA_PUBLIC_API_URL` 改为真正的外部 API 地址并核对跨域来源。保留 `ZAKURA_NODE_UPDATE_URL=https://server:8787` 供 Compose 受管节点使用。
2. Cloudflare Tunnel、OpenResty 等代理需要为 `/api/runtime-nodes/tunnel` 保留 WebSocket Upgrade，禁用缓存和缓冲并允许长连接。启用设备签发、配置服务端信任根后，Runner 主机名为 `server`、`host.docker.internal` 或回环地址时，设备安装命令自动使用公开 API 的隧道地址。8788 仅需内部可达，可省略宿主端口映射。
   * 每次连接由 Server 发出随机挑战，Agent 用本地设备私钥签名。Server 根据当前绑定的设备证书校验签名、有效期和撤销状态，再将字节流接到本进程的 mTLS 监听地址。Agent 在隧道内校验服务端名称和证书链，注册、续签和 Hub 继续要求设备证书和运行令牌。安装脚本、首次授权和信任材料仍依赖公开 HTTPS 与可信代理。
   * 已配置独立外部 Runner 地址的部署保留原直连模式，例如 `https://runner.example.org:8788`。这时需直连或四层 TCP 透传。已安装设备固定了原地址，切换方式前应保留旧路径并安排设备迁移。Compose 受管节点继续直连内部监听器。
3. 保留原项目名、`ZAKURA_SECRET`、数据库、工作区、`node-bootstrap` 和节点状态，先做一致备份。`tls-issuer` 保存离线根和 `device-issuer.crt` 公开指纹依据，`tls-server` 保存独立的 `device-issuer.pem` 签发密钥。两卷须一起加密备份。固定记录与密钥不符或密钥缺失时从匹配备份恢复。API 只读挂载 `tls-server`，禁止把 `tls-issuer` 挂给 API。
4. 固定同一发行版的 `tls-init`、server、web 和 node 镜像摘要。发布 `latest` 不会同步现场 Compose、证书或数据库配置；切换前排除 Watchtower 等自动更新，核对运行容器和持久配置，并按[备份和版本切换](#备份和版本切换)验证当前 TLS 环境的恢复点。不能用切换 TLS 之前的备份代替。
   * 构建 server 镜像时打包本版 Agent 的 Linux、macOS、Windows × amd64、arm64 六个产物，设置可追溯的 `ZAKURA_AGENT_VERSION`。执行 `docker compose config -q` 和 `docker compose run --rm --no-deps tls-init`，沿用已有数据库和 profile。确认 PostgreSQL TCP 使用 `verify-full`，健康检查使用 HTTPS。每个 API 副本必须使用相同签发材料和撤销表。
   * 使用受管 ACP 的旧 Runner 要先升级。确认节点同时报告 `privateHomeV1` 和 `privateCreateV1`，再恢复受管登录和启动。仅节点在线不够；缺少任一能力时，新 server 会拒绝操作，不会降级写入旧目录。
   * 单副本按默认启动迁移，多副本先由单个发布任务按序执行迁移 46 `runner_device_identity`、47 `acp_active_homes`。重建 server 并确认就绪，再更新 Web。迁移 47 新建登录目录绑定表，并为 `acp_device_auth_attempts` 增加 `isolated_save`，不搬动或认领旧凭据。首次使用受管账号登录需重新授权；恢复时必须成套保留数据库、原 `ZAKURA_SECRET` 和对应工作区。
5. 从外网验证公开 HTTPS 的 `/api/livez` 和脚本域名信任链。在公开入口尝试注册和 Hub 应被拒绝，直连 8788 缺客户端证书应在 TLS 层失败。再用空白设备从页面安装，观察在线、心跳、断线重连和一次版本更新。确认原手动设备和受管节点仍在线后才扩大范围。失败时先暂停发布，按[回滚](#回滚)处理，保留 mTLS 校验。

### 非 Compose 服务端

| 服务端设置 | 内容及用途 |
| --- | --- |
| `ZAKURA_RUNNER_CA_FILE` | 原有手动和 Compose 客户端公开信任根，继续保留。服务端另将专用设备签发证书加入客户端信任库 |
| `ZAKURA_RUNNER_ISSUER_FILE` | 单个独立自签 CA 证书及对应私钥的 PEM 文件，仅服务账户可读。Compose 默认 `/pki/server/device-issuer.pem`。未配置时不能自动签发 |
| `ZAKURA_RUNNER_SERVER_CA_FILE` | 用于验证 Runner 服务端的公开 CA 包，PEM 最多 16 KiB。Compose 默认 `/pki/server/ca.pem`。服务端证书由系统可信根签发时可省略。启用自动安装时服务端在启动时校验地址、SAN 和链，Agent 只对专用入口使用这份信任 |

自建签发文件时，以下命令只在首次部署时在受保护的空目录执行。将生成文件交给 API 服务账户，只读挂载并做好加密备份。监控到期时间，签发 CA 剩余不足 30 天时拒绝加载或签发。不要用通用根代替它。

```sh
(
  set -eu
  umask 077
  mkdir device-pki
  cd device-pki
  openssl req -new -x509 -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 \
    -nodes -days 1825 -subj '/CN=Zakura device issuer' \
    -addext 'basicConstraints=critical,CA:TRUE,pathlen:0' \
    -addext 'keyUsage=critical,keyCertSign' -addext 'extendedKeyUsage=clientAuth' \
    -keyout device-issuer.pem -out issuer.crt
  cat issuer.crt >> device-issuer.pem
)
```

## 既有手工 Runner 登记与更新

本节只供维护既有手动信任链和节点令牌的管理员使用。设备页的新安装走上面的自动流程。

1. 管理员在可信 Web 页面创建节点，核对租户、节点 ID 和目标设备。目标设备本地生成私钥并提交 CSR。通过已认证渠道审批 CSR，签发端根据审批记录填入唯一 URI SAN `spiffe://zakura/node/<节点ID>`、`clientAuth` 扩展用途和独立序列号。不要直接照抄请求中的身份。受管 Compose 使用 `spiffe://zakura/installation/<安装ID>`，两类证书不能互换。
2. 用专用客户端签发 CA。将其公开根加入服务端 `ZAKURA_RUNNER_CA_FILE`，同一监听器服务 Compose 时保留原受管根。通过受保护的独立路径交付服务器信任根和签发后的客户端证书。私钥留在设备，限制为服务账户可读，Unix 上通常为 `0600`，Windows 使用受限 ACL。
3. 安装器和下载站点使用系统 HTTPS 信任，须事先配置。将下列路径换成安装设备上的绝对路径。`ZAKURA_AGENT_CA_FILE` 可以省略以使用系统根。若指定则**替换** Agent 的系统根，同时用于控制面和更新下载，信任包要包含两处实际需要的根。安装脚本不会自行下载 CA。

```sh
export ZAKURA_AGENT_CERT_FILE=/etc/zakura/node.crt
export ZAKURA_AGENT_KEY_FILE=/etc/zakura/node.key
export ZAKURA_AGENT_CA_FILE=/etc/zakura/trust.pem
openssl verify -purpose sslclient -CAfile /etc/zakura/client-issuer.crt "$ZAKURA_AGENT_CERT_FILE"
openssl x509 -in "$ZAKURA_AGENT_CERT_FILE" -noout -serial -dates -ext subjectAltName
```

4. 保留原安装的节点令牌、客户端证书、私钥和可信根。不要将令牌放入 URL、命令参数或历史记录。服务用 `ZAKURA_AGENT_TOKEN_FILE` 读取受限文件，`ZAKURA_AGENT_SERVER` 指向 8788 对应的 HTTPS 基址。Hub 握手在 `Authorization` 头中携带令牌，`hello` 不含令牌。需要组网时先安装支持从文件读取认证密钥的 Tailscale CLI，Windows 手工组网。
5. 复核设备接入、一次只读 RPC 以及断线重连。有效证书仍需匹配数据库令牌、当前安装、存储身份、撤销状态和连接代次。安装缓存失效后，已有凭据不会自动恢复到 UI。

内置更新从公共 API 或 `ZAKURA_NODE_UPDATE_URL`（Compose 受管节点默认为 `https://server:8787`）下载，不向更新站点发送客户端证书。签名下载票据在有效期内可复用，不能当成单次终端票据。更新器拒绝重定向、验证 SHA-256，可通过 `ZAKURA_UPDATE_PUBLIC_KEY` 要求 Ed25519 发布签名。启用前确保发布流程能提供对应签名，否则更新会失败。容器优先切换固定版本的镜像，保留状态卷。

## 换证、撤销与设备更换

* Compose 离线 CA 有效五年，服务和受管节点的叶证书有效 90 天。外部设备的自动续签周期见[设备页自动安装](#设备页自动安装)。定期安排 `docker compose run --rm --no-deps tls-init`，仅在任务运行时才检查剩余有效期，不足 30 天续签。没有常驻续签进程。预留维护窗口并监控每个入口的到期时间。CA 剩余不足 90 天会停止签发。签发卷丢失时从可信备份恢复，禁止静默重建信任。
* 下列示例强制换发叶证书和私钥并重新加载。PostgreSQL 行仅用于已启用的内置数据库，后续命令也应沿用原 profile 和原 Compose 文件。重建会中断连接，应先排空工作负载。

```sh
docker compose run --rm --no-deps -e ZAKURA_TLS_RENEW=1 tls-init
# 仅内置 PostgreSQL 需要此步，等待其重新就绪
docker compose --profile postgres up -d --no-deps --force-recreate --wait postgres
docker compose up -d --no-deps --force-recreate --wait server
docker compose up -d --no-deps --force-recreate web node
```

* API 和 Nginx 在启动时读证书，PostgreSQL 启动时重新复制 tmpfs 文件。仅换卷内文件不能证明切换完成。Agent 下次拨号重读证书和 CA。已建立的 Hub 连接在验证的对端证书链最早到期时关闭。换发后核对网络握手的序列号、可信根、原节点身份和实际 RPC。
* 更换 CA 时先将新旧公开根同时放入所有验证端独立管理的信任包，重载并验证，再切换服务证书、客户端证书和所有副本，最后移除旧根并断开旧连接。内置初始化器管理单一 CA，需要用成套新 PKI 卷和独立信任挂载分阶段切换，不要直接替换原 `authority.pem`。如旧根已泄露，隔离受影响入口并立即撤销信任，不保留交叠窗口。
* 紧急撤销先停用对应节点授权、隔离设备，并把客户端证书十六进制序列号加入 `ZAKURA_RUNNER_REVOKED_SERIALS`，多个值用逗号分隔。更新每个 API 副本并重启使列表生效和旧连接断开，检查旧证书重新接入失败。自动设备续签后应用只接受当前绑定的证书。手工证书换发后仍须显式撤销未过期的旧证书。
* 更换设备用新的密钥和经审批的新节点身份，按工作区迁移流程转移数据。受管安装及存储身份变化时须重新审批和登记。不要复制旧令牌、伪造存储 incarnation、清空撤销标记或删除历史数据库记录来绕过校验。

## 备份和版本切换

1. 记录镜像摘要、地址、代理和防火墙配置、数据库版本、卷映射、安装 ID 和证书序列号。排空写入，取得数据库与工作区的一致备份，同时保护原密钥、签发卷、引导和状态卷。先在隔离副本演练恢复。此传输变更不要求清表或重建历史节点。
2. 准备可验证的 HTTPS 站点、WSS 隧道或直连路由、证书和信任包。预置受信的安装包和设备签发材料，检查适配器到 API 的 DNS 和 CA。已有手动节点仍需保留有效证书。旧版仅支持 HTTP 或缺少客户端证书时，安排维护窗口并预置新客户端，不依赖旧明文通道分发密钥或指望切换后再在线自更新。
3. 先运行新镜像的 `tls-init`，沿用原 `node-bootstrap`。按需切换数据库 TLS，启动新 API 并确认 8787 和 8788 各自的认证边界，再切代理和 Web。多副本沿用原有单次数据库迁移策略，所有副本使用一致的节点信任、安装材料和撤销规则。禁止把严格和旧式入口混在可随机回退的同一上游池。
4. 先切一台 Runner 做登记和 RPC 验证，再分批升级其余设备。旧受管节点记录的地址若**恰好**是 `http://server:8787`，可在首次启动新节点时执行以下命令。其他地址使用实际保存的旧值，勿携带凭据。新目标固定为 HTTPS，客户端不会访问旧地址。

```sh
ZAKURA_AGENT_MIGRATE_FROM=http://server:8787 docker compose up -d --no-deps --force-recreate node
```

5. 迁移通过新 mTLS 入口重新向当前安装确认，安装 ID、节点 ID、设备 incarnation 和完整令牌必须不变。成功后只更新本地保存的服务地址。确认在线和 RPC 后，在部署配置中移除迁移变量并正常重建节点，复核原账号、历史会话、工作区和节点数量。拒绝迁移时保留原卷，检查目标、安装记录、授权和证书。

### 回滚

暂停分批升级，保留诊断信息和当前数据。优先回滚到上一套受信、仍有效且未撤销的证书、镜像和配置，按数据库、API、代理、Web、节点顺序恢复。地址变化仍须走授权迁移。若只有不支持 mTLS 的旧版，先关闭外部入口并隔离维护，使用切换前的成套快照在隔离环境验证，不能把旧明文服务重新暴露到网络。切换后已有写入时先保存增量并核对一致性，禁止用旧备份直接覆盖。不要删除卷或为回滚恢复已撤销的凭据。

## ACP、MCP 和模型

* 远程 ACP 的进程启动、stdio 和流通常复用 Runner WSS。适配器自行访问模型、`/v1` 或 `/mcp` 时另建 HTTPS 连接。为远端选择从该设备可达的 `PUBLIC_BASE_URL`。容器可能把本机 HTTPS 地址改写到 `host.docker.internal`，需确保解析、路由、监听地址和 SAN 均匹配。远程设备上的 `localhost` 指向设备自身。
* 将所需公开根装入适配器镜像或运行环境。Node 可用 `NODE_EXTRA_CA_CERTS`，Python 可用 `SSL_CERT_FILE`，curl 可用 `CURL_CA_BUNDLE`。旧 Python/LibreSSL 若只支持 TLS 1.2，应升级运行时或使用受信的兼容外层代理，回源仍要求 TLS 1.3。受管 MCP relay 禁止带凭据跟随重定向。不要向适配器分发签发私钥或节点私钥。
* 历史 HTTP 原生 stdio MCP 桥必须用新镜像重新部署。构建 `apps/server/Dockerfile.stdio` 时使用仓库根作为构建上下文。容器地址变化或独立证书到期前重新创建桥并经授权的 RPC 获取新公开证书。不要直接信任从未认证 TCP 端口读出的证书。

## 开发和验收

`pnpm dev` 使用本机回环开发入口。手工运行 API 见 [server README](../apps/server/README.md)。`ZAKURA_DEV_HTTP=1` 仅用于显式本机开发，Go 监听地址必须为数字回环 IP，不得混配 TLS 或独立 Runner 入口。它不放行 Docker DNS、私网、公网或通配监听。静态服务和 preview 默认要求 `ZAKURA_WEB_TLS_CERT_FILE`、`ZAKURA_WEB_TLS_KEY_FILE`，Node 代理可用 `NODE_EXTRA_CA_CERTS` 信任上游。开发模式不生成明文远程安装链接。

验收时同时检查正常请求和应拒绝的请求。

* `curl --cacert` 检查 `/livez`、`/readyz` 和 Web。用 `openssl s_client -connect localhost:8787 -servername localhost -verify_hostname localhost -verify_return_error -CAfile "$trust_dir/ca.pem" -tls1_3 </dev/null` 核对握手。8788 必须提供匹配的客户端证书才能完成请求。公共端口不提供 Hub，缺客户端证书、错误主机名、未知 CA、过期或撤销证书和明文降级均应失败。
* 登录后检验 Socket.IO polling 和 WebSocket、终端或桌面一次性票据、非法来源、重复使用和跨资源拒绝。检查日志中没有凭据值。连续 RPC 应复用连接，强制断开测试节点后确认重新握手、身份不变、读写恢复。记录断线到首次成功 RPC 的时间，区分握手耗时和页面轮询延迟。
* `502` 优先检查代理 CA、SNI、DNS 和证书日期。握手成功仍返回 `401` 或 `403` 时核对来源、票据范围、客户端 URI SAN 和当前授权。以受控日志检查状态，避免打印令牌、私钥和完整 URL。独立浏览器、实际第三方适配器和目标平台服务安装仍需在对应环境验收。
