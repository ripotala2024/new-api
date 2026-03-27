package handler

import (
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"

	"github.com/gin-gonic/gin"
)

var traefikAPIURL string

func init() {
	traefikAPIURL = os.Getenv("TRAEFIK_API_URL")
	if traefikAPIURL == "" {
		traefikAPIURL = "http://traefik:8080"
	}
}

// ProxyTraefikAPI 代理 Traefik API 请求
func ProxyTraefikAPI(c *gin.Context) {
	target, err := url.Parse(traefikAPIURL)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "invalid traefik url"})
		return
	}
	proxy := httputil.NewSingleHostReverseProxy(target)
	proxy.ServeHTTP(c.Writer, c.Request)
}
