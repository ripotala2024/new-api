package token

// MaskToken 对 token 字符串脱敏：保留前 4 + 后 4 字符，中间用 *** 替换。
// 长度 ≤ 8 时全部用 **** 遮盖。
func MaskToken(raw string) string {
	if len(raw) <= 8 {
		return "****"
	}
	return raw[:4] + "***" + raw[len(raw)-4:]
}
