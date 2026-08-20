package webui

import (
	"bytes"
	"embed"
	"errors"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strings"
	"time"
)

//go:embed dist
var embedded embed.FS

type handler struct {
	api    http.Handler
	assets fs.FS
}

func Handler(api http.Handler) (http.Handler, error) {
	if api == nil {
		return nil, errors.New("API handler is required")
	}
	assets, err := fs.Sub(embedded, "dist")
	if err != nil {
		return nil, err
	}
	return &handler{api: api, assets: assets}, nil
}

func (handler *handler) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	if request.URL.Path == "/api" || strings.HasPrefix(request.URL.Path, "/api/") {
		handler.api.ServeHTTP(writer, request)
		return
	}
	if request.Method != http.MethodGet && request.Method != http.MethodHead {
		writer.Header().Set("Allow", "GET, HEAD")
		http.Error(writer, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	cleaned := strings.TrimPrefix(path.Clean("/"+request.URL.Path), "/")
	if cleaned == "." || cleaned == "" {
		cleaned = "index.html"
	}
	if cleaned == "tools/pdf" || cleaned == "tools/pdf/" {
		cleaned = "tools/pdf/index.html"
	}
	data, err := fs.ReadFile(handler.assets, cleaned)
	if err != nil {
		// Each Svelte entry owns its client-side routes. API paths never reach
		// this fallback, so an API typo cannot accidentally return HTML with 200.
		if strings.HasPrefix(cleaned, "tools/pdf/") {
			cleaned = "tools/pdf/index.html"
		} else {
			cleaned = "index.html"
		}
		data, err = fs.ReadFile(handler.assets, cleaned)
		if err != nil {
			http.Error(writer, "web interface unavailable", http.StatusInternalServerError)
			return
		}
	}
	contentType := mime.TypeByExtension(path.Ext(cleaned))
	if contentType != "" {
		writer.Header().Set("Content-Type", contentType)
	}
	if strings.HasPrefix(cleaned, "assets/") {
		writer.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		writer.Header().Set("Cache-Control", "no-cache")
	}
	http.ServeContent(writer, request, cleaned, time.Time{}, bytes.NewReader(data))
}
