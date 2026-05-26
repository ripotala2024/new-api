package service

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/sqltpl"
)

// templateCache 进程内 SQL 模板缓存，受 RWMutex 保护。
// disabled 的模板也存在 map 中（便于 ReloadByName 增量更新），但 get() 会过滤。
type templateCache struct {
	mu    sync.RWMutex
	items map[string]*sqltpl.Template
}

func newTemplateCache() *templateCache {
	return &templateCache{items: make(map[string]*sqltpl.Template)}
}

func (c *templateCache) get(name string) (*sqltpl.Template, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	t, ok := c.items[name]
	if !ok || !t.Enabled {
		return nil, false
	}
	return t, true
}

func (c *templateCache) set(t *sqltpl.Template) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.items[t.Name] = t
}

func (c *templateCache) delete(name string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.items, name)
}

func (c *templateCache) replaceAll(list []*sqltpl.Template) {
	m := make(map[string]*sqltpl.Template, len(list))
	for _, t := range list {
		m[t.Name] = t
	}
	c.mu.Lock()
	c.items = m
	c.mu.Unlock()
}

// 全局缓存（包级）
var globalTemplateCache = newTemplateCache()

// GetTemplate 对外暴露的“按 name 取启用模板”接口
func GetTemplate(name string) (*sqltpl.Template, bool) {
	return globalTemplateCache.get(name)
}

// modelToInMemory 把 GORM 模型转成内存结构（解析 JSON 字段）
func modelToInMemory(m *model.SqlTemplate) (*sqltpl.Template, error) {
	if m == nil {
		return nil, errors.New("nil template")
	}
	var params []sqltpl.ParamSpec
	if m.ParamsSchema != "" {
		if err := common.UnmarshalJsonStr(m.ParamsSchema, &params); err != nil {
			return nil, err
		}
	}
	var ips []string
	if m.AllowedIPs != "" {
		if err := common.UnmarshalJsonStr(m.AllowedIPs, &ips); err != nil {
			return nil, err
		}
	}
	return &sqltpl.Template{
		Name:        m.Name,
		DbOp:        sqltpl.DbOp(m.DbOp),
		SQLText:     m.SqlText,
		Params:      params,
		Description: m.Description,
		MinRole:     m.MinRole,
		AllowedIPs:  ips,
		Enabled:     m.Enabled,
		MaxRows:     m.MaxRows,
		TimeoutMs:   m.TimeoutMs,
	}, nil
}

// LoadAllTemplatesFromDB 启动时全量加载
func LoadAllTemplatesFromDB() error {
	rows, err := model.GetAllSqlTemplates()
	if err != nil {
		return err
	}
	list := make([]*sqltpl.Template, 0, len(rows))
	for _, r := range rows {
		t, err := modelToInMemory(r)
		if err != nil {
			common.SysLog("sql_template: skip invalid template " + r.Name + ": " + err.Error())
			continue
		}
		list = append(list, t)
	}
	globalTemplateCache.replaceAll(list)
	common.SysLog("sql_template: loaded " + strconv.Itoa(len(list)) + " templates")
	return nil
}

// ReloadTemplateByName 按 name 从 DB 拉一次刷新缓存
func ReloadTemplateByName(name string) error {
	row, err := model.GetSqlTemplateByName(name)
	if err != nil {
		return err
	}
	t, err := modelToInMemory(row)
	if err != nil {
		return err
	}
	globalTemplateCache.set(t)
	return nil
}

// EvictTemplateByName 从缓存删除（DB 里也已经删了）
func EvictTemplateByName(name string) {
	globalTemplateCache.delete(name)
}

const (
	sqlTemplateInvalidateChannel = "new-api:sql_templates:invalidate"
	sqlTemplateReloadInterval    = 60 * time.Second
)

type invalidateMsg struct {
	Name   string `json:"name"`
	Action string `json:"action"` // "upsert" | "delete"
}

// PublishTemplateInvalidation 推送一条失效消息到 Redis；无 Redis 时是 no-op。
// 调用方在 DB 写成功后立即调用。
func PublishTemplateInvalidation(name, action string) {
	if !common.RedisEnabled || common.RDB == nil {
		return
	}
	payload, err := common.Marshal(&invalidateMsg{Name: name, Action: action})
	if err != nil {
		common.SysLog("sql_template: publish marshal failed: " + err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := common.RDB.Publish(ctx, sqlTemplateInvalidateChannel, payload).Err(); err != nil {
		common.SysLog("sql_template: publish failed: " + err.Error())
	}
}

// StartTemplateInvalidationSubscriber 启动后台订阅 + 兜底 reload goroutine。
// 在 main.go 启动流程中调用一次（在 LoadAllTemplatesFromDB 之后）。
func StartTemplateInvalidationSubscriber() {
	// 兜底 60s 全量 reload（无 Redis 也跑）
	go func() {
		ticker := time.NewTicker(sqlTemplateReloadInterval)
		defer ticker.Stop()
		var lastSeenMax int64
		for range ticker.C {
			cur, err := model.GetMaxSqlTemplateUpdatedAt()
			if err != nil {
				common.SysLog("sql_template: max(updated_at) check failed: " + err.Error())
				continue
			}
			if cur != lastSeenMax {
				if err := LoadAllTemplatesFromDB(); err != nil {
					common.SysLog("sql_template: fallback reload failed: " + err.Error())
				}
				lastSeenMax = cur
			}
		}
	}()

	// Redis 订阅
	if !common.RedisEnabled || common.RDB == nil {
		common.SysLog("sql_template: redis disabled, fallback reload only")
		return
	}
	go func() {
		ctx := context.Background()
		pubsub := common.RDB.Subscribe(ctx, sqlTemplateInvalidateChannel)
		defer pubsub.Close()
		ch := pubsub.Channel()
		for msg := range ch {
			var m invalidateMsg
			if err := common.UnmarshalJsonStr(msg.Payload, &m); err != nil {
				common.SysLog("sql_template: invalidation unmarshal failed: " + err.Error())
				continue
			}
			switch m.Action {
			case "delete":
				EvictTemplateByName(m.Name)
			case "upsert":
				if err := ReloadTemplateByName(m.Name); err != nil {
					common.SysLog("sql_template: reload after invalidation failed: " + err.Error())
				}
			default:
				common.SysLog("sql_template: unknown invalidation action: " + m.Action)
			}
		}
	}()
}
