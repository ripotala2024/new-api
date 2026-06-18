package chquality

import "testing"

func TestChooseSource(t *testing.T) {
	now := int64(1_000_000_000)
	dailyRetainSec := int64(180 * 86400)
	cases := []struct {
		name       string
		from, to   int64
		wantSource string
	}{
		{"完全本地-今天", now - 3600, now, sourceLocal},
		{"完全本地-150天前", now - 150*86400, now - 149*86400, sourceLocal},
		{"超期-200天前", now - 200*86400, now - 199*86400, sourceRemote},
		{"跨界-一半超期", now - 200*86400, now, sourceRemote},
		{"边界-恰好保留下界", now - dailyRetainSec, now, sourceLocal},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := chooseSource(c.from, c.to, now, dailyRetainSec)
			if got != c.wantSource {
				t.Fatalf("from=%d to=%d 期望 %s 得 %s", c.from, c.to, c.wantSource, got)
			}
		})
	}
}

func TestErrorRate(t *testing.T) {
	if r := errorRate(50, 1000); r < 0.047 || r > 0.048 { // 50/(1000+50)
		t.Fatalf("errorRate 错误: %v", r)
	}
	if r := errorRate(0, 0); r != 0 { // 分母 0 → 0
		t.Fatalf("零调用应为 0, 得 %v", r)
	}
}
