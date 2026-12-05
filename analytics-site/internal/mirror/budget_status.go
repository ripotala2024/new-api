package mirror

// Read-only admission ceilings; no Docker socket, Kubernetes token, or host
// privileges are required. Unknown limits use conservative fallback values.
func(s *Server) engineBudgetLimits()map[string]any{
 r:=resourceSample()
 memory,threads:=s.store.budgetCeiling(r)
 configuredMemory,configuredThreads:=ordinaryBudgetCeiling(r,s.store.reservedMemoryMB)
 _,free,known:=storageCapacity(s.store.Root)
 return map[string]any{"max_memory_mb":memory,"max_threads":threads,"max_configured_memory_mb":configuredMemory,"max_configured_threads":configuredThreads,"disk_free_bytes":free,"disk_known":known,"source_batch_mb_options":[]int{4,8,16,32,64},"source_batch_memory_ratio":sourceBatchMemoryRatio,"default_bulk":s.store.maintenanceBudget()}
}
