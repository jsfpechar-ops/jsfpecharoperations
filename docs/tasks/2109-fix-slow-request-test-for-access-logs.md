# 2109: Update TestWrapSlowRequestLogsSafeFields for Phase 1 http_request access logs

Status: review
Depends on: 2108 | Base commit: 5d97132bb | Branch: cursor/otel-observability-phases-1-2-d43a
Executor: Haiku 5.5 | Fits one session: 30 tool calls, 60k tokens

## 1. Objective

Fix the single CI failure (`TestWrapSlowRequestLogsSafeFields` in `go/cmd/ubyhost-web/main_test.go`) where the pre-Phase-1 assertion `buf.Len() != 0` failed because `wrapWith` now emits a PII-safe `http_request` INFO access log for non-probe routes.

## 2. Context

Exact anchor in `go/cmd/ubyhost-web/main_test.go` (lines 322–331):
```go
	fast := m.wrapWith("/fast", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}, logger)
	fast.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/fast?secret=123", nil))
	if buf.Len() != 0 {
		t.Fatalf("fast request logged unexpectedly: %s", buf.String())
	}

	slow := m.wrapWith("/reservations/{id}", func(w http.ResponseWriter, r *http.Request) {
```

## 3. Files

| Path | Action | What |
|---|---|---|
| `go/cmd/ubyhost-web/main_test.go` | edit | Assert fast request does not emit `slow_request` or leak `secret=123`, then reset `buf` before testing the slow request |

No other file may change.

## 4. Steps

### Step 1: Update `TestWrapSlowRequestLogsSafeFields` in `go/cmd/ubyhost-web/main_test.go`

Replace:
```go
	if buf.Len() != 0 {
		t.Fatalf("fast request logged unexpectedly: %s", buf.String())
	}
```
with:
```go
	fastLog := buf.String()
	if strings.Contains(fastLog, `"msg":"slow_request"`) {
		t.Fatalf("fast request logged slow_request unexpectedly: %s", fastLog)
	}
	if strings.Contains(fastLog, "secret=123") {
		t.Fatalf("fast request log leaked query string: %s", fastLog)
	}
	buf.Reset()
```

Command: `cd go && go test -v ./cmd/ubyhost-web -run 'TestWrapSlowRequestLogsSafeFields|TestObsWire' 2>&1 | tail -30`
Commit: `2109 step 1`

## 5. Do not touch

- Do not touch any file outside §3.

## 6. Commands

```bash
cd go && go test ./cmd/ubyhost-web/... 2>&1 | tail -30
python3 scripts/context_lint.py 2>&1 | tail -30
```

Expected: `ok ... cmd/ubyhost-web` and `context lint: OK`.

## 7. Acceptance

- [ ] `TestWrapSlowRequestLogsSafeFields` passes and still guards against `slow_request` on fast requests and query-string/PII leaks.
- [ ] All tests in `go/cmd/ubyhost-web/...` pass.
- [ ] `python3 scripts/context_lint.py` reports `context lint: OK`.

## 8. Stop and ask

Stop and write the report if the anchor is missing, a test fails twice, or you reach 25 tool calls / 50k tokens.

## 9. Report

Write `docs/tasks/2109-report.md` (<=600 tokens) and set `Status: review`.

## Risk list (for the reviewer)

- `go/cmd/ubyhost-web/main_test.go`

## Owner steps

None (CI re-runs automatically on push).
