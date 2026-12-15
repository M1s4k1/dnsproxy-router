// Package config 定义并加载 dnsproxy-router 的 YAML 配置。
package config

import (
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"dnsproxy-router/internal/ecs"
	"gopkg.in/yaml.v3"
)

// CertConfig 描述 TLS 证书的获取方式。
type CertConfig struct {
	// Mode: "acme"（用 acme.sh 申请并自动续期）或 "existing"（使用已有证书）。
	Mode string `yaml:"mode"`
	// Renew: acme 模式下是否自动续期（默认 true）。
	Renew bool `yaml:"renew"`
	// CertPath / KeyPath: 证书与私钥路径。
	// acme 模式为「安装目标路径」，existing 模式为「已有证书源路径」。
	CertPath string `yaml:"cert_path"`
	KeyPath  string `yaml:"key_path"`
	// Email: acme 注册邮箱。
	Email string `yaml:"email"`
	// Provider: DNS API 提供商（acme DNS-01 用），如 cloudflare。
	Provider string `yaml:"provider"`
}

// ECSConfig 描述发往上游的 EDNS Client Subnet 处理策略。
type ECSConfig struct {
	// Mode: "off"（移除 EDNS）/ "pass"（透传）/ "override"（覆写）。
	Mode string `yaml:"mode"`
	// Address: override 模式的固定前缀，如 "223.5.5.0/24"。
	Address string `yaml:"address"`
}

// ListenerConfig 描述一种入站监听协议。
type ListenerConfig struct {
	// Enabled: 是否开启该入站监听。
	Enabled bool `yaml:"enabled"`
	// Port: 监听端口（各协议有各自默认值）。
	Port int `yaml:"port"`
	// Path: 仅 DoH 使用，为 DoH 端点请求路径。
	Path string `yaml:"path"`
	// HTTP3: 仅 DoH 使用，是否同时启用 HTTP/3（QUIC/UDP，与 HTTP/2 同端口）。
	// 其余协议忽略本字段。
	HTTP3 bool `yaml:"http3"`
}

// ListenersConfig 描述入站监听：DoH / DoT / DoQ / 明文 DNS（UDP+TCP）。
type ListenersConfig struct {
	DoH      ListenerConfig `yaml:"doh"`
	DoT      ListenerConfig `yaml:"dot"`
	DoQ      ListenerConfig `yaml:"doq"`
	PlainDNS ListenerConfig `yaml:"plain_dns"`
}

// NeedsTLS 报告是否需要 TLS 证书：DoH/DoT/DoQ 任一开启即需要。
func (l ListenersConfig) NeedsTLS() bool {
	return l.DoH.Enabled || l.DoT.Enabled || l.DoQ.Enabled
}

