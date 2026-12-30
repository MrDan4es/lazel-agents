// Package webui serves the embedded browser chat UI built from webui/.
//
// The assets are compiled by Vite into runtime/webui/dist and embedded into
// the agent binary. Mounting is controlled by the lazel_agent(web_ui = True)
// flag and the runtime server Options.
package webui

import (
	"embed"
	"io/fs"
	"net/http"
	"path"
	"strings"
)

//go:embed dist
var distAssets embed.FS

// Handler returns an HTTP handler serving the embedded single-page chat UI.
// Unknown non-asset paths fall back to index.html so client-side routes work.
func Handler() http.Handler {
	sub, err := fs.Sub(distAssets, "dist")
	if err != nil {
		panic("webui: embedded dist directory is missing: " + err.Error())
	}
	files := http.FileServer(http.FS(sub))

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}

		name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if name == "" {
			name = "index.html"
		}
		if _, err := fs.Stat(sub, name); err != nil {
			if strings.HasPrefix(name, "assets/") {
				http.NotFound(w, r)
				return
			}
			// Serve the app shell for unknown non-asset paths.
			r = r.Clone(r.Context())
			r.URL.Path = "/"
		} else if name == "index.html" {
			// Serve index.html directly instead of letting http.FileServer
			// redirect /index.html to /.
			r = r.Clone(r.Context())
			r.URL.Path = "/"
		}

		if strings.HasPrefix(name, "assets/") {
			// Vite emits content-hashed asset names, safe to cache forever.
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		files.ServeHTTP(w, r)
	})
}
