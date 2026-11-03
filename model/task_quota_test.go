package model

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// 差额结算（service.RecalculateTaskQuota / RefundTaskQuota）在改完 task.Quota 后
// 需要把它单独落库：任务状态的落库发生在结算之前，结算时的赋值没有第二次写入机会。
//
// 只更新 quota 一列，不碰 status —— 否则会干扰 UpdateWithStatus 的 CAS 转态保护。
func TestPersistQuotaWritesOnlyQuotaColumn(t *testing.T) {
	truncateTables(t)

	task := &Task{
		TaskID:   "task_persist_quota",
		Status:   TaskStatusSuccess,
		Progress: "100%",
		Quota:    6250, // 预扣值
		Data:     json.RawMessage(`{}`),
	}
	insertTask(t, task)

	// 模拟结算：内存里改成实际额度，同时把 status 改成一个不该被写出去的值
	task.Quota = 25000
	task.Status = TaskStatusFailure

	require.NoError(t, task.PersistQuota())

	var reloaded Task
	require.NoError(t, DB.First(&reloaded, task.ID).Error)
	assert.Equal(t, 25000, reloaded.Quota, "quota 必须落库为实际结算额度")
	assert.EqualValues(t, TaskStatusSuccess, reloaded.Status,
		"PersistQuota 不得写出 status，否则会绕过 UpdateWithStatus 的 CAS 保护")
	assert.Equal(t, "100%", reloaded.Progress, "PersistQuota 不得写出其他列")
}

// 退款把额度归零也必须落库 —— quota 为 0 时不能被 GORM 的零值省略规则跳过。
func TestPersistQuotaPersistsZero(t *testing.T) {
	truncateTables(t)

	task := &Task{
		TaskID: "task_persist_quota_zero",
		Status: TaskStatusFailure,
		Quota:  8750,
		Data:   json.RawMessage(`{}`),
	}
	insertTask(t, task)

	task.Quota = 0
	require.NoError(t, task.PersistQuota())

	var reloaded Task
	require.NoError(t, DB.First(&reloaded, task.ID).Error)
	assert.Equal(t, 0, reloaded.Quota, "全额退款后 quota 必须落库为 0")
}
