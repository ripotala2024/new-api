package station

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestBusinessStationsIsComplementOfMain 验证 BusinessStations 是 MainStations 的补集
// 且保持注册序。报错监控只拉业务站日志，分错会把主站报错误当客户侧事件。
func TestBusinessStationsIsComplementOfMain(t *testing.T) {
	reg := New([]Station{
		{ID: "biz1", Name: "业务站1", IsMain: false},
		{ID: "main1", Name: "主站1", IsMain: true},
		{ID: "biz2", Name: "业务站2", IsMain: false},
		{ID: "main2", Name: "主站2", IsMain: true},
	}, "")

	biz := reg.BusinessStations()
	require.Len(t, biz, 2)
	assert.Equal(t, "biz1", biz[0].ID, "须保持注册序")
	assert.Equal(t, "biz2", biz[1].ID)

	main := reg.MainStations()
	require.Len(t, main, 2)

	// 两个集合无交集且合起来等于全部。
	assert.Len(t, reg.All(), len(biz)+len(main))
	for _, b := range biz {
		for _, m := range main {
			assert.NotEqual(t, b.ID, m.ID, "业务站与主站不得重叠")
		}
	}
}

// TestBusinessStationsEdgeCases 验证空注册表与全主站场景返回空切片而非 nil panic。
func TestBusinessStationsEdgeCases(t *testing.T) {
	t.Run("空注册表", func(t *testing.T) {
		assert.Empty(t, New(nil, "").BusinessStations())
	})
	t.Run("全部标记为主站", func(t *testing.T) {
		reg := New([]Station{{ID: "m1", IsMain: true}, {ID: "m2", IsMain: true}}, "")
		assert.Empty(t, reg.BusinessStations())
	})
	t.Run("全部为业务站", func(t *testing.T) {
		reg := New([]Station{{ID: "b1"}, {ID: "b2"}}, "")
		assert.Len(t, reg.BusinessStations(), 2)
	})
}

// TestBusinessStationsAfterReload 验证热重载后补集随之更新
// （站点管理里把某站标记为主站后，下一轮拉取须立刻停止拉它）。
func TestBusinessStationsAfterReload(t *testing.T) {
	reg := New([]Station{{ID: "s1", IsMain: false}}, "")
	require.Len(t, reg.BusinessStations(), 1)

	reg.Reload([]Station{{ID: "s1", IsMain: true}}, "")
	assert.Empty(t, reg.BusinessStations(), "改标记为主站后不再属于业务站集合")
	assert.Len(t, reg.MainStations(), 1)
}
