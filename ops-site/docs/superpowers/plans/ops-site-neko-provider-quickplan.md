# ops-site Neko Provider 快速实施计划

## 目标
在 ops-site 余额查询系统中新增 Neko RPA provider。

## 改动文件
1. `internal/feature/datasource/rpa_adapter.go` - 在 `rpaAdapters` map 中新增 `"neko"` 条目
2. `internal/feature/datasource/rpa_adapter_test.go` - 新增测试文件，验证 adapter 注册

## 实施步骤

### 1. 新增 Neko adapter 注册
在 `rpaAdapters` map 的 `"bigmodel"` 条目后新增：
```go
"neko": {Name: "neko", Extract: `<压缩的 JS>`},
```

JS 逻辑（压缩后）：
```javascript
(async()=>{try{const r=await fetch('/api/usage/summary',{credentials:'include'});if(r.status===401||r.status===403)return JSON.stringify({ok:false,err:'auth-expired'});const j=await r.json();const d=j.data||j;const num=x=>x==null?null:parseFloat(x);const value=num(d.balance);if(value==null)return JSON.stringify({ok:false,err:'no-balance'});const todayStats=d.today&&d.today.stats&&d.today.stats[0];const today=todayStats?num(todayStats.total_quota):null;const month=d.month?num(d.month.total_quota):null;return JSON.stringify({ok:true,value,today,month,raw:'neko-api'});}catch(e){const m=String(e);return JSON.stringify({ok:false,err:/auth-expired/.test(m)?'auth-expired':m})}})()
```

### 2. 新增单元测试
创建 `internal/feature/datasource/rpa_adapter_test.go`：
- `TestLookupRPAAdapter_Neko` - 验证 Neko adapter 存在
- `TestRPAAdapterNames_ContainsNeko` - 验证 adapter 列表包含 "neko"

## 验证方式
1. 编译：`go build ./cmd/ops-site`
2. 单元测试：`go test ./internal/feature/datasource -run TestRPAAdapter`
3. 手动集成测试：
   - 启动 CDP 容器并登录 Neko
   - 在数据源设置中添加 Neko 站点
   - 触发余额查询，验证数据写入 `ds_balance_snapshots`

## 预估时间
15 分钟
