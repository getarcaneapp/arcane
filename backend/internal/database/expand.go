package database

import (
	"database/sql/driver"
	"encoding/json/v2"
	"math"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"

	kit "kit.getarcane.app"
)

type IDs []string

const maxQueryParameters = 32766

var (
	optionalFilter = regexp.MustCompile(` \(CAST\(\$(\d+) AS \w+\) IS NULL OR `)
	sortTerm       = regexp.MustCompile(`^CASE CAST\(\$(\d+) AS TEXT\)((?: WHEN '\w+' THEN [a-z][\w.]*)+) END((?: COLLATE "C")?(?: DESC)?),\s*`)
	sortColumn     = regexp.MustCompile(`WHEN '(\w+)' THEN ([\w.]+)`)
	pageRange      = regexp.MustCompile(`LIMIT CAST\(\$(\d+) AS BIGINT\) OFFSET CAST\(\$(\d+) AS BIGINT\)`)
	branchList     = regexp.MustCompile(`FROM \(\s*(SELECT \w+(?:, \w+)* FROM \w+ WHERE [\w.]+) IN \(SELECT key FROM json_each\(\$(\d+)\)\)\s*\) AS `)
	idList         = regexp.MustCompile(` IN \(SELECT key FROM json_each\(\$(\d+)\)\)`)
	patternList    = regexp.MustCompile(`( OR |\()EXISTS \(SELECT 1 FROM json_each\(\$(\d+)\) WHERE (LOWER\([\w.]+\)|[\w.]+) LIKE key( ESCAPE '\\')?\)\)`)
)

func (v IDs) Value() (driver.Value, error) {
	if v == nil {
		return nil, nil
	}
	keys := make(map[string]int, len(v))
	for _, id := range v {
		keys[id] = 1
	}
	out, err := json.Marshal(keys)
	return string(out), err
}

func expandQuery(provider, query string, args []any) (string, []any) {
	_, query, _ = strings.Cut(query, "\n")
	if len(args) == 1 {
		if rows, ok := args[0].(*insertRows); ok {
			return rows.expand(provider, query, args)
		}
	}
	if provider == dbProviderSQLite {
		query = strings.ReplaceAll(strings.TrimSuffix(query, "FOR UPDATE\n"), ` COLLATE "C"`, "")
	} else {
		query = strings.ReplaceAll(query, "casefold(", "LOWER(")
	}
	if !strings.Contains(query, " IS NULL OR ") && !strings.Contains(query, "json_each($") && !strings.Contains(query, "CASE CAST($") {
		return query, args
	}
	if strings.Contains(query, "--") || strings.Contains(query, "/*") || strings.Count(query, "'")%2 != 0 {
		return query, args
	}

	expanded, expandedArgs := expandLists(expandPage(expandSort(expandFilters(query, args), args), args), args)
	expanded, expandedArgs, ok := renumber(provider, expanded, expandedArgs)
	if !ok || len(expandedArgs) > maxQueryParameters {
		return query, args
	}
	return expanded, expandedArgs
}

func argument(args []any, number string) (any, bool) {
	n, err := strconv.Atoi(number)
	if err != nil || n < 1 || n > len(args) {
		return nil, false
	}
	return args[n-1], true
}

func expandFilters(query string, args []any) string {
	var out strings.Builder
	for {
		match := optionalFilter.FindStringSubmatchIndex(query)
		if match == nil {
			out.WriteString(query)
			return strings.TrimSuffix(out.String(), "\nWHERE TRUE\n")
		}
		start, end := match[0], match[1]
		length := closingParen(query[end:])
		arg, found := argument(args, query[match[2]:match[3]])
		null, known := isNull(arg)
		switch {
		case !found || !known || length < 0:
			out.WriteString(query[:end])
			query = query[end:]
		case null:
			before, dropped := strings.CutSuffix(query[:start], " AND")
			out.WriteString(kit.Ternary(dropped, strings.TrimRight(before, " \n"), before+" TRUE"))
			query = query[end+length+1:]
		default:
			out.WriteString(query[:start] + " (")
			query = query[end:]
		}
	}
}

func isNull(arg any) (null, known bool) {
	switch value := arg.(type) {
	case nil:
		return true, true
	case IDs:
		return value == nil, true
	case driver.Valuer:
		return false, false
	}
	value := reflect.ValueOf(arg)
	return value.Kind() == reflect.Pointer && value.IsNil(), value.Kind() != reflect.Slice
}

