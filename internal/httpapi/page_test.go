package httpapi_test

import (
	"testing"

	"github.com/guiyones/folio/internal/httpapi"
)

// page keeps the size within 1 and 500, the bounds of openapi.yaml, even
// for a request that did not go through the validation.
func TestPage(t *testing.T) {
	ptr := func(n int) *int { return &n }
	tests := []struct {
		limit *int
		want  int
	}{
		{nil, 100},
		{ptr(0), 1},
		{ptr(20), 20},
		{ptr(500), 500},
		{ptr(501), 500},
	}
	for _, tt := range tests {
		if _, got := httpapi.Page(nil, tt.limit); got != tt.want {
			t.Errorf("page(nil, %v) = %d, want %d", tt.limit, got, tt.want)
		}
	}
}
