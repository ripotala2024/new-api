package balance

import "testing"

func TestComputeConsume_GoldenCases(t *testing.T) {
	cases := []struct {
		name      string
		balances  []float64
		consumed  float64
		recharged float64
		minBal    float64
	}{
		{"空序列", nil, 0, 0, 0},
		{"单点", []float64{100}, 0, 0, 100},
		{"纯下降", []float64{100, 80, 50}, 50, 0, 50},
		{"纯充值", []float64{50, 100, 150}, 0, 100, 50},
		{"先消耗后充值", []float64{100, 60, 90}, 40, 30, 60},
		{"充值跳变中段", []float64{100, 70, 200, 150}, 80, 130, 70},
		{"持平段", []float64{100, 100, 80, 80}, 20, 0, 80},
		{"先充后耗回落", []float64{20, 120, 30}, 90, 100, 20},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := ComputeConsume(c.balances)
			if r.Consumed != c.consumed {
				t.Errorf("consumed: want %v got %v", c.consumed, r.Consumed)
			}
			if r.Recharged != c.recharged {
				t.Errorf("recharged: want %v got %v", c.recharged, r.Recharged)
			}
			if len(c.balances) > 0 && r.MinBalance != c.minBal {
				t.Errorf("minBalance: want %v got %v", c.minBal, r.MinBalance)
			}
		})
	}
}
