//go:build !linux
package mirror
type DeviceSample struct{ReadBytes,WriteBytes,ReadOps,WriteOps int64}
type ResourceSample struct{Time int64;CPU,CPUStat,CPUPressure,MemoryStat,MemoryPressure,IOPressure,MemoryMax,MemoryCurrent,MemoryPeak,MemoryEvents,IOStat,IOMax string;Devices map[string]DeviceSample}
func resourceSample()ResourceSample{return ResourceSample{}}
