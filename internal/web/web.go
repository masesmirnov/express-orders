package web

import (
	"embed"
	"encoding/json"
	"io/fs"
	"net/http"
)

//go:embed static
var files embed.FS

const contentSecurityPolicy = "default-src 'self'; script-src 'self' https://api-maps.yandex.ru https://*.api-maps.yandex.ru https://yastatic.net; connect-src 'self' https://api-maps.yandex.ru https://*.api-maps.yandex.ru https://*.maps.yandex.net https://suggest-maps.yandex.ru https://geocode-maps.yandex.ru; img-src 'self' data: https://api-maps.yandex.ru https://*.api-maps.yandex.ru https://*.maps.yandex.net https://yastatic.net; style-src 'self' https://cdn.jsdelivr.net https://api-maps.yandex.ru https://*.api-maps.yandex.ru https://yastatic.net; font-src https://cdn.jsdelivr.net; worker-src data: https://api-maps.yandex.ru https://*.api-maps.yandex.ru https://yastatic.net; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"

// Handler serves the storefront and the operator console. The pages are built
// into the binary, so the gateway needs no files next to it.
func Handler(mapsKey, suggestKey, geocoderKey string) http.Handler {
	static, err := fs.Sub(files, "static")
	if err != nil {
		panic(err)
	}
	server := http.FileServerFS(static)
	maps, err := json.Marshal(map[string]string{"key": mapsKey, "suggest": suggestKey, "geocoder": geocoderKey})
	if err != nil {
		panic(err)
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header := w.Header()
		header.Set("Cache-Control", "no-cache")
		header.Set("Content-Security-Policy", contentSecurityPolicy)
		header.Set("X-Content-Type-Options", "nosniff")
		header.Set("Referrer-Policy", "strict-origin")
		if r.URL.Path == "/assets/maps.json" {
			header.Set("Content-Type", "application/json")
			_, _ = w.Write(maps)
			return
		}
		server.ServeHTTP(w, r)
	})
}