// Config 是服务的完整配置，同时被 Go 程序与交互式脚本消费。
type Config struct {
	// Domain: 服务域名（用于证书申请与验证）。
	Domain string `yaml:"domain"`
	// UseDomain: 是否使用域名（true 时用域名签发证书）。
	UseDomain bool `yaml:"use_domain"`
	// Listeners: 入站监听配置。
	Listeners ListenersConfig `yaml:"listeners"`
	// ECS: EDNS Client Subnet 处理策略。
	ECS ECSConfig `yaml:"ecs"`
	// Cert: 证书配置。
	Cert CertConfig `yaml:"cert"`
	// ProbeInterval: 探测周期。
	ProbeInterval Duration `yaml:"probe_interval"`
	// ProbeTimeout: 单次探测超时。
	ProbeTimeout Duration `yaml:"probe_timeout"`
	// ProbeCount: 每模式每轮探测次数（取中位数）。
	ProbeCount int `yaml:"probe_count"`
	// ProbeDomain: 探测用域名。
	ProbeDomain string `yaml:"probe_domain"`
	// CacheEnabled: 是否开启响应缓存（nil 视为 true，保持默认开启）。
	CacheEnabled *bool `yaml:"cache_enabled"`
	// CacheSizeBytes: 响应缓存大小（字节），仅在 CacheEnabled 时生效。
	CacheSizeBytes int `yaml:"cache_size_bytes"`
	// CacheTTL: 缓存固定过期时间（如 30m）。nil 表示使用默认 30m；0 表示跟随记录自身的 TTL。
	CacheTTL *Duration `yaml:"cache_ttl"`
	// CacheEviction: 缓存逐出策略：fifo / lru / lfu。
	CacheEviction string `yaml:"cache_eviction"`
	// CacheStaleMaxAge: 乐观缓存窗口——条目过期后仍保留的时长（如 1h），过期
	// 未超此时长的条目会先返回旧答案、后台回源刷新。0 表示不启用乐观缓存。
	CacheStaleMaxAge Duration `yaml:"cache_stale_max_age"`
	// CacheStaleAnswerTTL: 命中 stale 条目时返回给客户端的短 TTL；0 用默认 30s。
	CacheStaleAnswerTTL Duration `yaml:"cache_stale_answer_ttl"`
	// TTLMin: 上游记录 TTL 的下限钳制——低于此值拉高（如上游返回 0-TTL 时拉高
	// 以便缓存）；0 表示不钳制。
	TTLMin Duration `yaml:"ttl_min"`
	// TTLMax: 上游记录 TTL 的上限钳制——高于此值压低（防止缓存污染过久）；
	// 0 表示不钳制。
	TTLMax Duration `yaml:"ttl_max"`
	// Bootstrap: 解析上游主机名用的引导 DNS（明文）。
	Bootstrap []string `yaml:"bootstrap"`
	// BootstrapCacheTTL: 引导解析结果的缓存时长（0 表示不缓存）。
	BootstrapCacheTTL Duration `yaml:"bootstrap_cache_ttl"`
	// Hosts: 上游域名 → IP 静态映射，命中即直接用给定 IP，不再走引导 DNS。
	// 键为域名（可带点），值为 IP 列表（IPv4/IPv6 均可）。
	Hosts map[string][]string `yaml:"hosts"`
	// IPPriority: 上游域名同时有 IPv4/IPv6 时的地址族优先级：
	// "ipv4"（IPv4 优先）/ "ipv6"（IPv6 优先）/ "latency"（按延迟动态选族）。
	IPPriority string `yaml:"ip_priority"`
	// ProviderIPPriority: 每个服务商覆盖全局 ip_priority 的优先级，键为 dns 的服务商名。
	// 未列出的服务商回退到 IPPriority。
	ProviderIPPriority map[string]string `yaml:"provider_ip_priority"`
	// IPLatencyInterval: ip_priority=latency 时，重新探测各地址族延迟的周期。
	IPLatencyInterval Duration `yaml:"ip_latency_interval"`
	// UpstreamMode: 上游查询结果的赛马模式：
	// "fastest"（并发查询，谁先成功返回用谁）/ "weighted"（加权 + 延时窗口）。
	UpstreamMode string `yaml:"upstream_mode"`
	// UpstreamWeights: weighted 模式下各服务商的权重（1-100）。键为 dns 的服务商名。
	// 未列出的服务商默认权重 1（最低）。
	UpstreamWeights map[string]int `yaml:"upstream_weights"`
	// RaceWindow: weighted 模式的延时窗口（如 50ms）。第一个成功响应后，
	// 窗口期内到达的成功响应均纳入候选，超时抛弃。
	RaceWindow Duration `yaml:"race_window"`
	// AdaptiveSampleRequests: 自适应选路测量轮需要统计的请求数（默认 100）；
	// 显式设为 0 表示禁用自适应选路，回退到原有全量竞速方案。
	AdaptiveSampleRequests *int `yaml:"adaptive_sample_requests"`
	// AdaptiveGraceMs: 自适应选路宽限值（毫秒）：允许耗时 = 最快统计值 + grace_ms（默认 15）。
	AdaptiveGraceMs int `yaml:"adaptive_grace_ms"`
	// AdaptiveBucketMs: 自适应选路分组窗口（毫秒）：筛选出的上游按耗时分组，
	// 以当前最小耗时为起点，耗时 <= 起点 + bucket_ms 视为同一组（并列），默认 5。
	AdaptiveBucketMs int `yaml:"adaptive_bucket_ms"`
	// AdaptiveKeep: 自适应选路筛选后最多保留的上游数量（默认 1）。
	AdaptiveKeep int `yaml:"adaptive_keep"`
	// AdaptiveLockMinutes: 筛选结果锁定时长（分钟，默认 1440 即 24 小时）。
	AdaptiveLockMinutes int `yaml:"adaptive_lock_minutes"`
	// AdaptiveStat: 上游耗时统计量：mean / median（默认）/ trimmed_mean。
	AdaptiveStat string `yaml:"adaptive_stat"`
	// AdaptiveTimeoutMs: 上游单次查询超时（毫秒），也作为失败样本的惩罚值（默认 3000）。
	AdaptiveTimeoutMs int `yaml:"adaptive_timeout_ms"`
	// HealthHTTP: 健康检查 HTTP 监听地址（如 127.0.0.1:8080），提供 /healthz
	// 就绪探针；空字符串表示禁用。
	HealthHTTP string `yaml:"health_http"`
	// BreakerFailThreshold: 上游熔断阈值——某成员连续失败达到此次数即临时摘除，
	// 冷却期内不再调度（快速失败）；0 表示禁用熔断。
	BreakerFailThreshold int `yaml:"breaker_fail_threshold"`
	// BreakerCooldown: 熔断冷却时长，冷却到点后自动放行一次半开探测。
	BreakerCooldown Duration `yaml:"breaker_cooldown"`
	// DNSSEC: 是否向上游请求 DNSSEC 记录（在请求中设 DO 位）并缓存 RRSIG 等
	// 签名记录；客户端带 DO 位查询时即可命中缓存返回签名记录。仅透传、不验证。
	DNSSEC bool `yaml:"dnssec"`
	// UDPBufferSize: 明文 DNS（UDP）入站 socket 的读缓冲大小（字节）。更大的
	// 缓冲能在突发流量下减少内核丢包；0 表示不设置（用系统默认）。仅对
	// listeners.plain_dns 生效。
	UDPBufferSize int `yaml:"udp_buffer_size"`
	// RefuseAny: 是否拒绝 ANY 类型的查询（返回 NOTIMPLEMENTED）。防 DNS 反射
	// 放大攻击，同时省去对 ANY 的处理开销。
	RefuseAny bool `yaml:"refuse_any"`
	// DNS: 上游服务商 → 查询模式 → 地址。
	// 模式键形如 "DNS-over-HTTPS" / "DNS-over-TLS" / "DNS-over-QUIC" / "Plain DNS"。
	DNS map[string]map[string]string `yaml:"dns"`
}

