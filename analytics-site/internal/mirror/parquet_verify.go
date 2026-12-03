package mirror

import (
 "context"
 "database/sql"
 "errors"
 "fmt"
 "strings"
)

const maxValidationSegments=1024
var errParquetMismatch=errors.New("Parquet exact field mismatch")
func resourceRetryable(err error)bool{
 if err==nil||errors.Is(err,errParquetMismatch)||errors.Is(err,context.Canceled)||errors.Is(err,context.DeadlineExceeded){return false}
 s:=strings.ToLower(err.Error())
 return strings.Contains(s,"out of memory")||strings.Contains(s,"failed to pin block")||strings.Contains(s,"failed to allocate")||strings.Contains(s,"cannot allocate memory")||strings.Contains(s,"max_temp_directory_size")
}
func segmentCount(rows,target int64)int{
 n:=1;for n<maxValidationSegments&&rows>int64(n)*target{n*=2};return n
}
func bucketPredicate(keys string,n,b int)string{
 if n==1{return "TRUE"}
 return fmt.Sprintf("hash(%s) %% %d = %d",keys,n,b)
}
// Equal rows always map to the same bucket. Hash collisions merely put
// different rows into one bucket; equality is still checked on ALL columns,
// including NULLs and duplicate multiplicities, by exact EXCEPT ALL.
func compareSegments(ctx context.Context,parts int,compare func(int,int)error)error{
 var run func(int,int)error
 run=func(n,b int)error{
  if e:=ctx.Err();e!=nil{return e}
  e:=compare(n,b)
  if e==nil{return nil}
  if !resourceRetryable(e)||n>=maxValidationSegments{return fmt.Errorf("segment %d/%d: %w",b,n,e)}
  if e=run(n*2,b);e!=nil{return e};return run(n*2,b+n)
 }
 for b:=0;b<parts;b++{if e:=run(parts,b);e!=nil{return e}}
 return nil
}
func verifyParquet(ctx context.Context,db *sql.DB,table,path,cols,keys string,rows int64)error{
 var actual int64
 if e:=db.QueryRowContext(ctx,"SELECT count(*) FROM read_parquet("+quote(path)+")").Scan(&actual);e!=nil{return fmt.Errorf("Parquet count: %w",e)}
 if actual!=rows{return fmt.Errorf("%w: expected %d rows, got %d",errParquetMismatch,rows,actual)}
 return compareSegments(ctx,segmentCount(rows,8192),func(n,b int)error{
  where:=" WHERE "+bucketPredicate(keys,n,b)
  left:="SELECT "+cols+" FROM "+table+where
  right:="SELECT "+cols+" FROM read_parquet("+quote(path)+")"+where
  // Sequential directions avoid retaining two simultaneous large hash tables.
  for _,pair:=range [][2]string{{left,right},{right,left}}{
   var diff int64
   if e:=db.QueryRowContext(ctx,"SELECT count(*) FROM (("+pair[0]+") EXCEPT ALL ("+pair[1]+"))").Scan(&diff);e!=nil{return fmt.Errorf("Parquet exact comparison: %w",e)}
   if diff!=0{return fmt.Errorf("%w: %d differing rows",errParquetMismatch,diff)}
  }
  return nil
 })
}
