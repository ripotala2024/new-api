package controller

import (
	"net/http"

	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"

	"github.com/gin-gonic/gin"
)

func GetGroups(c *gin.Context) {
	groupNames := ratio_setting.GetGroupRatioOrderedKeys()
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    groupNames,
	})
}

func GetUserGroups(c *gin.Context) {
	usableGroups := make(map[string]map[string]interface{})
	userGroup := ""
	userTag := ""
	userId := c.GetInt("id")
	userGroup, _ = model.GetUserGroup(userId, false)
	userTag, _ = model.GetUserTag(userId)
	userUsableGroups := service.GetUserUsableGroups(userGroup, userTag)
	// tag 模式：用户有 tag 且有配置，或者有 default 标签配置
	effectiveTag := userTag
	if effectiveTag == "" {
		effectiveTag = "default"
	}
	isTagMode := setting.GetTagUsableGroups(effectiveTag) != nil
	orderedKeys := ratio_setting.GetGroupRatioOrderedKeys()
	// Build ordered list of usable group names
	order := make([]string, 0)
	for _, groupName := range orderedKeys {
		if displayName, ok := userUsableGroups[groupName]; ok {
			groupInfo := map[string]interface{}{
				"ratio": service.GetUserGroupRatio(userGroup, groupName),
				"desc":  displayName,
			}
			if isTagMode {
				groupInfo["display_name"] = displayName
				groupInfo["desc"] = setting.GetUsableGroupDescription(groupName)
			}
			usableGroups[groupName] = groupInfo
			order = append(order, groupName)
		}
	}
	if _, ok := userUsableGroups["auto"]; ok {
		usableGroups["auto"] = map[string]interface{}{
			"ratio": "自动",
			"desc":  setting.GetUsableGroupDescription("auto"),
		}
		order = append(order, "auto")
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    usableGroups,
		"order":   order,
	})
}

func GetTagList(c *gin.Context) {
	tags := setting.GetTagUsableGroupKeys()
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    tags,
	})
}

// PreviewRenameGroup GET /api/group/rename/preview?old_name=&new_name=
func PreviewRenameGroup(c *gin.Context) {
	oldName := c.Query("old_name")
	newName := c.Query("new_name")
	if oldName == "" || newName == "" {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": "old_name 与 new_name 必填",
		})
		return
	}
	preview, err := service.PreviewRenameGroup(oldName, newName)
	if err != nil {
		// service 仅在 DB 故障时返回 error；其余校验状态在 preview.Validation 中体现
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": err.Error(),
		})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    preview,
	})
}

// RenameGroup POST /api/group/rename  Body: {old_name, new_name, dry_run?}
func RenameGroup(c *gin.Context) {
	var req struct {
		OldName string `json:"old_name"`
		NewName string `json:"new_name"`
		DryRun  bool   `json:"dry_run"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": "参数解析失败：" + err.Error(),
		})
		return
	}
	res, err := service.RenameGroup(req.OldName, req.NewName, req.DryRun)
	if err != nil {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": err.Error(),
		})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    res,
	})
}