// boolPtr 返回指向 b 的指针，用于构造可选 bool 字段的默认值。
func boolPtr(b bool) *bool {
	return &b
}

// intPtr 返回指向 n 的指针，用于构造可选 int 字段的默认值。
func intPtr(n int) *int {
	return &n
}

// durationPtr 返回指向 d 的指针，用于构造可选 duration 字段的默认值。
func durationPtr(d time.Duration) *Duration {
	v := Duration(d)
	return &v
}

// dayRE 匹配「天数 + 可选剩余标准时长」。剩余部分（若存在）必须以数字开头，
// 排除 2d-3h、2d+3h 这类负号/符号混入；其合法性与溢出由 time.ParseDuration 把关。
var dayRE = regexp.MustCompile(`^([0-9]+)d([0-9].*)?$`)

// Duration 是支持「天」单位的时长类型。Go 原生 time.ParseDuration 最大到小时 h，
// 不支持 d（天）；此处自定义解析，1d = 24h。底层仍是 time.Duration，比较/算术语义不变。
type Duration time.Duration

// UnmarshalYAML 实现 yaml.Unmarshaler，使配置里的时长支持 d 天单位。
func (d *Duration) UnmarshalYAML(value *yaml.Node) error {
	if value.Kind != yaml.ScalarNode {
		return fmt.Errorf("时长必须为字符串")
	}
	v, err := ParseDuration(value.Value)
	if err != nil {
		return err
	}
	*d = Duration(v)
	return nil
}

// String 返回 time.Duration 风格的可读表示（如 5m0s、1h0m0s）。
func (d Duration) String() string { return time.Duration(d).String() }

