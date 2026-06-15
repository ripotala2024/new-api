package station

import "testing"

func sample() *Registry {
	return New([]Station{
		{ID: "cn", Name: "国内", BaseURL: "https://cn.x", SK: "sk-cn", UID: 1},
		{ID: "us", Name: "国外", BaseURL: "https://us.x", SK: "sk-us", UID: 1},
	}, "us")
}

func TestRegistry_Get(t *testing.T) {
	r := sample()
	s, ok := r.Get("cn")
	if !ok || s.SK != "sk-cn" {
		t.Fatalf("Get(cn) = %+v ok=%v", s, ok)
	}
	if _, ok := r.Get("nope"); ok {
		t.Fatal("Get(nope) should be false")
	}
}

func TestRegistry_Default(t *testing.T) {
	if r := sample(); r.Default().ID != "us" {
		t.Fatalf("Default = %q, want us", r.Default().ID)
	}
}

func TestRegistry_AllOrderPreserved(t *testing.T) {
	all := sample().All()
	if len(all) != 2 || all[0].ID != "cn" || all[1].ID != "us" {
		t.Fatalf("All = %+v", all)
	}
}
