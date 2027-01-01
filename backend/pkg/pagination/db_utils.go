package pagination

import (
	"strings"

	kit "kit.getarcane.app"
)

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
