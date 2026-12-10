package assembly

import (
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path"
	"strings"
	"time"
)

// The optional frontend listener serves static content independently of the API.
func webServer(root, addr string) (*http.Server, error) {
	dir := os.DirFS(root)
	if index, err := fs.Stat(dir, "index.html"); err != nil || !index.Mode().IsRegular() {
		return nil, errors.New("web bundle requires index.html")
	}
	files := http.FileServer(http.FS(dir))
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		w.Header().Set("Cache-Control", "no-cache")
		if name != "" {
			info, err := fs.Stat(dir, name)
			if err == nil && info.Mode().IsRegular() {
				if strings.HasPrefix(name, "assets/") {
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				}
				files.ServeHTTP(w, r)
				return
			}
			if strings.HasPrefix(name, "assets/") {
				http.NotFound(w, r)
				return
			}
		}
		// Serve the SPA entry for client-side routes without redirecting the browser.
		req := r.Clone(r.Context())
		req.URL.Path = "/"
		files.ServeHTTP(w, req)
	})
	return &http.Server{Addr: addr, Handler: handler, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 90 * time.Second}, nil
}
