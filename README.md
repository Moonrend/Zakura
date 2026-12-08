# Zakura

协同提升 Agent 的智能。

## 部署

需要 Docker 与 Docker Compose v2。克隆仓库后一条命令完成部署（自动生成 `.env` 与 `ZAKURA_SECRET`、拉取镜像、等待健康检查）：

```bash
git clone https://github.com/Moonrend/Zakura.git && cd Zakura
./scripts/deploy.sh                                 # SQLite，Web: http://localhost:3001
./scripts/deploy.sh --host 203.0.113.10             # 通过 IP / 主机名对外访问
./scripts/deploy.sh --postgres                      # 内置 Postgres（pgvector）
./scripts/deploy.sh --domain zakura.example.com     # Caddy 自动 HTTPS（API 默认 api.zakura.example.com）
./scripts/deploy.sh --build                         # 从当前源码构建镜像
```

参数会写入 `.env`，之后的命令沿用相同配置，也可以直接使用 `docker compose`。首次打开 Web 完成管理员初始化后，node 会自动登记。

| 命令 | 说明 |
|------|------|
| `./scripts/deploy.sh upgrade` | 备份数据库后拉取/构建新镜像并重启（`--version 0.1.0` 固定版本） |
| `./scripts/deploy.sh backup` | 备份 SQLite / 内置 Postgres 到 `./backups` |
| `./scripts/deploy.sh status` / `logs [服务]` | 查看状态 / 日志 |
| `./scripts/deploy.sh down` | 停止服务（保留数据卷） |

启动后脚本还会准备 server 按需启动的运行时镜像：工作区 `zakura-workspace-dev`（约 700 MB）、ACP sidecar 和 4 个 stdio MCP 桥接镜像；无法拉取时从源码构建，可用 `--skip-runtime-images` 跳过。SearXNG 等平台服务在 Web 中启用时才拉取；Headscale 仅用于 SaaS，见 [docker/headscale](./docker/headscale/README.md)。

`make deploy` / `make upgrade` / `make logs` 等价。`.env` 中的 `ZAKURA_SECRET` 用于加密数据，请备份且不要更换；全部可配置项见 [`.env.example`](./.env.example)，运维与恢复见 [apps/server/docs/OPERATIONS.md](./apps/server/docs/OPERATIONS.md)。

## License

[GNU Affero General Public License v3.0](./LICENSE)
Copyright (C) 2026 `Sunwuyuan <wuyuan.dev>`


此项目曾在 [LINUX DO](https://linux.do/) 推广过。