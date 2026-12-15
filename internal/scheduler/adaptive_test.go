package scheduler

import (
	"testing"
	"time"

	"github.com/miekg/dns"
)

func TestComputeAdaptiveStat(t *testing.T) {
	vals := []float64{10, 20, 30, 40, 50}
	if got := computeAdaptiveStat(vals, "mean"); got != 30 {
		t.Fatalf("mean = %v, want 30", got)
	}
	if got := computeAdaptiveStat(vals, "median"); got != 30 {
		t.Fatalf("median = %v, want 30", got)
	}
	if got := computeAdaptiveStat([]float64{1, 2, 3, 4}, "median"); got != 2.5 {
		t.Fatalf("median even = %v, want 2.5", got)
	}
	vals10 := []float64{1, 2, 3, 4, 5, 6, 7, 8, 9, 100}
	if got := computeAdaptiveStat(vals10, "trimmed_mean"); got != 5.5 {
		t.Fatalf("trimmed_mean = %v, want 5.5", got)
	}
}

func adaptiveChosenID(t *testing.T, a *adaptiveUpstream) string {
	t.Helper()
	resp, err := a.Exchange(question())
	if err != nil {
		t.Fatalf("Exchange 失败: %v", err)
	}
	for _, rr := range resp.Answer {
		if txt, ok := rr.(*dns.TXT); ok {
			return txt.Txt[0]
		}
	}
	t.Fatalf("响应未携带 id 标记")
	return ""
}

func waitAdaptive(t *testing.T, timeout time.Duration, fn func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if fn() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("等待条件超时")
}

func newTestAdaptive(ups []*countingUpstream, names []string, opts adaptiveOpts) *adaptiveUpstream {
	members := make([]racingMember, 0, len(ups))
	for _, u := range ups {
		members = append(members, racingMember{weight: 1, upstream: u})
	}
	opts.names = names
	return newAdaptiveUpstream(members, opts)
}

// TestAdaptiveMeasureSelectAndLock 验证：测量轮所有成员都被调用并记录耗时，
// 评估后按 keep 锁定到最快成员，锁定期只调用选中成员，到期后重新测量。
func TestAdaptiveMeasureSelectAndLock(t *testing.T) {
	fast := &countingUpstream{id: "fast", delay: 5 * time.Millisecond}
	mid := &countingUpstream{id: "mid", delay: 50 * time.Millisecond}
	slow := &countingUpstream{id: "slow", delay: 200 * time.Millisecond}

	a := newTestAdaptive(
		[]*countingUpstream{fast, mid, slow},
		[]string{"fast", "mid", "slow"},
		adaptiveOpts{
			sampleRequests: 3,
			graceMs:        80,
			keep:           1,
			lockMinutes:    60,
			stat:           "median",
			timeoutMs:      1000,
		},
	)
	defer a.Close()

	for i := 0; i < 3; i++ {
		if got := adaptiveChosenID(t, a); got != "fast" {
			t.Fatalf("第 %d 次应选 fastest 方案的 fast，得到 %q", i+1, got)
		}
	}

	waitAdaptive(t, 3*time.Second, func() bool {
		a.mu.Lock()
		defer a.mu.Unlock()
		return !a.measuring
	})

	if fast.calls.Load() != 3 || mid.calls.Load() != 3 || slow.calls.Load() != 3 {
		t.Fatalf("测量轮各成员应调用 3 次，实际 fast=%d mid=%d slow=%d",
			fast.calls.Load(), mid.calls.Load(), slow.calls.Load())
	}

	a.mu.Lock()
	selected := append([]int(nil), a.selected...)
	a.mu.Unlock()
	if len(selected) != 1 || selected[0] != 0 {
		t.Fatalf("selected=%v，期望只保留 fast(0)", selected)
	}

	// 锁定阶段：只允许选中成员参与原有竞速，其余成员不再被调用。
	for i := 0; i < 2; i++ {
		if got := adaptiveChosenID(t, a); got != "fast" {
			t.Fatalf("锁定阶段应命中 fast，得到 %q", got)
		}
	}
	time.Sleep(100 * time.Millisecond)
	if fast.calls.Load() != 5 || mid.calls.Load() != 3 || slow.calls.Load() != 3 {
		t.Fatalf("锁定阶段调用次数异常：fast=%d mid=%d slow=%d",
			fast.calls.Load(), mid.calls.Load(), slow.calls.Load())
	}

	// 锁定到期：下一条查询触发新一轮测量，全部成员再次参与。
	a.mu.Lock()
	a.lockedUntil = time.Now().Add(-time.Second)
	a.mu.Unlock()

	if got := adaptiveChosenID(t, a); got != "fast" {
		t.Fatalf("到期后的查询应正常返回 fast，得到 %q", got)
	}
	a.mu.Lock()
	measuring := a.measuring
	a.mu.Unlock()
	if !measuring {
		t.Fatal("锁定到期后应回到测量轮")
	}
	waitAdaptive(t, 2*time.Second, func() bool {
		return fast.calls.Load() == 6 && mid.calls.Load() == 4 && slow.calls.Load() == 4
	})
}

