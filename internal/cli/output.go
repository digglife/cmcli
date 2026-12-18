package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
	"unicode"
)

func decodeJSON(data []byte) (any, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, err
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("response must contain exactly one JSON value")
	}
	return value, nil
}

func writeJSON(out io.Writer, value any) error {
	encoder := json.NewEncoder(out)
	encoder.SetIndent("", "  ")
	return encoder.Encode(value)
}

func renderValue(out io.Writer, format string, value any) error {
	switch format {
	case "json":
		return writeJSON(out, value)
	case "raw":
		return json.NewEncoder(out).Encode(value)
	case "table":
		return writeTable(out, value)
	default:
		return usagef("output must be json, table, or raw")
	}
}

func writeTable(out io.Writer, value any) error {
	if object, ok := value.(map[string]any); ok {
		if content, ok := object["content"]; ok {
			value = content
		}
	}
	rows, ok := value.([]any)
	if !ok {
		// Catalog listing uses []map, while decoded API JSON uses []any.
		if objects, ok := value.([]map[string]any); ok {
			rows = make([]any, len(objects))
			for i, object := range objects {
				rows[i] = object
			}
		} else {
			rows = []any{value}
		}
	}
	if len(rows) == 0 {
		return nil
	}
	objects := make([]map[string]any, len(rows))
	columns := map[string]bool{}
	for i, row := range rows {
		object, ok := row.(map[string]any)
		if !ok {
			object = map[string]any{"value": row}
		}
		objects[i] = object
		for key := range object {
			columns[key] = true
		}
	}
	keys := make([]string, 0, len(columns))
	priority := []string{"id", "userId", "awsAccountId", "name", "code", "method", "path", "email", "status"}
	for _, key := range priority {
		if columns[key] {
			keys = append(keys, key)
			delete(columns, key)
		}
	}
	rest := make([]string, 0, len(columns))
	for key := range columns {
		rest = append(rest, key)
	}
	slices.Sort(rest)
	keys = append(keys, rest...)
	if len(keys) > 8 {
		keys = keys[:8]
	}
	writer := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	header := make([]string, len(keys))
	for i, key := range keys {
		header[i] = safeCell(strings.ToUpper(key))
	}
	if _, err := fmt.Fprintln(writer, strings.Join(header, "\t")); err != nil {
		return err
	}
	for _, row := range objects {
		cells := make([]string, len(keys))
		for i, key := range keys {
			switch item := row[key].(type) {
			case nil:
				cells[i] = "-"
			case string:
				cells[i] = safeCell(item)
			default:
				data, err := json.Marshal(item)
				if err != nil {
					return err
				}
				cells[i] = safeCell(string(data))
			}
		}
		if _, err := fmt.Fprintln(writer, strings.Join(cells, "\t")); err != nil {
			return err
		}
	}
	return writer.Flush()
}

func safeCell(value string) string {
	var result strings.Builder
	for _, r := range value {
		if unicode.IsControl(r) || unicode.In(r, unicode.Cf) {
			escaped := strconv.Quote(string(r))
			result.WriteString(escaped[1 : len(escaped)-1])
		} else {
			result.WriteRune(r)
		}
	}
	return result.String()
}
