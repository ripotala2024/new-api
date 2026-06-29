package controller

import (
	"net/http"

	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

// PreviewRenameTag GET /api/tag/rename/preview?old_name=&new_name=
// 预览 tag 改名影响范围，不执行实际修改
func PreviewRenameTag(c *gin.Context) {
	oldName := c.Query("old_name")
	newName := c.Query("new_name")
	if oldName == "" || newName == "" {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": "old_name 与 new_name 必填",
		})
		return
	}
	preview, err := service.PreviewRenameTag(oldName, newName)
	if err != nil {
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

// RenameTag POST /api/tag/rename  Body: {old_name, new_name, dry_run?}
// 执行 tag 改名，支持 dry_run 模式
func RenameTag(c *gin.Context) {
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
	res, err := service.RenameTag(req.OldName, req.NewName, req.DryRun)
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
