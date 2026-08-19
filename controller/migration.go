package controller

import (
	"fmt"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
)

var (
	migrationMutex    sync.Mutex
	runningWeekNo     int = -1
	migrationStatus   string
	migrationProgress int
)

func GetFrtMigrationWeeks(c *gin.Context) {
	weeks, err := model.GetFrtMigrationWeeks()
	if err != nil {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": err.Error(),
		})
		return
	}

	if weeks == nil {
		// 前端对 data 直接做 filter/map，返回 null 会触发 TypeError。
		weeks = []model.MigrationWeek{}
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    weeks,
	})
}

func GetFrtMigrationStatus(c *gin.Context) {
	migrationMutex.Lock()
	defer migrationMutex.Unlock()

	c.JSON(http.StatusOK, gin.H{
		"success":       true,
		"runningWeekNo": runningWeekNo,
		"status":        migrationStatus,
		"progress":      migrationProgress,
	})
}

func ExecuteFrtMigrationWeek(c *gin.Context) {
	// 前置 guard：非 PG 库直接拒绝（防止白跑后台 goroutine）
	if !common.UsingLogDatabase(common.DatabaseTypePostgreSQL) {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": "FRT 物化列迁移仅支持 PostgreSQL 日志库",
		})
		return
	}

	weekNoStr := c.Param("weekNo")
	weekNo, err := strconv.Atoi(weekNoStr)
	if err != nil {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": "无效的周次参数",
		})
		return
	}

	migrationMutex.Lock()
	if runningWeekNo != -1 {
		migrationMutex.Unlock()
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": fmt.Sprintf("第 %d 周正在执行中，请等待完成", runningWeekNo),
		})
		return
	}

	runningWeekNo = weekNo
	migrationStatus = "starting"
	migrationProgress = 0
	migrationMutex.Unlock()

	// 异步执行迁移任务
	go func() {
		defer func() {
			migrationMutex.Lock()
			runningWeekNo = -1
			migrationStatus = ""
			migrationProgress = 0
			migrationMutex.Unlock()
		}()

		err := executeMigrationTask(weekNo)
		if err != nil {
			common.SysError(fmt.Sprintf("第 %d 周迁移失败: %v", weekNo, err))
			migrationMutex.Lock()
			migrationStatus = "failed"
			migrationMutex.Unlock()
			time.Sleep(3 * time.Second) // 保持失败状态3秒供前端显示
		}
	}()

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": fmt.Sprintf("第 %d 周迁移任务已启动", weekNo),
	})
}

func executeMigrationTask(weekNo int) error {
	// 步骤1: 添加列（如果不存在）
	updateStatus("adding_column", 10)
	if err := model.EnsureFrtMsColumn(); err != nil {
		return fmt.Errorf("添加 frt_ms 列失败: %w", err)
	}

	// 步骤2: 获取本周时间范围
	updateStatus("getting_week_range", 20)
	weekInfo, err := model.GetWeekRange(weekNo)
	if err != nil {
		return fmt.Errorf("获取第 %d 周时间范围失败: %w", weekNo, err)
	}

	// 步骤3: 回填数据
	updateStatus("backfilling", 40)
	if err := model.BackfillFrtMsForWeek(weekInfo.WeekStart, weekInfo.WeekEnd); err != nil {
		return fmt.Errorf("回填数据失败: %w", err)
	}

	// 步骤4: 创建索引
	updateStatus("creating_index", 70)
	indexName := model.FrtWeekIndexName(weekInfo.WeekStart)
	if err := model.CreateFrtIndexForWeek(indexName, weekInfo.WeekStart, weekInfo.WeekEnd); err != nil {
		return fmt.Errorf("创建索引失败: %w", err)
	}

	// 步骤5: 完成
	updateStatus("completed", 100)
	time.Sleep(1 * time.Second) // 保持完成状态1秒
	return nil
}

func updateStatus(status string, progress int) {
	migrationMutex.Lock()
	migrationStatus = status
	migrationProgress = progress
	migrationMutex.Unlock()
}
