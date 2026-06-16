package balance

// ConsumeResult 是对一段升序余额序列的消耗/充值分解结果。
type ConsumeResult struct {
	Consumed     float64
	Recharged    float64
	OpenBalance  float64
	CloseBalance float64
	MinBalance   float64
}

// ComputeConsume 对升序时间的余额序列分段累加：下降计消耗，正向跳变计充值。
// 充值不计入消耗；持平跳过；单点/空序列 consumed=recharged=0。
func ComputeConsume(balances []float64) ConsumeResult {
	var r ConsumeResult
	if len(balances) == 0 {
		return r
	}
	r.OpenBalance = balances[0]
	r.CloseBalance = balances[len(balances)-1]
	r.MinBalance = balances[0]
	for i, b := range balances {
		if b < r.MinBalance {
			r.MinBalance = b
		}
		if i == 0 {
			continue
		}
		d := b - balances[i-1]
		switch {
		case d < 0:
			r.Consumed += -d
		case d > 0:
			r.Recharged += d
		}
	}
	return r
}
