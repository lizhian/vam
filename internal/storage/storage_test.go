package storage_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lizhian/vam/internal/projects"
	"github.com/lizhian/vam/internal/storage"
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func makeSymlink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(link), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
}

func TestMigrateMovesDataDirAndRewritesManagedSymlinks(t *testing.T) {
	home := t.TempDir()
	oldDir := filepath.Join(home, storage.LegacyDirName)
	newDir := filepath.Join(home, storage.DirName)
	projectDir := filepath.Join(home, "work", "proj1")

	writeFile(t, filepath.Join(oldDir, "skills", "owner@repo", "alpha", "SKILL.md"), "# alpha")
	writeFile(t, filepath.Join(oldDir, "skills", "a_@_b", "beta", "SKILL.md"), "# beta")
	writeFile(t, filepath.Join(oldDir, "skills", "legacy", "gamma", "SKILL.md"), "# gamma")
	writeFile(t, filepath.Join(oldDir, "sqlite.db"), "db-bytes")
	writeFile(t, filepath.Join(oldDir, "agentsmd", "library.json"), `{"version":2}`)

	projectsJSON, err := json.Marshal(map[string]any{
		"version": 1,
		"projects": map[string]any{
			projectDir: map[string]any{},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(oldDir, "projects", "projects.json"), string(projectsJSON))

	foreignTarget := filepath.Join(home, "other", "skill")
	writeFile(t, filepath.Join(foreignTarget, "SKILL.md"), "# foreign")

	globalDir := filepath.Join(home, ".agents", "skills")
	makeSymlink(t, filepath.Join(oldDir, "skills", "owner@repo", "alpha"), filepath.Join(globalDir, "vam@owner@repo@alpha"))
	makeSymlink(t, filepath.Join("..", "..", ".viva-agents-manager", "skills", "a_@_b", "beta"), filepath.Join(globalDir, "vam_@_a_@_b_@_beta"))
	makeSymlink(t, filepath.Join(oldDir, "skills", "legacy", "gamma"), filepath.Join(globalDir, "vam___legacy___gamma"))
	makeSymlink(t, filepath.Join(oldDir, "skills", "owner@repo", "alpha"), filepath.Join(globalDir, "custom-skill"))
	makeSymlink(t, foreignTarget, filepath.Join(globalDir, "vam@foreign@skill"))
	writeFile(t, filepath.Join(globalDir, "vam@regular-file"), "keep")

	projSkillsDir := filepath.Join(projectDir, ".agents", "skills")
	makeSymlink(t, filepath.Join(oldDir, "skills", "owner@repo", "alpha"), filepath.Join(projSkillsDir, "vam@owner@repo@alpha"))
	makeSymlink(t, foreignTarget, filepath.Join(projSkillsDir, "other-link"))

	if err := storage.Migrate(home, projects.PathsForMigration); err != nil {
		t.Fatalf("Migrate failed: %v", err)
	}

	if _, err := os.Lstat(oldDir); !os.IsNotExist(err) {
		t.Fatalf("expected old directory %s to be gone, got err=%v", oldDir, err)
	}
	for rel, want := range map[string]string{
		"sqlite.db":             "db-bytes",
		"agentsmd/library.json": `{"version":2}`,
	} {
		data, err := os.ReadFile(filepath.Join(newDir, rel))
		if err != nil || string(data) != want {
			t.Fatalf("%s = %q, %v; want %q", rel, data, err, want)
		}
	}

	for _, tc := range []struct {
		link, wantTarget, wantSkill string
	}{
		{
			link:       filepath.Join(globalDir, "vam@owner@repo@alpha"),
			wantTarget: filepath.Join(newDir, "skills", "owner@repo", "alpha"),
			wantSkill:  "# alpha",
		},
		{
			link:       filepath.Join(globalDir, "vam_@_a_@_b_@_beta"),
			wantTarget: filepath.Join(newDir, "skills", "a_@_b", "beta"),
			wantSkill:  "# beta",
		},
		{
			link:       filepath.Join(globalDir, "vam___legacy___gamma"),
			wantTarget: filepath.Join(newDir, "skills", "legacy", "gamma"),
			wantSkill:  "# gamma",
		},
		{
			link:       filepath.Join(projSkillsDir, "vam@owner@repo@alpha"),
			wantTarget: filepath.Join(newDir, "skills", "owner@repo", "alpha"),
			wantSkill:  "# alpha",
		},
	} {
		target, err := os.Readlink(tc.link)
		if err != nil {
			t.Fatalf("readlink %s: %v", tc.link, err)
		}
		if target != tc.wantTarget {
			t.Fatalf("target of %s = %q, want %q", tc.link, target, tc.wantTarget)
		}
		data, err := os.ReadFile(filepath.Join(tc.link, "SKILL.md"))
		if err != nil || string(data) != tc.wantSkill {
			t.Fatalf("skill via %s = %q, %v; want %q", tc.link, data, err, tc.wantSkill)
		}
	}

	if target, err := os.Readlink(filepath.Join(globalDir, "custom-skill")); err != nil || target != filepath.Join(oldDir, "skills", "owner@repo", "alpha") {
		t.Fatalf("custom-skill changed to %q, %v", target, err)
	}
	if target, err := os.Readlink(filepath.Join(globalDir, "vam@foreign@skill")); err != nil || target != foreignTarget {
		t.Fatalf("vam@foreign@skill changed to %q, %v", target, err)
	}
	if data, err := os.ReadFile(filepath.Join(globalDir, "vam@regular-file")); err != nil || string(data) != "keep" {
		t.Fatalf("vam@regular-file changed to %q, %v", data, err)
	}
	if target, err := os.Readlink(filepath.Join(projSkillsDir, "other-link")); err != nil || target != foreignTarget {
		t.Fatalf("project other-link changed to %q, %v", target, err)
	}
}

func TestMigrateSelfHealsInterruptedRunAndSkipsOfflineOrSymlinkedProjects(t *testing.T) {
	home := t.TempDir()
	oldDir := filepath.Join(home, storage.LegacyDirName)
	newDir := filepath.Join(home, storage.DirName)
	writeFile(t, filepath.Join(newDir, "skills", "owner@repo", "alpha", "SKILL.md"), "# alpha")

	offlineProject := filepath.Join(home, "work", "offline")
	symlinkedAgentsProj := filepath.Join(home, "work", "symlinked-agents")
	symlinkedSkillsProj := filepath.Join(home, "work", "symlinked-skills")
	outsideDir := filepath.Join(home, "outside")
	makeSymlink(t, filepath.Join(oldDir, "skills", "owner@repo", "alpha"), filepath.Join(outsideDir, "skills", "vam@owner@repo@alpha"))
	makeSymlink(t, filepath.Join(oldDir, "skills", "owner@repo", "alpha"), filepath.Join(outsideDir, "vam@owner@repo@alpha"))

	if err := os.MkdirAll(symlinkedAgentsProj, 0o700); err != nil {
		t.Fatal(err)
	}
	makeSymlink(t, outsideDir, filepath.Join(symlinkedAgentsProj, ".agents"))

	if err := os.MkdirAll(filepath.Join(symlinkedSkillsProj, ".agents"), 0o700); err != nil {
		t.Fatal(err)
	}
	makeSymlink(t, outsideDir, filepath.Join(symlinkedSkillsProj, ".agents", "skills"))

	onlineProj := filepath.Join(home, "work", "online")
	makeSymlink(t, filepath.Join(oldDir, "skills", "owner@repo", "alpha"), filepath.Join(onlineProj, ".agents", "skills", "vam@owner@repo@alpha"))

	projectsJSON, err := json.Marshal(map[string]any{
		"version": 1,
		"projects": map[string]any{
			offlineProject:      map[string]any{},
			symlinkedAgentsProj: map[string]any{},
			symlinkedSkillsProj: map[string]any{},
			onlineProj:          map[string]any{},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(newDir, "projects", "projects.json"), string(projectsJSON))

	globalLink := filepath.Join(home, ".agents", "skills", "vam@owner@repo@alpha")
	makeSymlink(t, filepath.Join(oldDir, "skills", "owner@repo", "alpha"), globalLink)

	// Run twice to verify idempotency and interrupted-state self-healing.
	for i := range 2 {
		if err := storage.Migrate(home, projects.PathsForMigration); err != nil {
			t.Fatalf("Migrate pass %d failed: %v", i+1, err)
		}
	}

	if _, err := os.Lstat(offlineProject); !os.IsNotExist(err) {
		t.Fatalf("offline project directory was created: %v", err)
	}

	wantNewTarget := filepath.Join(newDir, "skills", "owner@repo", "alpha")
	for _, link := range []string{globalLink, filepath.Join(onlineProj, ".agents", "skills", "vam@owner@repo@alpha")} {
		got, err := os.Readlink(link)
		if err != nil || got != wantNewTarget {
			t.Fatalf("link %s = %q, %v; want %q", link, got, err, wantNewTarget)
		}
	}

	// Links reachable only through symlinked .agents or .agents/skills must remain untouched.
	wantOldTarget := filepath.Join(oldDir, "skills", "owner@repo", "alpha")
	for _, untouched := range []string{
		filepath.Join(outsideDir, "skills", "vam@owner@repo@alpha"),
		filepath.Join(outsideDir, "vam@owner@repo@alpha"),
	} {
		got, err := os.Readlink(untouched)
		if err != nil || got != wantOldTarget {
			t.Fatalf("symlinked project dir leaked rewrite to %s: got %q, %v", untouched, got, err)
		}
	}
}

func TestMigrateRejectsDualDirectoryConflictWithoutSideEffects(t *testing.T) {
	for _, emptyNew := range []bool{false, true} {
		name := "non-empty-new"
		if emptyNew {
			name = "empty-new"
		}
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			oldDir := filepath.Join(home, storage.LegacyDirName)
			newDir := filepath.Join(home, storage.DirName)

			writeFile(t, filepath.Join(oldDir, "skills", "owner@repo", "alpha", "SKILL.md"), "# old")
			if emptyNew {
				if err := os.MkdirAll(newDir, 0o700); err != nil {
					t.Fatal(err)
				}
			} else {
				writeFile(t, filepath.Join(newDir, "skills", "owner@repo", "alpha", "SKILL.md"), "# new")
			}

			globalLink := filepath.Join(home, ".agents", "skills", "vam@owner@repo@alpha")
			oldTarget := filepath.Join(oldDir, "skills", "owner@repo", "alpha")
			makeSymlink(t, oldTarget, globalLink)

			err := storage.Migrate(home, projects.PathsForMigration)
			if err == nil {
				t.Fatal("expected conflict error when both directories exist")
			}
			if !strings.Contains(err.Error(), oldDir) || !strings.Contains(err.Error(), newDir) {
				t.Fatalf("conflict error %q should name both %s and %s", err.Error(), oldDir, newDir)
			}
			if data, rerr := os.ReadFile(filepath.Join(oldDir, "skills", "owner@repo", "alpha", "SKILL.md")); rerr != nil || string(data) != "# old" {
				t.Fatalf("old directory altered: %q, %v", data, rerr)
			}
			if !emptyNew {
				if data, rerr := os.ReadFile(filepath.Join(newDir, "skills", "owner@repo", "alpha", "SKILL.md")); rerr != nil || string(data) != "# new" {
					t.Fatalf("new directory altered: %q, %v", data, rerr)
				}
			}
			if got, rerr := os.Readlink(globalLink); rerr != nil || got != oldTarget {
				t.Fatalf("symlink modified on conflict: got %q, %v", got, rerr)
			}
		})
	}
}

func TestMigrateRejectsNonDirectoryLegacyPathAndAllowsFreshHome(t *testing.T) {
	freshHome := t.TempDir()
	if err := storage.Migrate(freshHome, projects.PathsForMigration); err != nil {
		t.Fatalf("fresh Migrate failed: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(freshHome, storage.DirName)); !os.IsNotExist(err) {
		t.Fatalf("fresh Migrate should not eagerly create %s: err=%v", storage.DirName, err)
	}

	for _, kind := range []string{"file", "symlink"} {
		t.Run(kind, func(t *testing.T) {
			home := t.TempDir()
			oldDir := filepath.Join(home, storage.LegacyDirName)
			newDir := filepath.Join(home, storage.DirName)
			realDir := filepath.Join(home, "elsewhere")
			if err := os.MkdirAll(realDir, 0o700); err != nil {
				t.Fatal(err)
			}
			if kind == "file" {
				writeFile(t, oldDir, "not a directory")
			} else {
				makeSymlink(t, realDir, oldDir)
			}
			if err := storage.Migrate(home, projects.PathsForMigration); err == nil {
				t.Fatalf("expected error for non-directory legacy path (%s)", kind)
			}
			if _, err := os.Lstat(newDir); !os.IsNotExist(err) {
				t.Fatalf("new dir %s should not exist on error: %v", newDir, err)
			}
		})
	}
}

func TestMigrateIgnoresCorruptProjectsConfigWhileRewritingGlobalLinks(t *testing.T) {
	home := t.TempDir()
	oldDir := filepath.Join(home, storage.LegacyDirName)
	newDir := filepath.Join(home, storage.DirName)

	writeFile(t, filepath.Join(oldDir, "skills", "owner@repo", "alpha", "SKILL.md"), "# alpha")
	writeFile(t, filepath.Join(oldDir, "projects", "projects.json"), "{corrupt json")
	globalLink := filepath.Join(home, ".agents", "skills", "vam@owner@repo@alpha")
	makeSymlink(t, filepath.Join(oldDir, "skills", "owner@repo", "alpha"), globalLink)

	if err := storage.Migrate(home, projects.PathsForMigration); err != nil {
		t.Fatalf("Migrate should not fail on corrupt projects.json: %v", err)
	}
	wantTarget := filepath.Join(newDir, "skills", "owner@repo", "alpha")
	if got, err := os.Readlink(globalLink); err != nil || got != wantTarget {
		t.Fatalf("global link = %q, %v; want %q", got, err, wantTarget)
	}
}

func TestMigrateChecksParentsInTheMovedRootAndIgnoresForeignEntries(t *testing.T) {
	home := t.TempDir()
	paths := storage.Paths(home)
	writeFile(t, filepath.Join(paths.LegacySkills, "a@b", "tdd", "SKILL.md"), "skill")
	old := paths.LegacySkills + filepath.FromSlash("/a@b/../a@b/tdd")
	link := filepath.Join(paths.Enabled, "vam@a@b@tdd")
	makeSymlink(t, old, link)
	if _, err := os.Stat(link); err != nil {
		t.Fatal("original was not enabled", err)
	}
	ordinary := filepath.Join(home, "file")
	writeFile(t, ordinary, "foreign")
	raw := ordinary + filepath.FromSlash("/../skill")
	for _, name := range []string{"vampire", "vam@other@name"} {
		makeSymlink(t, raw, filepath.Join(paths.Enabled, name))
	}
	for range 2 {
		if err := storage.Migrate(home, projects.PathsForMigration); err != nil {
			t.Error("foreign traversal blocked migration", err)
		}
		if got, err := os.ReadFile(filepath.Join(link, "SKILL.md")); err != nil || string(got) != "skill" {
			t.Errorf("lost live link during migration: %q %v", got, err)
		}
		for _, name := range []string{"vampire", "vam@other@name"} {
			if got, err := os.Readlink(filepath.Join(paths.Enabled, name)); err != nil || got != raw {
				t.Errorf("foreign link changed: %q %v", got, err)
			}
		}
	}
}

func TestMigrationCannotUseAProjectSnapshotRejectedByTheManager(t *testing.T) {
	for _, problem := range []string{"version", "nil selection", "invalid skill", "invalid temporary directory"} {
		t.Run(problem, func(t *testing.T) {
			home := t.TempDir()
			layout := storage.Paths(home)
			project := filepath.Join(home, "project")
			record := map[string]any{}
			entries := map[string]any{project: record}
			snapshot := map[string]any{"version": 1, "projects": entries}
			switch problem {
			case "version":
				snapshot["version"] = 2
			case "nil selection":
				entries[project] = nil
			case "invalid skill":
				record["skills"] = []map[string]string{{"Source": "a@b", "Name": "../elsewhere"}}
			case "invalid temporary directory":
				snapshot["tempConversationDirs"] = []map[string]string{{"name": "temp", "path": "relative"}}
			}
			data, err := json.Marshal(snapshot)
			if err != nil {
				t.Fatal(err)
			}
			file := filepath.Join(layout.Projects, "projects.json")
			writeFile(t, file, string(data))
			old := filepath.Join(layout.LegacySkills, "a@b", "tdd")
			link := filepath.Join(project, ".agents", "skills", "vam@a@b@tdd")
			global := filepath.Join(layout.Enabled, "vam@a@b@tdd")
			makeSymlink(t, old, link)
			makeSymlink(t, old, global)
			if _, err := projects.Open(projects.Config{Root: layout.Projects}, nil); err == nil {
				t.Fatal("fixture accepted by manager")
			}
			if err := storage.Migrate(home, projects.PathsForMigration); err != nil {
				t.Fatal(err)
			}
			if got, err := os.Readlink(link); err != nil || got != old {
				t.Fatalf("rewrote a project from an invalid snapshot: %q %v", got, err)
			}
			if got, err := os.Readlink(global); err != nil || got != filepath.Join(layout.Skills, "a@b", "tdd") {
				t.Fatalf("unrelated global link: %q %v", got, err)
			}
			if got, err := os.ReadFile(file); err != nil || string(got) != string(data) {
				t.Fatal("modified an invalid snapshot")
			}
		})
	}
}

func TestDataRootMigrationKeepsInternalEntryAndSiblingTraversal(t *testing.T) {
	home := t.TempDir()
	paths := storage.Paths(home)
	dir := filepath.Join(paths.LegacySkills, "a@b", "review")
	writeFile(t, filepath.Join(dir, "notes.md"), "original")
	makeSymlink(t, dir+filepath.FromSlash("//notes.md"), filepath.Join(dir, "SKILL.md"))
	if err := os.MkdirAll(filepath.Join(paths.Legacy, "other"), 0700); err != nil {
		t.Fatal(err)
	}
	raw := paths.Legacy + filepath.FromSlash("/other/../skills/a@b/review")
	link := filepath.Join(paths.Enabled, "vam@a@b@review")
	makeSymlink(t, raw, link)
	if !storage.GlobalLinks(paths.LegacySkills, paths.Enabled).Enabled("a@b", "review") {
		t.Fatal("invalid original link")
	}
	for range 2 {
		if err := storage.Migrate(home, projects.PathsForMigration); err != nil {
			t.Fatal(err)
		}
		if b, err := os.ReadFile(filepath.Join(link, "SKILL.md")); err != nil || string(b) != "original" {
			t.Fatalf("lost skill entry: %q %v", b, err)
		}
		if !storage.GlobalLinks(paths.Skills, paths.Enabled).Enabled("a@b", "review") {
			t.Fatal("skill disabled by move")
		}
	}
}

func TestDataRootMoveRestoresDocumentsWithAbsoluteIntermediateLinks(t *testing.T) {
	home := t.TempDir()
	paths := storage.Paths(home)
	dir := filepath.Join(paths.LegacySkills, "a@b", "review")
	writeFile(t, filepath.Join(dir, "data.md"), "original")
	makeSymlink(t, filepath.Join(dir, "data.md"), filepath.Join(dir, "notes.md"))
	makeSymlink(t, "notes.md", filepath.Join(dir, "SKILL.md"))
	link := filepath.Join(paths.Enabled, "vam@a@b@review")
	makeSymlink(t, dir, link)
	for range 2 {
		if err := storage.Migrate(home, projects.PathsForMigration); err == nil {
			t.Error("moved a chain that still depends on the old root")
		}
		if got, err := os.ReadFile(filepath.Join(link, "SKILL.md")); err != nil || string(got) != "original" {
			t.Fatalf("lost entry after root move: %q, %v", got, err)
		}
		if _, err := os.Lstat(paths.Data); !os.IsNotExist(err) {
			t.Errorf("left partial new data root: %v", err)
		}
	}
}

func TestDataRootMigrationPreservesSourceAddressEntry(t *testing.T) {
	home := t.TempDir()
	paths := storage.Paths(home)
	source := filepath.Join(paths.LegacySkills, "a_@_b")
	writeFile(t, filepath.Join(source, "tdd", "SKILL.md"), "original")
	writeFile(t, filepath.Join(source, "address.json"), `{"address":"a_/_b"}`)
	makeSymlink(t, filepath.Join(source, "address.json"), filepath.Join(source, ".source.json"))
	if address, err := storage.ReadSourceAddress(source); err != nil || address != "a_/_b" {
		t.Fatalf("invalid original address %q: %v", address, err)
	}
	if err := storage.Migrate(home, projects.PathsForMigration); err != nil {
		t.Fatal(err)
	}
	address, err := storage.ReadSourceAddress(filepath.Join(paths.Skills, "a_@_b"))
	if err != nil || address != "a_/_b" {
		t.Fatalf("lost address %q: %v", address, err)
	}
}

func TestMigrationMustNotEnableAnOldTraversalViaTheFutureRoot(t *testing.T) {
	for _, kind := range []string{"absolute", "relative", "portable", "new-root", "new-root-alias", "new-root-via-old", "old-root", "deep"} {
		t.Run(kind, func(t *testing.T) {
			home := t.TempDir()
			paths := storage.Paths(home)
			writeFile(t, filepath.Join(paths.LegacySkills, "a@b", "tdd", "SKILL.md"), "original")
			if err := os.Mkdir(filepath.Join(paths.Legacy, "inside"), 0700); err != nil {
				t.Fatal(err)
			}
			target := filepath.Join(paths.Data, "inside")
			switch kind {
			case "relative":
				target = filepath.Join("..", storage.DirName, "inside")
			case "portable":
				target = "inside"
			}
			makeSymlink(t, target, filepath.Join(paths.Legacy, "other"))
			raw := paths.Legacy + filepath.FromSlash("/other/../skills/a@b/tdd")
			suffix := filepath.FromSlash("/../" + storage.LegacyDirName + "/skills/a@b/tdd")
			switch kind {
			case "new-root":
				raw = paths.Data + suffix
			case "new-root-alias":
				bridge := filepath.Join(home, "alias")
				makeSymlink(t, paths.Data, bridge)
				raw = bridge + suffix
			case "new-root-via-old":
				raw = paths.Legacy + filepath.FromSlash("/../"+storage.DirName) + suffix
			case "old-root":
				raw = paths.Legacy + suffix
			case "deep":
				last := "skills"
				for i := range 12 {
					next := "alias" + string(rune('A'+i))
					makeSymlink(t, last, filepath.Join(paths.Legacy, next))
					last = next
				}
				raw = paths.Legacy + filepath.FromSlash("/"+last+"/../skills/a@b/tdd")
			}
			link := filepath.Join(paths.Enabled, "vam@a@b@tdd")
			makeSymlink(t, raw, link)
			before := storage.GlobalLinks(paths.LegacySkills, paths.Enabled).Enabled("a@b", "tdd")
			if before != (kind == "portable" || kind == "old-root" || kind == "deep") {
				t.Fatal("invalid fixture")
			}
			for range 2 {
				if err := storage.Migrate(home, projects.PathsForMigration); err != nil {
					t.Fatal(err)
				}
				if after := storage.GlobalLinks(paths.Skills, paths.Enabled).Enabled("a@b", "tdd"); after != before {
					t.Errorf("enabled changed: %v -> %v", before, after)
				}
				if got, err := os.Readlink(link); !before && (err != nil || got != raw) {
					t.Fatalf("rewrote inactive link: %q %v", got, err)
				}
			}
		})
	}
}

func TestDataRootMoveDoesNotReviveAnInvalidDocument(t *testing.T) {
	home := t.TempDir()
	paths := storage.Paths(home)
	old := filepath.Join(paths.LegacySkills, "a@b", "review")
	writeFile(t, filepath.Join(old, "actual.md"), "original")
	makeSymlink(t, filepath.Join(paths.Skills, "a@b", "review", "actual.md"), filepath.Join(old, "SKILL.md"))
	link := filepath.Join(paths.Enabled, "vam@a@b@review")
	makeSymlink(t, old, link)
	if err := storage.Migrate(home, projects.PathsForMigration); err == nil {
		t.Fatal("invalid document became active during migration")
	}
	if target, err := os.Readlink(link); err != nil || target != old {
		t.Errorf("rewrote inactive link: %q %v", target, err)
	}
	if data, err := os.ReadFile(filepath.Join(old, "actual.md")); err != nil || string(data) != "original" {
		t.Errorf("lost original: %q %v", data, err)
	}
}
