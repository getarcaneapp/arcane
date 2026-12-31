package pagination

import (
	"strings"

	kit "kit.getarcane.app"
)

type (
	Params struct {
		KnownTotal *int64
		Start      int
		Limit      int
		SkipCount  bool
	}
)

const (
	UnknownTotal int64 = -1
)

func (p Params) FetchWindow() int {
	if p.Limit == -1 {
		return -1
	}
	return p.Start + p.Limit + kit.Ternary(p.SkipCount, 1, 0)
}

func (p Params) pageSize() int {
	if p.Limit <= 0 {
		return 20
	}
	return min(p.Limit, 100)
}

func (p Params) NeedsCount() bool {
	return p.Limit != -1 && !p.SkipCount && p.KnownTotal == nil
}

func (p Params) OffsetLimit() (int, int) {
	if p.Limit == -1 {
		return 0, -1
	}
	return max(p.Start, 0), p.pageSize() + kit.Ternary(p.SkipCount, 1, 0)
}

func Page[T any](params Params, items []T, totalItems int64) ([]T, Response) {
	if params.Limit == -1 {
		return items, Response{
			TotalPages:   1,
			TotalItems:   int64(len(items)),
			CurrentPage:  1,
			ItemsPerPage: len(items),
		}
	}

	offset := max(params.Start, 0)
	pageSize := params.pageSize()

	// CurrentPage is a display value derived from the offset; the query itself
	// uses the exact offset, so an offset that does not land on a page boundary
	// is honoured rather than rounded.
	page := (offset / pageSize) + 1

	if params.SkipCount {
		return items[:min(len(items), pageSize)], Response{
			TotalPages:   UnknownTotal,
			TotalItems:   UnknownTotal,
			CurrentPage:  page,
			ItemsPerPage: pageSize,
			HasNextPage:  len(items) > pageSize,
		}
	}

	totalPages := (totalItems + int64(pageSize) - 1) / int64(pageSize)
	if totalItems == 0 {
		totalPages = 1
	}

	return items, Response{
		TotalPages:   totalPages,
		TotalItems:   totalItems,
		CurrentPage:  page,
		ItemsPerPage: pageSize,
		HasNextPage:  int64(offset+len(items)) < totalItems,
	}
}

func FilterValues(value string) []string {
	switch {
	case value == "":
		return nil
	case strings.Contains(value, ","):
		return kit.TrimNonEmpty(strings.Split(value, ","))
	default:
		return []string{value}
	}
}

func paginateItemsFunction[T any](items []T, params Params) []T {
	if params.Limit <= 0 {
		return items
	}

	itemsCount := len(items)

	start := min(max(params.Start, 0), itemsCount)

	end := min(start+params.Limit, itemsCount)

	return items[start:end]
}
