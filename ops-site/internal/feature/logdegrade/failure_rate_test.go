package logdegrade

import (
	"testing"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/upstream"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEvaluateFailureRate(t *testing.T) {
	base := Rule{ID: 1, Name: "FR", Type: TypeFailureRate, WindowSec: 300,
		MinSamples: 20, FailRateBp: 3000, Action: ActionDisable}
	ec := func(code string, n int64) upstream.LogStatErrCode {
		return upstream.LogStatErrCode{Code: code, Count: n}
	}

	t.Run("样本不足_不命中", func(t *testing.T) {
		hit, err := EvaluateFailureRate(base, "cn", 12, FailureRateSample{Total: 10, Failed: 9})
		require.NoError(t, err)
		assert.Nil(t, hit)
	})
	t.Run("total为0_不命中防除零", func(t *testing.T) {
		hit, err := EvaluateFailureRate(base, "cn", 12, FailureRateSample{Total: 0, Failed: 0})
		require.NoError(t, err)
		assert.Nil(t, hit)
	})
	t.Run("失败率等于阈值_命中", func(t *testing.T) {
		// 30/100 = 3000bp，等于阈值
		hit, err := EvaluateFailureRate(base, "cn", 12, FailureRateSample{Total: 100, Failed: 30})
		require.NoError(t, err)
		require.NotNil(t, hit)
		assert.Equal(t, 3000, hit.ActualValue)
		assert.Equal(t, 3000, hit.Threshold)
		assert.Equal(t, int64(12), hit.ChannelID)
	})
	t.Run("失败率低于阈值_不命中", func(t *testing.T) {
		hit, err := EvaluateFailureRate(base, "cn", 12, FailureRateSample{Total: 100, Failed: 29})
		require.NoError(t, err)
		assert.Nil(t, hit)
	})
	t.Run("AND_率够码不够_不命中", func(t *testing.T) {
		r := base
		r.StatusCodes = "429"
		r.WindowCount = 10 // 需 429 累计≥10
		hit, err := EvaluateFailureRate(r, "cn", 12, FailureRateSample{
			Total: 100, Failed: 40, ErrorCodes: []upstream.LogStatErrCode{ec("429", 5), ec("500", 35)}})
		require.NoError(t, err)
		assert.Nil(t, hit)
	})
	t.Run("AND_率够码够_命中", func(t *testing.T) {
		r := base
		r.StatusCodes = "429,500-502"
		r.WindowCount = 10
		hit, err := EvaluateFailureRate(r, "cn", 12, FailureRateSample{
			Total: 100, Failed: 40, ErrorCodes: []upstream.LogStatErrCode{ec("429", 6), ec("500", 8)}})
		require.NoError(t, err)
		require.NotNil(t, hit)
	})
}