// ParseDuration 解析时长字符串：在 time.ParseDuration 基础上额外支持 d（天）。
// 例如 1d、2d12h、3d30m；纯标准时长（ns/us/ms/s/m/h）直接交给 time.ParseDuration。
func ParseDuration(s string) (time.Duration, error) {
	if v, err := time.ParseDuration(s); err == nil {
		return v, nil
	}
	m := dayRE.FindStringSubmatch(s)
	if m == nil {
		return 0, fmt.Errorf("非法时长 %q：需为 数字+单位（ns/us/ms/s/m/h/d），如 15m、3s、1h、1d", s)
	}
	days, err := strconv.ParseInt(m[1], 10, 64)
	if err != nil {
		return 0, fmt.Errorf("非法时长 %q：天数过大", s)
	}
	// 溢出保护：天 * 24h 可能超出 time.Duration 范围。
	dayDur := time.Duration(days) * 24 * time.Hour
	if dayDur/24/time.Hour != time.Duration(days) {
		return 0, fmt.Errorf("非法时长 %q：天数过大", s)
	}
	if m[2] == "" {
		return dayDur, nil
	}
	rest, err := time.ParseDuration(m[2])
	if err != nil {
		return 0, fmt.Errorf("非法时长 %q：%v", s, err)
	}
	if dayDur+rest < 0 {
		return 0, fmt.Errorf("非法时长 %q：结果不能为负", s)
	}
	return dayDur + rest, nil
}

// validateDoHPath 校验 DoH 请求路径：必须以 / 开头、不含查询串/片段、无非法转义。
func validateDoHPath(p string) error {
	if p == "" {
		return nil
	}
	if p[0] != '/' {
		return fmt.Errorf("doh_path 必须以 / 开头，当前为 %q", p)
	}
	if _, err := url.ParseRequestURI(p); err != nil {
		return fmt.Errorf("doh_path 非法 %q: %w", p, err)
	}
	if p != "/" && p[len(p)-1] == '/' {
		return fmt.Errorf("doh_path 不能以 / 结尾（%q）", p)
	}
	return nil
}

// DefaultConfig 返回内置默认配置。
func DefaultConfig() Config {
	return Config{
		Domain:    "example.com",
		UseDomain: true,
		Listeners: ListenersConfig{
			DoH:      ListenerConfig{Enabled: true, Port: 443, Path: "/dns-query"},
			DoT:      ListenerConfig{Enabled: false, Port: 853},
			DoQ:      ListenerConfig{Enabled: false, Port: 853},
			PlainDNS: ListenerConfig{Enabled: false, Port: 53},
		},
		ECS: ECSConfig{Mode: "off", Address: ""},
		Cert: CertConfig{
			Mode:     "acme",
			Renew:    true,
			CertPath: "/etc/dnsproxy/certs/fullchain.pem",
			KeyPath:  "/etc/dnsproxy/certs/privkey.pem",
			Email:    "you@example.com",
			Provider: "cloudflare",
		},
		ProbeInterval:  Duration(15 * time.Minute),
		ProbeTimeout:   Duration(3 * time.Second),
		ProbeCount:     3,
		ProbeDomain:    "example.com.",
		CacheEnabled:   boolPtr(true),
		CacheSizeBytes: 64 * 1024 * 1024,
		CacheTTL:       durationPtr(30 * time.Minute),
		CacheEviction:  "lru",
		// CacheStaleMaxAge 默认 0（不启用乐观缓存），需显式配置才启用。
		CacheStaleMaxAge:    0,
		CacheStaleAnswerTTL: 0,
		// TTLMin/TTLMax 默认 0（不钳制），需显式配置才启用。
		TTLMin:    0,
		TTLMax:    0,
		Bootstrap: []string{"1.1.1.1:53", "8.8.8.8:53"},
		// Hosts 默认留空：域名→IP 静态映射属用户私密配置，请通过 config.yaml
		// 或 interactive-setup.sh 自行填写。
		Hosts: map[string][]string{},
		// IPPriority 默认 ipv4（IPv4 优先）。
		IPPriority:         "ipv4",
		ProviderIPPriority: map[string]string{},
		IPLatencyInterval:  Duration(15 * time.Minute),
		// UpstreamMode 默认 fastest（并发赛马，谁先成功返回用谁）。
		UpstreamMode:    "fastest",
		UpstreamWeights: map[string]int{},
		RaceWindow:      Duration(50 * time.Millisecond),
		// Adaptive 选路默认开启：100 条测量样本、15ms 宽限、保留 1 个、锁定 24 小时、median、超时 3s。
		AdaptiveSampleRequests: intPtr(100),
		AdaptiveGraceMs:        15,
		AdaptiveBucketMs:       5,
		AdaptiveKeep:           1,
		AdaptiveLockMinutes:    1440,
		AdaptiveStat:           "median",
		AdaptiveTimeoutMs:      3000,
		// HealthHTTP 默认空（禁用 /healthz），需显式配置才启用。
		HealthHTTP: "",
		// 熔断默认关闭（阈值 0 = 禁用）。省略 breaker_fail_threshold 字段时，
		// yaml 反序列化得到零值 0，与「默认禁用」一致；需显式配置阈值才启用。
		BreakerFailThreshold: 0,
		BreakerCooldown:      Duration(0),
		// DNSSEC 默认关闭：仅透传、不验证，需显式开启。
		DNSSEC: false,
		// UDPBufferSize 默认 0（不设置，用系统默认）。
		UDPBufferSize: 0,
		// RefuseAny 默认关闭。
		RefuseAny: false,
		// BootstrapCacheTTL 默认 0（不缓存），需显式配置才缓存。
		// DNS 默认留空：上游端点属用户私密配置，请通过 config.yaml 或
		// interactive-setup.sh 自行填写（空值会被 LoadConfig 校验拒绝）。
		DNS: map[string]map[string]string{},
	}
}