// TestAdaptiveGraceFilterAndKeep 验证 grace_ms 过滤 + 保留数量上限：
// 最快 ~5ms、第二 ~20ms、第三 ~200ms，grace=80ms、keep=3，则前两个达标被保留，第三被过滤。
func TestAdaptiveGraceFilterAndKeep(t *testing.T) {
	fast := &countingUpstream{id: "fast", delay: 5 * time.Millisecond}
	mid := &countingUpstream{id: "mid", delay: 20 * time.Millisecond}
	slow := &countingUpstream{id: "slow", delay: 200 * time.Millisecond}

	a := newTestAdaptive(
		[]*countingUpstream{fast, mid, slow},
		[]string{"fast", "mid", "slow"},
		adaptiveOpts{
			sampleRequests: 2,
			graceMs:        80,
			keep:           3,
			lockMinutes:    60,
			stat:           "median",
			timeoutMs:      1000,
		},
	)
	defer a.Close()

	for i := 0; i < 2; i++ {
		_ = adaptiveChosenID(t, a)
	}
	waitAdaptive(t, 3*time.Second, func() bool {
		a.mu.Lock()
		defer a.mu.Unlock()
		return !a.measuring
	})

	a.mu.Lock()
	selected := append([]int(nil), a.selected...)
	a.mu.Unlock()
	if len(selected) != 2 || selected[0] != 0 || selected[1] != 1 {
		t.Fatalf("selected=%v，期望保留 fast(0) 与 mid(1)", selected)
	}
	if slow.calls.Load() != 2 {
		t.Fatalf("slow 测量轮应被调用 2 次，实际 %d", slow.calls.Load())
	}
}

// TestAdaptiveFailurePenalty 验证失败上游按 timeout_ms 惩罚并被排除。
func TestAdaptiveFailurePenalty(t *testing.T) {
	good := &countingUpstream{id: "good", delay: 5 * time.Millisecond}
	bad := &countingUpstream{id: "bad", fail: true}

	a := newTestAdaptive(
		[]*countingUpstream{good, bad},
		[]string{"good", "bad"},
		adaptiveOpts{
			sampleRequests: 2,
			graceMs:        50,
			keep:           2,
			lockMinutes:    60,
			stat:           "median",
			timeoutMs:      300,
		},
	)
	defer a.Close()

	for i := 0; i < 2; i++ {
		if got := adaptiveChosenID(t, a); got != "good" {
			t.Fatalf("应选 good，得到 %q", got)
		}
	}
	waitAdaptive(t, 2*time.Second, func() bool {
		a.mu.Lock()
		defer a.mu.Unlock()
		return !a.measuring
	})

	a.mu.Lock()
	selected := append([]int(nil), a.selected...)
	a.mu.Unlock()
	if len(selected) != 1 || selected[0] != 0 {
		t.Fatalf("失败上游应按 timeout_ms 惩罚被排除，selected=%v", selected)
	}
	if bad.calls.Load() != 2 {
		t.Fatalf("bad 测量轮应被调用 2 次，实际 %d", bad.calls.Load())
	}
}

