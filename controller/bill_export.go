package controller

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

type billDownloadTicket struct {
	BillID, FileID, Username string
	UserID, Role, Expires    int64
}

func billUser(c *gin.Context) (int, bool) {
	id, ok := c.Get("id")
	if !ok {
		return 0, false
	}
	value, ok := id.(int)
	return value, ok && value > 0
}

func billError(c *gin.Context, err error) {
	var warning *service.BillCoverageWarning
	if errors.As(err, &warning) {
		c.JSON(http.StatusConflict, gin.H{
			"success": false, "message": warning.Error(),
			"code": "bill_partial_confirmation_required", "data": warning,
		})
		return
	}
	switch {
	case errors.Is(err, service.ErrBillExportUnavailable):
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": err.Error()})
	case errors.Is(err, service.ErrBillInvalidPeriod), errors.Is(err, service.ErrBillInvalidScope), errors.Is(err, service.ErrBillInvalidAction):
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
	case errors.Is(err, model.ErrBillExportBusy):
		c.JSON(http.StatusConflict, gin.H{"success": false, "message": err.Error()})
	case errors.Is(err, gorm.ErrRecordNotFound):
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "账单不存在"})
	default:
		common.ApiError(c, err)
	}
}

func GetBillExports(c *gin.Context) {
	owner, ok := billUser(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"success": false, "message": "未登录"})
		return
	}
	list, err := service.GetBillExportList(c.Request.Context(), owner)
	if err != nil {
		billError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": list})
}

func GetBillExport(c *gin.Context) {
	owner, ok := billUser(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"success": false, "message": "未登录"})
		return
	}
	bill, err := service.GetOwnedBillExport(c.Request.Context(), c.Param("id"), owner)
	if err != nil {
		billError(c, err)
		return
	}
	view, err := service.ViewBillExport(bill, time.Now())
	if err != nil {
		billError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": view})
}

func CreateBillExport(c *gin.Context) {
	owner, ok := billUser(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"success": false, "message": "未登录"})
		return
	}
	var request service.BillExportRequest
	if err := common.DecodeJson(c.Request.Body, &request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "账单请求格式无效"})
		return
	}
	bill, err := service.CreateBillExport(c.Request.Context(), owner, request)
	if err != nil {
		billError(c, err)
		return
	}
	view, err := service.ViewBillExport(bill, time.Now())
	if err != nil {
		billError(c, err)
		return
	}
	status := http.StatusAccepted
	if view.Status == model.SystemTaskStatusSucceeded {
		status = http.StatusOK
	}
	c.JSON(status, gin.H{"success": true, "data": view})
}

func UpdateBillExport(c *gin.Context) {
	owner, ok := billUser(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"success": false, "message": "未登录"})
		return
	}
	bill, err := service.GetOwnedBillExport(c.Request.Context(), c.Param("id"), owner)
	if err != nil {
		billError(c, err)
		return
	}
	action := c.Param("action")
	var confirmation service.BillRetentionConfirmation
	if action == "retry" || action == "regenerate" {
		if err := common.DecodeJson(c.Request.Body, &confirmation); err != nil && !errors.Is(err, io.EOF) {
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "账单请求格式无效"})
			return
		}
	}
	updated, err := service.UpdateBillExport(c.Request.Context(), bill, action, confirmation)
	if err != nil {
		billError(c, err)
		return
	}
	view, err := service.ViewBillExport(updated, time.Now())
	if err != nil {
		billError(c, err)
		return
	}
	status := http.StatusAccepted
	if action == "cancel" {
		status = http.StatusOK
	}
	c.JSON(status, gin.H{"success": true, "data": view})
}

