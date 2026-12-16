package main

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestSecurityHeadersMiddleware(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(securityHeadersMiddleware())
	r.GET("/", func(c *gin.Context) { c.String(http.StatusOK, "ok") })

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	required := []string{
		"X-Frame-Options",
		"X-Content-Type-Options",
		"Referrer-Policy",
		"Permissions-Policy",
		"Content-Security-Policy",
	}
	for _, hdr := range required {
		if w.Header().Get(hdr) == "" {
			t.Errorf("expected response header %s to be set", hdr)
		}
	}
}

func TestBuildCORSMiddleware(t *testing.T) {
	gin.SetMode(gin.TestMode)

	// 1. Default empty config disables cross-origin ACAO
	if mw := buildCORSMiddleware(""); mw != nil {
		t.Fatal("expected nil CORS middleware when CORS_ALLOWED_ORIGINS is empty")
	}

	// 2. Explicit origin allows only whitelisted origin
	mw := buildCORSMiddleware("https://cqidcnetflow.example.com")
	if mw == nil {
		t.Fatal("expected non-nil CORS middleware for explicit origin")
	}
	r := gin.New()
	r.Use(mw)
	r.GET("/api/v1/health", func(c *gin.Context) { c.Status(http.StatusOK) })

	reqAllowed := httptest.NewRequest(http.MethodGet, "/api/v1/health", nil)
	reqAllowed.Header.Set("Origin", "https://cqidcnetflow.example.com")
	wAllowed := httptest.NewRecorder()
	r.ServeHTTP(wAllowed, reqAllowed)
	if got := wAllowed.Header().Get("Access-Control-Allow-Origin"); got != "https://cqidcnetflow.example.com" {
		t.Fatalf("expected allowed origin header, got %q", got)
	}

	reqEvil := httptest.NewRequest(http.MethodGet, "/api/v1/health", nil)
	reqEvil.Header.Set("Origin", "https://evil.example.com")
	wEvil := httptest.NewRecorder()
	r.ServeHTTP(wEvil, reqEvil)
	if got := wEvil.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Fatalf("expected empty ACAO for untrusted origin, got %q", got)
	}
}
