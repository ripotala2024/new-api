package mirror

import(
 "os"
 "path/filepath"
 "strconv"
 "strings"
 "time"
)
type DeviceSample struct{
 ReadBytes int64 `json:"read_bytes"`
 WriteBytes int64 `json:"write_bytes"`
 ReadOps int64 `json:"read_ops"`
 WriteOps int64 `json:"write_ops"`
}
type ResourceSample struct{
 Time int64 `json:"time_unix_nano"`
 CPU string `json:"cpu_max"`
 CPUStat string `json:"cpu_stat"`
 CPUPressure string `json:"cpu_pressure"`
 MemoryStat string `json:"memory_stat"`
 MemoryPressure string `json:"memory_pressure"`
 IOPressure string `json:"io_pressure"`
 MemoryMax string `json:"memory_max"`
 MemoryCurrent string `json:"memory_current"`
 MemoryPeak string `json:"memory_peak"`
 MemoryEvents string `json:"memory_events"`
 IOStat string `json:"io_stat"`
 IOMax string `json:"io_max"`
 Devices map[string]DeviceSample `json:"devices"`
}
func resourceSample()ResourceSample{
 r:=ResourceSample{Time:time.Now().UnixNano(),Devices:map[string]DeviceSample{}}
 root:="/sys/fs/cgroup"
 b,_:=os.ReadFile("/proc/self/cgroup")
 found:=false
 for _,line:=range strings.Split(string(b),"\n"){
  if strings.HasPrefix(line,"0::"){
   member:=strings.TrimPrefix(line,"0::");candidate:=filepath.Join(root,strings.TrimPrefix(member,"/"))
   if _,e:=os.Stat(filepath.Join(candidate,"cpu.max"));e==nil{root=candidate;found=true}
   break
  }
 }
 if !found{return r}
 read:=func(name string)string{b,e:=os.ReadFile(filepath.Join(root,name));if e!=nil{return ""};return strings.TrimSpace(string(b))}
 r.CPU=read("cpu.max");r.CPUStat=read("cpu.stat");r.CPUPressure=read("cpu.pressure");r.MemoryStat=read("memory.stat");r.MemoryPressure=read("memory.pressure");r.IOPressure=read("io.pressure");r.MemoryMax=read("memory.max");r.MemoryCurrent=read("memory.current");r.MemoryPeak=read("memory.peak");r.MemoryEvents=read("memory.events");r.IOStat=read("io.stat");r.IOMax=read("io.max")
 for _,line:=range strings.Split(r.IOStat,"\n"){
  parts:=strings.Fields(line);if len(parts)<2{continue}
  var d DeviceSample
  for _,field:=range parts[1:]{k,v,ok:=strings.Cut(field,"=");if !ok{continue};n,e:=strconv.ParseInt(v,10,64);if e!=nil{continue};switch k{case "rbytes":d.ReadBytes=n;case "wbytes":d.WriteBytes=n;case "rios":d.ReadOps=n;case "wios":d.WriteOps=n}}
  r.Devices[parts[0]]=d
 }
 return r
}
