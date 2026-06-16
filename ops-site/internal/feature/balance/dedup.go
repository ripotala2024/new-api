package balance

import "fmt"

const (
	// StateOK 余额非告警态。
	StateOK = "ok"
	// StateBelow 余额跌破阈值告警态。
	StateBelow = "below"
)

// StateOf 二态判定。对照 _legacy >= 语义：balance >= threshold（且 threshold>0）为非告警。
// threshold<=0 视为未配置阈值，恒为 ok。
func StateOf(balance, threshold float64) string {
	if threshold <= 0 {
		return StateOK
	}
	if balance < threshold {
		return StateBelow
	}
	return StateOK
}

// ShouldAlert 对照 _legacy checkAndAlert 状态跳变：仅"上次非 below 且本次 below"告警。
// prev 为空（无上次记录）时不告警（对照 legacy: 取不到上次记录则 return）。
func ShouldAlert(prevState, curState string) bool {
	if prevState == "" {
		return false
	}
	return prevState != StateBelow && curState == StateBelow
}

// DedupKey 与 _legacy 一致：balance:{id}:insufficient
func DedupKey(targetID int64) string {
	return fmt.Sprintf("balance:%d:insufficient", targetID)
}
