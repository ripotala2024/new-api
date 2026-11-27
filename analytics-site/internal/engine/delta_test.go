package engine

import (
	"context"
	"testing"
	"time"
)
func TestPhysicalParquetDelta(t *testing.T){
	ctx,cancel:=context.WithTimeout(context.Background(),60*time.Second)
	defer cancel()
	if _,err:=DeltaSmoke(ctx,t.TempDir(),400);err!=nil{t.Fatal(err)}
}

func TestLocalIdentityAndArchive(t *testing.T){
	tz,err:=time.LoadLocation("Asia/Shanghai")
	if err!=nil{t.Fatal(err)}
	f,_,err:=(Fact{LogID:4,CreatedAt:1,Type:2}).normalized("local",tz)
	if err!=nil||f.Site!="local"||f.SourceID!=4{t.Fatalf("%+v %v",f,err)}
	_,_,err=(Fact{LogID:4,SourceID:99,CreatedAt:1,Type:2}).normalized("local",tz)
	if err==nil{t.Fatal("archive row accepted without origin site")}
}
