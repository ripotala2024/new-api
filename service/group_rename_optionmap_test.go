package service

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
)

// TestApplyOptionPatchesInMemory_SyncsCommonOptionMap 回归测试：
// 修复前 applyOptionPatchesInMemory 只刷新 ratio_setting/setting 模块的内存，
// 但忘了同步 common.OptionMap。导致 GET /api/option/ 拿到旧 JSON，
// 直到 model.SyncOptions 周期任务（默认 60s）才从 DB 回灌。
// 用户感知：保存后没生效，过段时间又生效。
func TestApplyOptionPatchesInMemory_SyncsCommonOptionMap(t *testing.T) {
	const key = "GroupRatio"
	const newJSON = `{"default":1,"vip-renamed":0.5}`

	// 备份 & 还原，避免污染其他测试
	common.OptionMapRWMutex.Lock()
	if common.OptionMap == nil {
		common.OptionMap = make(map[string]string)
	}
	prev, hadPrev := common.OptionMap[key]
	common.OptionMap[key] = `{"default":1,"vip":0.5}` // 模拟旧值
	common.OptionMapRWMutex.Unlock()
	t.Cleanup(func() {
		common.OptionMapRWMutex.Lock()
		if hadPrev {
			common.OptionMap[key] = prev
		} else {
			delete(common.OptionMap, key)
		}
		common.OptionMapRWMutex.Unlock()
	})

	applyOptionPatchesInMemory([]optionPatch{
		{Key: key, NewValue: newJSON},
	})

	common.OptionMapRWMutex.RLock()
	got := common.OptionMap[key]
	common.OptionMapRWMutex.RUnlock()

	if got != newJSON {
		t.Fatalf("common.OptionMap[%q] not synced.\nwant: %s\ngot:  %s", key, newJSON, got)
	}
}
