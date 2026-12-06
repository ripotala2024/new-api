package controller

import (
	"net/http"
	"strconv"

	"github.com/QuantumNous/new-api/common"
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

// buildUsableGroupsPayload 构造指定用户的可用分组视图（分组详情 map + 展示顺序）。
// 口径必须与 validateTokenGroups 的校验依据保持一致：两者都以「令牌所有者」的
// group/tag 推导 usable groups。管理员跨用户编辑令牌时若改用管理员自己的口径，
// 会出现下拉可选项与后端校验不一致的问题。
func buildUsableGroupsPayload(userId int) (map[string]map[string]any, []string) {
	usableGroups := make(map[string]map[string]any)
	var userGroup, userTag string
	// Anonymous requests to the public groups endpoint do not have a user ID.
	if userId > 0 {
		userGroup, _ = model.GetUserGroup(userId, false)
		userTag, _ = model.GetUserTag(userId)
	}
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
			groupInfo := map[string]any{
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
		usableGroups["auto"] = map[string]any{
			"ratio": "auto",
			"desc":  setting.GetUsableGroupDescription("auto"),
		}
		order = append(order, "auto")
	}
	return usableGroups, order
}

func GetUserGroups(c *gin.Context) {
	usableGroups, order := buildUsableGroupsPayload(c.GetInt("id"))
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    usableGroups,
		"order":   order,
	})
}

// GetUserGroupsByAdmin 管理员按用户 ID 查询该用户的可用分组。
// 用于「所有令牌」视图下编辑他人令牌的分组：可选项必须来自令牌所有者，
// 否则会与 UpdateTokenAdmin 的 validateTokenGroups 校验口径冲突。
func GetUserGroupsByAdmin(c *gin.Context) {
	userId, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if _, err := model.GetUserCache(userId); err != nil {
		common.ApiError(c, err)
		return
	}
	usableGroups, order := buildUsableGroupsPayload(userId)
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

// GetGroupImpact GET /api/group/impact?group_name=&kind=delete|unselect
// 只读分析「某分组按指定方式失效」会影响哪些令牌与用户，供前端在管理员
// 执行删除 / 取消勾选「用户可选」前展示二次确认信息。
func GetGroupImpact(c *gin.Context) {
	groupName := c.Query("group_name")
	if groupName == "" {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": "group_name 必填",
		})
		return
	}
	kind := service.GroupImpactKind(c.DefaultQuery("kind", string(service.GroupImpactDelete)))
	if kind != service.GroupImpactDelete && kind != service.GroupImpactUnselect {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": "kind 仅支持 delete 或 unselect",
		})
		return
	}
	impact, err := service.AnalyzeGroupImpact(groupName, kind)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    impact,
	})
}

// PreviewDeleteGroup GET /api/group/delete/preview?group_name=
// 与 /api/group/impact?kind=delete 等价，保留独立路径以便与 rename 的
// preview/execute 成对结构保持一致。
func PreviewDeleteGroup(c *gin.Context) {
	groupName := c.Query("group_name")
	if groupName == "" {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": "group_name 必填",
		})
		return
	}
	impact, err := service.AnalyzeGroupImpact(groupName, service.GroupImpactDelete)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    impact,
	})
}

// DeleteGroup POST /api/group/delete  Body: {group_name, dry_run?}
// 级联删除分组：摘掉令牌引用、用户分组回落 default、清理相关 option。
func DeleteGroup(c *gin.Context) {
	var req struct {
		GroupName string `json:"group_name"`
		DryRun    bool   `json:"dry_run"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": "参数解析失败：" + err.Error(),
		})
		return
	}
	res, err := service.DeleteGroup(req.GroupName, req.DryRun)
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
