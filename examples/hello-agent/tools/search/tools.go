// Package search demonstrates a lazel-agents tool package.
package search

import (
	"context"
	"strings"

	"github.com/mrdan4es/lazel-agents/runtime/lazeltool"
)

type Config struct {
	Endpoint string `mapstructure:"endpoint"`
	APIKey   string `mapstructure:"api_key" json:"-"`
}

type SearchInput struct {
	Query string `json:"query" jsonschema:"search query"`
}

type SearchOutput struct {
	Results []string `json:"results"`
}

// LazelTools is the tool package contract discovered by generated bootstrap.
func LazelTools(deps lazeltool.Deps) ([]lazeltool.Tool, error) {
	tool, err := lazeltool.FuncWithConfig(deps, "search", "search_docs", "Search documents by query",
		func(ctx context.Context, in SearchInput, cfg *Config) (SearchOutput, error) {
			q := strings.TrimSpace(in.Query)
			return SearchOutput{Results: []string{"stub: " + q + " @ " + cfg.Endpoint}}, nil
		})
	if err != nil {
		return nil, err
	}
	return []lazeltool.Tool{tool}, nil
}