// LoadConfig 从 YAML 文件加载配置。
func LoadConfig(path string) (Config, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return Config{}, fmt.Errorf("读取配置 %s: %w", path, err)
	}
	var c Config
	if err := yaml.Unmarshal(b, &c); err != nil {
		return Config{}, fmt.Errorf("解析配置 %s: %w", path, err)
	}
	if err := c.normalize(); err != nil {
		return Config{}, err
	}
	return c, nil
}

// defaultPort 返回入站监听协议的默认端口。
func defaultPort(l ListenerConfig, def int) int {
	if l.Port <= 0 {
		return def
	}
	return l.Port
}

// validateListeners 校验入站监听配置：至少开启一种，端口合法。
func (c *Config) validateListeners() error {
	c.Listeners.DoH.Port = defaultPort(c.Listeners.DoH, 443)
	c.Listeners.DoT.Port = defaultPort(c.Listeners.DoT, 853)
	c.Listeners.DoQ.Port = defaultPort(c.Listeners.DoQ, 853)
	c.Listeners.PlainDNS.Port = defaultPort(c.Listeners.PlainDNS, 53)

	if !c.Listeners.DoH.Enabled && !c.Listeners.DoT.Enabled &&
		!c.Listeners.DoQ.Enabled && !c.Listeners.PlainDNS.Enabled {
		return fmt.Errorf("至少开启一种入站监听（doh/dot/doq/plain_dns）")
	}

	validatePort := func(name string, l ListenerConfig) error {
		if l.Enabled && (l.Port < 1 || l.Port > 65535) {
			return fmt.Errorf("%s 端口非法：%d", name, l.Port)
		}
		return nil
	}
	for name, l := range map[string]ListenerConfig{
		"listeners.doh":       c.Listeners.DoH,
		"listeners.dot":       c.Listeners.DoT,
		"listeners.doq":       c.Listeners.DoQ,
		"listeners.plain_dns": c.Listeners.PlainDNS,
	} {
		if err := validatePort(name, l); err != nil {
			return err
		}
	}

	if c.Listeners.DoH.Enabled {
		if c.Listeners.DoH.Path == "" {
			c.Listeners.DoH.Path = "/dns-query"
		}
		if err := validateDoHPath(c.Listeners.DoH.Path); err != nil {
			return err
		}
	}
	return nil
}

