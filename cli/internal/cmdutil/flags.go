package cmdutil

import (
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/ofkm/cli"
)

// FlagInfo is the display form of a flag definition, whose fields the library keeps private.
type FlagInfo struct {
	Name, Short, Usage, Default string
	Hidden, Bool                bool
}

// DescribeFlag reads a cli.Flag[T] of any T.
func DescribeFlag(def cli.FlagDef) FlagInfo {
	flag := reflect.ValueOf(def)
	value := flag.FieldByName("Default").Interface()
	text := fmt.Sprint(value)
	if items, ok := value.([]string); ok {
		text = "[" + strings.Join(items, ",") + "]"
	}
	//exhaustruct:enforce
	return FlagInfo{
		Name:    flag.FieldByName("Name").String(),
		Short:   flag.FieldByName("Short").String(),
		Usage:   flag.FieldByName("Usage").String(),
		Default: text,
		Hidden:  flag.FieldByName("Hidden").Bool(),
		Bool:    flag.FieldByName("Parse").IsNil() && flag.FieldByName("Default").Kind() == reflect.Bool,
	}
}

// Enum restricts a flag to the allowed values, matched case-insensitively.
// The empty value is always allowed as unset; invalid nonempty defaults panic.
func Enum[T ~string](flag cli.Flag[T], allowed ...T) cli.Flag[T] {
	values := slices.Clone(allowed)
	choices := make([]string, len(values))
	for i, choice := range values {
		choices[i] = string(choice)
	}
	parse := func(value string) (T, error) {
		if value == "" {
			return "", nil
		}
		idx := slices.IndexFunc(choices, func(choice string) bool { return strings.EqualFold(choice, value) })
		if idx < 0 {
			return "", fmt.Errorf("invalid value %q (allowed: %s)", value, strings.Join(choices, ", "))
		}
		return values[idx], nil
	}
	if _, parseErr := parse(string(flag.Default)); parseErr != nil {
		panic(fmt.Sprintf("flag --%s: default %v", flag.Name, parseErr))
	}
	listed := slices.DeleteFunc(slices.Clone(choices), func(choice string) bool { return choice == "" })
	//exhaustruct:enforce
	return cli.Flag[T]{
		Default:     flag.Default,
		Parse:       parse,
		Validate:    flag.Validate,
		Name:        flag.Name,
		Short:       flag.Short,
		Usage:       fmt.Sprintf("%s (%s)", flag.Usage, strings.Join(listed, ", ")),
		Env:         flag.Env,
		Placeholder: flag.Placeholder,
		Required:    flag.Required,
		Hidden:      flag.Hidden,
	}
}

func ExclusiveFlags(cmd *cli.Context, names ...string) error {
	active := make([]string, 0, len(names))
	for _, name := range names {
		value, ok := cmd.Flags.Value[any](name)
		if !ok {
			return fmt.Errorf("unknown flag --%s", name)
		}
		// Compare printed forms so an empty slice value (--labels=) still counts as unset.
		if cmd.Flags.IsSet(name) && fmt.Sprint(value) != fmt.Sprint(reflect.Zero(reflect.TypeOf(value))) {
			active = append(active, "--"+name)
		}
	}
	if len(active) > 1 {
		return fmt.Errorf("flags %s cannot be used together", strings.Join(active, " and "))
	}
	return nil
}

// CommaValues splits repeated flag values on commas, like pflag string slices.
func CommaValues(values []string) []string {
	var fields []string
	for _, value := range values {
		fields = append(fields, strings.Split(value, ",")...)
	}
	return fields
}

// KeyValues parses repeated KEY=VALUE flag values, like pflag string maps.
func KeyValues(values []string) (map[string]string, error) {
	fields := CommaValues(values)
	if len(fields) == 0 {
		return nil, nil
	}
	pairs := make(map[string]string, len(fields))
	for _, field := range fields {
		key, value, ok := strings.Cut(field, "=")
		if !ok {
			return nil, fmt.Errorf("%s must be formatted as key=value", field)
		}
		pairs[key] = value
	}
	return pairs, nil
}
