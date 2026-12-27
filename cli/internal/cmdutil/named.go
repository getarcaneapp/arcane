package cmdutil

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/spf13/cobra"

	"getarcane.dev/cli/v3/internal/client"
	"getarcane.dev/types/v3"
)

type (
	NamedResource[T any] struct {
		Identify func(T) (id, name string)
		GetPath  func(id string) string
		Singular string
		Plural   string
		ListPath string
		ListCmd  string
	}

	SearchFlags struct {
		search string
		sort   string
		order  string
	}
)

func (r NamedResource[T]) Find(cmd *cobra.Command, c *client.Client, identifier string) (*T, error) {
	matches := func(item T, _, original string) bool {
		id, name := r.Identify(item)
		return strings.EqualFold(id, original) || strings.EqualFold(name, original)
	}
	found, _, err := ResourceRef[T, T]{
		Singular: r.Singular,
		Plural:   r.Plural,
		IDHint:   "the full ID",
		ListCmd:  r.ListCmd,
		Matches:  matches,
		Label: func(item T) string {
			id, name := r.Identify(item)
			return fmt.Sprintf("%s (%s)", name, id)
		},
		Promote: func(item T) *T { return &item },
		SearchCandidates: func(ctx context.Context, c *client.Client, identifier string) ([]T, error) {
			items, listErr := r.all(ctx, c)
			var candidates []T
			for _, item := range items {
				if matches(item, "", identifier) {
					candidates = append(candidates, item)
				}
			}
			if len(candidates) > 0 || r.GetPath == nil {
				return candidates, listErr
			}
			result, err := c.DoJSON[types.ApiResponse[T]](ctx, http.MethodGet, r.GetPath(identifier), nil)
			if err != nil {
				if statusErr, ok := errors.AsType[*client.StatusError](err); ok && statusErr.StatusCode == http.StatusNotFound {
					err = nil
				}
				return nil, cmp.Or(listErr, err)
			}
			if id, _ := r.Identify(result.Data); id != identifier {
				return nil, listErr
			}
			return []T{result.Data}, nil
		},
	}.Resolve(cmd.Context(), c, identifier, AllowPrompt(cmd))
	return found, err
}

func (r NamedResource[T]) Names(ctx context.Context, c *client.Client) map[string]string {
	items, _ := r.all(ctx, c)
	names := make(map[string]string, len(items))
	for _, item := range items {
		id, name := r.Identify(item)
		names[id] = name
	}
	return names
}

func (r NamedResource[T]) all(ctx context.Context, c *client.Client) ([]T, error) {
	result, err := c.DoJSON[types.ApiResponse[[]T]](ctx, http.MethodGet, r.ListPath+"?limit=-1", nil)
	if err != nil {
		return nil, fmt.Errorf("failed to list %s: %w", r.Plural, err)
	}
	return result.Data, nil
}

func (f *SearchFlags) Register(cmd *cobra.Command, searched string, sortFields ...string) {
	cmd.Flags().StringVar(&f.search, "search", "", "Only show items whose "+searched+" contains this text")
	EnumVarP(cmd, cmd.Flags(), &f.sort, "sort", "", "", "Field to sort by", sortFields...)
	EnumVarP(cmd, cmd.Flags(), &f.order, "order", "", "", "Sort order", "asc", "desc")
}

func (f *SearchFlags) Query() url.Values {
	query := url.Values{}
	for name, value := range map[string]string{"search": f.search, "sort": f.sort, "order": f.order} {
		if value != "" {
			query.Set(name, value)
		}
	}
	return query
}
