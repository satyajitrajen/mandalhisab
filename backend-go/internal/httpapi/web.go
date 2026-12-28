package httpapi

import (
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"

	contract "mandalhisab/api"
)

// Release describes the app build offered to people outside the app stores.
type Release struct {
	Version, MinVersion string
	Build, MinBuild     int
	Force               bool
	SizeMB              float64
}

func (a *api) registerWeb(mux *http.ServeMux) {
	mux.Handle("GET /api/v2/app/version", a.endpoint(a.version, false))
	mux.HandleFunc("GET /openapi.yaml", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/yaml; charset=utf-8")
		w.Write(contract.OpenAPI)
	})
	for _, path := range []string{"/doc", "/docs"} {
		mux.HandleFunc("GET "+path, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'")
			w.Write([]byte(docsPage))
		})
	}
	if a.webRoot == "" {
		return
	}
	// The published website is a single page that reads the path itself.
	for _, path := range []string{"/{$}", "/privacy", "/privacy-policy", "/terms", "/terms-and-conditions", "/delete-account", "/data-deletion"} {
		mux.HandleFunc("GET "+path, a.page("index.html"))
	}
	for _, name := range []string{"favicon.ico", "favicon.png", "favicon.svg", "icons.svg", "mandalhishob.png", "robots.txt", "sitemap.xml"} {
		mux.HandleFunc("GET /"+name, a.page(name))
	}
	mux.HandleFunc("GET /assets/{file}", func(w http.ResponseWriter, r *http.Request) {
		a.page(filepath.Join("assets", filepath.Base(r.PathValue("file"))))(w, r)
	})
	mux.HandleFunc("GET /download", func(w http.ResponseWriter, r *http.Request) {
		// About 70 MB: far longer than a normal response on a phone connection.
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(30 * time.Minute))
		w.Header().Set("Content-Type", "application/vnd.android.package-archive")
		w.Header().Set("Content-Disposition", `attachment; filename="MandalHishob.apk"`)
		a.page("mandalhishob.apk")(w, r)
	})
}

// page opens names inside the website folder only, and never lists a folder.
func (a *api) page(name string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		f, err := os.OpenInRoot(a.webRoot, name)
		if err != nil {
			w.Header().Del("Content-Type")
			w.Header().Del("Content-Disposition")
			http.NotFound(w, r)
			return
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil || info.IsDir() {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")
		http.ServeContent(w, r, info.Name(), info.ModTime(), f)
	}
}

// version keeps Laravel's field names: installed apps already read them.
func (a *api) version(r *http.Request, _ string) (any, error) {
	build, _ := strconv.Atoi(r.URL.Query().Get("buildNumber"))
	v := a.release
	return map[string]any{
		"updateAvailable": v.Build > build, "isForceUpdate": v.Build > build && (v.Force || build > 0 && build < v.MinBuild),
		"latestVersion": v.Version, "latestBuildNumber": v.Build, "minSupportedVersion": v.MinVersion,
		"releaseTitleMarathi": "नवीन अपडेट उपलब्ध आहे! 🚩", "releaseTitleEnglish": "New update available! 🚩",
		"releaseNotesMarathi": "• सुधारणा आणि त्रुटी दुरुस्ती", "releaseNotesEnglish": "• Improvements and bug fixes",
		"downloadUrl": a.publicURL + "/download", "apkSizeMb": v.SizeMB,
	}, nil
}

const docsPage = `<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>MandalHisab API</title><style>body{font:1rem/1.6 system-ui,sans-serif;max-width:40rem;margin:3rem auto;padding:0 1rem}</style></head><body>
<h1>MandalHisab API</h1><p>The API is described in <a href="/openapi.yaml">openapi.yaml</a>. Open that file in any OpenAPI viewer, such as Postman.</p></body></html>`
