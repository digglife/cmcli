// Package catalog contains operation metadata extracted from the SDK's pinned
// CMAPI specification. Runtime discovery does not access Swagger or require
// Swagger credentials.
package catalog

import (
	"embed"
	"encoding/json"
	"fmt"
)

//go:generate go run ../../tools/catalog
//go:embed operations.json
var files embed.FS

// Parameter describes an operation's path or query input.
type Parameter struct {
	Name        string   `json:"name"`
	In          string   `json:"in"`
	Type        string   `json:"type"`
	ItemType    string   `json:"itemType,omitempty"`
	Required    bool     `json:"required"`
	Description string   `json:"description,omitempty"`
	Enum        []string `json:"enum,omitempty"`
	Default     any      `json:"default,omitempty"`
}

// Body describes the request payload and its resolved JSON schema.
type Body struct {
	Required     bool     `json:"required"`
	ContentTypes []string `json:"contentTypes"`
	Schema       any      `json:"schema,omitempty"`
}

// Operation is one regular-user CMAPI operation.
type Operation struct {
	ID            string      `json:"id"`
	Method        string      `json:"method"`
	Path          string      `json:"path"`
	Summary       string      `json:"summary,omitempty"`
	Description   string      `json:"description,omitempty"`
	Parameters    []Parameter `json:"parameters,omitempty"`
	Body          *Body       `json:"body,omitempty"`
	ResponseTypes []string    `json:"responseTypes,omitempty"`
}

// Load returns a fresh catalog. Callers may safely modify it.
func Load() ([]Operation, error) {
	data, err := files.ReadFile("operations.json")
	if err != nil {
		return nil, fmt.Errorf("read operation catalog: %w", err)
	}
	var operations []Operation
	if err := json.Unmarshal(data, &operations); err != nil {
		return nil, fmt.Errorf("decode operation catalog: %w", err)
	}
	return operations, nil
}
