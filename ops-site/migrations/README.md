# ops-site/migrations/

> 真实迁移文件位于 `ops-site/internal/repo/opsdb/migrations/`，本目录仅作为架构 §Naming Patterns "ops-site/migrations/<UTC-timestamp>_<purpose>.sql" 的可寻迹索引。
>
> 真实位置受 `//go:embed` 边界约束（embed 文件必须在声明所在 Go 包目录或子目录内）。
>
> 添加新迁移：在 `internal/repo/opsdb/migrations/` 下新增 `<UTC-timestamp>_<purpose>.sql`，按文件名升序自动执行；不回滚不修改既有 baseline。
