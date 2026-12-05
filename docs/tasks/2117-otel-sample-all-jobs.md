# 2117: Always sample all background job.* spans in OTel sampler

Status: review
Depends on: 2113 | Base commit: origin/main | Branch: cursor/otel-sample-all-jobs-d43a
Executor: Haiku 5.5 | Fits one session: 30 tool calls, 60k tokens

## 1. Objective

Update `ubyHostSampler` so every background job span (`job.*`, not just `job.submit`) is sampled at 100% in Tempo, ensuring every job log `trace_id` in Loki links to a live trace.

## 2. Context

- `go/internal/obs/otel.go` lines 81–96:
```go
// NewUbyHostSampler always samples UbyPort and submit spans and head-samples the rest.
func NewUbyHostSampler(httpRatio float64) sdktrace.Sampler {
	return ubyHostSampler{ratio: sdktrace.TraceIDRatioBased(httpRatio)}
}

type ubyHostSampler struct {
	ratio sdktrace.Sampler
}

func (s ubyHostSampler) ShouldSample(p sdktrace.SamplingParameters) sdktrace.SamplingResult {
	if strings.HasPrefix(p.Name, "ubyport.") || p.Name == "job.submit" {
		return sdktrace.AlwaysSample().ShouldSample(p)
	}
	return s.ratio.ShouldSample(p)
}
```
- `go/internal/obs/otel_test.go` lines 35–39:
```go
	cases := map[string]bool{
		"ubyport.Submit": true,
		"job.submit":     true,
		"GET /dashboard": false,
	}
```
- `docs/OBSERVABILITY.md` line 150:
```markdown
- **Sampling.** `ubyport.*` and `job.submit` spans are always sampled. Routine HTTP requests are head-sampled at `OTEL_TRACES_SAMPLER_ARG` (default `0.10`).
```

## 3. Files

| Path | Action | What |
|---|---|---|
| `go/internal/obs/otel.go` | edit | Sample all `job.*` spans (`strings.HasPrefix(p.Name, "job.")`) and update comment |
| `go/internal/obs/otel_test.go` | edit | Add `"job.ical": true` and `"job.deadlines": true` to `TestUbyHostSampler` |
| `docs/OBSERVABILITY.md` | edit | Update sampling bullet from `job.submit` to `job.*` |

No other file may change.

## 4. Steps

### Step 1: Update `go/internal/obs/otel.go` and `go/internal/obs/otel_test.go`

1. In `go/internal/obs/otel.go`:
   - Update comment to `// NewUbyHostSampler always samples UbyPort and background job spans and head-samples the rest.`
   - Replace `if strings.HasPrefix(p.Name, "ubyport.") || p.Name == "job.submit" {` with `if strings.HasPrefix(p.Name, "ubyport.") || strings.HasPrefix(p.Name, "job.") {`.
2. In `go/internal/obs/otel_test.go`:
   - In `TestUbyHostSampler`, add `"job.ical": true` and `"job.deadlines": true` to `cases`.

Command: `cd go && go test -race -v ./internal/obs/... -run TestUbyHostSampler 2>&1 | tail -30`
Commit: `2117 step 1`

### Step 2: Update `docs/OBSERVABILITY.md`

Replace:
```markdown
- **Sampling.** `ubyport.*` and `job.submit` spans are always sampled. Routine HTTP requests are head-sampled at `OTEL_TRACES_SAMPLER_ARG` (default `0.10`).
```
with:
```markdown
- **Sampling.** `ubyport.*` and all background `job.*` spans are always sampled. Routine HTTP requests are head-sampled at `OTEL_TRACES_SAMPLER_ARG` (default `0.10`).
```

Command: `python3 scripts/context_lint.py 2>&1 | tail -30`
Commit: `2117 step 2`

## 5. Do not touch

- Do not touch any file outside §3.

## 6. Commands

```bash
cd go && go test -race -v ./internal/obs/... 2>&1 | tail -30
python3 scripts/context_lint.py 2>&1 | tail -30
```

Expected: `PASS` (`ok ... internal/obs`) and `context lint: OK`.

## 7. Acceptance

- [ ] `ubyHostSampler` samples all `job.*` spans at 100%.
- [ ] `TestUbyHostSampler` verifies `job.submit`, `job.ical`, and `job.deadlines` are always sampled while `GET /dashboard` respects `httpRatio`.
- [ ] `docs/OBSERVABILITY.md` reflects `job.*` sampling and `context_lint.py` passes.

## 8. Stop and ask

Stop and write the report if an anchor is missing, a test fails twice, or you reach 25 tool calls / 50k tokens.

## 9. Report

Write `docs/tasks/2117-report.md` (<=600 tokens) and set `Status: review`.

## Risk list (for the reviewer)

- `go/internal/obs/otel.go`

## Owner steps

Merge PR and deploy `main` to production.
