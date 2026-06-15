package modeltest

import (
	"testing"

	"github.com/gin-gonic/gin"
)

func TestNewHandler_NotPanic(t *testing.T) {
	// NewHandler(nil) 不应 panic；svc 由调用方在运行时保证非 nil
	h := NewHandler(nil)
	if h == nil {
		t.Fatal("NewHandler returned nil")
	}
}

func TestRegister_RegistersAllRoutes(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := NewHandler(nil)
	r := gin.New()
	g := r.Group("/api/v1/modeltest")
	h.Register(g)
	if got, want := len(r.Routes()), 11; got != want {
		t.Fatalf("route count = %d, want %d", got, want)
	}
}
