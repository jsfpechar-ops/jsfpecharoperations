package layout

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"
)

func TestShellParallelErrors(t *testing.T) {
	root := errors.New("db down")
	canceled := context.Canceled
	noRows := pgx.ErrNoRows

	if got := shellParallelErrors(root, canceled, nil); !errors.Is(got, root) {
		t.Fatalf("real error + canceled = %v, want %v", got, root)
	}
	if got := shellParallelErrors(canceled, nil, nil); !errors.Is(got, canceled) {
		t.Fatalf("only canceled = %v, want canceled", got)
	}
	if got := shellParallelErrors(noRows, canceled, nil); !errors.Is(got, canceled) {
		t.Fatalf("no rows + canceled = %v, want canceled", got)
	}
	if got := shellParallelErrors(noRows, nil, nil); got != nil {
		t.Fatalf("only no rows = %v, want nil", got)
	}
}
