package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
)

// Check every production file, including platform-specific implementations
// excluded from this build. Integration tests may deliberately cross layers.
func TestArchitecture(t *testing.T) {
	build, ok := debug.ReadBuildInfo()
	if !ok || build.Main.Path == "" {
		t.Fatal("missing Go module metadata")
	}
	for _, issue := range architectureIssues(t, os.DirFS("."), build.Main.Path) {
		t.Error(issue)
	}
}

func TestArchitectureRejectsBypasses(t *testing.T) {
	cases := []struct{ path, source, want string }{
		{"main_other.go", `package main;import "os/exec"`, "cannot import os/exec"},
		{"main_windows.go", `//go:build ignore

package main
import disk "os"
var read = disk.Readlink`, "SkillLinks"},
		{"internal/projects/save.go", `package projects; import files "os";func save(){files.OpenFile("x",files.O_WRONLY|files.O_TRUNC,0600)}`, "storage"},
		{"internal/projects/open.go", `package projects;import db "example/internal/sqlitefile";var open=db.Open`, "writable"},
		{"internal/domain/model.go", `package domain; import _ "example/internal/storage"`, "disallowed dependency"},
		{"internal/projects/read.go", `package projects;import "os";var read=os.Open`, ""},
		{"internal/projects/save_test.go", `package projects;import "os";var write=os.WriteFile`, ""},
	}
	for _, tc := range cases {
		t.Run(tc.path, func(t *testing.T) {
			root := fstest.MapFS{tc.path: &fstest.MapFile{Data: []byte(tc.source)}}
			issues := architectureIssues(t, root, "example")
			if tc.want == "" && len(issues) == 0 {
				return
			}
			if tc.want == "" || len(issues) != 1 || !strings.Contains(issues[0], tc.want) {
				t.Fatalf("want %q, got %v", tc.want, issues)
			}
		})
	}
}

func architectureIssues(t *testing.T, root fs.FS, module string) []string {
	t.Helper()
	var issues []string
	report := func(format string, args ...any) { issues = append(issues, fmt.Sprintf(format, args...)) }
	prefix := module + "/internal/"
	allowed := map[string][]string{
		".":              {"domain", "library", "projects", "settings", "storage", "instructions", "shell", "skillinstall"},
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
	checkDependencyGraph(t, allowed)
	files := token.NewFileSet()
	err := fs.WalkDir(root, ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if name != "." && (strings.HasPrefix(entry.Name(), ".") || entry.Name() == "vendor" || entry.Name() == "testdata") {
				return fs.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			return nil
		}
		pkg := strings.TrimPrefix(path.Dir(name), "internal/")
		deps, known := allowed[pkg]
		if !known {
			report("%s: declare the dependency direction of %s in TestArchitecture", name, pkg)
		}
		data, err := fs.ReadFile(root, name)
		if err != nil {
			return err
		}
		file, err := parser.ParseFile(files, name, data, 0)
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
				report("%s: use a qualified import for %s", files.Position(spec.Pos()), target)
			case local && !slices.Contains(deps, internal):
				report("%s: disallowed dependency %s → %s", files.Position(spec.Pos()), pkg, internal)
			case !allowedImport(pkg, target):
				report("%s: %s cannot import %s", files.Position(spec.Pos()), pkg, target)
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
					report("%s: only the skill index can open a writable database", files.Position(n.Pos()))
				}
			case "database/sql.Open", "database/sql.OpenDB":
				if pkg != "sqlitefile" {
					report("%s: use sqlitefile for database paths and access modes", files.Position(n.Pos()))
				}
			case "os.Readlink":
				if pkg != "storage" {
					report("%s: use storage.SkillLinks for link ownership", files.Position(n.Pos()))
				}
			case "os.CreateTemp", "os.Create", "os.OpenFile", "os.WriteFile", "os.Truncate", "os.Rename", "os.Remove", "os.RemoveAll", "os.Mkdir", "os.MkdirAll", "os.MkdirTemp", "os.Symlink", "os.Link":
				if pkg != "storage" && pkg != "library" {
					report("%s: use storage for file mutations, or os.Open for reading", files.Position(n.Pos()))
				}
			case "github.com/vivaui/viva/app.RevealPath":
				if pkg != "pages" {
					report("%s: use pages.FolderOpener", files.Position(n.Pos()))
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return issues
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
		return pkg == "." || pkg == "shell" || pkg == "icons" || pkg == "kit" || pkg == "pages" || strings.HasPrefix(pkg, "pages/")
	}
	return true
}

// Check the entire permitted graph, even when a platform-specific edge is
// absent from this build. The compiler checks concrete imports per build.
func checkDependencyGraph(t *testing.T, allowed map[string][]string) {
	t.Helper()
	checked := map[string]bool{}
	var visit func(string, []string)
	visit = func(pkg string, ancestors []string) {
		if checked[pkg] {
			return
		}
		if slices.Contains(ancestors, pkg) {
			t.Fatalf("cycle in allowed dependencies: %v → %s", ancestors, pkg)
		}
		deps, ok := allowed[pkg]
		if !ok {
			t.Fatalf("unknown dependency %q in allowed graph", pkg)
		}
		for _, dep := range deps {
			visit(dep, append(ancestors, pkg))
		}
		checked[pkg] = true
	}
	for pkg := range allowed {
		visit(pkg, nil)
	}
}
