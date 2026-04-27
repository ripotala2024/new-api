package model

import (
	"fmt"
	"time"

	"github.com/QuantumNous/new-api/common"
)

func cacheGetTokenDept(id int) (*TokenDept, error) {
	if !common.RedisEnabled {
		return nil, fmt.Errorf("redis is not enabled")
	}
	var dept TokenDept
	err := common.RedisHGetObj(fmt.Sprintf("token_dept:%d", id), &dept)
	if err != nil {
		return nil, err
	}
	return &dept, nil
}

func cacheSetTokenDept(dept TokenDept) error {
	return common.RedisHSetObj(fmt.Sprintf("token_dept:%d", dept.Id), &dept, time.Duration(common.RedisKeyCacheSeconds())*time.Second)
}

func cacheDeleteTokenDept(id int) error {
	return common.RedisDelKey(fmt.Sprintf("token_dept:%d", id))
}

// CacheDeleteTokenDept is the exported version for controller layer
func CacheDeleteTokenDept(id int) error {
	return cacheDeleteTokenDept(id)
}

func cacheIncrTokenDeptUsedQuota(id int, increment int64) error {
	return common.RedisHIncrBy(fmt.Sprintf("token_dept:%d", id), "used_quota", increment)
}

// CacheIncrTokenDeptUsedQuota is the exported version for service layer
func CacheIncrTokenDeptUsedQuota(id int, increment int64) error {
	return cacheIncrTokenDeptUsedQuota(id, increment)
}

func GetTokenDeptCache(id int) (*TokenDept, error) {
	if common.RedisEnabled {
		dept, err := cacheGetTokenDept(id)
		if err == nil {
			return dept, nil
		}
	}
	dept, err := GetTokenDeptById(id)
	if err != nil {
		return nil, err
	}
	if common.RedisEnabled {
		_ = cacheSetTokenDept(*dept)
	}
	return dept, nil
}
