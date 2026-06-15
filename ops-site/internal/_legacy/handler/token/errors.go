package token

import "errors"

// ErrTokenNotFound 表示快照查询时主站不存在该 tokenID。
// handler 据此返回 404 而非 502。
var ErrTokenNotFound = errors.New("token not found")
