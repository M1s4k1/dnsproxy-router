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
