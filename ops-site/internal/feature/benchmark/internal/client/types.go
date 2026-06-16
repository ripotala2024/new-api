package client

type Usage struct {
	Prompt              int
	Completion          int
	CacheReadTokens     int
	CacheCreationTokens int
	ReasoningTokens     int
	Total               int
}

type ErrorKind string

const (
	KindOK        ErrorKind = "ok"
	KindTimeout   ErrorKind = "timeout"
	KindRateLimit ErrorKind = "rate_limit"
	KindAuth      ErrorKind = "auth"
	Kind4xx       ErrorKind = "4xx"
	Kind5xx       ErrorKind = "5xx"
	KindNetwork   ErrorKind = "network"
	KindParse     ErrorKind = "parse"
	KindCanceled  ErrorKind = "canceled" // ctx 被主动取消（用户停止 / 调度回收），不计为失败
	KindUnknown   ErrorKind = "unknown"
)

type Result struct {
	StatusCode int
	Usage      Usage
	Estimated  bool
	ErrorKind  ErrorKind
	ErrorMsg   string
}

type ChatRequest struct {
	Model       string
	System      string
	User        string
	MaxTokens   int
	Temperature float64
	Stream      bool
}
