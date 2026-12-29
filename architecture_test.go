package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// Check every production file, including platform-specific implementations
// excluded from this build. Integration tests may deliberately cross layers.
func TestArchitecture(t *testing.T) {
	build, ok := debug.ReadBuildInfo()
	if !ok || build.Main.Path == "" {
		t.Fatal("missing Go module metadata")
	}
	prefix := build.Main.Path + "/internal/"
	allowed := map[string][]string{
		"domain":         nil,
		"storage":        {"domain"},
		"sqlitefile":     nil,
		"library":        {"storage", "domain", "sqlitefile"},
		"skillinstall":   {"storage", "domain"},
		"instructions":   {"storage"},
		"projects":       {"domain", "instructions", "storage", "sqlitefile"},
		"settings":       {"storage"},
		"icons":          nil,
		"version":        nil,
		"kit":            {"icons", "version"},
		"pages":          {"kit"},
		"pages/agentsmd": {"pages", "kit", "instructions"},
		"pages/projects": {"pages", "kit", "icons", "domain", "instructions", "projects"},
		"pages/settings": {"pages", "kit", "settings"},
		"pages/skills":   {"pages", "kit", "icons", "domain"},
		"shell":          {"pages", "pages/agentsmd", "pages/projects", "pages/settings", "pages/skills", "kit", "domain", "projects", "settings"},
	}
	files := token.NewFileSet()
	err := filepath.WalkDir("internal", func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			return nil
		}
		pkg := strings.TrimPrefix(filepath.ToSlash(filepath.Dir(name)), "internal/")
		deps, known := allowed[pkg]
		if !known {
			t.Errorf("%s: declare the dependency direction of %s in TestArchitecture", name, pkg)
		}
		file, err := parser.ParseFile(files, name, nil, 0)
		if err != nil {
			return err
		}
		imports := map[string]string{}
		for _, spec := range file.Imports {
			target, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				return err
			}
			alias := path.Base(target)
			if spec.Name != nil {
				alias = spec.Name.Name
			}
			imports[alias] = target
			internal, local := strings.CutPrefix(target, prefix)
			switch {
			case alias == ".":
				t.Errorf("%s: use a qualified import for %s", files.Position(spec.Pos()), target)
			case local && !slices.Contains(deps, internal):
				t.Errorf("%s: disallowed dependency %s → %s", files.Position(spec.Pos()), pkg, internal)
			case !allowedImport(pkg, target):
				t.Errorf("%s: %s cannot import %s", files.Position(spec.Pos()), pkg, target)
			}
		}
		ast.Inspect(file, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			id, ok := sel.X.(*ast.Ident)
			if !ok || id.Obj != nil {
				return true
			}
			call := imports[id.Name] + "." + sel.Sel.Name
			switch call {
			case prefix + "sqlitefile.Open":
				if pkg != "library" {
					t.Errorf("%s: only the skill index can open a writable database", files.Position(n.Pos()))
				}
			case "database/sql.Open", "database/sql.OpenDB":
				if pkg != "sqlitefile" {
					t.Errorf("%s: use sqlitefile for database paths and access modes", files.Position(n.Pos()))
				}
			case "os.Readlink":
				if pkg != "storage" {
					t.Errorf("%s: use storage.SkillLinks for link ownership", files.Position(n.Pos()))
				}
			case "os.CreateTemp", "os.Create", "os.WriteFile", "os.Rename":
				if pkg == "settings" || pkg == "projects" || pkg == "instructions" {
					t.Errorf("%s: persist through storage.WriteFileAtomic", files.Position(n.Pos()))
				}
			case "github.com/vivaui/viva/app.RevealPath":
				if pkg != "pages" {
					t.Errorf("%s: use pages.FolderOpener", files.Position(n.Pos()))
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func allowedImport(pkg, target string) bool {
	switch target {
	case "database/sql":
		return pkg == "library" || pkg == "projects" || pkg == "sqlitefile"
	case "modernc.org/sqlite":
		return pkg == "sqlitefile"
	case "os/exec":
		return pkg == "skillinstall"
	case "os", "io/fs", "net/http", "syscall":
		return pkg != "domain"
	}
	if strings.HasPrefix(target, "github.com/vivaui/viva/") {
		return pkg == "shell" || pkg == "icons" || pkg == "kit" || pkg == "pages" || strings.HasPrefix(pkg, "pages/")
	}
	return true
}
