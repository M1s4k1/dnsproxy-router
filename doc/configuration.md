# 配置详解

配置文件为 YAML（见 [config.example.yaml](../config.example.yaml)）。交互脚本会引导你生成 `config.yaml`（默认路径 `/etc/dnsproxy/config.yaml`）；也可手动 `cp config.example.yaml config.yaml` 后编辑。关键字段：

> 所有时长字段（`probe_interval`、`probe_timeout`、`cache_ttl`、`cache_stale_max_age`、`cache_stale_answer_ttl`、`ttl_min`、`ttl_max`、`bootstrap_cache_ttl`、`ip_latency_interval`、`race_window`）支持单位 `ns` / `us` / `ms` / `s` / `m` / `h` / `d`（`d`=天，`1d`=24h），可组合如 `2d12h`、`2d12h30m`。

## 字段一览

| 字段 | 说明 | 默认 |
| --- | --- | --- |
| `use_domain` | 是否使用域名（证书申请） | `true` |
| `domain` | 服务域名 | `example.com` |
| `listeners.doh` | DoH 入站：`enabled` / `port`（443） / `path`（`/dns-query`） / `http3`（是否启用 HTTP/3，默认关） | 开启 |
| `listeners.dot` | DoT 入站：`enabled` / `port`（853） | 关闭 |
| `listeners.doq` | DoQ 入站：`enabled` / `port`（853） | 关闭 |
| `listeners.plain_dns` | 明文 DNS 入站：`enabled` / `port`（53，UDP+TCP 同端口） | 关闭 |
| `ecs.mode` | ECS 策略：`off`（移除）\| `pass`（透传）\| `override`（覆写） | `off` |
| `ecs.address` | `override` 模式的固定前缀（如 `223.5.5.0/24`） | — |
| `cert.mode` | `acme`（申请+续期）\| `existing`（已有证书） | `acme` |
| `cert.renew` | acme 模式是否自动续期 | `true` |
| `cert.cert_path` / `cert.key_path` | 证书/私钥路径 | — |
| `cert.email` | acme 注册邮箱 | — |
| `cert.provider` | DNS API 提供商（acme DNS-01，见下） | `cloudflare` |
| `probe_interval` | 探测周期 | `15m` |
| `probe_timeout` | 单次探测超时 | `3s` |
| `probe_count` | 每模式探测次数（取中位数） | `3` |
| `probe_domain` | 探测用域名 | `example.com.` |
| `cache_enabled` | 是否开启响应缓存 | `true` |
| `cache_size_bytes` | 响应缓存大小（仅开启时生效） | `67108864` |
| `cache_ttl` | 缓存固定过期时间（`0s` 表示跟随记录自身 TTL） | `30m` |
| `cache_eviction` | 逐出策略：`fifo` \| `lru` \| `lfu` | `lru` |
| `cache_stale_max_age` | 乐观缓存窗口：过期后保留旧答案的时长（`0s` 关闭） | `0s` |
| `cache_stale_answer_ttl` | 命中旧答案时返回客户端的短 TTL（`0s` 用默认 30s） | `0s` |
| `ttl_min` | TTL 下限钳制：低于此值拉高（`0s` 不设） | `0s` |
| `ttl_max` | TTL 上限钳制：高于此值压低（`0s` 不设） | `0s` |
| `bootstrap` | 引导 DNS（明文） | `1.1.1.1:53, 8.8.8.8:53` |
| `bootstrap_cache_ttl` | 引导解析结果缓存时长（`0s` 关闭） | `0s` |
| `hosts` | 上游域名 → IP 静态映射（见下） | 空 |
| `ip_priority` | 双栈时的地址族优先级（全局兜底）：`ipv4` \| `ipv6` \| `latency` | `ipv4` |
| `provider_ip_priority` | 每个服务商覆盖全局 `ip_priority` 的优先级，键为服务商名 | 空（回退全局） |
| `ip_latency_interval` | `latency` 模式的延迟探测周期 | `15m` |
| `upstream_mode` | 查询结果赛马模式：`fastest` \| `weighted` | `fastest` |
| `upstream_weights` | `weighted` 模式下各服务商权重（1-100），键为服务商名 | 空（默认 1） |
| `race_window` | `weighted` 模式的延时窗口 | `50ms` |
| `adaptive_sample_requests` | 自适应选路：测量轮每个上游收集的耗时样本数（≈请求数）；`0` 禁用自适应选路，未设置默认 100，负数报错 | `100` |
| `adaptive_grace_ms` | 自适应选路：宽限值（毫秒），允许耗时 = 最快统计值 + grace；`0` 回退默认、负数报错 | `15` |
| `adaptive_bucket_ms` | 自适应选路：耗时分组窗口（毫秒），以当前最小耗时为起点 `<= 起点+bucket` 归入同一并列组；`0` 回退默认、负数报错 | `5` |
| `adaptive_keep` | 自适应选路：筛选后最多保留的上游数量（至少保留 1 个） | `1` |
| `adaptive_lock_minutes` | 自适应选路：筛选结果锁定时长（分钟） | `1440` |
| `adaptive_stat` | 自适应选路：耗时统计量：`mean` \| `median` \| `trimmed_mean` | `median` |
| `adaptive_timeout_ms` | 自适应选路：单次上游查询超时（毫秒），同时作为失败样本的惩罚值 | `3000` |
| `health_http` | `/healthz` 就绪探针监听地址（如 `127.0.0.1:8080`；留空禁用） | 空 |
| `breaker_fail_threshold` | 上游熔断阈值：连续失败 N 次临时摘除（`0` 禁用） | `0`（禁用） |
| `breaker_cooldown` | 熔断冷却时长，冷却后自动半开恢复 | `0s`（开启熔断时省略则回退 `30s`） |
| `dnssec` | 客户端带 DO 时向上游透传 DO 位、缓存 RRSIG（仅透传不验证） | `false` |
| `udp_buffer_size` | 明文 UDP 入站 socket 读缓冲大小（字节；`0` 用系统默认，仅 `plain_dns` 生效） | `0` |
| `refuse_any` | 拒绝 `ANY` 类型查询（防 DNS 反射放大攻击） | `false` |
| `dns` | 上游服务商 map（见下） | 无（必填） |

