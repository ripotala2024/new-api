package logdegrade

import "testing"

func p(id int64, success bool) Probe { return Probe{ID: id, TS: id * 100, Success: success} }

func TestEvaluateConsecutiveFail(t *testing.T) {
	rule := Rule{ID: 1, Name: "R1", Type: TypeConsecutiveFail, FailCount: 3, Action: ActionDisable}

	t.Run("最近3条全失败_命中", func(t *testing.T) {
		// 倒序：最新在前
		probes := []Probe{p(10, false), p(9, false), p(8, false), p(7, true)}
		hit, err := EvaluateConsecutiveFail(rule, 100, probes)
		if err != nil {
			t.Fatal(err)
		}
		if hit == nil {
			t.Fatal("want hit")
		}
		if hit.ActualValue != 3 || hit.Threshold != 3 || len(hit.ProbeIDs) != 3 {
			t.Fatalf("hit detail mismatch: %+v", hit)
		}
	})

	t.Run("最近3条含成功_不命中", func(t *testing.T) {
		probes := []Probe{p(10, false), p(9, true), p(8, false), p(7, false)}
		hit, _ := EvaluateConsecutiveFail(rule, 100, probes)
		if hit != nil {
			t.Fatalf("want no hit, got %+v", hit)
		}
	})

	t.Run("记录不足_不命中", func(t *testing.T) {
		probes := []Probe{p(10, false), p(9, false)}
		hit, _ := EvaluateConsecutiveFail(rule, 100, probes)
		if hit != nil {
			t.Fatal("want no hit on insufficient records")
		}
	})

	t.Run("只看最近N条_第4条失败不影响", func(t *testing.T) {
		// 最近3条全失败即命中，更早的成功无关
		probes := []Probe{p(10, false), p(9, false), p(8, false), p(7, true), p(6, true)}
		hit, _ := EvaluateConsecutiveFail(rule, 100, probes)
		if hit == nil {
			t.Fatal("want hit")
		}
	})

	t.Run("非法fail_count_报错", func(t *testing.T) {
		bad := Rule{ID: 1, Type: TypeConsecutiveFail, FailCount: 0}
		if _, err := EvaluateConsecutiveFail(bad, 100, nil); err == nil {
			t.Fatal("want error on fail_count<=0")
		}
	})
}

func TestEvaluateWindowFailCount(t *testing.T) {
	rule := Rule{ID: 2, Name: "R2", Type: TypeWindowFailCount, WindowSec: 600, WindowCount: 5, Action: ActionAlert}

	t.Run("失败数达阈值_命中", func(t *testing.T) {
		probes := []Probe{p(1, false), p(2, false), p(3, false), p(4, false), p(5, false), p(6, true)}
		hit, err := EvaluateWindowFailCount(rule, 100, probes, 1000)
		if err != nil {
			t.Fatal(err)
		}
		if hit == nil || hit.ActualValue != 5 || hit.WindowStart != 1000 {
			t.Fatalf("want hit with 5 fails, got %+v", hit)
		}
	})

	t.Run("失败数超阈值_命中", func(t *testing.T) {
		probes := []Probe{p(1, false), p(2, false), p(3, false), p(4, false), p(5, false), p(6, false)}
		hit, _ := EvaluateWindowFailCount(rule, 100, probes, 1000)
		if hit == nil || hit.ActualValue != 6 {
			t.Fatalf("want hit with 6 fails, got %+v", hit)
		}
	})

	t.Run("失败数不足_不命中", func(t *testing.T) {
		probes := []Probe{p(1, false), p(2, false), p(3, true)}
		hit, _ := EvaluateWindowFailCount(rule, 100, probes, 1000)
		if hit != nil {
			t.Fatalf("want no hit, got %+v", hit)
		}
	})

	t.Run("非法参数_报错", func(t *testing.T) {
		bad := Rule{ID: 2, Type: TypeWindowFailCount, WindowSec: 0, WindowCount: 5}
		if _, err := EvaluateWindowFailCount(bad, 100, nil, 0); err == nil {
			t.Fatal("want error")
		}
	})
}
