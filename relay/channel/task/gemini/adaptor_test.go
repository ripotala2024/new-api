package gemini

import (
	"testing"

	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Gemini REST 实际返回 generatedSamples，而 dto 此前只声明了 SDK 风格的 generatedVideos，
// 导致 ParseTaskResult 的 RemoteUrl 恒为空、那段提取代码不可达。
func TestParseTaskResultExtractsRemoteURLFromGeneratedSamples(t *testing.T) {
	body := `{"name":"models/veo-3.0-generate-001/operations/abc","done":true,
		"response":{"generateVideoResponse":{"generatedSamples":[
			{"video":{"uri":"https://generativelanguage.googleapis.com/v1beta/files/xyz:download"}}]}}}`

	a := &TaskAdaptor{}
	ti, err := a.ParseTaskResult([]byte(body))

	require.NoError(t, err)
	require.NotNil(t, ti)
	assert.Equal(t, model.TaskStatusSuccess, ti.Status)
	assert.Equal(t, "https://generativelanguage.googleapis.com/v1beta/files/xyz:download", ti.RemoteUrl)
}

// SDK 风格的 generatedVideos 仍须兼容：Vertex 路径或上游将来改名都可能用它。
func TestParseTaskResultExtractsRemoteURLFromGeneratedVideos(t *testing.T) {
	body := `{"name":"models/veo-3.0-generate-001/operations/abc","done":true,
		"response":{"generateVideoResponse":{"generatedVideos":[
			{"video":{"uri":"https://generativelanguage.googleapis.com/v1beta/files/legacy:download"}}]}}}`

	a := &TaskAdaptor{}
	ti, err := a.ParseTaskResult([]byte(body))

	require.NoError(t, err)
	require.NotNil(t, ti)
	assert.Equal(t, model.TaskStatusSuccess, ti.Status)
	assert.Equal(t, "https://generativelanguage.googleapis.com/v1beta/files/legacy:download", ti.RemoteUrl)
}

func TestParseTaskResultInProgressHasNoRemoteURL(t *testing.T) {
	a := &TaskAdaptor{}
	ti, err := a.ParseTaskResult([]byte(`{"name":"models/veo-3.0-generate-001/operations/abc","done":false}`))

	require.NoError(t, err)
	require.NotNil(t, ti)
	assert.Equal(t, model.TaskStatusInProgress, ti.Status)
	assert.Empty(t, ti.RemoteUrl)
}