func closingParen(query string) int {
	depth := 1
	quoted := false
	for i := range len(query) {
		switch {
		case query[i] == '\'':
			quoted = !quoted
		case quoted:
		case query[i] == '(':
			depth++
		case query[i] == ')':
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

func expandSort(query string, args []any) string {
	before, terms, ok := strings.Cut(query, "ORDER BY ")
	if !ok {
		return query
	}
	var out strings.Builder
	out.WriteString(before + "ORDER BY ")
	for {
		term := sortTerm.FindStringSubmatch(terms)
		if term == nil {
			out.WriteString(terms)
			return out.String()
		}
		terms = terms[len(term[0]):]
		arg, _ := argument(args, term[1])
		name, known := arg.(string)
		if !known {
			out.WriteString(term[0])
			continue
		}
		for _, column := range sortColumn.FindAllStringSubmatch(term[2], -1) {
			if column[1] == name {
				out.WriteString(column[2] + term[3] + ", ")
				break
			}
		}
	}
}

func expandPage(query string, args []any) string {
	return pageRange.ReplaceAllStringFunc(query, func(match string) string {
		groups := pageRange.FindStringSubmatch(match)
		size, _ := argument(args, groups[1])
		start, _ := argument(args, groups[2])
		if start != any(int64(0)) {
			return match
		}
		limit, _, _ := strings.Cut(match, " OFFSET")
		return kit.Ternary(size == any(int64(math.MaxInt64)), "", limit)
	})
}

func expandLists(query string, args []any) (string, []any) {
	args = slices.Clip(args)
	bind := func(prefix string, ids IDs) []string {
		placeholders := make([]string, len(ids))
		for i, id := range ids {
			args = append(args, id)
			placeholders[i] = prefix + "$" + strconv.Itoa(len(args))
		}
		return placeholders
	}
	expanded := branchList.ReplaceAllStringFunc(query, func(match string) string {
		groups := branchList.FindStringSubmatch(match)
		arg, _ := argument(args, groups[2])
		ids, _ := arg.(IDs)
		ids = kit.Unique(ids)
		if len(ids) < 2 {
			return match
		}
		return "FROM (" + strings.Join(bind(groups[1]+" = ", ids), " UNION ALL ") + ") AS "
	})
	expanded = idList.ReplaceAllStringFunc(expanded, func(match string) string {
		arg, _ := argument(args, idList.FindStringSubmatch(match)[1])
		ids, known := arg.(IDs)
		switch {
		case !known || len(ids) == 0 && strings.Contains(query, " NOT"+match):
			return match
		case len(ids) == 0:
			return " IN (NULL)"
		}
		return " IN (" + strings.Join(bind("", ids), ", ") + ")"
	})
	expanded = patternList.ReplaceAllStringFunc(expanded, func(match string) string {
		groups := patternList.FindStringSubmatch(match)
		arg, _ := argument(args, groups[2])
		patterns, known := arg.(IDs)
		switch {
		case !known || len(patterns) == 0 && groups[1] == "(":
			return match
		case len(patterns) == 0:
			return ")"
		}
		return groups[1] + "(" + strings.Join(bind(groups[3]+" LIKE ", patterns), groups[4]+" OR ") + groups[4] + "))"
	})
	return expanded, args
}

func renumber(provider, query string, args []any) (string, []any, bool) {
	var out strings.Builder
	used := make([]any, 0, len(args))
	numbers := make([]int, len(args)+1)
	for {
		i := strings.IndexAny(query, "'$")
		if i < 0 {
			out.WriteString(query)
			return out.String(), used, true
		}
		end := i + 1
		if query[i] == '\'' {
			length := strings.IndexByte(query[end:], '\'')
			if length < 0 {
				return "", nil, false
			}
			end += length + 1
			out.WriteString(query[:end])
			query = query[end:]
			continue
		}
		for end < len(query) && query[end] >= '0' && query[end] <= '9' {
			end++
		}
		if end == i+1 {
			out.WriteString(query[:end])
			query = query[end:]
			continue
		}
		number, err := strconv.Atoi(query[i+1 : end])
		if err != nil || number < 1 || number > len(args) {
			return "", nil, false
		}
		if provider == dbProviderSQLite {
			used = append(used, args[number-1])
			out.WriteString(query[:i] + "?")
			query = query[end:]
			continue
		}
		if numbers[number] == 0 {
			used = append(used, args[number-1])
			numbers[number] = len(used)
		}
		out.WriteString(query[:i+1] + strconv.Itoa(numbers[number]))
		query = query[end:]
	}
}
