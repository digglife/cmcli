package catalog_test

import (
	"strings"
	"testing"

	"github.com/digglife/cmcli/internal/catalog"
)

func TestCatalog(t *testing.T) {
	t.Parallel()
	operations, err := catalog.Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(operations) != 188 {
		t.Fatalf("expected 188 operations: %d", len(operations))
	}
	seen := map[string]bool{}
	previous := ""
	for _, op := range operations {
		if op.ID == "" || seen[op.ID] || op.Method == "" || !strings.HasPrefix(op.Path, "/") {
			t.Fatalf("invalid operation: %+v", op)
		}
		if previous > op.ID {
			t.Fatal("catalog is not sorted")
		}
		previous = op.ID
		seen[op.ID] = true
		for _, p := range op.Parameters {
			if p.In == "path" && !strings.Contains(op.Path, "{"+p.Name+"}") {
				t.Fatalf("invalid path parameter: %+v", p)
			}
		}
	}
	operations[0].ID = "changed"
	fresh, err := catalog.Load()
	if err != nil {
		t.Fatal(err)
	}
	if fresh[0].ID == "changed" {
		t.Fatal("catalog state is shared")
	}
}
