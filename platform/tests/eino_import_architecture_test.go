package tests

import (
	"fmt"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"testing"
)

func TestEinoImportsStayInsideAdapter(t *testing.T) {
	_, current, _, _ := runtime.Caller(0)
	platformRoot := filepath.Clean(filepath.Join(filepath.Dir(current), ".."))
	adapterRoot := filepath.Join(platformRoot, "framework", "einoadapter")
	var violations []string
	err := filepath.WalkDir(platformRoot, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			if path == adapterRoot {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") {
			return nil
		}
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		for _, imported := range file.Imports {
			name, err := strconv.Unquote(imported.Path.Value)
			if err != nil {
				return err
			}
			if !isEinoImport(name) {
				continue
			}
			relative, err := filepath.Rel(platformRoot, path)
			if err != nil {
				return err
			}
			violations = append(violations, fmt.Sprintf("%s:%d imports %s", filepath.ToSlash(relative), fset.Position(imported.Pos()).Line, name))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(violations) != 0 {
		sort.Strings(violations)
		t.Fatalf("Eino imports must stay in framework/einoadapter:\n%s", strings.Join(violations, "\n"))
	}
}

func isEinoImport(path string) bool {
	for _, root := range []string{"github.com/cloudwego/eino", "github.com/cloudwego/eino-ext"} {
		if path == root || strings.HasPrefix(path, root+"/") {
			return true
		}
	}
	return false
}

func TestEinoImportMatcher(t *testing.T) {
	for _, tc := range []struct {
		path string
		want bool
	}{
		{"github.com/cloudwego/eino/adk", true},
		{"github.com/cloudwego/eino-ext/components/model/openai", true},
		{"github.com/cloudwego/einoadapter", false},
		{"github.com/cloudwego/eino-extra", false},
	} {
		if got := isEinoImport(tc.path); got != tc.want {
			t.Errorf("isEinoImport(%q) = %t, want %t", tc.path, got, tc.want)
		}
	}
}
