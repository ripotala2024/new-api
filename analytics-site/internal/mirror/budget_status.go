package mirror

// Read-only admission ceilings; no Docker socket, Kubernetes token, or host
// privileges are required. Unknown limits use conservative fallback values.
func(s *Server) engineBudgetLimits()map[string]any{
 r:=resourceSample()
 memory,threads:=s.store.budgetCeiling(r)
 _,free,known:=storageCapacity(s.store.Root)
 return map[string]any{"max_memory_mb":memory,"max_threads":threads,"disk_free_bytes":free,"disk_known":known,"default_bulk":s.store.maintenanceBudget()}
}
