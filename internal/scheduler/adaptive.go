package scheduler

import (
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/AdguardTeam/dnsproxy/upstream"
	"github.com/miekg/dns"
)

var errUpstreamTimeout = errors.New("upstream query timeout")

// adaptiveOpts 控制自适应选路+锁定包装层。
type adaptiveOpts struct {
	sampleRequests       int
	graceMs              int
	bucketMs             int
	keep                 int
	lockMinutes          int
	stat                 string
	timeoutMs            int
	weighted             bool
	window               time.Duration
	breakerFailThreshold int
	breakerCooldown      time.Duration
	logger               *slog.Logger
	names                []string
}

type adaptiveSample struct {
	ms float64
	ok bool
}

// adaptiveUpstream 包装原有的 racingUpstream 竞速方案：
//
//   - 测量轮：所有候选成员（每个服务商选出的最优模式）通过原有 fastest/weighted
//     竞速方案并发处理查询；每个成员被 timedUpstream 包一层，额外记录各自耗时。
//     每个上游累计收集 sampleRequests 个样本后（失败/超时按 timeoutMs 惩罚），
//     计算统计值（mean/median/trimmed_mean）。
//   - 过滤：允许耗时 allowed = 最快统计值 + graceMs；统计值 <= allowed 的成员
//     按快慢排序，最多保留 keep 个（不足 keep 时保留全部达标的，至少保留 1 个）。
//   - 锁定：接下来 lockMinutes 分钟内，只对保留下来的成员使用原有竞速方案
//     （keep=1 时即退化为单上游透传）；到期后由下一条查询触发新一轮测量。
//
// 原有 racingUpstream 的竞速算法与 fastest/weighted 语义保持不变。
type adaptiveUpstream struct {
	opts    adaptiveOpts
	logger  *slog.Logger
	members []racingMember // 保留原始 upstream，用于锁定阶段与 Close

	fullRacing *racingUpstream // 测量轮：全部成员 + timed 包装

	mu           sync.Mutex
	measuring    bool
	round        uint64
	samples      [][]adaptiveSample
	evalTimerSet bool
	selected     []int
	lockedUntil  time.Time
	lockedRacing *racingUpstream // 锁定轮：仅选中成员的原有竞速
}

var _ upstream.Upstream = (*adaptiveUpstream)(nil)

func newAdaptiveUpstream(members []racingMember, opts adaptiveOpts) *adaptiveUpstream {
	if opts.bucketMs <= 0 {
		opts.bucketMs = 5
	}
	// 标签用于日志/选路标识；未提供名称时退回上游地址。
	if len(opts.names) != len(members) {
		opts.names = make([]string, len(members))
		for i := range members {
			opts.names[i] = members[i].upstream.Address()
		}
	}
	a := &adaptiveUpstream{
		opts:      opts,
		logger:    opts.logger,
		members:   members,
		measuring: true,
		round:     1,
	}
	a.samples = allocAdaptiveSamples(len(members), opts.sampleRequests)

	// 测量轮：原有 racing 方案 + 每个成员套一层计时记录。
	timedMembers := make([]racingMember, len(members))
	for i, m := range members {
		timedMembers[i] = racingMember{
			weight:   m.weight,
			upstream: &timedUpstream{owner: a, idx: i, inner: m.upstream},
		}
	}
	a.fullRacing = a.buildRacing(timedMembers)

	return a
}

func allocAdaptiveSamples(n, capacity int) [][]adaptiveSample {
	samples := make([][]adaptiveSample, n)
	for i := range samples {
		samples[i] = make([]adaptiveSample, 0, capacity)
	}
	return samples
}

func (a *adaptiveUpstream) timeout() time.Duration {
	return time.Duration(a.opts.timeoutMs) * time.Millisecond
}

func (a *adaptiveUpstream) label(i int) string {
	if i >= 0 && i < len(a.opts.names) && a.opts.names[i] != "" {
		return a.opts.names[i]
	}
	return fmt.Sprintf("member-%d", i)
}

