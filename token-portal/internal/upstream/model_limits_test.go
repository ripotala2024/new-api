package upstream

import (
	"encoding/json"
	"testing"
)

// ModelLimitsList 的结果直接进 /api/token-detail 响应。
// 曾返回 nil → JSON null → 前端读 .length 整页白屏，故这里连序列化一起验。

func TestModelLimitsList(t *testing.T) {
	cases := []struct {
		name string
		row  TokenRow
		want []string
	}{
		{
			name: "未启用白名单：空数组而非 nil",
			row:  TokenRow{ModelLimitsEnabled: false, ModelLimits: "gpt-4"},
			want: []string{},
		},
		{
			name: "启用但内容为空：空数组",
			row:  TokenRow{ModelLimitsEnabled: true, ModelLimits: ""},
			want: []string{},
		},
		{
			name: "全是分隔符与空白：空数组",
			row:  TokenRow{ModelLimitsEnabled: true, ModelLimits: " , ,, "},
			want: []string{},
		},
		{
			name: "正常拆分并去空白",
			row:  TokenRow{ModelLimitsEnabled: true, ModelLimits: "gpt-4, claude-3 ,,gemini"},
			want: []string{"gpt-4", "claude-3", "gemini"},
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := c.row.ModelLimitsList()
			if got == nil {
				t.Fatal("返回 nil：会序列化成 null，前端读 .length 即崩")
			}
			if len(got) != len(c.want) {
				t.Fatalf("长度 = %d(%v)，想要 %d(%v)", len(got), got, len(c.want), c.want)
			}
			for i := range c.want {
				if got[i] != c.want[i] {
					t.Fatalf("[%d] = %q，想要 %q", i, got[i], c.want[i])
				}
			}
		})
	}
}

func TestModelLimitsListSerializesToArray(t *testing.T) {
	// 未启用白名单是绝大多数令牌的常态，这条路径必须产出 [] 而不是 null。
	row := TokenRow{ModelLimitsEnabled: false}
	b, err := json.Marshal(map[string]any{"model_limits": row.ModelLimitsList()})
	if err != nil {
		t.Fatalf("序列化失败: %v", err)
	}
	if want := `{"model_limits":[]}`; string(b) != want {
		t.Fatalf("序列化结果 = %s，想要 %s", b, want)
	}
}
