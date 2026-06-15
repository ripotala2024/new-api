package portal

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
	"github.com/QuantumNous/new-api/ops-site/internal/service/urlvalidator"
)

// ErrInvalidInput 标识 Create/Update 的输入校验类错误（URL 非法 / 必填缺失），
// handler 据此映射 400；其它错误（DB 等）默认映射 500。
var ErrInvalidInput = errors.New("invalid input")

// ErrDuplicate 标识 (name, url) 唯一约束冲突，handler 据此映射 409。
// 防止 audit.Write 失败后前端重试造成的重复落库（review finding #1）。
var ErrDuplicate = errors.New("portal_link with same name and url already exists")

type Service struct {
	db   *gorm.DB
	mode urlvalidator.Mode
}

// New 构造 Service。mode 决定 URL SSRF 校验严格度（与 ops-site CLAUDE.md 铁律 #9 同源）。
func New(db *gorm.DB, mode urlvalidator.Mode) *Service {
	return &Service{db: db, mode: mode}
}

type CreateInput struct {
	Name         string
	URL          string
	Category     string
	Region       string
	Icon         string
	DisplayOrder int
	OpenMode     string
	Enabled      *bool
}

type UpdateInput struct {
	Name         *string
	URL          *string
	Category     *string
	Region       *string
	Icon         *string
	DisplayOrder *int
	OpenMode     *string
	Enabled      *bool
}

type CategoryGroup struct {
	Name  string             `json:"name"`
	Links []opsdb.PortalLink `json:"links"`
}

func (s *Service) ListGrouped(ctx context.Context) ([]CategoryGroup, error) {
	rows, err := opsdb.FindEnabledPortalLinks(ctx, s.db)
	if err != nil {
		return nil, err
	}
	groups := []CategoryGroup{}
	idx := map[string]int{}
	for _, r := range rows {
		i, ok := idx[r.Category]
		if !ok {
			groups = append(groups, CategoryGroup{Name: r.Category})
			i = len(groups) - 1
			idx[r.Category] = i
		}
		groups[i].Links = append(groups[i].Links, r)
	}
	return groups, nil
}

func (s *Service) ListAll(ctx context.Context) ([]opsdb.PortalLink, error) {
	return opsdb.FindAllPortalLinks(ctx, s.db)
}

func (s *Service) Get(ctx context.Context, id int64) (*opsdb.PortalLink, error) {
	return opsdb.FindPortalLinkByID(ctx, s.db, id)
}

func (s *Service) Create(ctx context.Context, in CreateInput) (*opsdb.PortalLink, error) {
	if err := urlvalidator.Validate(ctx, in.URL, s.mode); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	if in.Name == "" || in.Category == "" {
		return nil, fmt.Errorf("%w: name and category are required", ErrInvalidInput)
	}
	openMode := in.OpenMode
	if openMode == "" {
		openMode = "new_tab"
	}
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	now := time.Now()
	pl := &opsdb.PortalLink{
		Name: in.Name, URL: in.URL, Category: in.Category, Region: in.Region,
		Icon: in.Icon, DisplayOrder: in.DisplayOrder, OpenMode: openMode, Enabled: enabled,
		CreatedAt: now, UpdatedAt: now,
	}
	if err := opsdb.CreatePortalLink(ctx, s.db, pl); err != nil {
		if isUniqueViolation(err) {
			return nil, ErrDuplicate
		}
		return nil, err
	}
	return pl, nil
}

func (s *Service) Update(ctx context.Context, id int64, in UpdateInput) (*opsdb.PortalLink, error) {
	fields := map[string]any{"updated_at": time.Now()}
	if in.Name != nil {
		fields["name"] = *in.Name
	}
	if in.URL != nil {
		if err := urlvalidator.Validate(ctx, *in.URL, s.mode); err != nil {
			return nil, fmt.Errorf("%w: %v", ErrInvalidInput, err)
		}
		fields["url"] = *in.URL
	}
	if in.Category != nil {
		fields["category"] = *in.Category
	}
	if in.Region != nil {
		fields["region"] = *in.Region
	}
	if in.Icon != nil {
		fields["icon"] = *in.Icon
	}
	if in.DisplayOrder != nil {
		fields["display_order"] = *in.DisplayOrder
	}
	if in.OpenMode != nil {
		fields["open_mode"] = *in.OpenMode
	}
	if in.Enabled != nil {
		fields["enabled"] = *in.Enabled
	}
	if err := opsdb.UpdatePortalLink(ctx, s.db, id, fields); err != nil {
		if isUniqueViolation(err) {
			return nil, ErrDuplicate
		}
		return nil, err
	}
	return opsdb.FindPortalLinkByID(ctx, s.db, id)
}

func (s *Service) SoftDelete(ctx context.Context, id int64) error {
	return opsdb.SetPortalLinkEnabled(ctx, s.db, id, false)
}

// isUniqueViolation 检测 SQLite UNIQUE 约束冲突。
// SQLite 错误信息格式："UNIQUE constraint failed: portal_link.name, portal_link.url"
func isUniqueViolation(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "unique") || strings.Contains(msg, "duplicate")
}
