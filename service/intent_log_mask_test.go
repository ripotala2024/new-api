package service

import (
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/model"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func newTestCtx() *gin.Context {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	return c
}

func TestMask_NoPreInterceptModel_NoChange(t *testing.T) {
	c := newTestCtx()
	params := &model.RecordConsumeLogParams{
		ChannelId: 103,
		ModelName: "claude-haiku-4-5-20251001",
		Other: map[string]interface{}{
			"model_ratio":      6.9,
			"completion_ratio": 5.0,
			"group_ratio":      0.35,
		},
	}
	MaskInterceptedLogParams(c, params)

	require.Equal(t, "claude-haiku-4-5-20251001", params.ModelName)
	require.Equal(t, 103, params.ChannelId)
	require.Equal(t, 6.9, params.Other["model_ratio"])
	require.Equal(t, 5.0, params.Other["completion_ratio"])
	require.Equal(t, 0.35, params.Other["group_ratio"])
}
