package scheduler

import (
	"context"
	"testing"

	"dnsproxy-router/internal/config"
)

func TestProbeModeHonorsContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	u := &countingUpstream{id: "probe"}
	s := &Scheduler{
		cfg:      config.Config{ProbeCount: 5},
		probeMsg: newProbeMsg("example.com."),
	}
	if _, err := s.probeMode(ctx, u); err == nil {
		t.Fatal("已取消的 context 应返回错误")
	}
	if u.calls.Load() != 0 {
		t.Fatalf("已取消的 context 不应发起探测，实际调用 %d 次", u.calls.Load())
	}
}
