package handler

import (
	_ "embed"
	"net/http"

	"github.com/swaggo/swag"
)

//go:embed apidocs.html
var apiDocsPage []byte

func (h *common) apiDocs(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(apiDocsPage)
}

func (h *common) apiSpec(w http.ResponseWriter, r *http.Request) {
	spec, err := swag.ReadDoc()
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_, _ = w.Write([]byte(spec))
}
