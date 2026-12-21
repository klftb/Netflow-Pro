package main

import (
	"embed"
	"io/fs"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

//go:embed all:dist
var embeddedUIFS embed.FS

func registerEmbeddedFrontend(r *gin.Engine) error {
	distFS, err := fs.Sub(embeddedUIFS, "dist")
	if err != nil {
		return err
	}

	serveIndex := func(c *gin.Context) {
		indexBytes, readErr := fs.ReadFile(distFS, "index.html")
		if readErr != nil {
			c.String(http.StatusNotFound, "Frontend bundle not found")
			return
		}
		c.Header("Cache-Control", "no-store, no-cache, must-revalidate")
		c.Data(http.StatusOK, "text/html; charset=utf-8", indexBytes)
	}

	r.GET("/", serveIndex)
	r.HEAD("/", serveIndex)

	assetsFS, err := fs.Sub(distFS, "assets")
	if err == nil {
		fileServer := http.StripPrefix("/assets/", http.FileServer(http.FS(assetsFS)))
		r.GET("/assets/*filepath", func(c *gin.Context) {
			c.Header("Cache-Control", "public, max-age=31536000, immutable")
			fileServer.ServeHTTP(c.Writer, c.Request)
		})
	}

	r.NoRoute(func(c *gin.Context) {
		p := c.Request.URL.Path
		if strings.HasPrefix(p, "/api/") {
			c.JSON(http.StatusNotFound, gin.H{"code": 404, "message": "API endpoint not found"})
			return
		}
		serveIndex(c)
	})
	return nil
}
