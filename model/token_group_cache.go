package model

import (
	"fmt"
	"time"

	"github.com/QuantumNous/new-api/common"
)

func cacheGetTokenGroup(id int) (*TokenGroup, error) {
	if !common.RedisEnabled {
		return nil, fmt.Errorf("redis is not enabled")
	}
	var group TokenGroup
	err := common.RedisHGetObj(fmt.Sprintf("token_group:%d", id), &group)
	if err != nil {
		return nil, err
	}
	return &group, nil
}

func cacheSetTokenGroup(group TokenGroup) error {
	return common.RedisHSetObj(fmt.Sprintf("token_group:%d", group.Id), &group, time.Duration(common.RedisKeyCacheSeconds())*time.Second)
}

func cacheDeleteTokenGroup(id int) error {
	return common.RedisDelKey(fmt.Sprintf("token_group:%d", id))
}

func cacheIncrTokenGroupUsedQuota(id int, increment int64) error {
	return common.RedisHIncrBy(fmt.Sprintf("token_group:%d", id), "used_quota", increment)
}

// CacheIncrTokenGroupUsedQuota is the exported version for service layer
func CacheIncrTokenGroupUsedQuota(id int, increment int64) error {
	return cacheIncrTokenGroupUsedQuota(id, increment)
}

func GetTokenGroupCache(id int) (*TokenGroup, error) {
	if common.RedisEnabled {
		group, err := cacheGetTokenGroup(id)
		if err == nil {
			return group, nil
		}
	}
	group, err := GetTokenGroupById(id)
	if err != nil {
		return nil, err
	}
	if common.RedisEnabled {
		_ = cacheSetTokenGroup(*group)
	}
	return group, nil
}
