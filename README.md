# dnsproxy-router

一个对外提供 **DoH / DoT / DoQ / 明文 DNS** 的 DNS 代理，内部对多家上游服务商做「动态择优 + 并发赛马」。

基于 [AdguardTeam/dnsproxy](https://github.com/AdguardTeam/dnsproxy) 库构建，DNS 编解码、各协议前端、去重由成熟库承担；调度层（选路、赛马、响应缓存、ECS 策略、引导解析）为自建实现。

## 快速开始

在目标服务器（Linux + systemd）上以 root 执行：

```bash
bash <(curl -fsSL https://raw.githubusercontent.com/M1s4k1/dnsproxy-router/main/interactive-setup.sh)
```

脚本会自动完成：检查环境 → 获取二进制（或源码编译）→ 交互引导填配置 → 生成 `config.yaml` → 申请证书 → 写 systemd 单元 → 启动服务。

> fork 本项目后，把脚本里的 `REPO="M1s4k1/dnsproxy-router"` 改成你自己的仓库，即可从你自己的 Release 下载。

### 验证

**DoH**（HTTP/2 + 二进制 DNS 报文）：

```bash
curl -H 'accept: application/dns-message' \
  'https://你的域名/dns-query?dns=AAABAAABAAAAAAAAB2V4YW1wbGUDY29tAAABAAE' | xxd | head
```

**DoT / DoQ**：

```bash
kdig -d @你的域名 +tls-ca +tls-host=你的域名 example.com A   # DoT
kdig -d @你的域名 +quic example.com A                        # DoQ
```

**明文 DNS**：

```bash
dig @你的域名 example.com A
```

返回二进制 DNS 报文即为正常。`dns-query` 换成你配置的 DoH `path`（支持多层子路径，如 `/dns/query/v1`）。若配置了非默认端口，URL/命令需补上 `:端口`。

## 特性

- **多协议入站**：DoH / DoT / DoQ / 明文 DNS（UDP+TCP），各自独立开关与端口。
- **动态择优**：周期性探测每家上游各模式的延迟，自动为每家选出延迟最低的模式。
- **并发赛马**：每次查询向各家「当前最优线路」并发发出，支持「最快返回」与「加权 + 延时窗口」两种选择模式。
- **自适应选路 + 锁定**：测量轮并发竞速并记录各上游耗时，按宽限值过滤、按耗时窗口分组并按权重排序取前 N 个，在锁定时间内只使用选中上游竞速，减少上游重复请求。
- **响应缓存**：TTL / 逐出策略（fifo/lru/lfu）/ 乐观缓存 / TTL 覆写 / 请求合并。
- **连接复用**：选路未变化时跨周期复用热连接池与缓存，无冷启动。
- **上游 DoH 自动 HTTP/3**：`https://` 上游首次建连时并发探测 QUIC 与 TLS，QUIC 更快可用则走 h3，否则自动降级 HTTP/2。
- **上游熔断**：连续失败达到阈值即临时摘除、冷却后自动恢复，避免周期内反复打故障上游。
- **SIGHUP 热重载**：改配置发 `SIGHUP` 即热切换调度器，不断服务、不丢在途请求。
- **/healthz 就绪探针**：独立 HTTP 端点，选路未就绪返回 503、就绪返回 200。
- **ECS 策略**：`off`（移除）/ `pass`（透传）/ `override`（覆写）三种 EDNS Client Subnet 处理。
- **DNSSEC 透传**：客户端带 DO 位时向上游透传 DO 位并缓存 RRSIG（仅透传，不验证）。
- **可自定义 DoH 路径**：DoH 端点路径任意定制，支持多层子路径。
- **多协议上游**：上游支持 DoH / DoT / DoQ / Plain DNS。

## 工作原理

```text
                 ┌─────────────────────────────────────────────┐
                 │               周期性探路                     │
                 │  对每家 × 每种模式 发 A 记录查询测 RTT        │
                 │  每家选出延迟最低的模式                       │
                 │  （例如 provider-a→DoH, provider-b→DoQ）      │
                 └─────────────────────────────────────────────┘
                                    │ 更新选路
                                    ▼
  客户端 ──DoH/DoT/DoQ/明文──▶ 多家并发赛马 ──▶ 最快者返回
```

- **外层（scheduler）**：每 `probe_interval`（默认 15m）探测，每家各模式探测 `probe_count` 次取中位数 RTT，选出每家延迟最低的模式。
- **内层（赛马）**：每次收到查询，向各家「当前最优线路」并发查询，按 `upstream_mode` 选择结果——`fastest`（谁先成功返回用谁）或 `weighted`（加权 + 延时窗口）。

## 文档

详细文档见 [doc/](doc/) 目录：

- [配置详解](doc/configuration.md) —— 全部配置字段的说明、示例与默认值（入站监听、证书、缓存、ECS、熔断、DNSSEC、上游等）。
- [构建、发布与运维](doc/operations.md) —— 本地构建、GitHub Actions 自动发布、systemd 运维、热重载、防火墙端口。
