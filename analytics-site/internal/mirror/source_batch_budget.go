package mirror

import "context"

const defaultSourceBatchMB=4
const sourceBatchMBUnit=1000000
const sourceBatchMemoryRatio=8

type sourceBatchMBKey struct{}

func validSourceBatchMB(n int)bool{
 switch n{case 4,8,16,32,64:return true}
 return false
}
func bulkSourceBatchMB(n int)int{
 if n==0{return defaultSourceBatchMB}
 return n
}
func sourceBatchBytes(ctx context.Context)int{
 if n,ok:=ctx.Value(sourceBatchMBKey{}).(int);ok&&validSourceBatchMB(n){return n*sourceBatchMBUnit}
 return MaxBatchBytes
}
// Raw page bytes are not a total RSS bound. Decoded rows, driver buffers
// and DuckDB staging coexist. Reserve headroom with a conservative ratio.
func sourceBatchBudgetAllowed(n int,b EngineBudget)bool{
 return validSourceBatchMB(n)&&(n==defaultSourceBatchMB||n<=b.MemoryMB/sourceBatchMemoryRatio)
}
func sourcePageExceedsBytes(used,next,limit int)bool{
 return used>limit||next>limit-used
}
