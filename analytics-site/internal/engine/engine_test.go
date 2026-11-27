package engine

import (
	"context"
	"testing"
	"time"
)
func TestParquetRoundTrip(t *testing.T){
	ctx,cancel:=context.WithTimeout(context.Background(),30*time.Second);defer cancel()
	if _,err:=Smoke(ctx,t.TempDir(),400);err!=nil{t.Fatal(err)}
}
