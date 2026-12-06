package mirror

import (
 "testing"

 "github.com/stretchr/testify/require"
)

func TestOrdinaryCapacityBudget(t *testing.T){
 for _,tc:=range []struct{
  name,limit,cpu string
  peer,mb,threads int
 }{
  {"unknown","max","max 100000",0,512,1},
  {"small","1073741824","100000 100000",0,512,1},
  {"small with customer","1073741824","100000 100000",128,408,1},
  {"expanded","2147483648","200000 100000",128,945,2},
  {"large","4294967296","800000 100000",128,2019,4},
 }{
  t.Run(tc.name,func(t *testing.T){
   sample:=ResourceSample{MemoryMax:tc.limit,CPU:tc.cpu}
   mb,threads:=ordinaryBudgetCeiling(sample,tc.peer)
   require.Equal(t,tc.mb,mb)
   require.Equal(t,tc.threads,threads)
  })
 }
 small:=ResourceSample{MemoryMax:"1073741824",CPU:"100000 100000"}
 larger:=ResourceSample{MemoryMax:"2147483648",CPU:"200000 100000"}
 b:=EngineBudget{MemoryMB:768,Threads:1,SpillMB:8192}
 require.ErrorIs(t,validateOrdinaryBudget(b,small),errEngineBudget)
 require.ErrorIs(t,validateOrdinaryBudget(b,ResourceSample{}),errEngineBudget)
 require.NoError(t,validateOrdinaryBudget(b,larger))
 b.MemoryMB=1100
 require.ErrorIs(t,validateOrdinaryBudget(b,larger),errEngineBudget)
}

func TestExpandedPressureAdmission(t *testing.T){
 b:=EngineBudget{MemoryMB:896,Threads:2,SpillMB:8192}
 for _,tc:=range []struct{
  current,psi string
  want int
  blocked bool
 }{
  {"536870912","",896,false},
  {"1288490189","",590,false},
  {"1503238554","",375,false},
  {"1717986919","",161,false},
  {"1868310774","",0,true},
  {"1932735284","",0,true},
  {"536870912","full avg10=10.00",0,true},
  {"","",512,false},
 }{
  for _,strategy:=range []resourceStrategy{strategyBalanced,strategyPerformance}{
   got,err:=strategyReadBudget(strategy,b,ResourceSample{MemoryMax:"2147483648",MemoryCurrent:tc.current,MemoryPressure:tc.psi})
   if tc.blocked{require.ErrorIs(t,err,errResourcePressure);continue}
   require.NoError(t,err)
   require.Equal(t,tc.want,got.MemoryMB,"strategy %s current %s",strategy,tc.current)
  }
 }
 stable,err:=strategyReadBudget(strategyStable,b,ResourceSample{MemoryMax:"4294967296",MemoryCurrent:"536870912"})
 require.NoError(t,err)
 require.Equal(t,256,stable.MemoryMB)
 require.Equal(t,1,stable.Threads)
}

func TestProcessCapacityDefaults(t *testing.T){
 for _,tc:=range []struct{
  limit,cpu string
  mib int64
  procs int
 }{
  {"max","max 100000",160,1},
  {"1073741824","100000 100000",160,1},
  {"2147483648","200000 100000",256,2},
  {"4294967296","400000 100000",512,4},
  {"17179869184","800000 100000",1024,4},
 }{
  memory,procs:=processResourceDefaults(ResourceSample{MemoryMax:tc.limit,CPU:tc.cpu})
  require.Equal(t,tc.mib<<20,memory)
  require.Equal(t,tc.procs,procs)
 }
}


// The input's max must match the actual reservation rule, even after
// switching from a local value to ConfigMap desired values.
func TestRuntimeBudgetBoundsReflectCustomerReservation(t *testing.T){
 fields:=[]runtimeFieldView{{runtimeField:runtimeFieldMap()["ANALYTICS_DUCKDB_MEMORY_MB"]},{runtimeField:runtimeFieldMap()["ANALYTICS_DUCKDB_THREADS"]}}
 sample:=ResourceSample{MemoryMax:"2147483648",CPU:"200000 100000"}
 values:=map[string]string{customerAPIEnabled:"1","ANALYTICS_SELF_RANKING_MEMORY_MB":"128"}
 applyRuntimeBudgetBounds(fields,values,sample)
 require.Equal(t,945,fields[0].Max)
 require.Equal(t,2,fields[1].Max)
 values["ANALYTICS_SELF_RANKING_MEMORY_MB"]="256"
 applyRuntimeBudgetBounds(fields,values,sample)
 require.Equal(t,817,fields[0].Max)
 values[customerAPIEnabled]="0"
 values["ANALYTICS_SELF_RANKING_ENABLED"]="1"
 applyRuntimeBudgetBounds(fields,values,sample)
 require.Equal(t,1073,fields[0].Max)
 values[customerAPIEnabled]=""
 applyRuntimeBudgetBounds(fields,values,sample)
 require.Equal(t,817,fields[0].Max)
 delete(values,"ANALYTICS_SELF_RANKING_ENABLED")
 values["ANALYTICS_LOG_COMPAT_ENABLED"]="1"
 applyRuntimeBudgetBounds(fields,values,sample)
 require.Equal(t,1073,fields[0].Max)
 applyRuntimeBudgetBounds(fields,map[string]string{customerAPIEnabled:"1"},ResourceSample{MemoryMax:"1073741824",CPU:"100000 100000"})
 require.Equal(t,408,fields[0].Max)
 require.Equal(t,1,fields[1].Max)
}
