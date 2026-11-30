package mailnotify

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"
)

type fakeLangRow struct {
	val string
	err error
}

func (r fakeLangRow) Scan(dest ...any) error {
	if r.err != nil {
		return r.err
	}
	*(dest[0].(*string)) = r.val
	return nil
}

type fakeLangQuerier struct {
	row     fakeLangRow
	lastSQL string
	lastArg any
}

func (q *fakeLangQuerier) QueryRow(_ context.Context, sql string, args ...any) pgx.Row {
	q.lastSQL = sql
	if len(args) > 0 {
		q.lastArg = args[0]
	}
	return q.row
}

func TestNormaliseHostMailLanguage(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"", "cs"},
		{"cs", "cs"},
		{"CS-cz", "cs"},
		{"en", "en"},
		{"en-GB", "en"},
		{"vi", "vi"},
		{"VI_vn", "vi"},
		{"de", "cs"},
		{"fr", "cs"},
	}
	for _, c := range cases {
		if got := NormaliseHostMailLanguage(c.in); got != c.want {
			t.Errorf("NormaliseHostMailLanguage(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestHostMailLanguageQueriesAndDefaults(t *testing.T) {
	ctx := context.Background()
	if got := HostMailLanguage(ctx, nil, 1); got != "cs" {
		t.Fatalf("nil querier = %q, want cs", got)
	}
	if got := HostMailLanguage(ctx, &fakeLangQuerier{row: fakeLangRow{val: "en"}}, 0); got != "cs" {
		t.Fatalf("zero user = %q, want cs", got)
	}
	q := &fakeLangQuerier{row: fakeLangRow{val: "vi"}}
	if got := HostMailLanguage(ctx, q, 42); got != "vi" {
		t.Fatalf("stored vi = %q, want vi", got)
	}
	if q.lastArg != int64(42) {
		t.Fatalf("lastArg = %v, want 42", q.lastArg)
	}
	qErr := &fakeLangQuerier{row: fakeLangRow{err: errors.New("boom")}}
	if got := HostMailLanguage(ctx, qErr, 42); got != "cs" {
		t.Fatalf("query error = %q, want cs", got)
	}
	var nilPtr *int64
	if got := HostMailLanguagePtr(ctx, q, nilPtr); got != "cs" {
		t.Fatalf("nil ptr = %q, want cs", got)
	}
	id := int64(7)
	qEnt := &fakeLangQuerier{row: fakeLangRow{val: "en"}}
	if got := HostMailLanguageForEntity(ctx, qEnt, id); got != "en" {
		t.Fatalf("entity en = %q, want en", got)
	}
}
