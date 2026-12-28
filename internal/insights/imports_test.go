package insights

import (
	"go/parser"
	"go/token"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The package can reach nothing but the database pool it is given.
// spec: insights/Local calculation
func TestNoWayOut(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	allowed := []string{"bytes", "cmp", "context", "crypto/sha256", "encoding/binary", "encoding/json", "errors", "fmt", "hash",
		"maps", "math", "math/bits", "slices", "strconv", "time",
		"github.com/jackc/pgx/v5", "github.com/jackc/pgx/v5/pgxpool",
		"github.com/thereisnotime/vitalsink/internal/db", "github.com/thereisnotime/vitalsink/internal/identity"}
	checked := 0
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		checked++
		for _, i := range f.Imports {
			if path := strings.Trim(i.Path.Value, `"`); !slices.Contains(allowed, path) {
				t.Errorf("%s imports %s, which may open a connection", name, path)
			}
		}
	}
	if checked < 5 {
		t.Errorf("only %d files checked", checked)
	}
}
