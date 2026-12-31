package pagination

import (
	"fmt"
	"strings"

	"gorm.io/gorm"

	kit "kit.getarcane.app"
	"kit.getarcane.app/mapping"
)

func ApplyFilter(q *gorm.DB, column, value string) *gorm.DB {
	if value == "" {
		return q
	}
	if strings.Contains(value, ",") {
		return q.Where(column+" IN ?", kit.TrimNonEmpty(strings.Split(value, ",")))
	}
	return q.Where(column+" = ?", value)
}

func ApplyLikeSearch(q *gorm.DB, search, condition string) *gorm.DB {
	term := strings.TrimSpace(search)
	if term == "" {
		return q
	}

	pattern := "%" + term + "%"
	args := make([]any, strings.Count(condition, "?"))
	for i := range args {
		args[i] = pattern
	}

	return q.Where(condition, args...)
}

func (params QueryParams) PaginateSortAndMapDB[M, D any](query *gorm.DB, records *[]M) ([]D, Response, error) {
	paginationResp, err := PaginateAndSortDB(params, query, records)
	if err != nil {
		return nil, Response{}, fmt.Errorf("paginate db records: %w", err)
	}

	out, err := mapping.MapSlice[M, D](*records)
	if err != nil {
		return nil, Response{}, fmt.Errorf("map db records: %w", err)
	}

	return out, paginationResp, nil
}

func BooleanFilter(value string) *bool {
	var filter *bool
	for part := range strings.SplitSeq(value, ",") {
		parsed, valid := kit.ParseBool(part)
		if !valid {
			continue
		}
		if filter != nil && *filter != parsed {
			return nil
		}
		filter = &parsed
	}
	return filter
}

func ApplyBooleanFilter(q *gorm.DB, column, value string) *gorm.DB {
	if filter := BooleanFilter(value); filter != nil {
		return q.Where(column+" = ?", *filter)
	}
	return q
}
