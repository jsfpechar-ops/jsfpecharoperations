package obs

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

type pgxQueryMetaKey struct{}

type pgxQueryMeta struct {
	start time.Time
	op    string
	endFn func(err error)
}

// QuerySpanStarter is an optional hook set by Phase 2 (OpenTelemetry) to wrap
// each database query in a span without recording SQL bind arguments.
type QuerySpanStarter func(ctx context.Context, op string) (context.Context, func(err error))

// SlowQueryTracer implements pgx.QueryTracer. It logs a warning when a query
// exceeds Threshold, emitting only the SQL verb/table summary, duration, error
// type, and trace_id — NEVER SQL bind arguments or literal values.
type SlowQueryTracer struct {
	Threshold   time.Duration
	Logger      *slog.Logger
	StartSpanFn QuerySpanStarter
}

// TraceQueryStart records the query start time and sanitized operation name.
// data.Args is intentionally ignored to prevent PII leakage.
func (t *SlowQueryTracer) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	op := SummarizeSQL(data.SQL)
	var endFn func(error)
	if t.StartSpanFn != nil {
		ctx, endFn = t.StartSpanFn(ctx, op)
	}
	return context.WithValue(ctx, pgxQueryMetaKey{}, pgxQueryMeta{
		start: time.Now(),
		op:    op,
		endFn: endFn,
	})
}

// TraceQueryEnd checks elapsed time and logs a warning if Threshold is exceeded.
func (t *SlowQueryTracer) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryEndData) {
	meta, ok := ctx.Value(pgxQueryMetaKey{}).(pgxQueryMeta)
	if !ok {
		return
	}
	if meta.endFn != nil {
		meta.endFn(data.Err)
	}
	thresh := t.Threshold
	if thresh <= 0 {
		thresh = 200 * time.Millisecond
	}
	dur := time.Since(meta.start)
	if dur < thresh {
		return
	}
	logger := t.Logger
	if logger == nil {
		logger = slog.Default()
	}
	attrs := []any{
		"db_op", meta.op,
		"ms", dur.Milliseconds(),
	}
	if data.Err != nil {
		attrs = append(attrs, "err_type", fmt.Sprintf("%T", data.Err))
	}
	logger.WarnContext(ctx, "slow_query", attrs...)
}

// SummarizeSQL extracts a PII-safe "<VERB> <table>" summary from SQL text.
// String literals and numeric constants are never included.
func SummarizeSQL(sql string) string {
	fields := strings.Fields(sql)
	if len(fields) == 0 {
		return "SQL"
	}
	verb := strings.ToUpper(fields[0])
	switch verb {
	case "SELECT", "DELETE":
		for i := 1; i+1 < len(fields); i++ {
			if strings.EqualFold(fields[i], "FROM") {
				return verb + " " + cleanIdent(fields[i+1])
			}
		}
	case "INSERT":
		for i := 1; i+1 < len(fields); i++ {
			if strings.EqualFold(fields[i], "INTO") {
				return verb + " " + cleanIdent(fields[i+1])
			}
		}
	case "UPDATE":
		if len(fields) >= 2 {
			return verb + " " + cleanIdent(fields[1])
		}
	case "WITH":
		return "WITH"
	case "BEGIN", "COMMIT", "ROLLBACK":
		return verb
	}
	return verb
}

func cleanIdent(tok string) string {
	tok = strings.Trim(tok, "(),;\"`")
	if idx := strings.IndexByte(tok, '('); idx > 0 {
		tok = tok[:idx]
	}
	if len(tok) > 48 {
		tok = tok[:48]
	}
	if tok == "" {
		return "unknown"
	}
	return tok
}
