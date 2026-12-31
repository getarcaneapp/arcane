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

	totalItems := kit.FromPtr(params.KnownTotal)
	if params.NeedsCount() {
		if err := query.Count(&totalItems).Error; err != nil {
			return Response{}, err
		}
	}

	offset, limit := params.OffsetLimit()
	if err := query.Offset(offset).Limit(limit).Find(result).Error; err != nil {
		return Response{}, err
	}

	var response Response
	*result, response = Page(params.Params, *result, totalItems)
	return response, nil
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
