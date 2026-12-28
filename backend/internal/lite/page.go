package lite

import (
	_ "embed"
	"net/http"
)

//go:embed page.html
var pageHTML []byte

// servePage mengirim halaman Lite. Halaman boleh terbuka (tailnet saja di
// level jaringan); tanpa API key yang benar data tidak keluar karena
// /api/lite/* yang menjaga, bukan halaman ini.
func servePage(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("Content-Security-Policy",
		"default-src 'self'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; "+
			"connect-src 'self'; img-src data:; frame-ancestors 'none'; base-uri 'none'")
	_, _ = w.Write(pageHTML)
}
