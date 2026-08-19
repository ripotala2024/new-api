package upstream

import "testing"

// TestModelNamePattern 锁住模型名的模糊匹配转换。
//
// 主站 model/log.go 的 applyExplicitLogTextFilter 只在值含 % 时走 LIKE，
// 否则精确等值；且 model/token.go 的 validateLikePattern 有三条硬约束：
// 最多 2 个 %、不允许连续 %、去掉 % 后至少 2 字节。转换若越过任一条，
// 主站会整个请求报错，用户看到的是查询失败而不是空结果。
func TestModelNamePattern(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{
			// 核心用例：用户输入 gpt 期望命中 gpt-4o，必须补两侧 %
			name: "普通关键词两侧补通配符",
			in:   "gpt",
			want: "%gpt%",
		},
		{
			// 补出来的 % 恰好是上限 2 个，不能再多
			name: "补后不超过两个通配符",
			in:   "claude-opus-4",
			want: "%claude-opus-4%",
		},
		{
			// 用户自带 % 时原样透传，保住前缀匹配这种用法
			name: "已含前缀通配符则透传",
			in:   "gpt%",
			want: "gpt%",
		},
		{
			name: "已含两侧通配符则透传",
			in:   "%gpt%",
			want: "%gpt%",
		},
		{
			// 若再补 % 会变成 3 个，被主站拒掉整个请求
			name: "中间含通配符则透传",
			in:   "gpt%turbo",
			want: "gpt%turbo",
		},
		{
			// 补 % 后去掉 % 只剩 1 字节，触发主站「至少 2 字符」报错，
			// 故退回精确匹配：查不到胜过查询失败
			name: "单字节关键词退回精确匹配",
			in:   "g",
			want: "g",
		},
		{
			// 单个汉字是 3 字节，按主站的字节口径可以模糊
			name: "单个汉字按字节数可模糊",
			in:   "豆",
			want: "%豆%",
		},
		{
			name: "空值不过滤",
			in:   "",
			want: "",
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := modelNamePattern(c.in); got != c.want {
				t.Errorf("modelNamePattern(%q) = %q，want %q", c.in, got, c.want)
			}
		})
	}
}

// TestLogFilterValuesModelName 确认模糊转换真的落到了发往主站的 query 上。
// modelNamePattern 单测过了但 values() 忘接线的话，功能依然是坏的。
func TestLogFilterValuesModelName(t *testing.T) {
	got := LogFilter{Type: 2, ModelName: "gpt"}.values().Get("model_name")
	if got != "%gpt%" {
		t.Errorf("model_name = %q，want %q", got, "%gpt%")
	}

	// 空模型名不该出现在 query 里，否则主站会按空串走过滤分支
	q := LogFilter{Type: 2}.values()
	if _, ok := q["model_name"]; ok {
		t.Errorf("空模型名不应写入 query，实际 = %q", q.Get("model_name"))
	}
}
