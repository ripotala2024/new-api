package secret

import "strings"

// ValidateMasterKey 应在 main.go 早于 opsdb.Open 调用；失败则 fail-fast 退出
func ValidateMasterKey(mode, key string) error {
	if key == "" {
		return ErrSecretKeyMissing
	}
	if len(key) < 32 {
		return ErrSecretKeyTooShort
	}
	if mode == "prod" && strings.HasPrefix(key, "dev-") {
		return ErrSecretDevKeyInProd
	}
	return nil
}
