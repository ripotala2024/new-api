package providerclient

// BalanceResult 余额查询结果
type BalanceResult struct {
	Quota     float64 // 总配额
	UsedQuota float64 // 已使用配额
	Balance   float64 // 可用余额
	Currency  string  // 币种
	Source    string  // 数据来源标记: new-api | sub2api | unsupported
	Error     error   // 查询错误
}