// TestAdaptiveTimeoutPenalty 验证超时上游按 timeout_ms 惩罚且不会卡住评估。
func TestAdaptiveTimeoutPenalty(t *testing.T) {
	fast := &countingUpstream{id: "fast", delay: 5 * time.Millisecond}
	hang := &countingUpstream{id: "hang", delay: 2 * time.Second}

	a := newTestAdaptive(
		[]*countingUpstream{fast, hang},
		[]string{"fast", "hang"},
		adaptiveOpts{
			sampleRequests: 2,
			graceMs:        50,
			keep:           2,
			lockMinutes:    60,
			stat:           "median",
			timeoutMs:      100,
		},
	)
	defer a.Close()

	start := time.Now()
	for i := 0; i < 2; i++ {
		if got := adaptiveChosenID(t, a); got != "fast" {
			t.Fatalf("应选 fast，得到 %q", got)
		}
	}
	waitAdaptive(t, time.Second, func() bool {
		a.mu.Lock()
		defer a.mu.Unlock()
		return !a.measuring
	})
	if elapsed := time.Since(start); elapsed > 800*time.Millisecond {
		t.Fatalf("超时惩罚应让评估在 timeout 附近完成，实际耗时 %v", elapsed)
	}

	a.mu.Lock()
	selected := append([]int(nil), a.selected...)
	a.mu.Unlock()
	if len(selected) != 1 || selected[0] != 0 {
		t.Fatalf("超时上游应被排除，selected=%v", selected)
	}
	if hang.calls.Load() != 2 {
		t.Fatalf("hang 测量轮应被调用 2 次，实际 %d", hang.calls.Load())
	}
}

// TestSelectAdaptiveBucketsAndWeights 验证新筛选逻辑：
// 耗时 3,5,12,16,21,34ms，bucket=5ms，分组 [3,5] [12,16] [21] [34]；
// keep=3 时取前两组 [3,5]+[12,16]，再按权重排序取前 3。
func TestSelectAdaptiveBucketsAndWeights(t *testing.T) {
	stats := []float64{3, 5, 12, 16, 21, 34}
	entries := make([]adaptiveStatEntry, len(stats))
	for i, s := range stats {
		entries[i] = adaptiveStatEntry{idx: i, stat: s}
	}
	weights := []int{1, 2, 3, 4, 5, 6}

	got := selectAdaptive(entries, weights, 100, 5, 3)
	want := []int{3, 2, 1} // 16(w4), 12(w3), 5(w2)
	if len(got) != len(want) {
		t.Fatalf("keep=3 selected=%v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("keep=3 selected=%v, want %v", got, want)
		}
	}

	got = selectAdaptive(entries, weights, 100, 5, 4) // [3,5]+[12,16] 全取，按权重 16,12,5,3
	want = []int{3, 2, 1, 0}
	for i := range want {
		if i >= len(got) || got[i] != want[i] {
			t.Fatalf("keep=4 selected=%v, want %v", got, want)
		}
	}

	got = selectAdaptive(entries, weights, 100, 5, 5) // 追加 [21] 组
	want = []int{4, 3, 2, 1, 0}
	for i := range want {
		if i >= len(got) || got[i] != want[i] {
			t.Fatalf("keep=5 selected=%v, want %v", got, want)
		}
	}

	// grace 过滤：allowed=3+10=13，只留 [3,5,12]；首组 [3,5] 已有 2 个 >= keep=1，
	// 池为 [3(w1),5(w2)]，按权重选 5ms（idx 1）即使它比 3ms 慢。
	got = selectAdaptive(entries, weights, 10, 5, 1)
	want = []int{1}
	if len(got) != len(want) || got[0] != want[0] {
		t.Fatalf("grace+bucket selected=%v, want %v", got, want)
	}

	// 边界包含：anchor 3 + bucket 5 = 8，8ms 应归入 [3,8] 同组。
	// 给 8ms 更高权重且 keep=1：若 8ms 在首组内则按权重选中 idx=1，
	// 若边界为开区间（8ms 落到下一组）则首组只有 3ms，结果会是 idx=0。
	boundary := []adaptiveStatEntry{
		{idx: 0, stat: 3},
		{idx: 1, stat: 8},
	}
	got = selectAdaptive(boundary, []int{1, 10}, 100, 5, 1)
	if len(got) != 1 || got[0] != 1 {
		t.Fatalf("boundary selected=%v, want [1] (8ms 应包含在首组内)", got)
	}
}
