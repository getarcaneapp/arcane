package pagination

import (
	"cmp"
	"slices"

	kit "kit.getarcane.app"

	"getarcane.dev/types/v3"
)

type (
	Environmental interface {
		Environment() types.EnvironmentRef
	}

	EnvironmentPage[T any] struct {
		Environment    types.EnvironmentRef
		Items          []T
		Total          int64
		TotalAvailable int64
	}
)

func WithEnvironment[T Environmental](c Config[T]) Config[T] {
	byEnvironment := func(a, b T) int {
		left, right := a.Environment(), b.Environment()
		return cmp.Or(cmp.Compare(left.Name, right.Name), cmp.Compare(left.ID, right.ID))
	}
	if len(c.SortBindings) == 0 {
		c.SortBindings = []SortBinding[T]{{Key: "environment", Fn: byEnvironment, DescFn: reverseSortFn(byEnvironment)}}
		return c
	}

	first := c.SortBindings[0]
	c.SortBindings = append(append([]SortBinding[T]{{
		Key:    first.Key,
		Fn:     chainSortFn(first.Fn, byEnvironment),
		DescFn: kit.Ternary[SortOption[T]](first.DescFn != nil, chainSortFn(first.DescFn, byEnvironment), nil),
	}}, c.SortBindings[1:]...), SortBinding[T]{
		Key:    "environment",
		Fn:     chainSortFn(byEnvironment, first.Fn),
		DescFn: chainSortFn(reverseSortFn(byEnvironment), first.Fn),
	})
	return c
}

func MergeEnvironmentPages[T Environmental, PT interface {
	*T
	SetEnvironment(types.EnvironmentRef)
}](config Config[T], pages []EnvironmentPage[T], params QueryParams) ([]T, Response) {
	var itemCount int
	var total, totalAvailable int64
	for _, page := range pages {
		itemCount += len(page.Items)
		total += cmp.Or(page.Total, int64(len(page.Items)))
		totalAvailable += page.TotalAvailable
	}

	all := slices.Grow([]T(nil), itemCount)
	for _, page := range pages {
		start := len(all)
		all = append(all, page.Items...)
		for i := range page.Items {
			PT(&all[start+i]).SetEnvironment(page.Environment)
		}
	}
	if params.Limit > 0 && int64(params.Start) >= total {
		params.Start = int(max(total-1, 0)) / params.Limit * params.Limit
	}
	return WithEnvironment(config).OrderAndPaginate(all, params), BuildResponse(total, totalAvailable, params)
}
