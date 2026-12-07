package web

import (
	"embed"
	"encoding/json"
	"io/fs"
	"net/http"
)

//go:embed static
var files embed.FS

const contentSecurityPolicy = "default-src 'self'; img-src 'self' data:; style-src 'self' https://cdn.jsdelivr.net; font-src https://cdn.jsdelivr.net; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"

// Handler serves the storefront and the operator console. The pages are built
// into the binary, so the gateway needs no files next to it.
func Handler(mapsKey, suggestKey string) http.Handler {
	static, err := fs.Sub(files, "static")
	if err != nil {
		panic(err)
	}
	server := http.FileServerFS(static)
	maps, err := json.Marshal(map[string]string{"key": mapsKey, "suggest": suggestKey})
	if err != nil {
		panic(err)
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header := w.Header()
		header.Set("Cache-Control", "no-cache")
		header.Set("Content-Security-Policy", contentSecurityPolicy)
		header.Set("X-Content-Type-Options", "nosniff")
		header.Set("Referrer-Policy", "no-referrer")
		if r.URL.Path == "/assets/maps.json" {
			header.Set("Content-Type", "application/json")
			_, _ = w.Write(maps)
			return
		}
		server.ServeHTTP(w, r)
	})
}