// normalize 校验并补全默认值。
func (c *Config) normalize() error {
	if err := c.validateListeners(); err != nil {
		return err
	}
	if c.ECS.Mode == "" {
		c.ECS.Mode = "off"
	}
	if _, err := ecs.New(c.ECS.Mode, c.ECS.Address); err != nil {
		return err
	}
	// 仅当需要 TLS（DoH/DoT/DoQ 任一开启）时才校验证书路径。
	if c.Listeners.NeedsTLS() {
		if c.Cert.CertPath == "" || c.Cert.KeyPath == "" {
			return fmt.Errorf("cert.cert_path 和 cert.key_path 不能为空")
		}
		if c.Cert.Mode != "acme" && c.Cert.Mode != "existing" {
			return fmt.Errorf("cert.mode 必须为 acme 或 existing，当前为 %q", c.Cert.Mode)
		}
	}
	if c.ProbeInterval <= 0 {
		c.ProbeInterval = Duration(15 * time.Minute)
	}
	if c.ProbeTimeout <= 0 {
		c.ProbeTimeout = Duration(3 * time.Second)
	}
	if c.ProbeCount <= 0 {
		c.ProbeCount = 3
	}
	if c.ProbeDomain == "" {
		c.ProbeDomain = "example.com."
	}
	// 探测域名必须是完全限定域名（FQDN，以 . 结尾），否则 dnsproxy 打包查询时
	// 报 "domain must be fully qualified"。此处自动补尾点，兼容手写配置遗漏。
	c.ProbeDomain = strings.TrimRight(c.ProbeDomain, ".") + "."
	if c.CacheEnabled == nil {
		c.CacheEnabled = boolPtr(true)
	}
	if c.CacheSizeBytes <= 0 {
		c.CacheSizeBytes = 64 * 1024 * 1024
	}
	if c.CacheTTL == nil {
		c.CacheTTL = durationPtr(30 * time.Minute)
	}
	if c.CacheEviction == "" {
		c.CacheEviction = "lru"
	}
	switch c.CacheEviction {
	case "fifo", "lru", "lfu":
	default:
		return fmt.Errorf("cache_eviction 必须为 fifo/lru/lfu，当前为 %q", c.CacheEviction)
	}
	if c.TTLMin < 0 || c.TTLMax < 0 {
		return fmt.Errorf("ttl_min/ttl_max 不能为负")
	}
	if c.TTLMin > 0 && c.TTLMax > 0 && c.TTLMin > c.TTLMax {
		return fmt.Errorf("ttl_min（%s）不能大于 ttl_max（%s）", c.TTLMin, c.TTLMax)
	}
	if len(c.Bootstrap) == 0 {
		c.Bootstrap = []string{"1.1.1.1:53", "8.8.8.8:53"}
	}
	if err := c.validateHosts(); err != nil {
		return err
	}
	if c.IPPriority == "" {
		c.IPPriority = "ipv4"
	}
	switch c.IPPriority {
	case "ipv4", "ipv6", "latency":
	default:
		return fmt.Errorf("ip_priority 必须为 ipv4/ipv6/latency，当前为 %q", c.IPPriority)
	}
	for name, prio := range c.ProviderIPPriority {
		if name == "" {
			return fmt.Errorf("provider_ip_priority 键（服务商名）不能为空")
		}
		switch prio {
		case "ipv4", "ipv6", "latency":
		default:
			return fmt.Errorf("服务商 %s 的 provider_ip_priority 必须为 ipv4/ipv6/latency，当前为 %q", name, prio)
		}
	}
	if c.IPLatencyInterval <= 0 {
		c.IPLatencyInterval = Duration(15 * time.Minute)
	}
	if c.UpstreamMode == "" {
		c.UpstreamMode = "fastest"
	}
	switch c.UpstreamMode {
	case "fastest", "weighted":
	default:
		return fmt.Errorf("upstream_mode 必须为 fastest/weighted，当前为 %q", c.UpstreamMode)
	}
	if c.RaceWindow <= 0 {
		c.RaceWindow = Duration(50 * time.Millisecond)
	}
	if c.AdaptiveSampleRequests == nil {
		c.AdaptiveSampleRequests = intPtr(100)
	}
	if *c.AdaptiveSampleRequests < 0 {
		return fmt.Errorf("adaptive_sample_requests 不能为负，当前为 %d", *c.AdaptiveSampleRequests)
	}
	if c.AdaptiveGraceMs < 0 {
		return fmt.Errorf("adaptive_grace_ms 不能为负，当前为 %d", c.AdaptiveGraceMs)
	}
	if c.AdaptiveGraceMs == 0 {
		c.AdaptiveGraceMs = 15
	}
	if c.AdaptiveBucketMs < 0 {
		return fmt.Errorf("adaptive_bucket_ms 不能为负，当前为 %d", c.AdaptiveBucketMs)
	}
	if c.AdaptiveBucketMs == 0 {
		c.AdaptiveBucketMs = 5
	}
	if c.AdaptiveKeep <= 0 {
		c.AdaptiveKeep = 1
	}
	if c.AdaptiveLockMinutes <= 0 {
		c.AdaptiveLockMinutes = 1440
	}
	if c.AdaptiveTimeoutMs <= 0 {
		c.AdaptiveTimeoutMs = 3000
	}
	if c.AdaptiveStat == "" {
		c.AdaptiveStat = "median"
	}
	switch c.AdaptiveStat {
	case "mean", "median", "trimmed_mean":
	default:
		return fmt.Errorf("adaptive_stat 必须为 mean/median/trimmed_mean，当前为 %q", c.AdaptiveStat)
	}
	if c.HealthHTTP != "" {
		// 用 net.SplitHostPort 校验，与 main.go 里 net.Listen 接受的格式一致：
		// 接受 "host:port"（含 "localhost:8080"）与 ":8080"（监听所有接口）。
		if _, _, err := net.SplitHostPort(c.HealthHTTP); err != nil {
			return fmt.Errorf("health_http 非法 %q: %w", c.HealthHTTP, err)
		}
	}
	if c.BreakerFailThreshold < 0 {
		return fmt.Errorf("breaker_fail_threshold 不能为负，当前为 %d", c.BreakerFailThreshold)
	}
	if c.BreakerCooldown < 0 {
		return fmt.Errorf("breaker_cooldown 不能为负，当前为 %s", c.BreakerCooldown)
	}
	if c.BreakerFailThreshold > 0 && c.BreakerCooldown == 0 {
		// 熔断开启但冷却为 0：无冷却期会导致上游被摘除后立即半开放行、
		// 打故障上游，故回退默认 30s 冷却。
		c.BreakerCooldown = Duration(30 * time.Second)
	}
	if c.UDPBufferSize < 0 {
		return fmt.Errorf("udp_buffer_size 不能为负，当前为 %d", c.UDPBufferSize)
	}
	for name, w := range c.UpstreamWeights {
		if name == "" {
			return fmt.Errorf("upstream_weights 键（服务商名）不能为空")
		}
		if w < 1 || w > 100 {
			return fmt.Errorf("服务商 %s 的权重非法 %d：需为 1~100", name, w)
		}
	}
	if len(c.DNS) == 0 {
		return fmt.Errorf("dns 不能为空")
	}
	for name, modes := range c.DNS {
		if name == "" {
			return fmt.Errorf("dns 键（服务商名）不能为空")
		}
		if len(modes) == 0 {
			return fmt.Errorf("服务商 %s 的查询模式不能为空", name)
		}
	}
	return nil
}

