package pagination

import (
	"cmp"
	"reflect"
	"strconv"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/schema"

	kit "kit.getarcane.app"
)

func PaginateAndSortDB[M any](params QueryParams, query *gorm.DB, result *[]M) (Response, error) {
	sortColumn := params.Sort
	sortDirection := cmp.Or(string(params.Order), "asc")

	modelType := reflect.TypeFor[M]()
	sortField, sortFieldFound := modelType.FieldByName(kit.Capitalize(sortColumn))
	if !sortFieldFound && sortColumn != "" {
		sortField, sortFieldFound = modelType.FieldByNameFunc(func(name string) bool {
			field, _ := modelType.FieldByName(name)
			jsonName, _, _ := strings.Cut(field.Tag.Get("json"), ",")
			return jsonName == sortColumn
		})
	}
	isSortable, _ := strconv.ParseBool(sortField.Tag.Get("sortable"))

	sortDirection = kit.Ternary(sortDirection != "asc" && sortDirection != "desc", "asc", sortDirection)

	var orderColumns []clause.OrderByColumn
	columnName := ""
	if sortFieldFound && isSortable {
		columnName = cmp.Or(schema.ParseTagSetting(sortField.Tag.Get("gorm"), ";")["COLUMN"], query.NamingStrategy.ColumnName("", sortField.Name))
		orderColumns = append(orderColumns, clause.OrderByColumn{
			Column: clause.Column{Name: columnName},
			Desc:   sortDirection == "desc",
		})
	}
	if _, hasID := modelType.FieldByName("ID"); hasID && columnName != "id" && !orderedByID(query) {
		orderColumns = append(orderColumns, clause.OrderByColumn{
			Column: clause.Column{Table: clause.CurrentTable, Name: "id"},
		})
	}
	if len(orderColumns) > 0 {
		query = query.Clauses(clause.OrderBy{Columns: orderColumns})
	}

	limit := params.Limit
	// limit = -1 means "show all" - skip pagination
	if limit == -1 {
		return paginateDBAll(query, result)
	}
	if limit <= 0 {
		limit = 20
	} else if limit > 100 {
		limit = 100
	}

	return paginateDB(params.Start, limit, query, result, params.SkipCount)
}

func orderedByID(query *gorm.DB) bool {
	existing, ok := query.Statement.Clauses["ORDER BY"]
	if !ok {
		return false
	}
	orderBy, ok := existing.Expression.(clause.OrderBy)
	if !ok {
		return false
	}
	for _, column := range orderBy.Columns {
		name := column.Column.Name
		if column.Column.Raw {
			fields := strings.Fields(name)
			if len(fields) == 0 {
				continue
			}
			name = fields[0]
		}
		name = strings.Trim(name[strings.LastIndex(name, ".")+1:], "`\"")
		if strings.EqualFold(name, "id") || name == clause.PrimaryKey {
			return true
		}
	}
	return false
}

func paginateDBAll[M any](query *gorm.DB, result *[]M) (Response, error) {
	if err := query.Find(result).Error; err != nil {
		return Response{}, err
	}

	totalItems := len(*result)
	return Response{
		TotalPages:   1,
		TotalItems:   int64(totalItems),
		CurrentPage:  1,
		ItemsPerPage: totalItems,
	}, nil
}

func paginateDB[M any](offset, pageSize int, query *gorm.DB, result *[]M, skipCount bool) (Response, error) {
	if offset < 0 {
		offset = 0
	}
	if pageSize < 1 {
		pageSize = 1
	}

	// CurrentPage is a display value derived from the offset; the query itself
	// uses the exact offset, so an offset that does not land on a page boundary
	// is honoured rather than rounded.
	page := (offset / pageSize) + 1

	var totalItems int64
	if !skipCount {
		if err := query.Count(&totalItems).Error; err != nil {
			return Response{}, err
		}
	}

	if err := query.Offset(offset).Limit(pageSize + kit.Ternary(skipCount, 1, 0)).Find(result).Error; err != nil {
		return Response{}, err
	}

	if skipCount {
		hasNextPage := len(*result) > pageSize
		*result = (*result)[:min(len(*result), pageSize)]
		return Response{
			TotalPages:   UnknownTotal,
			TotalItems:   UnknownTotal,
			CurrentPage:  page,
			ItemsPerPage: pageSize,
			HasNextPage:  hasNextPage,
		}, nil
	}

	totalPages := (totalItems + int64(pageSize) - 1) / int64(pageSize)
	if totalItems == 0 {
		totalPages = 1
	}

	return Response{
		TotalPages:   totalPages,
		TotalItems:   totalItems,
		CurrentPage:  page,
		ItemsPerPage: pageSize,
		HasNextPage:  int64(offset+len(*result)) < totalItems,
	}, nil
}
