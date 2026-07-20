package model

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGetAllLogs_IpExactFilter(t *testing.T) {
	setupLogTestDB(t)
	require.NoError(t, createLog(&Log{UserId: 1, Type: LogTypeConsume, ModelName: "m", Ip: "1.2.3.4"}))
	require.NoError(t, createLog(&Log{UserId: 1, Type: LogTypeConsume, ModelName: "m", Ip: "5.6.7.8"}))
	require.NoError(t, createLog(&Log{UserId: 1, Type: LogTypeConsume, ModelName: "m", Ip: ""}))

	// ip 命中：只返回该 IP 一条。
	got, total, err := GetAllLogs(LogTypeConsume, 0, 0, "", "", "", 0, 100, 0, "", "", "", "", "1.2.3.4")
	require.NoError(t, err)
	assert.EqualValues(t, 1, total, "ip 精确过滤应只命中 1 条")
	require.Len(t, got, 1)
	assert.Equal(t, "1.2.3.4", got[0].Ip)

	// ip 为空：不过滤，返回全部 3 条。
	_, total, err = GetAllLogs(LogTypeConsume, 0, 0, "", "", "", 0, 100, 0, "", "", "", "", "")
	require.NoError(t, err)
	assert.EqualValues(t, 3, total, "ip 为空不应过滤")

	// ip 不存在：零命中。
	_, total, err = GetAllLogs(LogTypeConsume, 0, 0, "", "", "", 0, 100, 0, "", "", "", "", "9.9.9.9")
	require.NoError(t, err)
	assert.EqualValues(t, 0, total, "不存在的 ip 应零命中")
}

func TestGetAllLogsForExport_IpExactFilter(t *testing.T) {
	setupLogTestDB(t)
	require.NoError(t, createLog(&Log{UserId: 1, Type: LogTypeConsume, ModelName: "m", Ip: "1.2.3.4"}))
	require.NoError(t, createLog(&Log{UserId: 1, Type: LogTypeConsume, ModelName: "m", Ip: "5.6.7.8"}))

	got, err := GetAllLogsForExport(LogTypeConsume, 0, 0, "", "", "", 0, "", "", "", "1.2.3.4")
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, "1.2.3.4", got[0].Ip)

	got, err = GetAllLogsForExport(LogTypeConsume, 0, 0, "", "", "", 0, "", "", "", "")
	require.NoError(t, err)
	assert.Len(t, got, 2, "ip 为空不应过滤")
}