// Weight 返回服务商的权重（1-100）；未配置时返回默认 1。
func (c *Config) Weight(name string) int {
	if w, ok := c.UpstreamWeights[name]; ok && w >= 1 {
		return w
	}
	return 1
}

// validateHosts 校验 hosts 映射：域名非空、每个 IP 均可解析，且至少一个 IP。
func (c *Config) validateHosts() error {
	for name, addrs := range c.Hosts {
		if name == "" {
			return fmt.Errorf("hosts 键（域名）不能为空")
		}
		if len(addrs) == 0 {
			return fmt.Errorf("hosts 域名 %q 的 IP 列表不能为空", name)
		}
		for _, a := range addrs {
			if _, err := netip.ParseAddr(a); err != nil {
				return fmt.Errorf("hosts 域名 %q 的 IP 非法 %q: %w", name, a, err)
			}
		}
	}
	return nil
}

// IPPriorityFor 返回指定服务商的地址族优先级：命中 ProviderIPPriority 时
// 用之覆盖，否则回退全局 IPPriority。
func (c *Config) IPPriorityFor(provider string) string {
	if p, ok := c.ProviderIPPriority[provider]; ok && p != "" {
		return p
	}
	return c.IPPriority
}

// UpstreamTarget 是一个「按延迟选族」的探测目标：主机名 + 端口。
type UpstreamTarget struct {
	Host string
	Port uint16
}

