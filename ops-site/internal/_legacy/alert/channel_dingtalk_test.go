package alert

import "testing"

func TestDingtalkSign(t *testing.T) {
	ts := int64(1622427132153)
	secret := "SECtest"
	sign := dingtalkSign(secret, ts)
	if sign == "" {
		t.Fatal("sign should not be empty")
	}
	if sign != dingtalkSign(secret, ts) {
		t.Fatal("sign should be deterministic")
	}
	if sign == dingtalkSign(secret, ts+1) {
		t.Fatal("sign should differ for different timestamps")
	}
}
