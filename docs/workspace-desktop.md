# Agent 工作区桌面与共享节点

工作区运行 Debian 容器，使用宿主机内核。`full` 镜像启用电脑后会启动 TigerVNC 的 `Xtigervnc`、Openbox、Xfce 面板和桌面。应用菜单中可打开 Thunar 文件管理器、Mousepad 编辑器和 `xfce4-terminal` 终端。浏览器与其他应用加入同一容器内的 D-Bus 和 AT-SPI 会话。仅使用命令行的工作区无需启动图形进程。

控制台使用 noVNC，通过一次性票据和 WebSocket 代理访问容器内的 `127.0.0.1:5900`。`Xtigervnc` 直接跟踪 X11 画面变化，协商 RFB ContinuousUpdates 后按需推送变化区域，每秒最多更新 40 次。客户端只缩放显示，桌面分辨率保持固定，方便 `computer_*` 工具按像素定位。显示服务日志位于 `/var/log/zakura/tigervnc.log`。

服务端会按顺序合并等待节点确认期间收到的输入。更新服务端后，旧版 x11vnc 工作区也能使用这项优化。要启用连续画面更新，需保存工作成果并用新的 `full` 镜像重建工作区。仅重启现有容器会沿用原来的显示服务。

桌面上的 Workspace 链接指向 `/workspace`。需要跨重建保留的文档和安装脚本应放在这里。系统包、用户配置和其他容器内文件会随容器重建而丢失。不要把 D-Bus、X11、Docker 套接字或其他租户的目录挂载到工作区。

## 资源限制

在首次引导或「工作区 → 主工作区」中选择档位，再分别调整处理器、内存和数据盘。新建默认使用标准档。已有工作区保留原配置，点击「调整资源」后可修改。修改需要电脑管理权限和在线的新版节点 Agent，正在执行独占操作时需等操作结束。配置随实例保存，更新镜像时会沿用。

| 档位 | 处理器 | 内存 | 数据盘 |
| --- | ---: | ---: | ---: |
| 轻量 | 0.5 核 | 1 GiB | 5 GiB |
| 基础 | 1 核 | 2 GiB | 10 GiB |
| 标准 | 2 核 | 4 GiB | 20 GiB |
| 高性能 | 4 核 | 8 GiB | 50 GiB |
| 大型 | 8 核 | 16 GiB | 100 GiB |

处理器和内存限制作用于主工作区容器。运行中或停止后均可原地调整，降低内存可能触发进程退出。专属节点可按项选择无限制。新建时省略相应 Docker 限制，原地解除限制时使用 Docker 引擎当前可用的核数和内存。Agent 明确设置的 `ZAKURA_CONTAINER_CPUS` 和 `ZAKURA_CONTAINER_MEMORY` 仍作为上限。共享节点最多可选 2 核、4 GiB 和 50 GiB。

数据盘采用软限制，按 `/workspace` 中普通文件的逻辑大小计量，包含挂载在这里的工作区应用数据。容器系统层和临时目录不计入。创建、启动、缩容时会检查用量，文件面板写入也会检查剩余空间。容器内进程直接写入时，服务端每 30 秒发起一轮检查，复核超额后停止主工作区并保留数据。扫描耗时、节点断连或工作区忙会延迟处理，超额后可扩容或清理文件再启动。需要严格隔离磁盘用量的节点还应启用宿主机文件系统配额。

## 安装软件

在有网络出口的工作区内运行 `apt-get update && apt-get install -y hello`，无需 sudo。镜像默认删除软件源索引。首次安装前需要更新索引。

运行时仍使用 `--cap-drop=ALL` 和 `no-new-privileges`。在有效能力为零的 root 容器中，APT 下载器无法切换到 `_apt` 用户，因此以容器内 root 身份运行，失去了下载器单独降权的保护。软件源签名校验保持开启。只使用可信、签名的软件源。依赖修改属主、切换用户、启动系统服务或加载内核模块的包可能安装失败。建议将此类依赖在构建镜像时预装。

