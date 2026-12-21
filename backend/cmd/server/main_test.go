package main

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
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
	csp := w.Header().Get("Content-Security-Policy")
	if strings.Contains(csp, "cdn.jsdelivr.net") || strings.Contains(csp, "unsafe-eval") {
		t.Fatalf("expected strict offline CSP without CDN or unsafe-eval, got: %s", csp)
	}
}

func TestEmbeddedFrontendOffline(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	if err := registerEmbeddedFrontend(r); err != nil {
		t.Fatalf("registerEmbeddedFrontend failed: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 for /, got %d", w.Code)
	}
	html := w.Body.String()
	if !strings.Contains(html, `id="app"`) {
		t.Fatalf("expected Vue root container in index.html, got: %s", html)
	}
	if strings.Contains(html, "http://") || strings.Contains(html, "https://") || strings.Contains(html, "cdn.") {
		t.Fatalf("expected zero external CDN links in embedded index.html, got: %s", html)
	}

	re := regexp.MustCompile(`(/assets/[a-zA-Z0-9._-]+\.(js|css))`)
	matches := re.FindAllString(html, -1)
	if len(matches) < 2 {
		t.Fatalf("expected JS and CSS asset links in embedded index.html, got %v", matches)
	}
	for _, assetPath := range matches {
		aReq := httptest.NewRequest(http.MethodGet, assetPath, nil)
		aW := httptest.NewRecorder()
		r.ServeHTTP(aW, aReq)
		if aW.Code != http.StatusOK || aW.Body.Len() == 0 {
			t.Fatalf("expected 200 non-empty response for embedded asset %s, got code=%d len=%d", assetPath, aW.Code, aW.Body.Len())
		}
	}

	apiReq := httptest.NewRequest(http.MethodGet, "/api/v1/does-not-exist", nil)
	apiW := httptest.NewRecorder()
	r.ServeHTTP(apiW, apiReq)
	if apiW.Code != http.StatusNotFound {
		t.Fatalf("expected 404 JSON for missing /api/ path, got %d", apiW.Code)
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