// UpstreamTargets 返回所有上游探测目标（去重），用于「按延迟选族」。
// 来源有二：dns 各模式地址里提取出的主机名+端口，以及 hosts 静态映射的键
// （其端口取自 dns 中同名主机；未出现时默认 443）。
func (c *Config) UpstreamTargets() []UpstreamTarget {
	seen := make(map[string]UpstreamTarget)

	for _, modes := range c.DNS {
		for _, addr := range modes {
			if t, ok := targetFromAddr(addr); ok {
				seen[strings.ToLower(t.Host)] = t
			}
		}
	}
	for name := range c.Hosts {
		key := strings.ToLower(name)
		if _, ok := seen[key]; !ok {
			seen[key] = UpstreamTarget{Host: key, Port: 443}
		}
	}

	targets := make([]UpstreamTarget, 0, len(seen))
	for _, t := range seen {
		targets = append(targets, t)
	}
	sort.Slice(targets, func(i, j int) bool { return targets[i].Host < targets[j].Host })
	return targets
}

// UpstreamTargetsFor 返回单个服务商的「按延迟选族」探测目标（去重）。
// 与 UpstreamTargets 不同：只扫该服务商自己的模式地址，不加 hosts-only 兜底——
// hosts 条目是全局的、不归属任何服务商，无法分配 per-provider 优先级。
func (c *Config) UpstreamTargetsFor(provider string) []UpstreamTarget {
	seen := make(map[string]UpstreamTarget)
	for _, addr := range c.DNS[provider] {
		if t, ok := targetFromAddr(addr); ok {
			seen[strings.ToLower(t.Host)] = t
		}
	}

	targets := make([]UpstreamTarget, 0, len(seen))
	for _, t := range seen {
		targets = append(targets, t)
	}
	sort.Slice(targets, func(i, j int) bool { return targets[i].Host < targets[j].Host })
	return targets
}

// targetFromAddr 从上游地址提取「主机名+端口」。地址形如
// https://host:443/dns-query、tls://host:853、quic://host:853、udp://1.1.1.1:53。
// 主机为 IP 时返回 ok=false（无需探测）。
func targetFromAddr(addr string) (UpstreamTarget, bool) {
	scheme := ""
	rest := addr
	if i := strings.Index(addr, "://"); i >= 0 {
		scheme = addr[:i]
		rest = addr[i+3:]
	}
	// 去掉路径。
	if i := strings.IndexByte(rest, '/'); i >= 0 {
		rest = rest[:i]
	}

	// 拆分 host 与 port。
	host, portStr := rest, ""
	if h, p, err := net.SplitHostPort(rest); err == nil {
		host, portStr = h, p
	} else if i := strings.LastIndexByte(rest, ':'); i > 0 && strings.Count(rest, ":") == 1 {
		host, portStr = rest[:i], rest[i+1:]
	}
	host = strings.Trim(host, "[]")
	if host == "" {
		return UpstreamTarget{}, false
	}
	if _, err := netip.ParseAddr(host); err == nil {
		return UpstreamTarget{}, false // 主机名本身是 IP
	}

	port := defaultPortForScheme(scheme)
	if p, err := strconv.ParseUint(portStr, 10, 16); err == nil {
		port = uint16(p)
	}
	return UpstreamTarget{Host: host, Port: port}, true
}

// defaultPortForScheme 返回各 scheme 的默认端口；未知 scheme 用 443。
func defaultPortForScheme(scheme string) uint16 {
	switch scheme {
	case "tls", "quic", "h3":
		return 853
	case "udp", "tcp":
		return 53
	default:
		return 443
	}
}