func CreateBillDownloadTicket(c *gin.Context) {
	owner, ok := billUser(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"success": false, "message": "未登录"})
		return
	}
	var request struct {
		FileID string `json:"file_id"`
	}
	if err := common.DecodeJson(c.Request.Body, &request); err != nil || request.FileID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "下载文件无效"})
		return
	}
	bill, err := service.GetOwnedBillExport(c.Request.Context(), c.Param("id"), owner)
	if err != nil {
		billError(c, err)
		return
	}
	view, err := service.ViewBillExport(bill, time.Now())
	if err != nil {
		billError(c, err)
		return
	}
	var found bool
	for _, file := range view.Files {
		if file.ID == request.FileID {
			found = true
		}
	}
	if !found {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "账单文件不存在或已过期"})
		return
	}
	// AdminAuth provides the current dashboard/PAT identity.
	username := c.GetString("username")
	role := c.GetInt("role")
	ticket := billDownloadTicket{BillID: bill.ID, FileID: request.FileID, Username: username, UserID: int64(owner), Role: int64(role), Expires: time.Now().Add(10 * time.Minute).Unix()}
	body, err := common.Marshal(ticket)
	if err != nil {
		billError(c, err)
		return
	}
	mac := hmac.New(sha256.New, []byte(common.SessionSecret))
	_, _ = mac.Write(body)
	token := base64.RawURLEncoding.EncodeToString(body) + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{"url": "/api/bill/download/" + token}})
}

func billDownloadIdentityMatches(c *gin.Context, ticket billDownloadTicket) bool {
	id, role := c.GetInt("id"), c.GetInt("role")
	return id > 0 && role >= common.RoleAdminUser && c.GetString("username") != "" &&
		int64(id) == ticket.UserID && int64(role) == ticket.Role && c.GetString("username") == ticket.Username
}

func DownloadBillExport(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.Header("Referrer-Policy", "no-referrer")
	parts := strings.Split(c.Param("ticket"), ".")
	if len(parts) != 2 {
		c.Status(http.StatusNotFound)
		return
	}
	body, err := base64.RawURLEncoding.DecodeString(parts[0])
	signature, signatureErr := base64.RawURLEncoding.DecodeString(parts[1])
	mac := hmac.New(sha256.New, []byte(common.SessionSecret))
	_, _ = mac.Write(body)
	var ticket billDownloadTicket
	if err != nil || signatureErr != nil || !hmac.Equal(signature, mac.Sum(nil)) || common.Unmarshal(body, &ticket) != nil || ticket.Expires <= time.Now().Unix() {
		c.Status(http.StatusUnauthorized)
		return
	}
	// A ticket is not a bearer credential. AdminAuth has already checked
	// current account status, role, session revocation and PAT scope.
	id := c.GetInt("id")
	if !billDownloadIdentityMatches(c, ticket) {
		c.Status(http.StatusForbidden)
		return
	}
	bill, err := service.GetOwnedBillExport(c.Request.Context(), ticket.BillID, id)
	if err != nil {
		c.Status(http.StatusNotFound)
		return
	}
	view, err := service.ViewBillExport(bill, time.Now())
	if err != nil {
		c.Status(http.StatusNotFound)
		return
	}
	var selected service.BillExportFile
	for _, file := range view.Files {
		if file.ID == ticket.FileID {
			selected = file
		}
	}
	if selected.ID == "" || !filepath.IsLocal(selected.Name) || filepath.Base(selected.Name) != selected.Name {
		c.Status(http.StatusNotFound)
		return
	}
	dir := os.Getenv("BILL_EXPORT_DIR")
	if !filepath.IsAbs(dir) {
		c.Status(http.StatusNotFound)
		return
	}
	root, err := os.OpenRoot(filepath.Clean(dir))
	if err != nil {
		c.Status(http.StatusNotFound)
		return
	}
	defer root.Close()
	file, err := root.Open(filepath.Join(bill.ID, bill.TaskID, "files", selected.Name))
	if err != nil {
		c.Status(http.StatusNotFound)
		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() != selected.Bytes {
		c.Status(http.StatusNotFound)
		return
	}
	c.Header("Content-Disposition", "attachment; filename="+strconv.Quote(selected.Name))
	c.Header("X-Content-Type-Options", "nosniff")
	http.ServeContent(c.Writer, c.Request, selected.Name, info.ModTime(), file)
}
