package main

import (
	"fmt"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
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
		{"storage/write.go", `package storage;import "os";var write=os.WriteFile`, "declare"},
		{"internal/domain/alias.go", `package domain;import _ "example/storage"`, "disallowed dependency"},
		{"internal/projects/legacy.go", `package projects;import old "io/ioutil";var write=old.WriteFile`, "storage"},
		{"internal/settings/root.go", `package settings;import "os";var root=os.OpenRoot`, "storage"},
		{"main_process.go", `package main;import system "os";var launch=system.StartProcess`, "skillinstall"},
		{"internal/pages/skills/doc.go", `package skills;import c "github.com/vivaui/viva/components";var view c.MarkdownView`, "pages.Reader"},
		{"internal/pages/projects/modal.go", `package projects;import kit "example/internal/kit";var create=kit.NewModal`, "Base.NewModal"},
		{"internal/pages/skills/dialog.go", `package skills;import "github.com/vivaui/viva/ui";var dialog=ui.Dialog`, "Base.NewModal"},
		{"internal/projects/copy.go", `package projects;import "os";var copyTree=os.CopyFS`, "storage"},
		{"internal/projects/link.go", `package projects;import fs "io/fs";var link=fs.ReadLink`, "SkillLinks"},
		{"internal/projects/rename.go", `package projects;import "syscall";var move=syscall.Rename`, "cannot import syscall"},
		{"internal/pages/skills/delete.go", `package skills;import sc "syscall";var del=sc.Unlink`, "cannot import syscall"},
		{"internal/projects/link_unix.go", `package projects;import "golang.org/x/sys/unix";var link=unix.Readlink`, "cannot import golang.org/x/sys/unix"},
		{"internal/projects/process_windows.go", `package projects;import "syscall";var launch=syscall.CreateProcess`, "cannot import syscall"},
		{"internal/storage/process_windows.go", `package storage;import "syscall";var launch=syscall.CreateProcess`, "syscall.ENAMETOOLONG"},
		{"internal/storage/errno.go", `package storage;import sys "syscall";const limit=sys.ENAMETOOLONG`, ""},
		{"internal/projects/shadow.go", `package projects;import "os"; func f(os interface{ Remove() }){os.Remove()}`, ""},
		{"internal/projects/home.go", `package projects;import "os";var home=os.UserHomeDir`, "startup"},
		{"internal/pages/projects/check.go", `package projects;import "os";var stat=os.Stat`, "cannot import os"},
		{"internal/storage/env.go", `package storage;import "os";var env=os.Getenv`, "environment"},
		{"internal/skillinstall/env.go", `package skillinstall;import "os";var env=os.Environ`, ""},
		{"internal/projects/chmod.go", `package projects;import "os";func save(path string){f,_:=os.Open(path); f.Chmod(0600)}`, "storage"},
		{"internal/projects/truncate.go", `package projects;import "os";func save(f *os.File){f.Truncate(0)}`, "storage"},
		{"internal/settings/chown.go", `package settings;import disk "os";var write=(*disk.File).Chown`, "storage"},
		{"internal/settings/writer.go", `package settings;import "os";var write=(*os.Root).WriteFile`, "storage"},
		{"internal/projects/lookup.go", `package projects;import "os";func inspect(root *os.Root){root.Readlink("x")}`, "SkillLinks"},
		{"internal/library/root.go", `package library;import "os";var inspect=(*os.Root).Readlink`, "SkillLinks"},
		{"internal/projects/local.go", `package projects;import "os";type log struct{};func(log) Truncate(int){};func f(file log){file.Truncate(0);_=os.Getpid()}`, ""},
		{"internal/pages/skills/alert.go", `package skills;import "github.com/vivaui/viva/ui";var create=ui.AlertDialog`, "Base.NewModal"},
		{"internal/pages/skills/modal.go", `package skills;import "github.com/vivaui/viva/ui";var create=ui.Modal`, "Base.NewModal"},
		{"internal/pages/skills/dialog_base.go", `package skills;import "github.com/vivaui/viva/base";var create=base.Dialog`, "Base.NewModal"},
		{"internal/pages/skills/alert_base.go", `package skills;import "github.com/vivaui/viva/base";var create=base.AlertDialog`, "Base.NewModal"},
		{"internal/pages/skills/modal_base.go", `package skills;import "github.com/vivaui/viva/base";var create=base.Modal`, "Base.NewModal"},
		{"internal/projects/reader.go", `package projects;import "io/fs";func read(root fs.ReadLinkFS){root.ReadLink("x")}`, "SkillLinks"},
		{"internal/settings/overwrite.go", `package settings;import "os";func save(f *os.File){f.Write(nil)}`, "storage"},
		{"internal/pages/agentsmd/http.go", `package agentsmd;import "net/http";var load=http.Get`, "cannot import net/http"},
		{"internal/previewimage/render.go", `package previewimage;import "github.com/vivaui/viva/gfx"`, "cannot import"},
		{"internal/pages/settings/dialog.go", `package settings;import c "github.com/vivaui/viva/components";var draw=c.BeginDialog`, "Base.NewModal"},
		{"internal/pages/settings/alert.go", `package settings;import c "github.com/vivaui/viva/components";var draw=c.BeginAlertDialog`, "Base.NewModal"},
		{"internal/pages/settings/frame.go", `package settings;import "github.com/vivaui/viva/ui";var draw=(*ui.Frame).Dialog`, "Base.NewModal"},
		{"internal/pages/settings/frame_alert.go", `package settings;import "github.com/vivaui/viva/base";var draw=(*base.Frame).AlertDialog`, "Base.NewModal"},
		{"internal/pages/settings/direct.go", `package settings;import "github.com/vivaui/viva/ui";func show(c ui.C){c.GetF().AlertDialog(ui.AlertDialogSpec{})}`, "Base.NewModal"},
		{"internal/pages/settings/local.go", `package settings;import "github.com/vivaui/viva/ui";type page struct{};func(page)Dialog(ui.C){};func show(p page,c ui.C){p.Dialog(c)}`, ""},
		{"internal/storage/manifest.go", `package storage;import "os";var _,_=os.ReadFile("projects.json")`, "internal/projects"},
		{"internal/library/manifest.go", `package library;const name=".source.json"`, "internal/storage"},
		{"internal/pages/settings/data.go", `package settings;const path="settings.json"`, "internal/settings"},
		{"internal/projects/share.go", `package projects;const file="library.json"`, "internal/instructions"},
		{"internal/projects/manifest.go", `package projects;const path="projects.json"`, ""},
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
	prefix := module + "/"
	allowed := map[string][]string{
		".":                       {"internal/domain", "internal/library", "internal/projects", "internal/settings", "internal/storage", "internal/instructions", "internal/shell", "internal/skillinstall"},
		"internal/domain":         nil,
		"internal/storage":        {"internal/domain"},
		"internal/sqlitefile":     nil,
		"internal/library":        {"internal/storage", "internal/domain", "internal/sqlitefile"},
		"internal/skillinstall":   {"internal/storage", "internal/domain"},
		"internal/instructions":   {"internal/storage"},
		"internal/projects":       {"internal/domain", "internal/instructions", "internal/storage", "internal/sqlitefile"},
		"internal/settings":       {"internal/storage"},
		"internal/icons":          nil,
		"internal/version":        nil,
		"internal/kit":            {"internal/icons", "internal/version"},
		"internal/pages":          {"internal/kit", "internal/domain"},
		"internal/pages/agentsmd": {"internal/pages", "internal/kit", "internal/icons", "internal/instructions", "internal/previewimage"},
		"internal/previewimage":   nil,
		"internal/pages/projects": {"internal/pages", "internal/kit", "internal/icons", "internal/instructions", "internal/projects"},
		"internal/pages/settings": {"internal/pages", "internal/kit", "internal/settings"},
		"internal/pages/skills":   {"internal/pages", "internal/kit", "internal/icons", "internal/domain"},
		"internal/shell":          {"internal/pages", "internal/pages/agentsmd", "internal/pages/projects", "internal/pages/settings", "internal/pages/skills", "internal/kit", "internal/domain", "internal/projects", "internal/settings"},
	}
	checkDependencyGraph(t, allowed)
	// Private snapshot names belong to their readers. Other packages pass
	// configured roots and consume validated data, including at startup.
	owners := map[string]string{
		"projects.json": "internal/projects",
		"library.json":  "internal/instructions",
		"settings.json": "internal/settings",
		".source.json":  "internal/storage",
	}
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
		pkg := path.Dir(name)
		deps, known := allowed[pkg]
		if !known {
			report("%s: declare the dependency direction of %s in TestArchitecture", name, pkg)
			return nil
		}
		data, err := fs.ReadFile(root, name)
		if err != nil {
			return err
		}
		file, err := parser.ParseFile(files, name, data, 0)
		if err != nil {
			return err
		}
		checkMethods := false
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
			if slices.Contains(methodPackages, target) {
				checkMethods = true
			}
			dep, local := strings.CutPrefix(target, prefix)
			switch {
			case alias == ".":
				report("%s: use a qualified import for %s", files.Position(spec.Pos()), target)
			case local && !slices.Contains(deps, dep):
				report("%s: disallowed dependency %s → %s", files.Position(spec.Pos()), pkg, dep)
			case !allowedImport(pkg, target):
				report("%s: %s cannot import %s", files.Position(spec.Pos()), pkg, target)
			}
		}
		ast.Inspect(file, func(n ast.Node) bool {
			if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING {
				value, _ := strconv.Unquote(lit.Value)
				if owner := owners[value]; owner != "" && owner != pkg {
					report("%s: %s is owned by %s", files.Position(lit.Pos()), value, owner)
				}
				return false
			}
			sel, ok := n.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			id, ok := sel.X.(*ast.Ident)
			if !ok || id.Obj != nil || imports[id.Name] == "" {
				return true
			}
			if problem := selectorIssue(pkg, prefix, imports[id.Name], sel.Sel.Name); problem != "" {
				report("%s: %s", files.Position(n.Pos()), problem)
			}
			return true
		})
		if !checkMethods {
			return nil
		}
		for sel, method := range boundaryMethods(t, files, file) {
			owner := method.Obj().Pkg()
			if owner == nil {
				continue
			}
			if problem := selectorIssue(pkg, prefix, owner.Path(), sel.Sel.Name); problem != "" {
				report("%s: %s", files.Position(sel.Pos()), problem)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return issues
}

var methodPackages = []string{"os", "io/fs", "github.com/vivaui/viva/ui", "github.com/vivaui/viva/base"}

// Obtain actual Go export data from the pinned module graph once. The
// default importer alone only resolves the standard library and GOPATH.
var boundaryImports = sync.OnceValues(func() (types.Importer, error) {
	args := []string{"list", "-deps", "-export", "-f", "{{.ImportPath}}\t{{.Export}}"}
	cmd := exec.Command("go", append(args, methodPackages...)...)
	cmd.Env = append(os.Environ(), "GOPROXY=off")
	out, err := cmd.CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("load boundary types: %w: %s", err, out)
	}
	files := map[string]string{}
	for line := range strings.SplitSeq(strings.TrimSpace(string(out)), "\n") {
		name, file, ok := strings.Cut(line, "\t")
		if ok && file != "" {
			files[name] = file
		}
	}
	return importer.ForCompiler(token.NewFileSet(), "gc", func(path string) (io.ReadCloser, error) {
		file, ok := files[path]
		if !ok {
			return nil, fmt.Errorf("not a boundary import: %s", path)
		}
		return os.Open(file)
	}), nil
})