## 多租户部署

服务端根据 `runtime_nodes.is_shared` 决定新容器的网络策略。共享节点默认允许访问 IPv4 公网，支持 DNS、HTTPS、APT 和外部模型 API。工作区、临时电脑及 ACP/MCP 辅助容器各自使用独立的网络命名空间。共享节点拒绝按名称覆盖现有容器的 `docker.run`。平台托管服务有独立的管理入口。

节点自动创建 `zakura-public-transport-v1` 网桥。首次使用需要 Docker 能拉取固定摘要的 Alpine 镜像。每个工作负载配一个只读、无工作区挂载的辅助容器，仅该容器拥有自己命名空间内的 `NET_ADMIN`。它先配置路由规则，阻断私网、链路本地、保留地址和外部 IPv6，再允许租户加入。Docker 内置 DNS 和本机回环保留。策略初始化失败会中止创建。节点重启后由 Agent 启动工作区并检查网络就绪。删除工作区时一并回收对应的辅助容器。

地址过滤无法区分普通公网服务与宿主机或其他租户暴露的公网服务。部署时还需通过外部防火墙保护管理接口、限制公网回流，确认 Docker 子网使用私网地址，检查云平台专用地址。已有受控出口的节点可在服务端 `ZAKURA_ISOLATED_EGRESS_NODES` 中列出节点 ID，多个 ID 用逗号分隔。这些节点直接使用管理员预先配置的 `zakura-isolated-egress` 网络，外部网络策略需自行验证。

先更新节点 Agent，再更新服务端和工作区镜像。滚动升级前应停止在共享节点调度新任务。策略只在创建时应用。旧容器、已有适配器和已运行的会话不会自动迁移，单纯重启容器也不会更换网络。保存工作成果后，通过工作区生命周期管理重建并核查容器的 NetworkMode、挂载和资源限制。共享宿主内核及磁盘仍有风险，应配置独立磁盘配额。对于不受信任的多租户代码，优先使用按租户拆分的虚拟机或独立节点。

## 回归测试

从仓库根目录执行以下命令。测试只使用两个无网络、无宿主挂载的临时容器，验证回环监听、VNC 认证、中文输入、跨会话拒绝和权限配置。

```sh
docker build --target full -t zakura-workspace:test docker/workspace
python3 scripts/test-workspace-desktop.py zakura-workspace:test
```

在 `apps/server` 目录运行以下测试，将 `ZAKURA_DESKTOP_CHROME` 设为本地 Chromium 系浏览器的可执行文件绝对路径。测试使用已安装的 noVNC 和临时浏览器配置，给节点写入确认增加 60 毫秒延迟，检查真实桌面的输入与重连。日志中的 `motion` 记录三秒内采样点的颜色变化次数、连发六个字符到画面反馈的毫秒数以及是否启用了连续更新。它衡量的是这个测试场景下的表现。

```sh
ZAKURA_DESKTOP_INTEGRATION=1 ZAKURA_DESKTOP_IMAGE=zakura-workspace:test \
  ZAKURA_DESKTOP_CHROME=/usr/bin/chromium \
  go test ./internal/runtime -run '^TestWorkspaceDesktopBrowserIntegration$' -count=1 -v
```

另在 `apps/agent` 下运行 `ZAKURA_EGRESS_TEST_IMAGE=zakura-workspace:test go test ./internal/docker -run TestPublicNetworkIntegration -count=1` 测试真实公网、APT、跨容器访问限制、恢复和清理。该测试会联网并创建可复用的受管网桥。

参考实现包括 [Memoh 的桌面启动逻辑](https://github.com/memohai/Memoh/blob/main/cmd/bridge/display.go)、[Memoh 的 AT-SPI 工具](https://github.com/memohai/Memoh/tree/main/crates/a11y-cli) 和 [E2B Desktop 的 Xfce 模板](https://github.com/e2b-dev/desktop/blob/main/template/template.py)。
