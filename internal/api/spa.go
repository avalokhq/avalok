package api

import (
	"io/fs"
	"net/http"
	"path"
	"strings"

	"github.com/avalokhq/avalok/internal/webui"
)

const notBuiltPage = `<!doctype html><html><head><meta charset="utf-8"><title>Avalok</title>
<style>body{font-family:system-ui,sans-serif;max-width:40rem;margin:4rem auto;padding:0 1rem;color:#222;line-height:1.5}
code{background:#f3f3f3;padding:.1rem .3rem;border-radius:4px}</style></head><body>
<h1>Avalok is running</h1>
<p>The API is up, but this build has no web interface embedded.</p>
<p>Use the official image (<code>ghcr.io/avalokhq/avalok</code>), or build from source with <code>./build.sh</code>,
which builds the frontend first.</p>
<p>Health: <a href="/healthz">/healthz</a> &middot; Version: <a href="/api/v1/version">/api/v1/version</a></p>
</body></html>`

// spa serves the embedded frontend. Unknown paths get index.html so client-side routes work;
// hashed assets are cached for a year, index.html never.
func (s *Server) spa() http.Handler {
	if !webui.Built() {
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(notBuiltPage))
		})
	}
	root := webui.FS()
	files := http.FileServerFS(root)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		p := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if p != "" && p != "index.html" {
			if st, err := fs.Stat(root, p); err == nil && !st.IsDir() {
				if strings.HasPrefix(p, "assets/") {
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				}
				files.ServeHTTP(w, r)
				return
			}
			if path.Ext(p) != "" && !strings.HasSuffix(p, ".html") {
				http.NotFound(w, r) // a missing asset, not a client route
				return
			}
		}
		w.Header().Set("Cache-Control", "no-cache")
		http.ServeFileFS(w, r, root, "index.html")
	})
}
