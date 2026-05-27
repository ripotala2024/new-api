package prompts

import (
	"sync"

	"github.com/tiktoken-go/tokenizer"
)

var (
	encOnce sync.Once
	encVal  tokenizer.Codec
	encErr  error
)

func encoder() (tokenizer.Codec, error) {
	encOnce.Do(func() {
		encVal, encErr = tokenizer.Get(tokenizer.Cl100kBase)
	})
	return encVal, encErr
}

// EstimateTokens 用 cl100k_base 估算 token 数；失败时退化为 字符数/4 的近似。
func EstimateTokens(s string) int {
	enc, err := encoder()
	if err != nil {
		return len(s) / 4
	}
	ids, _, err := enc.Encode(s)
	if err != nil {
		return len(s) / 4
	}
	return len(ids)
}
