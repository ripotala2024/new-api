package controller

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestFormatGroupRatioForExport 锁定导出「专属倍率」列的回退契约：
// 修改用户分组/标签后请求走普通分组倍率、专属倍率快照为哨兵值 -1 时，
// 该列必须回退展示 group_ratio，而不是留空（与前端 getGroupRatioText 一致）。
func TestFormatGroupRatioForExport(t *testing.T) {
	tests := []struct {
		name  string
		other logOtherExport
		want  string
	}{
		{
			name:  "命中用户分组专属倍率，展示专属倍率",
			other: logOtherExport{UserGroupRatio: 0.5, GroupRatio: 2.0},
			want:  "0.50",
		},
		{
			name:  "未命中专属（哨兵-1），回退普通分组倍率",
			other: logOtherExport{UserGroupRatio: -1, GroupRatio: 2.0},
			want:  "2.00",
		},
		{
			name:  "未命中专属且分组倍率为默认1，仍回退展示1",
			other: logOtherExport{UserGroupRatio: -1, GroupRatio: 1.0},
			want:  "1.00",
		},
		{
			name:  "两者均缺失（都为0），留空",
			other: logOtherExport{UserGroupRatio: 0, GroupRatio: 0},
			want:  "",
		},
		{
			name:  "专属为0视为未命中，回退普通分组倍率",
			other: logOtherExport{UserGroupRatio: 0, GroupRatio: 1.5},
			want:  "1.50",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, formatGroupRatioForExport(tt.other))
		})
	}
}
