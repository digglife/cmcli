// Command catalog extracts reproducible CLI metadata from the pinned SDK.
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

func main() {
	if err := generate(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func generate() error {
	output, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", "github.com/digglife/cmapi-go").Output()
	if err != nil {
		return fmt.Errorf("locate pinned SDK: %w", err)
	}
	data, err := os.ReadFile(filepath.Join(strings.TrimSpace(string(output)), "api", "openapi.json"))
	if err != nil {
		return err
	}
	var spec struct {
		Paths map[string]map[string]struct {
			ID          string           `json:"operationId"`
			Summary     string           `json:"summary"`
			Description string           `json:"description"`
			Parameters  []map[string]any `json:"parameters"`
			RequestBody map[string]any   `json:"requestBody"`
			Responses   map[string]struct {
				Content map[string]any `json:"content"`
			} `json:"responses"`
		} `json:"paths"`
		Components struct {
			Schemas map[string]any `json:"schemas"`
		} `json:"components"`
	}
	if err := json.Unmarshal(data, &spec); err != nil {
		return err
	}
	var operations []map[string]any
	for path, methods := range spec.Paths {
		for method, op := range methods {
			if op.ID == "" {
				return fmt.Errorf("missing operationId for %s %s", method, path)
			}
			result := map[string]any{"id": op.ID, "method": strings.ToUpper(method), "path": path, "summary": op.Summary, "description": op.Description}
			var parameters []map[string]any
			for _, p := range op.Parameters {
				schema, _ := p["schema"].(map[string]any)
				param := map[string]any{"name": p["name"], "in": p["in"], "required": p["required"], "type": schema["type"]}
				for _, key := range []string{"enum", "default"} {
					if v, ok := schema[key]; ok {
						param[key] = v
					}
				}
				if v, ok := p["description"]; ok {
					param["description"] = v
				}
				if item, ok := schema["items"].(map[string]any); ok {
					param["itemType"] = item["type"]
				}
				parameters = append(parameters, param)
			}
			if len(parameters) > 0 {
				result["parameters"] = parameters
			}
			if op.RequestBody != nil {
				content, _ := op.RequestBody["content"].(map[string]any)
				types := sortedKeys(content)
				body := map[string]any{"required": op.RequestBody["required"], "contentTypes": types}
				preferred := "application/json"
				if _, ok := content[preferred]; !ok && len(types) > 0 {
					preferred = types[0]
				}
				if media, ok := content[preferred].(map[string]any); ok {
					body["schema"] = resolve(media["schema"], spec.Components.Schemas, map[string]bool{})
				}
				result["body"] = body
			}
			responseTypes := map[string]any{}
			for status, response := range op.Responses {
				if strings.HasPrefix(status, "2") {
					for typ := range response.Content {
						responseTypes[typ] = true
					}
				}
			}
			if len(responseTypes) > 0 {
				result["responseTypes"] = sortedKeys(responseTypes)
			}
			operations = append(operations, result)
		}
	}
	slices.SortFunc(operations, func(a, b map[string]any) int { return strings.Compare(a["id"].(string), b["id"].(string)) })
	output, err = json.MarshalIndent(operations, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile("operations.json", append(output, '\n'), 0644)
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return keys
}

func resolve(value any, schemas map[string]any, seen map[string]bool) any {
	switch v := value.(type) {
	case map[string]any:
		if ref, ok := v["$ref"].(string); ok {
			name := strings.TrimPrefix(ref, "#/components/schemas/")
			if seen[name] {
				return v
			}
			if schema, ok := schemas[name]; ok {
				seen[name] = true
				result := resolve(schema, schemas, seen)
				delete(seen, name)
				return result
			}
		}
		result := make(map[string]any, len(v))
		for key, item := range v {
			result[key] = resolve(item, schemas, seen)
		}
		return result
	case []any:
		result := make([]any, len(v))
		for i, item := range v {
			result[i] = resolve(item, schemas, seen)
		}
		return result
	default:
		return value
	}
}
