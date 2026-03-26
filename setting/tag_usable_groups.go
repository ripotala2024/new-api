package setting

import (
	"sync"

	"github.com/QuantumNous/new-api/common"
)

// tagUsableGroups: map[tagName]map[groupName]description
var tagUsableGroups = map[string]map[string]string{}
var tagUsableGroupsMutex sync.RWMutex

func GetTagUsableGroups(tag string) map[string]string {
	tagUsableGroupsMutex.RLock()
	defer tagUsableGroupsMutex.RUnlock()

	groups, ok := tagUsableGroups[tag]
	if !ok {
		return nil
	}
	// 返回副本
	copy := make(map[string]string, len(groups))
	for k, v := range groups {
		copy[k] = v
	}
	return copy
}

func GetTagUsableGroupKeys() []string {
	tagUsableGroupsMutex.RLock()
	defer tagUsableGroupsMutex.RUnlock()

	keys := make([]string, 0, len(tagUsableGroups))
	for k := range tagUsableGroups {
		keys = append(keys, k)
	}
	return keys
}

func TagUsableGroups2JSONString() string {
	tagUsableGroupsMutex.RLock()
	defer tagUsableGroupsMutex.RUnlock()

	jsonBytes, err := common.Marshal(tagUsableGroups)
	if err != nil {
		common.SysLog("error marshalling tag usable groups: " + err.Error())
		return "{}"
	}
	return string(jsonBytes)
}

func UpdateTagUsableGroupsByJSONString(jsonStr string) error {
	tagUsableGroupsMutex.Lock()
	defer tagUsableGroupsMutex.Unlock()

	tagUsableGroups = make(map[string]map[string]string)
	return common.Unmarshal([]byte(jsonStr), &tagUsableGroups)
}
