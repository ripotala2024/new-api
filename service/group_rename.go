package service

import (
	"errors"
	"strings"
	"sync"
)

// reservedGroupNames 不可作为 old 或 new 的分组名
var reservedGroupNames = map[string]struct{}{
	"default": {},
	"auto":    {},
}

// renameMutex 进程内串行化分组改名（多实例分布式锁不在本期范围）
var renameMutex sync.Mutex

const maxGroupNameLen = 64

// validateRename 校验分组改名参数。返回 nil 表示通过。
// 参数会被 TrimSpace 后再校验，调用方无需自行清洗。
func validateRename(oldName, newName string) error {
	oldName = strings.TrimSpace(oldName)
	newName = strings.TrimSpace(newName)
	if oldName == "" {
		return errors.New("旧分组名不能为空")
	}
	if newName == "" {
		return errors.New("新分组名不能为空")
	}
	if oldName == newName {
		return errors.New("新旧分组名不能同名")
	}
	if _, ok := reservedGroupNames[oldName]; ok {
		return errors.New("保留分组（default/auto）不可改名")
	}
	if _, ok := reservedGroupNames[newName]; ok {
		return errors.New("不能改为保留分组名（default/auto）")
	}
	if strings.Contains(newName, ",") {
		return errors.New("新分组名不能包含逗号")
	}
	if len(newName) > maxGroupNameLen {
		return errors.New("新分组名长度超过限制（最多 64 字符）")
	}
	return nil
}
