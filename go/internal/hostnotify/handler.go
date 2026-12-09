package hostnotify

import (
	"bytes"
	"context"
	"errors"
	"html/template"
	"log/slog"
	"net/http"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Executor carries out one consumed action. Each action kind registers one.
type Executor interface {
	Execute(ctx context.Context, action Action) error
}

type ExecutorFunc func(ctx context.Context, action Action) error

func (f ExecutorFunc) Execute(ctx context.Context, action Action) error {
	return f(ctx, action)
}

type Handler struct {
	DB        *pgxpool.Pool
	Secret    string
	Executors map[string]Executor
}

// RegisterRoutes mounts GET and POST /a/{token}. GET only renders the confirmation
// card, so an email link scanner that fetches it cannot spend the token.
func RegisterRoutes(mux *http.ServeMux, h *Handler) {
	mux.HandleFunc("GET /a/{token}", h.confirm)
	mux.HandleFunc("POST /a/{token}", h.execute)
}

func (h *Handler) confirm(w http.ResponseWriter, r *http.Request) {
	raw := r.PathValue("token")
	s, err := PeekToken(r.Context(), h.DB, h.Secret, raw)
	if errors.Is(err, ErrNotFound) {
		writePage(w, http.StatusGone, gonePage)
		return
	}
	if err != nil {
		slog.ErrorContext(r.Context(), "host action peek failed", "err", err)
		writePage(w, http.StatusInternalServerError, failedPage)
		return
	}
	if h.Executors[s.ActionKind] == nil {
		writePage(w, http.StatusInternalServerError, unavailablePage)
		return
	}
	text := confirmCopy[s.ActionKind]
	writePage(w, http.StatusOK, pageData{
		Title:   text.Heading,
		Heading: text.Heading,
		Body:    text.Body,
		Token:   raw,
		Button:  text.Button,
	})
}

func (h *Handler) execute(w http.ResponseWriter, r *http.Request) {
	raw := r.PathValue("token")
	s, err := PeekToken(r.Context(), h.DB, h.Secret, raw)
	if errors.Is(err, ErrNotFound) {
		writePage(w, http.StatusGone, gonePage)
		return
	}
	if err != nil {
		slog.ErrorContext(r.Context(), "host action peek failed", "err", err)
		writePage(w, http.StatusInternalServerError, failedPage)
		return
	}
	executor := h.Executors[s.ActionKind]
	if executor == nil {
		writePage(w, http.StatusInternalServerError, unavailablePage)
		return
	}
	action, err := ConsumeToken(r.Context(), h.DB, h.Secret, raw)
	if errors.Is(err, ErrNotFound) {
		writePage(w, http.StatusGone, gonePage)
		return
	}
	if err != nil {
		slog.ErrorContext(r.Context(), "host action consume failed", "err", err)
		writePage(w, http.StatusInternalServerError, failedPage)
		return
	}
	if err := executor.Execute(r.Context(), action); err != nil {
		slog.ErrorContext(r.Context(), "host action failed", "kind", action.ActionKind, "err", err)
		writePage(w, http.StatusInternalServerError, failedPage)
		return
	}
	writePage(w, http.StatusOK, donePage)
}

type pageData struct {
	Title   string
	Heading string
	Body    string
	Token   string
	Button  string
}

type confirmText struct {
	Heading string
	Body    string
	Button  string
}

var confirmCopy = map[string]confirmText{
	KindLeonSendDraft: {
		Heading: "Send this reply?",
		Body:    "The drafted reply goes to the guest from your address.",
		Button:  "Send reply",
	},
	KindUbyportRetry: {
		Heading: "Retry this filing?",
		Body:    "The UbyPort submission is queued to run again.",
		Button:  "Retry filing",
	},
	KindCleanerReleasePin: {
		Heading: "Release the door code?",
		Body:    "The cleaner's door code is released for this turnover.",
		Button:  "Release code",
	},
}

var (
	gonePage        = pageData{Title: "Link no longer works", Heading: "This link has expired", Body: "It was already used or is past its time. Open UbyHost to get a fresh one."}
	donePage        = pageData{Title: "Done", Heading: "Done", Body: "You can close this page."}
	failedPage      = pageData{Title: "Not finished", Heading: "We could not finish that", Body: "The link is used up, so it will not work again. Open UbyHost to check the action."}
	unavailablePage = pageData{Title: "Not available", Heading: "This action is not available", Body: "Nothing changed. Open UbyHost to check the action."}
)

var pageTmpl = template.Must(template.New("host-action").Parse(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="color-scheme" content="light">
<meta name="robots" content="noindex">
<title>{{.Title}}</title>
<style>
body{margin:0;min-height:100vh;display:flex;align-items:center;justify-content:center;background:#f7f7f5;color:#20201e;font:16px/1.5 Manrope,system-ui,-apple-system,"Segoe UI",sans-serif}
main{box-sizing:border-box;width:min(92vw,420px);padding:28px;background:#fff;border:1px solid #deded9;border-radius:12px}
h1{margin:0 0 12px;font-size:22px;line-height:1.25}
p{margin:0 0 20px}
button{width:100%;min-height:44px;padding:12px 16px;border:0;border-radius:999px;background:#c85a52;color:#fff;font-size:16px;font-weight:600;cursor:pointer}
button:hover{background:#ad4942}
.muted{margin:16px 0 0;color:#73736e;font-size:14px}
</style>
</head>
<body>
<main>
<h1>{{.Heading}}</h1>
<p>{{.Body}}</p>
{{if .Token}}<form method="post" action="/a/{{.Token}}"><button type="submit">{{.Button}}</button></form>
<p class="muted">Close this page to cancel. The link works once.</p>{{end}}
</main>
</body>
</html>
`))

func writePage(w http.ResponseWriter, status int, data pageData) {
	var buf bytes.Buffer
	if err := pageTmpl.Execute(&buf, data); err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Robots-Tag", "noindex")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'")
	w.WriteHeader(status)
	_, _ = w.Write(buf.Bytes())
}
