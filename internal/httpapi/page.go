package httpapi

// Page sizes of the list requests.
const (
	// defaultPage is the page size when the client sends no limit.
	defaultPage = 100
	// maxPage bounds the page size, as the limit of openapi.yaml does.
	maxPage = 500
)

// page returns the cursor and the page size of a list request: from the
// start and defaultPage when the client sends none, and the size within 1
// and maxPage.
func page(after *int64, limit *int) (int64, int) {
	a, l := int64(0), defaultPage
	if after != nil {
		a = *after
	}
	if limit != nil {
		l = min(max(*limit, 1), maxPage)
	}
	return a, l
}
