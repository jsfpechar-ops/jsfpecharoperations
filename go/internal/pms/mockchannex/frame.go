package mockchannex

import (
	"net/http"
)

const frameHTML = `<!doctype html>
<html lang="cs">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Kanály (staging, mock)</title>
<style>
body{margin:0;padding:20px;font:15px/1.5 system-ui,sans-serif;color:#1f2430;background:#fff}
h1{font-size:18px;margin:0 0 4px}
p{margin:0 0 16px;color:#5b6270}
.mock{display:inline-block;margin-bottom:12px;padding:2px 8px;border-radius:999px;background:#fff4d6;color:#7a5200;font-size:12px;font-weight:600}
ul{list-style:none;margin:0;padding:0;border:1px solid #e3e6ec;border-radius:12px}
li{display:flex;align-items:center;justify-content:space-between;gap:12px;padding:12px 16px;border-top:1px solid #e3e6ec}
li:first-child{border-top:0}
.ok{color:#17663a;font-weight:600}
</style>
</head>
<body>
<span class="mock">CHANNEX MOCK · staging</span>
<h1>Připojené kanály</h1>
<p>Simulované připojení pro staging. Nic se neodesílá na Airbnb, Booking.com ani Vrbo.</p>
<ul>
<li><span>Airbnb</span><span class="ok">Připojeno</span></li>
<li><span>Booking.com</span><span class="ok">Připojeno</span></li>
<li><span>Vrbo</span><span class="ok">Připojeno</span></li>
</ul>
</body>
</html>
`

// FrameHandler serves the staging stand-in for the Channex headless Channel iFrame.
// It is static, sets no cookies, and never echoes query values.
func FrameHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
			return
		}
		h := w.Header()
		h.Set("Content-Type", "text/html; charset=utf-8")
		h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; frame-ancestors 'self'; base-uri 'none'; form-action 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Cache-Control", "no-store")
		_, _ = w.Write([]byte(frameHTML))
	})
}
