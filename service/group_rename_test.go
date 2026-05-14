package service

import (
	"strings"
	"testing"
)

func TestValidateRename_OldEqualsNew(t *testing.T) {
	err := validateRename("vip", "vip")
	if err == nil || !strings.Contains(err.Error(), "同名") {
		t.Fatalf("expected same-name error, got %v", err)
	}
}

func TestValidateRename_ReservedOld(t *testing.T) {
	err := validateRename("default", "newname")
	if err == nil || !strings.Contains(err.Error(), "保留") {
		t.Fatalf("expected reserved-name error, got %v", err)
	}
	err = validateRename("auto", "newname")
	if err == nil || !strings.Contains(err.Error(), "保留") {
		t.Fatalf("expected reserved-name error, got %v", err)
	}
}

func TestValidateRename_EmptyName(t *testing.T) {
	err := validateRename("", "newname")
	if err == nil || !strings.Contains(err.Error(), "空") {
		t.Fatalf("expected empty-old error, got %v", err)
	}
	err = validateRename("oldname", "")
	if err == nil || !strings.Contains(err.Error(), "空") {
		t.Fatalf("expected empty-new error, got %v", err)
	}
}

func TestValidateRename_NewContainsComma(t *testing.T) {
	err := validateRename("vip", "new,name")
	if err == nil || !strings.Contains(err.Error(), "逗号") {
		t.Fatalf("expected comma error, got %v", err)
	}
}

func TestValidateRename_NewTooLong(t *testing.T) {
	long := strings.Repeat("a", 65)
	err := validateRename("vip", long)
	if err == nil || !strings.Contains(err.Error(), "长度") {
		t.Fatalf("expected length error, got %v", err)
	}
}

func TestValidateRename_NewIsReserved(t *testing.T) {
	err := validateRename("vip", "default")
	if err == nil || !strings.Contains(err.Error(), "保留") {
		t.Fatalf("expected reserved-new error, got %v", err)
	}
}

func TestValidateRename_HappyPath(t *testing.T) {
	if err := validateRename("vip", "premium"); err != nil {
		t.Fatalf("expected nil, got %v", err)
	}
}
