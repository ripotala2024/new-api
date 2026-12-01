package limits

import (
	"context"
	"testing"
	"time"
)

func TestPacing(t *testing.T) {
	l, err := New(4_000_000,100)
	if err != nil { t.Fatal(err) }
	now:=time.Unix(1,0)
	if d,e:=l.Delay(now,2_000_000,1); e!=nil || d!=500*time.Millisecond { t.Fatalf("%s %v",d,e) }
	if d,e:=l.Delay(now,1,50); e!=nil || d!=time.Second { t.Fatalf("%s %v",d,e) }
	if _,e:=l.Delay(now,4_000_001,1); e==nil { t.Fatal("oversized batch accepted") }
	ctx,cancel:=context.WithCancel(context.Background()); cancel()
	if e:=l.Wait(ctx,1,1); e!=context.Canceled { t.Fatalf("expected cancellation: %v",e) }
}
