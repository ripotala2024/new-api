package main

import (
	"context"
	"log"
	"time"

	"gorm.io/gorm"

	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
)

// bootstrapPortalLinks 检测空表则插入 5 条 starter，便于演示。
// 已有数据时直接返回，不覆盖。
func bootstrapPortalLinks(ctx context.Context, db *gorm.DB) error {
	n, err := opsdb.CountPortalLinks(ctx, db)
	if err != nil {
		return err
	}
	if n > 0 {
		log.Printf("[bootstrap] portal_link table already has %d rows, skip seed", n)
		return nil
	}

	now := time.Now()
	starters := []*opsdb.PortalLink{
		{Name: "号池-A", URL: "https://example.invalid/numpool-a", Category: "号池", Icon: "Database", DisplayOrder: 0, Enabled: true, OpenMode: "new_tab", CreatedAt: now, UpdatedAt: now},
		{Name: "工具-Token", URL: "https://example.invalid/tools/token", Category: "工具", Icon: "Key", DisplayOrder: 0, Enabled: true, OpenMode: "new_tab", CreatedAt: now, UpdatedAt: now},
		{Name: "工具-Logs", URL: "https://example.invalid/tools/logs", Category: "工具", Icon: "FileText", DisplayOrder: 1, Enabled: true, OpenMode: "new_tab", CreatedAt: now, UpdatedAt: now},
		{Name: "其它-A", URL: "https://example.invalid/region-a", Category: "其它", Icon: "Globe", DisplayOrder: 0, Enabled: true, OpenMode: "new_tab", CreatedAt: now, UpdatedAt: now},
		{Name: "其它-B", URL: "https://example.invalid/region-b", Category: "其它", Icon: "Globe", DisplayOrder: 1, Enabled: true, OpenMode: "new_tab", CreatedAt: now, UpdatedAt: now},
	}
	for _, pl := range starters {
		if err := opsdb.CreatePortalLink(ctx, db, pl); err != nil {
			return err
		}
	}
	log.Printf("[bootstrap] seeded %d portal_link starter rows", len(starters))
	log.Printf("[bootstrap] NOTE: starter URLs use .invalid TLD (RFC 6761 placeholder, will not resolve). " +
		"Visit /_admin/portal-links to replace with real URLs.")
	return nil
}