// buildRacing 按原有 racingUpstream 方案构造竞速实例。
func (a *adaptiveUpstream) buildRacing(members []racingMember) *racingUpstream {
	r := newRacing(members, a.opts.weighted, a.opts.window)
	if a.opts.breakerFailThreshold > 0 {
		r.breaker = newBreaker(len(members), a.opts.breakerFailThreshold, a.opts.breakerCooldown, a.opts.logger)
	}
	return r
}

// startRoundLocked 重置状态开始新一轮测量。调用方需持有 a.mu。
func (a *adaptiveUpstream) startRoundLocked() {
	a.measuring = true
	a.round++
	a.samples = allocAdaptiveSamples(len(a.members), a.opts.sampleRequests)
	a.evalTimerSet = false
	a.selected = nil
	a.lockedUntil = time.Time{}
	a.lockedRacing = nil
}

func (a *adaptiveUpstream) Address() string { return "" }

func (a *adaptiveUpstream) Close() error {
	var firstErr error
	for _, m := range a.members {
		if err := m.upstream.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func (a *adaptiveUpstream) Exchange(req *dns.Msg) (*dns.Msg, error) {
	a.mu.Lock()
	now := time.Now()
	if !a.measuring && !now.Before(a.lockedUntil) {
		a.startRoundLocked()
		if a.logger != nil {
			a.logger.Info("自适应选路：锁定到期，开始新一轮测量",
				"round", a.round,
				"sample_requests", a.opts.sampleRequests,
			)
		}
	}
	var racer *racingUpstream
	if a.measuring {
		racer = a.fullRacing
	} else {
		racer = a.lockedRacing
	}
	a.mu.Unlock()

	if racer == nil {
		return nil, upstream.ErrNoUpstreams
	}
	return racer.Exchange(req)
}

// beginMeasuredAttempt 返回调用时刻的测量轮次；若已不在测量轮则 active=false。
func (a *adaptiveUpstream) beginMeasuredAttempt() (round uint64, active bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.round, a.measuring
}

// recordAttempt 记录测量轮中某个成员一次尝试的结果。
// 失败/超时按 timeoutMs 作为惩罚样本；每个成员最多收集 sampleRequests 个样本，
// 全部成员收满后立即评估；若某成员因熔断排除或长时间未返回，则在首个成员收满后
// 最多再等 timeoutMs+100ms 强制评估（缺少样本的成员按 timeoutMs 惩罚）。
func (a *adaptiveUpstream) recordAttempt(round uint64, idx int, elapsed time.Duration, ok bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if !a.measuring || a.round != round {
		return
	}
	if idx < 0 || idx >= len(a.members) || idx >= len(a.samples) {
		return
	}
	if len(a.samples[idx]) >= a.opts.sampleRequests {
		return
	}

	ms := float64(elapsed) / float64(time.Millisecond)
	if !ok {
		ms = float64(a.opts.timeoutMs)
	}
	a.samples[idx] = append(a.samples[idx], adaptiveSample{ms: ms, ok: ok})

	if a.allSamplesFullLocked() {
		a.evaluateLocked(time.Now())
		return
	}
	if !a.evalTimerSet && len(a.samples[idx]) >= a.opts.sampleRequests {
		a.evalTimerSet = true
		roundCopy := a.round
		delay := a.timeout() + 100*time.Millisecond
		time.AfterFunc(delay, func() {
			a.mu.Lock()
			defer a.mu.Unlock()
			if a.measuring && a.round == roundCopy {
				a.evaluateLocked(time.Now())
			}
		})
	}
}

func (a *adaptiveUpstream) allSamplesFullLocked() bool {
	for i := 0; i < len(a.members); i++ {
		if i >= len(a.samples) || len(a.samples[i]) < a.opts.sampleRequests {
			return false
		}
	}
	return true
}

type adaptiveStatEntry struct {
	idx       int
	stat      float64
	successes int
	failures  int
}

func (a *adaptiveUpstream) evaluateLocked(now time.Time) {
	entries := make([]adaptiveStatEntry, 0, len(a.members))
	for i := 0; i < len(a.members); i++ {
		vals := make([]float64, 0, len(a.samples[i]))
		succ, fail := 0, 0
		for _, s := range a.samples[i] {
			vals = append(vals, s.ms)
			if s.ok {
				succ++
			} else {
				fail++
			}
		}
		// 缺失的样本（被熔断排除、或强制评估时尚未完成）按超时惩罚补齐，
		// 避免只有少量成功样本的上游显得很快而被误选。
		missing := a.opts.sampleRequests - len(a.samples[i])
		for k := 0; k < missing; k++ {
			vals = append(vals, float64(a.opts.timeoutMs))
			fail++
		}
		if len(vals) == 0 {
			// 本轮没有样本（例如被熔断排除）：按超时惩罚。
			vals = []float64{float64(a.opts.timeoutMs)}
		}
		entries = append(entries, adaptiveStatEntry{
			idx:       i,
			stat:      computeAdaptiveStat(vals, a.opts.stat),
			successes: succ,
			failures:  fail,
		})
	}

	minStat := entries[0].stat
	for _, e := range entries[1:] {
		if e.stat < minStat {
			minStat = e.stat
		}
	}
	allowed := minStat + float64(a.opts.graceMs)

	sort.SliceStable(entries, func(i, j int) bool {
		if entries[i].stat != entries[j].stat {
			return entries[i].stat < entries[j].stat
		}
		return entries[i].idx < entries[j].idx
	})

	weights := make([]int, len(a.members))
	for i := range a.members {
		weights[i] = a.members[i].weight
	}
	selected := selectAdaptive(entries, weights, a.opts.graceMs, a.opts.bucketMs, a.opts.keep)
	if len(selected) == 0 {
		selected = append(selected, entries[0].idx)
	}

	// 用选中的原始成员构造锁定阶段的原有竞速实例（不带 timed 包装）。
	lockedMembers := make([]racingMember, 0, len(selected))
	for _, idx := range selected {
		lockedMembers = append(lockedMembers, a.members[idx])
	}
	lockedRacing := a.buildRacing(lockedMembers)

	a.round++
	a.measuring = false
	a.selected = selected
	a.lockedUntil = now.Add(time.Duration(a.opts.lockMinutes) * time.Minute)
	a.samples = nil
	a.evalTimerSet = false
	a.lockedRacing = lockedRacing

	if a.logger != nil {
		selectedLabels := make([]string, 0, len(selected))
		selectedSet := make(map[int]struct{}, len(selected))
		for _, idx := range selected {
			selectedSet[idx] = struct{}{}
			selectedLabels = append(selectedLabels, a.label(idx))
		}
		var b strings.Builder
		for i, e := range entries {
			if i > 0 {
				b.WriteString(", ")
			}
			mark := ""
			if _, ok := selectedSet[e.idx]; ok {
				mark = "*"
			}
			fmt.Fprintf(&b, "%s%s=%.1fms(ok=%d,fail=%d)", mark, a.label(e.idx), e.stat, e.successes, e.failures)
		}
		a.logger.Info("自适应选路完成",
			"stat", a.opts.stat,
			"fastest_ms", minStat,
			"grace_ms", float64(a.opts.graceMs),
			"allowed_ms", allowed,
			"bucket_ms", float64(a.opts.bucketMs),
			"kept", len(selected),
			"selected", selectedLabels,
			"all", b.String(),
			"locked_until", a.lockedUntil,
		)
	}
}

// selectAdaptive 按自适应规则从上传统计条目中选出最终保留的上游下标：
//  1. 允许耗时 allowed = 最快统计值 + graceMs，仅保留统计值 <= allowed 的条目；
//  2. 对保留条目按统计值升序分组：以当前最小耗时为起点 x，所有统计值 <= x+bucketMs
//     的条目归入同一并列组，然后从下一个未分组的最小值开始下一组；
//  3. 按组从低到高累积整组成员，直到已包含成员数 >= keep（不足则取全部）；
//  4. 将累积成员按权重降序排序（权重相同按统计值升序、再按下标升序），取前 keep 个。
//
// 返回的每个下标对应 entries[idx].idx（即成员下标）。
func selectAdaptive(entries []adaptiveStatEntry, weights []int, graceMs, bucketMs, keep int) []int {
	if len(entries) == 0 {
		return nil
	}
	if keep <= 0 {
		keep = 1
	}
	if bucketMs < 0 {
		bucketMs = 0
	}

	sorted := make([]adaptiveStatEntry, len(entries))
	copy(sorted, entries)
	sort.SliceStable(sorted, func(i, j int) bool {
		if sorted[i].stat != sorted[j].stat {
			return sorted[i].stat < sorted[j].stat
		}
		return sorted[i].idx < sorted[j].idx
	})

	minStat := sorted[0].stat
	allowed := minStat + float64(graceMs)
	filtered := make([]adaptiveStatEntry, 0, len(sorted))
	for _, e := range sorted {
		if e.stat <= allowed+1e-9 {
			filtered = append(filtered, e)
		}
	}
	if len(filtered) == 0 {
		filtered = append(filtered, sorted[0])
	}

	// 按耗时窗口分组（以组内最小耗时为起点），累积整组直到覆盖 keep 个成员。
	pool := make([]adaptiveStatEntry, 0, len(filtered))
	for i := 0; i < len(filtered); {
		anchor := filtered[i].stat
		upper := anchor + float64(bucketMs)
		j := i
		for j < len(filtered) && filtered[j].stat <= upper+1e-9 {
			j++
		}
		pool = append(pool, filtered[i:j]...)
		i = j
		if len(pool) >= keep {
			break
		}
	}

	weightOf := func(idx int) int {
		if idx >= 0 && idx < len(weights) {
			return weights[idx]
		}
		return 1
	}
	sort.SliceStable(pool, func(i, j int) bool {
		wi, wj := weightOf(pool[i].idx), weightOf(pool[j].idx)
		if wi != wj {
			return wi > wj
		}
		if pool[i].stat != pool[j].stat {
			return pool[i].stat < pool[j].stat
		}
		return pool[i].idx < pool[j].idx
	})

	n := keep
	if n > len(pool) {
		n = len(pool)
	}
	selected := make([]int, 0, n)
	for _, e := range pool[:n] {
		selected = append(selected, e.idx)
	}
	return selected
}

// computeAdaptiveStat 计算一组耗时样本（毫秒）的统计量。
func computeAdaptiveStat(vals []float64, stat string) float64 {
	if len(vals) == 0 {
		return 0
	}
	sorted := make([]float64, len(vals))
	copy(sorted, vals)
	sort.Float64s(sorted)

	switch stat {
	case "mean":
		var sum float64
		for _, v := range sorted {
			sum += v
		}
		return sum / float64(len(sorted))
	case "median":
		n := len(sorted)
		if n%2 == 1 {
			return sorted[n/2]
		}
		return (sorted[n/2-1] + sorted[n/2]) / 2
	case "trimmed_mean":
		n := len(sorted)
		trim := n / 10
		if trim*2 >= n {
			trim = 0
		}
		sl := sorted[trim : n-trim]
		var sum float64
		for _, v := range sl {
			sum += v
		}
		return sum / float64(len(sl))
	default:
		var sum float64
		for _, v := range sorted {
			sum += v
		}
		return sum / float64(len(sorted))
	}
}

// timedUpstream 包在测量轮成员外，记录每次实际竞速尝试的耗时；并给单次尝试
// 施加 adaptive_timeout_ms 超时，保证黑洞上游也能按超时值计入惩罚样本。
type timedUpstream struct {
	owner *adaptiveUpstream
	idx   int
	inner upstream.Upstream
}

func (t *timedUpstream) Exchange(req *dns.Msg) (*dns.Msg, error) {
	round, active := t.owner.beginMeasuredAttempt()
	if !active {
		return t.inner.Exchange(req)
	}

	start := time.Now()
	type result struct {
		resp *dns.Msg
		err  error
	}
	ch := make(chan result, 1)
	go func() {
		resp, err := t.inner.Exchange(req)
		ch <- result{resp: resp, err: err}
	}()

	timer := time.NewTimer(t.owner.timeout())
	defer timer.Stop()

	select {
	case r := <-ch:
		elapsed := time.Since(start)
		ok := r.err == nil && r.resp != nil
		t.owner.recordAttempt(round, t.idx, elapsed, ok)
		return r.resp, r.err
	case <-timer.C:
		t.owner.recordAttempt(round, t.idx, t.owner.timeout(), false)
		return nil, errUpstreamTimeout
	}
}

func (t *timedUpstream) Address() string { return t.inner.Address() }
func (t *timedUpstream) Close() error    { return nil }
