package limits

import (
	"context"
	"errors"
	"io"
	"time"
)

// CopyStats counts actual application operations/bytes and conservatively
// reserved bytes, not disk IOPS. A single read/write may cause multiple,
// deferred or no physical I/O operations.
type CopyStats struct {
	ReadBytes int64
	WrittenBytes int64
	ReadOps int64
	WriteOps int64
	ChargedBytes int64
	Elapsed time.Duration
}

// Copy transfers bounded chunks through an application read+write budget.
// The caller must own the source/destination lifecycle, perform checksum/fsync
// validation and publish only a successful candidate. In particular, this
// cannot regulate DuckDB's native internal I/O, fsync, or kernel writeback.
func (l *Limiter) Copy(ctx context.Context,dst io.Writer,src io.Reader)(stats CopyStats,err error){
	start:=time.Now()
	defer func(){stats.Elapsed=time.Since(start)}()
	if src==nil||dst==nil{return stats,errors.New("nil copy stream")}
	chunk:=int64(64*1024)
	if l.bytesPerSecond<chunk{chunk=l.bytesPerSecond}
	buf:=make([]byte,int(chunk))
	emptyReads:=0
	for{
		// Reserve the maximum possible read before issuing the operation. This
		// intentionally over-reserves the last short read and EOF probe.
		if err=l.Wait(ctx,chunk,1);err!=nil{return stats,err}
		stats.ChargedBytes+=chunk
		n,readErr:=src.Read(buf)
		stats.ReadOps++
		if n<0||n>len(buf){return stats,errors.New("invalid reader count")}
		stats.ReadBytes+=int64(n)
		if n>0{
			emptyReads=0
			if err=l.Wait(ctx,int64(n),1);err!=nil{return stats,err}
			stats.ChargedBytes+=int64(n)
			written,writeErr:=dst.Write(buf[:n]);stats.WriteOps++
			if written<0||written>n{return stats,errors.New("invalid writer count")}
			stats.WrittenBytes+=int64(written)
			if writeErr!=nil{return stats,writeErr}
			if written!=n{return stats,io.ErrShortWrite}
		}else if readErr==nil{
			emptyReads++
			if emptyReads>=100{return stats,io.ErrNoProgress}
		}
		if readErr==io.EOF{return stats,nil}
		if readErr!=nil{return stats,readErr}
	}
}
