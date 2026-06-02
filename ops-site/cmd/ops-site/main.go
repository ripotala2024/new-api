package main

import (
	"fmt"
	"log"

	"github.com/QuantumNous/new-api/ops-site/internal/config"
	"github.com/QuantumNous/new-api/ops-site/internal/server"
)

func main() {
	// 加载配置
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("Failed to load config: %v", err)
	}

	// 创建路由
	router := server.NewRouter(cfg)

	// 启动服务器
	addr := fmt.Sprintf(":%d", cfg.Port)
	fmt.Printf("ops-site listening on %s\n", addr)

	if err := router.Run(addr); err != nil {
		log.Fatalf("Failed to start server: %v", err)
	}
}
