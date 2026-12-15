# 构建、发布与运维

安装、运行后的日常操作、热重载与发布流程都在这里。配置字段的详细说明见 [configuration.md](configuration.md)。

## 构建

### 本地构建

```bash
go build -o dnsproxy-router ./cmd/dnsproxy                          # 本机架构
GOOS=linux GOARCH=amd64 go build -o dnsproxy-router ./cmd/dnsproxy  # x86_64
GOOS=linux GOARCH=arm64 go build -o dnsproxy-router ./cmd/dnsproxy  # arm64
```

> 需要 Go 1.26+。本地没装那么新也没关系——`GOTOOLCHAIN=auto`（默认）会自动下载对应工具链，首次构建需联网。

其他常用命令：

```bash
go test ./...                    # 运行测试
go vet ./...                     # 静态检查
gofmt -l ./cmd ./internal        # 检查格式
```

## GitHub Actions 自动发布

推送 `v*` 标签（如 `v1.0.0`）会触发 [.github/workflows/release.yml](../.github/workflows/release.yml)，交叉编译以下平台并发布到 GitHub Release：

| 平台 | 架构 | 产物名 |
| --- | --- | --- |
| Linux | amd64 / arm64 / armv7 | `dnsproxy-router-linux-{amd64,arm64,armv7}` |
| macOS | amd64 / arm64 | `dnsproxy-router-darwin-{amd64,arm64}` |
| Windows | amd64 / arm64 | `dnsproxy-router-windows-{amd64,arm64}.exe` |

```bash
git tag v1.0.0
git push origin v1.0.0
```

发布后，服务器上的 `interactive-setup.sh` 会优先从 Release 下载匹配架构的二进制（见 [快速开始](../README.md#快速开始)）。

## 安装路径

安装完成后，服务名、二进制与配置路径：

| 项目 | 路径 |
| --- | --- |
| systemd 服务 | `dnsproxy-router`（`/etc/systemd/system/dnsproxy-router.service`） |
| 二进制 | `/usr/local/bin/dnsproxy-router` |
| 配置文件 | `/etc/dnsproxy/config.yaml` |
| 证书目录 | `/etc/dnsproxy/certs/` |

## 常用命令

```bash
systemctl status dnsproxy-router      # 查看状态
journalctl -u dnsproxy-router -f      # 实时日志
systemctl restart dnsproxy-router     # 重启（改监听/证书/ECS 等不可热重载字段后）
systemctl reload dnsproxy-router      # 热重载（等价于 kill -HUP，见下）
curl http://127.0.0.1:8080/healthz    # 就绪探针（需配置 health_http）
```

## 热重载（SIGHUP）

改完 `config.yaml` 后执行 `systemctl reload dnsproxy-router`（或 `kill -HUP <pid>`），程序会重读配置、重建调度器，待新调度器完成首轮选路后才原子切换——不断服务、不丢在途请求。

- **可热重载的字段**：`dns`、缓存/熔断/探测/权重/自适应选路（`adaptive_*`）、`ip_priority`、`provider_ip_priority`、`hosts`、`bootstrap`。
- **不可热重载的字段**（改动需 `restart`）：`listeners`、`cert`、`ecs`、`health_http`、`dnssec`、`udp_buffer_size`、`refuse_any`。前两者涉及监听端口 / TLS 证书，后两者涉及请求改写与探针监听 / 入站 socket 缓冲 / 请求类型过滤，改动需重启进程生效。
- 热重载失败（配置非法，或新配置所有上游均不可用）会记日志并沿用旧配置。

## 防火墙 / 安全组

服务器防火墙 / 云安全组需放行你所开启协议的端口：

| 协议 | 端口 |
| --- | --- |
| DoH | `443/tcp`（开启 `http3` 时还需放行 `443/udp`） |
| DoT | `853/tcp` |
| DoQ | `853/udp` |
| 明文 DNS | `53/udp` + `53/tcp` |

## 说明

- 每轮探测后，若各家最优线路未变化，则**复用**既有连接（热 TLS/QUIC/TCP 池）与缓存，无冷启动；仅当某家线路切换时才对退役线路重建并延迟关闭旧连接。
- acme 模式下证书由 acme.sh 自动续期，续期后通过 `--reloadcmd` 重启服务加载新证书。
- 默认端口 443（DoH）/ 853（DoT、DoQ）/ 53（明文）均属特权端口（< 1024），需 root 运行；若改用非特权端口可非 root 运行。

## 目录结构

```text
dnsproxy/
├── cmd/dnsproxy/main.go        # 程序入口（组装各包、启动服务）
├── internal/
│   ├── config/                 # YAML 配置的加载与校验
│   ├── ecs/                    # EDNS Client Subnet 策略
│   ├── scheduler/              # 周期性探测 + 选路 + 赛马 + 缓存
│   ├── handler/                # 把选路注入每个请求
│   ├── cache/                  # 自建 DNS 响应缓存（TTL + 逐出策略）
│   ├── bootstrap/              # 引导解析缓存 + 域名→IP 静态映射
│   └── afp/                    # 地址族优先级（按延迟动态选族）
├── config.example.yaml         # 配置示例（复制为 config.yaml 后使用）
├── interactive-setup.sh        # 交互式部署脚本（服务器上运行）
├── doc/                        # 详细文档（本目录）
└── go.mod / go.sum
```
