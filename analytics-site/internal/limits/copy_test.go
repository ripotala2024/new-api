package limits

import (
	"bytes"
	"context"
	"io"
	"testing"
	"time"
)

func TestCopyReadWriteCombinedBudget(t *testing.T){
	l,err:=New(4_000_000,0);if err!=nil{t.Fatal(err)}
	data:=bytes.Repeat([]byte("p1"),500_000)
	var out bytes.Buffer
	ctx,cancel:=context.WithTimeout(context.Background(),5*time.Second);defer cancel()
	stats,err:=l.Copy(ctx,&out,bytes.NewReader(data));if err!=nil{t.Fatal(err)}
	if !bytes.Equal(data,out.Bytes())||stats.ReadBytes!=int64(len(data))||stats.WrittenBytes!=int64(len(data)){t.Fatalf("incorrect copy: %+v",stats)}
	if stats.Elapsed<500*time.Millisecond||stats.ChargedBytes<stats.ReadBytes+stats.WrittenBytes{t.Fatalf("combined budget was not charged: %+v",stats)}
}
type shortWriter struct{}
func(shortWriter)Write(p []byte)(int,error){return len(p)/2,nil}
func TestCopyFailsOnShortWriteOrCancel(t *testing.T){
	l,_:=New(4_000_000,0)
	if _,err:=l.Copy(context.Background(),shortWriter{},bytes.NewReader([]byte("fixture")));err!=io.ErrShortWrite{t.Fatalf("short write: %v",err)}
	ctx,cancel:=context.WithCancel(context.Background());cancel()
	if _,err:=l.Copy(ctx,io.Discard,bytes.NewReader([]byte("fixture")));err!=context.Canceled{t.Fatalf("cancel: %v",err)}
}
