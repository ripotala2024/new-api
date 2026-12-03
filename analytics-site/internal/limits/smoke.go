package limits

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// SmokeFileCopy exercises controlled application file reads/writes in a private
// temporary fixture directory. Verification reads and fsync are explicitly
// outside the paced transfer; this is not a physical disk throughput test.
func SmokeFileCopy(ctx context.Context,root string,bytesPerSecond,opsPerSecond int64)(CopyStats,error){
	var stats CopyStats
	l,err:=New(bytesPerSecond,opsPerSecond);if err!=nil{return stats,err}
	source:=filepath.Join(root,"paced-source.bin");dest:=filepath.Join(root,"paced-copy.bin")
	f,err:=os.OpenFile(source,os.O_CREATE|os.O_EXCL|os.O_WRONLY,0600);if err!=nil{return stats,err}
	pattern:=make([]byte,64*1024)
	for i:=range pattern{pattern[i]=byte(i%251)}
	for i:=0;i<16;i++{if _,err=f.Write(pattern);err!=nil{f.Close();return stats,err}}
	if err=f.Close();err!=nil{return stats,err}
	src,err:=os.Open(source);if err!=nil{return stats,err};defer src.Close()
	dst,err:=os.OpenFile(dest,os.O_CREATE|os.O_EXCL|os.O_WRONLY,0600);if err!=nil{return stats,err}
	stats,err=l.Copy(ctx,dst,src)
	if err!=nil{dst.Close();return stats,err}
	if err=dst.Sync();err!=nil{dst.Close();return stats,err}
	if err=dst.Close();err!=nil{return stats,err}
	sum:=func(path string)(string,error){f,err:=os.Open(path);if err!=nil{return "",err};defer f.Close();h:=sha256.New();if _,err=io.Copy(h,f);err!=nil{return "",err};return fmt.Sprintf("%x",h.Sum(nil)),nil}
	a,err:=sum(source);if err!=nil{return stats,err}
	b,err:=sum(dest);if err!=nil{return stats,err}
	if a!=b||stats.ReadBytes!=1_048_576||stats.WrittenBytes!=1_048_576{return stats,errors.New("paced copy fixture mismatch")}
	return stats,nil
}