// Check only methods whose declaring package can be resolved in this
// file. A different platform's symbols may be unavailable in this build.
func boundaryMethods(t *testing.T, files *token.FileSet, file *ast.File) map[*ast.SelectorExpr]*types.Selection {
	t.Helper()
	imports, err := boundaryImports()
	if err != nil {
		t.Fatal(err)
	}
	cfg := types.Config{Importer: imports, Error: func(error) {}}
	info := &types.Info{Selections: make(map[*ast.SelectorExpr]*types.Selection)}
	_, _ = cfg.Check(file.Name.Name, files, []*ast.File{file}, info)
	return info.Selections
}

// Inspect references as well as direct calls. Assigning a function to a
// local variable must not circumvent the same boundary.
func selectorIssue(pkg, prefix, target, name string) string {
	if target == "syscall" && pkg == "internal/storage" && name != "ENAMETOOLONG" {
		return "only syscall.ENAMETOOLONG is needed for generated link names"
	}
	switch target + "." + name {
	case prefix + "internal/sqlitefile.Open":
		if pkg != "internal/library" {
			return "only the skill index can open a writable database"
		}
	case "database/sql.Open", "database/sql.OpenDB":
		if pkg != "internal/sqlitefile" {
			return "use sqlitefile for database paths and access modes"
		}
	case "os.UserHomeDir":
		if pkg != "." {
			return "pass the home directory chosen at startup"
		}
	case "os.Getenv", "os.LookupEnv", "os.Environ", "os.ExpandEnv":
		if pkg != "." && pkg != "internal/skillinstall" {
			return "resolve the environment at startup or in the installer"
		}
	case "os.StartProcess":
		if pkg != "internal/skillinstall" {
			return "start child processes only in skillinstall"
		}
	case "os.Readlink", "io/fs.ReadLink":
		if pkg != "internal/storage" {
			return "use storage.SkillLinks for link ownership"
		}
	case "os.Write", "os.WriteString", "os.WriteAt", "os.ReadFrom", "os.OpenFile", "os.OpenRoot", "os.Create", "os.CreateTemp", "os.WriteFile", "os.Truncate",
		"os.Rename", "os.Remove", "os.RemoveAll", "os.Mkdir", "os.MkdirAll", "os.MkdirTemp", "os.Symlink", "os.Link",
		"os.CopyFS", "os.Chmod", "os.Chown", "os.Lchown", "os.Chtimes",
		"io/ioutil.WriteFile", "io/ioutil.TempFile", "io/ioutil.TempDir":
		if pkg != "internal/storage" && pkg != "internal/library" {
			return "use storage for file mutations, or os.Open for reading"
		}
	case prefix + "internal/kit.NewModal":
		if pkg != "internal/pages" {
			return "register page dialogs with pages.Base.NewModal"
		}
	case "github.com/vivaui/viva/components.BeginDialog", "github.com/vivaui/viva/components.BeginAlertDialog",
		"github.com/vivaui/viva/ui.Modal", "github.com/vivaui/viva/ui.AlertDialog",
		"github.com/vivaui/viva/base.Dialog", "github.com/vivaui/viva/base.Modal", "github.com/vivaui/viva/base.AlertDialog":
		return "register page dialogs with pages.Base.NewModal"
	case "github.com/vivaui/viva/ui.Dialog":
		if pkg != "internal/kit" {
			return "register page dialogs with pages.Base.NewModal"
		}
	case "github.com/vivaui/viva/components.MarkdownView":
		if pkg != "internal/pages" && pkg != "internal/pages/agentsmd" {
			return "use pages.Reader for read-only Markdown"
		}
	case "github.com/vivaui/viva/app.RevealPath":
		if pkg != "internal/pages" {
			return "use pages.FolderOpener"
		}
	}
	return ""
}

func allowedImport(pkg, target string) bool {
	switch target {
	case "database/sql":
		return pkg == "internal/library" || pkg == "internal/projects" || pkg == "internal/sqlitefile"
	case "modernc.org/sqlite":
		return pkg == "internal/sqlitefile"
	case "os/exec":
		return pkg == "internal/skillinstall"
	case "syscall":
		return pkg == "internal/storage"
	case "os", "io/fs", "io/ioutil":
		switch pkg {
		case ".", "internal/storage", "internal/library", "internal/settings", "internal/instructions", "internal/projects", "internal/skillinstall":
			return true
		}
		return false
	case "net/http":
		return pkg == "internal/previewimage"
	}
	// Bind new platform-specific I/O explicitly before adopting it.
	if strings.HasPrefix(target, "golang.org/x/sys/") {
		return false
	}
	if strings.HasPrefix(target, "github.com/vivaui/viva/") {
		return pkg == "." || pkg == "internal/shell" || pkg == "internal/icons" || pkg == "internal/kit" || pkg == "internal/pages" || strings.HasPrefix(pkg, "internal/pages/")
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
