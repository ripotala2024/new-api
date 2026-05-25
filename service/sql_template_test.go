package service

import (
	"testing"

	"github.com/QuantumNous/new-api/pkg/sqltpl"
)

func TestTemplateCache_GetAfterSet(t *testing.T) {
	c := newTemplateCache()
	tpl := &sqltpl.Template{Name: "x", Enabled: true, DbOp: sqltpl.DbOpQuery, SQLText: "SELECT 1"}
	c.set(tpl)
	got, ok := c.get("x")
	if !ok || got.Name != "x" {
		t.Fatalf("get after set failed: %v %v", got, ok)
	}
}

func TestTemplateCache_GetReturnsFalseWhenDisabled(t *testing.T) {
	c := newTemplateCache()
	tpl := &sqltpl.Template{Name: "x", Enabled: false}
	c.set(tpl)
	if _, ok := c.get("x"); ok {
		t.Fatalf("disabled template should not be returned by get")
	}
}

func TestTemplateCache_DeleteRemoves(t *testing.T) {
	c := newTemplateCache()
	c.set(&sqltpl.Template{Name: "x", Enabled: true})
	c.delete("x")
	if _, ok := c.get("x"); ok {
		t.Fatalf("deleted template should not exist")
	}
}

func TestTemplateCache_ReplaceAllAtomic(t *testing.T) {
	c := newTemplateCache()
	c.set(&sqltpl.Template{Name: "old", Enabled: true})
	c.replaceAll([]*sqltpl.Template{
		{Name: "new1", Enabled: true},
		{Name: "new2", Enabled: true},
	})
	if _, ok := c.get("old"); ok {
		t.Fatalf("old should be evicted by replaceAll")
	}
	if _, ok := c.get("new1"); !ok {
		t.Fatalf("new1 should exist")
	}
}
