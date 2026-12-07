package db_test

import (
	"database/sql"
	"errors"
	"testing"

	"github.com/guiyones/folio/internal/platform/db"
)

// result is a sql.Result with a fixed answer.
type result struct {
	n   int64
	err error
}

func (r result) LastInsertId() (int64, error) { return 0, nil }
func (r result) RowsAffected() (int64, error) { return r.n, r.err }

func TestAffected(t *testing.T) {
	broken := errors.New("driver sem contagem")

	tests := []struct {
		name    string
		results []sql.Result
		want    int64
		wantErr error
	}{
		{name: "none", results: []sql.Result{result{}, result{}}, want: 0},
		{name: "first", results: []sql.Result{result{n: 1}, result{}}, want: 1},
		{name: "second", results: []sql.Result{result{}, result{n: 1}}, want: 1},
		{name: "both", results: []sql.Result{result{n: 1}, result{n: 2}}, want: 3},
		// The error of one count is not "no row": it does not hide
		// behind the count of the other.
		{name: "error-first", results: []sql.Result{result{err: broken}, result{n: 1}}, wantErr: broken},
		{name: "error-second", results: []sql.Result{result{n: 1}, result{err: broken}}, wantErr: broken},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := db.Affected(tt.results...)
			if !errors.Is(err, tt.wantErr) || (tt.wantErr == nil && err != nil) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
			if tt.wantErr == nil && got != tt.want {
				t.Errorf("affected = %d, want %d", got, tt.want)
			}
		})
	}
}