## `cert.provider`：DNS API 提供商（DNS-01）

脚本复用 [acme.sh](https://github.com/acmesh-official/acme.sh) 的 DNS-01 机制，**支持 acme.sh 内置的全部提供商**。交互脚本预置了以下常用站到菜单，其余可通过「手动输入 provider 名」覆盖：

| 菜单 | provider | 所需凭证（环境变量） |
| --- | --- | --- |
| 1 | `cloudflare` | `CF_Token` |
| 2 | `ali`（阿里云） | `Ali_Key` + `Ali_Secret` |
| 3 | `dp`（DNSPod.cn） | `DP_Id` + `DP_Key` |
| 4 | `dpi`（DNSPod.com） | `DPI_Id` + `DPI_Key` |
| 5 | `tencent`（腾讯云） | `Tencent_SecretId` + `Tencent_SecretKey` |
| 6 | `huaweicloud`（华为云） | `HUAWEICLOUD_Username` + `HUAWEICLOUD_Password` + `HUAWEICLOUD_DomainName` |
| 7 | `gd`（GoDaddy） | `GD_Key` + `GD_Secret` |
| 8 | `namecheap` | `NAMECHEAP_USERNAME` + `NAMECHEAP_API_KEY` |

- `provider` 名即 acme.sh 的 `dns_<provider>.sh` 后缀，凭证变量名与 acme.sh 约定完全一致。
- 手动签发时可直接 `export` 对应环境变量再运行脚本，脚本检测到已存在的变量会跳过询问。
- 证书续期由 acme.sh 的 cron 自动完成，签发成功即注册 `--reloadcmd` 自动重启服务，与 provider 无关。

## `listeners` 字段：入站监听

四种入站协议，各自独立开关与端口。加密协议（DoH/DoT/DoQ）共享同一 TLS 证书；明文 DNS 无需证书。

```yaml
listeners:
  doh:
    enabled: true
    port: 443
    path: "/dns-query"   # 仅 DoH 使用，可自定义多层子路径
    http3: false         # 是否同时启用 HTTP/3（QUIC/UDP，与 HTTP/2 同端口）
  dot:
    enabled: false
    port: 853
  doq:
    enabled: false
    port: 853
  plain_dns:             # 同时监听 UDP 与 TCP 同一端口
    enabled: false
    port: 53
```

- 至少开启一种；`NeedsTLS`（DoH/DoT/DoQ 任一开启）时才需要配置 `cert`。
- `doh.http3` 开启后，入站 DoH 在**同一个 IP:端口**上额外监听 HTTP/3（QUIC/UDP），与 HTTP/2 并存；客户端先走 HTTP/2 协商 `Alt-Svc` 再切 QUIC。需放行该端口的 **UDP**（仅 TCP 不够）。
- 明文 DNS 属无加密、易被劫持，一般仅建议在内网/可信网络，或作为兜底使用。

## 响应缓存：过期时间、逐出策略、乐观缓存与 TTL 覆写

开启缓存后，除大小（`cache_size_bytes`）外还可配置过期时间、逐出策略、乐观缓存与 TTL 覆写：

- **过期时间（`cache_ttl`）**：固定过期时间，如 `30m` / `1h` / `2d`。设 `0s` 表示不设固定值，跟随响应记录自身的 TTL。
- **逐出策略（`cache_eviction`）**：缓存写满后，按哪种顺序淘汰旧条目：

| 值 | 策略 | 逐出对象 |
| --- | --- | --- |
| `fifo` | 先进先出 | 最早插入的条目 |
| `lru` | 最近最少使用 | 最久未被访问的条目 |
| `lfu` | 最不经常使用 | 访问次数最少的条目（同次数按插入先后） |

- **乐观缓存（stale-while-revalidate）**：设 `cache_stale_max_age > 0` 后，条目过期但仍在窗口内时，先返回旧答案（TTL 由 `cache_stale_answer_ttl` 决定），同时后台异步回源刷新。这样「过期瞬间」不会引发缓存击穿，客户端也不用等上游往返。默认 `0s` 关闭。
- **请求合并**：相同查询并发到达时，只向聚合上游发一份，其余等待共享结果，避免回源放大（由独立合并层承担，与是否开启缓存无关，始终生效，无需配置）。
- **TTL 覆写（上下限钳制）**：`ttl_min` / `ttl_max` 对上游返回的记录 TTL 做钳制——低于 `ttl_min` 拉高、高于 `ttl_max` 压低，区间内保留原值。钳制后的 TTL 同时决定**返回给客户端的可见 TTL**与**缓存过期时间**（`cache_ttl` 为 `0s` 跟随记录 TTL 时）。`ttl_min` 可把上游返回的 0-TTL 记录拉高以便缓存；`ttl_max` 可防止超大 TTL 造成缓存污染。两者均 `0s` 表示不启用。

```yaml
cache_enabled: true
cache_size_bytes: 67108864
cache_ttl: 30m
cache_eviction: lru
cache_stale_max_age: 1h     # 过期后保留旧答案 1 小时
cache_stale_answer_ttl: 30s # 旧答案返回给客户端的短 TTL
ttl_min: 60s                # 低于 60s 拉高（含 0-TTL）
ttl_max: 3600s              # 高于 1h 压低
```

- 命中缓存时，返回的响应各记录 TTL 会按剩余寿命递减；过期条目自动失效并重新向上游查询。
- ECS 纳入缓存键，`pass` 模式下不同子网不会互相串缓存。

## `hosts` 字段：上游域名 → IP 静态映射

引导 DNS 用于解析上游主机名（DoH/DoT/DoQ 的 hostname）。若某上游域名希望**固定解析到指定 IP**、跳过引导 DNS 查询，用 `hosts` 映射：

```yaml
hosts:
  dns.example.com:
    - "1.2.3.4"
    - "2001:db8::1"     # 可同时配 IPv4 与 IPv6
  dns.example.net:
    - "5.6.7.8"
ip_priority: ipv4
ip_latency_interval: 15m
```

- 键为上游主机名（可带或不带尾部点），值为 IP 列表（IPv4/IPv6 均可）。
- 命中即直接使用给定 IP，不再查询引导 DNS；未命中的域名照常走引导 DNS。

## `ip_priority` / `provider_ip_priority` 字段：双栈地址族优先级

当上游域名同时能解析出 IPv4 与 IPv6（无论来自 `hosts` 静态映射还是引导 DNS）时，决定优先用哪一族的地址。优先级**可按服务商单独配置**：

| 值 | 行为 |
| --- | --- |
| `ipv4` | IPv4 优先，连接失败自动回退 IPv6（默认） |
| `ipv6` | IPv6 优先，连接失败自动回退 IPv4 |
| `latency` | 周期探测两族连接延迟，选平均延迟更低的一族 |

- `ip_priority` 是**全局兜底**；`provider_ip_priority`（map，键为 `dns` 里的服务商名）为每家覆盖，未列出的服务商回退全局值。
- `latency` 模式下，程序每隔 `ip_latency_interval`（默认 `15m`）解析该服务商自己的主机名、分别测 IPv4/IPv6 连接延迟，比较平均后切换优选族；两次探测之间使用上次选定的族。探测周期全局统一。
- `ipv4` / `ipv6` 模式是静态偏好，`ip_latency_interval` 不生效。

```yaml
ip_priority: ipv4          # 全局兜底
provider_ip_priority:
  cf: latency              # 只 cf 按延迟选族
  adguard: ipv6            # 只 adguard IPv6 优先
```

- 探测目标来自该服务商 `dns` 各模式地址里的主机名（DoH→443、DoT/DoQ→853、明文→53）；纯 IP 字面量的服务商无主机名可测，`latency` 自动退化为 IPv4。
- `hosts` 里被固定为单栈的域名无法参与 `latency` 动态选族（探测只测得到单栈）。
- 注意：DoH 客户端对解析结果有粘性（连接复用使 `latency` 选族对 DoH 滞后，直到连接重建）；DoT / 明文每请求重新解析，可即时切换。

## `upstream_mode` 字段：查询结果赛马模式

每次查询都会向各家「当前最优线路」并发发出，`upstream_mode` 决定从返回结果里怎么选：

| 值 | 行为 |
| --- | --- |
| `fastest` | 并发查询，谁先成功返回就用谁（默认，等价于原来的并发赛马） |
| `weighted` | 加权 + 延时窗口：见下 |

**`weighted`（加权 + 延时窗口）**：

1. 先给每家服务商设权重（`upstream_weights`，1-100，越大越优先）。
2. 并发查询各家后，从**第一个成功响应**起，等待一个 `race_window`（默认 `50ms`）的延时窗口。
3. 窗口期内到达的成功响应都视为有效，超时的响应抛弃。
4. 在有效响应中取**权重最高**的那家；若权重相同，取**响应最快**的那家。

```yaml
upstream_mode: weighted
upstream_weights:
  cf: 8
  next: 1
  adguard: 20
  google: 5
race_window: 50ms
```

- 例如上面例子：`cf` 最快返回，其后 50ms 内 `next` 和 `adguard` 也返回了，则这三个都有效；最终返回权重最高的 `adguard`（20）。
- 未在 `upstream_weights` 中列出的服务商默认权重 1（最低）。
- `race_window` 越大，越偏向「等权重最高的那家」；越小越接近「最快返回」。
- `fastest` 模式下 `upstream_weights` 与 `race_window` 均被忽略。

## `adaptive_*` 字段：自适应选路 + 锁定（减少上游重复请求）

在每家服务商已经选出最优模式之后，调度层在原有 `racingUpstream` 竞速方案外面包一层
自适应选路，复用原有 fastest/weighted 语义：

1. **测量轮**：所有候选上游按 `upstream_mode` 正常竞速并响应客户端；每个上游额外记录
   自身耗时（通过计时包装），累计每个上游 `adaptive_sample_requests` 个样本后进入评估。
   失败/超时/无响应样本以 `adaptive_timeout_ms` 作为惩罚值计入统计。
2. **统计**：对每个上游的样本计算 `adaptive_stat`（`mean` 平均 / `median` 中位数 /
   `trimmed_mean` 去掉最高最低各 10% 后平均）。
3. **过滤**：`allowed = 最快统计值 + adaptive_grace_ms`；只保留统计值 `<= allowed` 的上游。
4. **耗时分组**：对保留的上游按统计值升序排列，以当前未分组的最小耗时为起点 `x`，
   所有统计值 `<= x + adaptive_bucket_ms` 的上游归为同一并列组，然后从下一个未分组的
   最小耗时开始下一组。例如统计值 `3,5,12,16,21,34`、`bucket_ms=5` 时分组为
   `[3,5]`、`[12,16]`、`[21]`、`[34]`。
5. **取组 + 权重排序**：按组从低到高累积整组成员，直到已包含成员数 `>= adaptive_keep`
   （不足则取全部组）。把这些组内的所有成员按 `upstream_weights` 权重降序排序
   （权重相同按统计值升序、再按成员顺序），取前 `adaptive_keep` 个。
6. **锁定**：接下来 `adaptive_lock_minutes` 分钟内只对保留的上游使用原有竞速方案
   （`adaptive_keep: 1` 时即为单上游透传，不再并发其他上游，从而显著减少上游请求）。
7. **到期**：锁定时长结束后的第一条查询触发新一轮测量轮。

```yaml
adaptive_sample_requests: 100
adaptive_grace_ms: 15
adaptive_bucket_ms: 5
adaptive_keep: 1
adaptive_lock_minutes: 1440   # 24 小时
adaptive_stat: median
adaptive_timeout_ms: 3000
```

- 测量轮中各上游的并发竞速及结果选择仍由原 `fastest` / `weighted` 实现完成，
  自适应层只负责采样统计、筛选和决定锁定阶段参与竞速的上游子集。
- `adaptive_sample_requests: 0` 表示禁用自适应选路，直接使用原有 `fastest` / `weighted` 全量竞速方案。
- 熔断（`breaker_*`）仍作用于原有竞速层：测量轮与锁定轮各自独立维护熔断状态。
- 缓存（`cache_enabled`）包在自适应层外层：缓存命中不触发上游查询，也不计入测量样本。

## `dns` 字段：服务商 → 模式 → 地址

项目**不内置任何上游端点**，请自行配置。示例（把地址替换成你自己的）：

```yaml
dns:
  provider-a:               # 服务商名（任意）
    DNS-over-HTTPS: "https://dns.example.com/dns-query"
    DNS-over-TLS:   "tls://dns.example.com:853"
    DNS-over-QUIC:  "quic://dns.example.com:853"
    Plain DNS:      "udp://dns.example.com:53"
  provider-b:
    DNS-over-HTTPS: "https://dns.example.net/dns-query"
```

- 服务商数量、每家支持的模式种类均任意。
- 模式键固定为 `DNS-over-HTTPS` / `DNS-over-TLS` / `DNS-over-QUIC` / `Plain DNS`。
- 地址格式遵循 dnsproxy 语法：`https://host/dns-query`、`tls://host:853`、`quic://host:853`、`udp://host:53`（`tcp://` 亦支持）。
- 使用交互脚本时，上游地址可省略前缀/端口/路径（脚本自动补全为 `https://host:443/dns-query`、`tls://host:853`、`quic://host:853`、`udp://host:53`）；手写配置文件则需按上面的完整格式。

## `ecs` 字段：EDNS Client Subnet 策略

控制发往上游的请求是否携带 EDNS Client Subnet（ECS，RFC 7871）：

| 模式 | 行为 |
| --- | --- |
| `off` | 不向上游传任何 EDNS 信息；客户端请求带 ECS 也会被移除 |
| `pass` | 透传客户端请求中的 ECS 原样（依赖库的 ECS 透传 + subnet 缓存） |
| `override` | 移除客户端 ECS，始终携带配置的固定前缀 `ecs.address` |

```yaml
ecs:
  mode: "override"
  address: "223.5.5.0/24"
```

- `off` / `override` 模式下 ECS 是确定性的，缓存对所有客户端一致，安全。
- `pass` 模式下 ECS 随客户端变化，会自动启用 subnet 缓存，避免不同地域客户端串缓存。
- 注意：`dnssec: true` 时，向上游请求设的 DO 位在 `off` 模式下不会被剥掉——程序先做 ECS 处理再设 DO，两者互不干扰。
