package library

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lizhian/vam/internal/domain"
)

// fakeSkill is one skill a fake installer writes.
type fakeSkill struct {
	Name  string
	Files map[string]string
}

// fakeInstaller writes the skills it was given into the folder it is handed, the
// way the skills CLI would, and reports where each one landed.
type fakeInstaller struct {
	skills []fakeSkill
	err    error
}

func (f fakeInstaller) Prepare(ctx context.Context, repo, dir string) ([]domain.PreparedSkill, error) {
	if f.err != nil {
		return nil, f.err
	}
	prepared := make([]domain.PreparedSkill, 0, len(f.skills))
	for _, skill := range f.skills {
		root := filepath.Join(dir, ".agents", "skills", skill.Name)
		for path, content := range skill.Files {
			full := filepath.Join(root, path)
			if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
				return nil, err
			}
			if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
				return nil, err
			}
		}
		prepared = append(prepared, domain.PreparedSkill{Name: skill.Name, Path: root})
	}
	return prepared, nil
}

// twoSkills is what most of these tests install.
func twoSkills() fakeInstaller {
	return fakeInstaller{skills: []fakeSkill{
		{Name: "tdd", Files: map[string]string{"SKILL.md": "# tdd", "notes.md": "notes"}},
		{Name: "code-review", Files: map[string]string{"SKILL.md": "# review"}},
	}}
}

// newLibrary builds a library over a throwaway folder.
func newLibrary(t *testing.T, installer domain.Installer) *Library {
	t.Helper()
	dir := t.TempDir()
	library, err := New(Config{
		Root:       filepath.Join(dir, "skills"),
		EnabledDir: filepath.Join(dir, "enabled"),
		Tmp:        filepath.Join(dir, ".tmp"),
		DBPath:     filepath.Join(dir, "sqlite.db"),
		Installer:  installer,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { library.Close() })
	return library
}

// names lists the skill names a source holds, in tree order.
func names(source domain.Source) []string {
	names := make([]string, len(source.Skills))
	for i, skill := range source.Skills {
		names[i] = skill.Name
	}
	return names
}

// TestInstallMigratesIntoTheLibrary checks the whole path: a repository is
// fetched into the temporary folder, migrated under its safe name, and listed
// with its skills.
func TestInstallMigratesIntoTheLibrary(t *testing.T) {
	library := newLibrary(t, twoSkills())

	var stages []domain.Progress
	if err := library.Install(context.Background(), "mattpocock/skills", func(progress domain.Progress) {
		stages = append(stages, progress)
	}); err != nil {
		t.Fatal(err)
	}

	source := filepath.Join(library.config.Root, "mattpocock@skills")
	for _, skill := range []string{"tdd", "code-review"} {
		if _, err := os.Stat(filepath.Join(source, skill, "SKILL.md")); err != nil {
			t.Fatalf("%s was not migrated: %v", skill, err)
		}
	}
	if _, err := os.Stat(filepath.Join(source, "tdd", "notes.md")); err != nil {
		t.Fatalf("a skill's other files were not copied: %v", err)
	}

	sources := library.Catalog().Sources
	if len(sources) != 1 {
		t.Fatalf("source count = %d, want 1", len(sources))
	}
	if sources[0].Repo != "mattpocock/skills" || sources[0].Label() != "mattpocock/skills" {
		t.Fatalf("source = %+v, want the repository it came from", sources[0])
	}
	if got := names(sources[0]); len(got) != 2 || got[0] != "code-review" || got[1] != "tdd" {
		t.Fatalf("skills = %v, want both, in tree order", got)
	}
	if len(stages) == 0 || stages[len(stages)-1] != domain.ProgressDone {
		t.Fatalf("stages = %v, want the last one to be done", stages)
	}
}

// TestInstallLeavesTheTemporaryFolderEmpty checks that a finished install takes
// its fetched copy with it.
func TestInstallLeavesTheTemporaryFolderEmpty(t *testing.T) {
	library := newLibrary(t, twoSkills())
	if err := library.Install(context.Background(), "a/b", nil); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(library.config.Tmp)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("the temporary folder still holds %d entries", len(entries))
	}
}

// TestInstallRefusesASecondTime checks that the same repository cannot be
// installed twice, and that the first install is untouched.
func TestInstallRefusesASecondTime(t *testing.T) {
	library := newLibrary(t, twoSkills())
	if err := library.Install(context.Background(), "a/b", nil); err != nil {
		t.Fatal(err)
	}
	if err := library.Install(context.Background(), "a/b", nil); !errors.Is(err, domain.ErrAlreadyInstalled) {
		t.Fatalf("second install = %v, want ErrAlreadyInstalled", err)
	}
	if sources := library.Catalog().Sources; len(sources) != 1 {
		t.Fatalf("source count after the refused install = %d, want 1", len(sources))
	}
}

// TestInstallRejectsBadRepositories checks what never reaches the installer.
func TestInstallRejectsBadRepositories(t *testing.T) {
	library := newLibrary(t, twoSkills())
	if err := library.Install(context.Background(), "  ", nil); !errors.Is(err, domain.ErrEmptyRepo) {
		t.Fatalf("empty repository = %v, want ErrEmptyRepo", err)
	}
	if err := library.Install(context.Background(), "a/b/c", nil); !errors.Is(err, domain.ErrBadRepo) {
		t.Fatalf("path = %v, want ErrBadRepo", err)
	}
}

// TestInstallFailureLeavesNothing checks that a repository the installer could
// not fetch writes neither a mirror nor an index row.
func TestInstallFailureLeavesNothing(t *testing.T) {
	failure := errors.New("no network")
	library := newLibrary(t, fakeInstaller{err: failure})

	if err := library.Install(context.Background(), "a/b", nil); !errors.Is(err, failure) {
		t.Fatalf("install = %v, want the installer's error", err)
	}
	if _, err := os.Stat(filepath.Join(library.config.Root, "a@b")); !os.IsNotExist(err) {
		t.Fatal("a failed install left a mirror behind")
	}
	if sources := library.Catalog().Sources; len(sources) != 0 {
		t.Fatalf("a failed install left %d sources", len(sources))
	}
}

// TestInstallRefusesAnEmptyRepository checks that a repository holding no skill
// is reported rather than installed as an empty source.
func TestInstallRefusesAnEmptyRepository(t *testing.T) {
	library := newLibrary(t, fakeInstaller{})
	if err := library.Install(context.Background(), "a/b", nil); !errors.Is(err, domain.ErrNoSkills) {
		t.Fatalf("install = %v, want ErrNoSkills", err)
	}
}

// TestInstallRefusesBadSkillNames checks that a skill cannot name a directory
// outside the source it belongs to.
func TestInstallRefusesBadSkillNames(t *testing.T) {
	for _, name := range []string{"../escape", "a/b", "bad@name"} {
		library := newLibrary(t, fakeInstaller{skills: []fakeSkill{
			{Name: name, Files: map[string]string{"SKILL.md": "# x"}},
		}})
		if err := library.Install(context.Background(), "a/b", nil); err == nil {
			t.Fatalf("installing a skill named %q was accepted", name)
		}
		if _, err := os.Stat(filepath.Join(library.config.Root, "a@b")); !os.IsNotExist(err) {
			t.Fatalf("skill %q left a mirror behind", name)
		}
	}
}

// TestInstallRequiresTheSkillDocument checks that a directory without a SKILL.md
// is not treated as a skill.
func TestInstallRequiresTheSkillDocument(t *testing.T) {
	library := newLibrary(t, fakeInstaller{skills: []fakeSkill{
		{Name: "empty", Files: map[string]string{"notes.md": "notes"}},
	}})
	if err := library.Install(context.Background(), "a/b", nil); err == nil {
		t.Fatal("a skill without a SKILL.md was installed")
	}
}

// TestScanFindsLocalFolders checks that a folder someone put in the library by
// hand is a source of its own, with no repository.
func TestScanFindsLocalFolders(t *testing.T) {
	library := newLibrary(t, twoSkills())
	mine := filepath.Join(library.config.Root, "我的技能", "notes")
	if err := os.MkdirAll(mine, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mine, "SKILL.md"), []byte("# notes"), 0o600); err != nil {
		t.Fatal(err)
	}
	library.rebuild()

	sources := library.Catalog().Sources
	if len(sources) != 1 {
		t.Fatalf("source count = %d, want 1", len(sources))
	}
	if sources[0].Repo != "" || sources[0].Label() != "我的技能" {
		t.Fatalf("local source = %+v, want no repository and its own name", sources[0])
	}
}

// TestScanSkipsFoldersWithNoSkill checks that the staging folder an install
// leaves for a moment, and a folder holding nothing, are not sources.
func TestScanSkipsFoldersWithNoSkill(t *testing.T) {
	library := newLibrary(t, twoSkills())
	for _, name := range []string{".staging-123", "empty"} {
		if err := os.MkdirAll(filepath.Join(library.config.Root, name), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	library.rebuild()
	if sources := library.Catalog().Sources; len(sources) != 0 {
		t.Fatalf("source count = %d, want none", len(sources))
	}
}

// TestIndexFollowsTheDisk checks the promise the index makes: opening the library
// again rebuilds it, so a folder deleted by hand stops being listed.
func TestIndexFollowsTheDisk(t *testing.T) {
	dir := t.TempDir()
	config := Config{
		Root:       filepath.Join(dir, "skills"),
		EnabledDir: filepath.Join(dir, "enabled"),
		Tmp:        filepath.Join(dir, ".tmp"),
		DBPath:     filepath.Join(dir, "sqlite.db"),
		Installer:  twoSkills(),
	}
	first, err := New(config)
	if err != nil {
		t.Fatal(err)
	}
	if err := first.Install(context.Background(), "a/b", nil); err != nil {
		t.Fatal(err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}

	second, err := New(config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { second.Close() })
	if sources := second.Catalog().Sources; len(sources) != 1 {
		t.Fatalf("source count = %d, want 1 after reopening", len(sources))
	}

	if err := os.RemoveAll(filepath.Join(config.Root, "a@b")); err != nil {
		t.Fatal(err)
	}
	if err := second.Close(); err != nil {
		t.Fatal(err)
	}
	third, err := New(config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { third.Close() })
	if sources := third.Catalog().Sources; len(sources) != 0 {
		t.Fatalf("a folder deleted by hand is still listed: %d sources", len(sources))
	}
}

// TestNewClearsTheTemporaryFolder checks that what a previous run left half
// fetched is gone by the time the library is ready.
func TestNewClearsTheTemporaryFolder(t *testing.T) {
	dir := t.TempDir()
	tmp := filepath.Join(dir, ".tmp")
	if err := os.MkdirAll(filepath.Join(tmp, "install-123"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, "install-123", "leftover"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	library, err := New(Config{
		Root:       filepath.Join(dir, "skills"),
		EnabledDir: filepath.Join(dir, "enabled"),
		Tmp:        tmp,
		DBPath:     filepath.Join(dir, "sqlite.db"),
		Installer:  twoSkills(),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { library.Close() })

	entries, err := os.ReadDir(tmp)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("the temporary folder still holds %d entries", len(entries))
	}
}

// TestNewClearsStaging checks that a migration interrupted between its copy and
// its rename does not leave a folder in the library for good.
func TestNewClearsStaging(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "skills")
	staging := filepath.Join(root, ".staging-123")
	if err := os.MkdirAll(staging, 0o700); err != nil {
		t.Fatal(err)
	}
	library, err := New(Config{
		Root:      root,
		Tmp:       filepath.Join(dir, ".tmp"),
		DBPath:    filepath.Join(dir, "sqlite.db"),
		Installer: twoSkills(),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { library.Close() })

	if _, err := os.Stat(staging); !os.IsNotExist(err) {
		t.Fatal("an interrupted migration left its staging folder behind")
	}
}

// TestCopyTreeRefusesAnEscapingLink checks that a repository cannot make the
// copy write or read outside the skill it shipped.
func TestCopyTreeRefusesAnEscapingLink(t *testing.T) {
	dir := t.TempDir()
	skill := filepath.Join(dir, "skill")
	if err := os.MkdirAll(skill, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skill, "SKILL.md"), []byte("# x"), 0o600); err != nil {
		t.Fatal(err)
	}
	secret := filepath.Join(dir, "secret")
	if err := os.WriteFile(secret, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, filepath.Join(skill, "leak")); err != nil {
		t.Fatal(err)
	}
	if err := copyTree(skill, filepath.Join(dir, "out")); err == nil {
		t.Fatal("copyTree accepted a link that leaves the skill")
	}
}

// TestDocumentReadsTheSkillFile checks the whole read: the file on disk becomes
// what the detail column shows.
func TestDocumentReadsTheSkillFile(t *testing.T) {
	library := newLibrary(t, twoSkills())
	if err := library.Install(context.Background(), "a/b", nil); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(library.config.Root, "a@b", "tdd", "SKILL.md")
	declared := "---\nname: Declared\ndescription: From the file.\n---\n\n# Body\n"
	if err := os.WriteFile(path, []byte(declared), 0o600); err != nil {
		t.Fatal(err)
	}

	document, err := library.Document("a@b", "tdd", "SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	if document.Name != "Declared" || document.Description != "From the file." || document.Body != "# Body\n" {
		t.Fatalf("document = %+v, want what the file declares", document)
	}
}

// TestDocumentRejectsNamesThatArePaths checks the one place two names are joined
// into a path: neither may walk out of the library.
func TestDocumentRejectsNamesThatArePaths(t *testing.T) {
	library := newLibrary(t, twoSkills())
	for _, names := range [][2]string{
		{"..", "tdd"},
		{"a@b", "../tdd"},
		{"a/b", "tdd"},
		{"", "tdd"},
		{"a@b", ""},
	} {
		if _, err := library.Document(names[0], names[1], "SKILL.md"); !errors.Is(err, domain.ErrNoDocument) {
			t.Fatalf("Document(%q, %q) = %v, want ErrNoDocument", names[0], names[1], err)
		}
	}
}

// TestDocumentReportsAMissingFile checks that a skill whose file is gone says so
// rather than showing an empty page.
func TestDocumentReportsAMissingFile(t *testing.T) {
	library := newLibrary(t, twoSkills())
	if _, err := library.Document("a@b", "tdd", "SKILL.md"); err == nil {
		t.Fatal("a missing document was read")
	}
}

// TestDocumentRefusesAHugeFile checks that one oversized file cannot stall the
// window thread.
func TestDocumentRefusesAHugeFile(t *testing.T) {
	library := newLibrary(t, twoSkills())
	if err := library.Install(context.Background(), "a/b", nil); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(library.config.Root, "a@b", "tdd", "SKILL.md")
	if err := os.Truncate(path, maxDocumentSize+1); err != nil {
		t.Fatal(err)
	}
	_, err := library.Document("a@b", "tdd", "SKILL.md")
	if err == nil || !strings.Contains(err.Error(), "MiB") {
		t.Fatalf("Document of an oversized file = %v, want a size complaint", err)
	}
}

// TestDocumentReadsAnotherFileOfTheSkill checks that a file the skill links to
// is read the same way as its own document.
func TestDocumentReadsAnotherFileOfTheSkill(t *testing.T) {
	library := newLibrary(t, twoSkills())
	if err := library.Install(context.Background(), "a/b", nil); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(library.config.Root, "a@b", "tdd", "DEEPENING.md")
	if err := os.WriteFile(path, []byte("# Deeper\n\nText.\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	document, err := library.Document("a@b", "tdd", "DEEPENING.md")
	if err != nil {
		t.Fatal(err)
	}
	if document.Name != "" || document.Body != "# Deeper\n\nText.\n" {
		t.Fatalf("document = %+v, want the file it names", document)
	}
}

// TestDocumentStaysInsideTheSkill checks that a link cannot read another skill's
// files, or anything else on the machine.
func TestDocumentStaysInsideTheSkill(t *testing.T) {
	library := newLibrary(t, twoSkills())
	if err := library.Install(context.Background(), "a/b", nil); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{
		"",
		"/etc/passwd",
		"../code-review/SKILL.md",
		"../../../../etc/passwd",
	} {
		if _, err := library.Document("a@b", "tdd", file); !errors.Is(err, domain.ErrNoDocument) {
			t.Fatalf("Document of %q = %v, want ErrNoDocument", file, err)
		}
	}
}

// TestDocumentRefusesALinkThatLeavesTheSkill checks the same for a link on disk:
// a skill someone made by hand could hold one, and it must not be followed.
func TestDocumentRefusesALinkThatLeavesTheSkill(t *testing.T) {
	library := newLibrary(t, twoSkills())
	if err := library.Install(context.Background(), "a/b", nil); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "secret.md")
	if err := os.WriteFile(outside, []byte("# Secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(library.config.Root, "a@b", "tdd", "leak.md")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	if _, err := library.Document("a@b", "tdd", "leak.md"); !errors.Is(err, domain.ErrNoDocument) {
		t.Fatalf("a link out of the skill was followed: %v", err)
	}
}

func TestInstallRechecksDestinationAfterFetch(t *testing.T) {
	l := newLibrary(t, twoSkills())
	dst := filepath.Join(l.config.Root, "a@b")
	err := l.Install(t.Context(), "a/b", func(stage domain.Progress) {
		if stage == domain.ProgressMigrating {
			if err := os.Mkdir(dst, 0o700); err != nil {
				t.Fatal(err)
			}
		}
	})
	if err == nil {
		t.Fatal("replaced a directory created during fetch")
	}
	if entries, err := os.ReadDir(dst); err != nil || len(entries) != 0 {
		t.Fatalf("new local directory was modified: %v, %v", entries, err)
	}
}

func TestSkillDocumentMustStayWithinItsSkillAfterResolution(t *testing.T) {
	l := newLibrary(t, twoSkills())
	if err := l.Install(t.Context(), "a/b", nil); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(l.config.Root, "a@b", "tdd")
	entry := filepath.Join(dir, "SKILL.md")
	if err := os.Remove(entry); err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{"notes.md", filepath.Join(dir, "notes.md")} {
		if err := os.Symlink(target, entry); err != nil {
			t.Fatal(err)
		}
		if err := l.SetEnabled("a@b", "tdd", true); err != nil {
			t.Fatal("rejected internal link", err)
		}
		doc, err := l.Document("a@b", "tdd", "SKILL.md")
		if err != nil || doc.Body != "notes" {
			t.Fatalf("local document: %q %v", doc.Body, err)
		}
		if err := os.Remove(entry); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("../code-review/SKILL.md", entry); err != nil {
		t.Fatal(err)
	}
	if l.links.Enabled("a@b", "tdd") {
		t.Error("link escaping the skill counted as enabled")
	}
	if err := l.SetEnabled("a@b", "tdd", true); err == nil {
		t.Error("accepted document outside skill")
	}
	if _, err := l.Document("a@b", "tdd", "SKILL.md"); !errors.Is(err, domain.ErrNoDocument) {
		t.Error("read external document", err)
	}
}

func TestRejectReplacedSkillDirectoryWhenFollowingAStaleSelection(t *testing.T) {
	l := newLibrary(t, twoSkills())
	if err := l.Install(t.Context(), "a/b", nil); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"tdd", "a@b"} {
		path := filepath.Join(l.config.Root, "a@b", "tdd")
		if name == "a@b" {
			path = filepath.Dir(path)
		}
		outside := filepath.Join(t.TempDir(), "unrelated")
		if err := os.Rename(path, outside); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, path); err != nil {
			t.Fatal(err)
		}
		if _, err := l.Document("a@b", "tdd", "SKILL.md"); !errors.Is(err, domain.ErrNoDocument) {
			t.Error("read redirected directory", name, err)
		}
		if _, err := l.SkillFolder("a@b", "tdd"); !errors.Is(err, domain.ErrNoDocument) {
			t.Error("revealed redirected directory", name, err)
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(outside, path); err != nil {
			t.Fatal(err)
		}
	}
}

func TestStartupCleanupPreservesUnknownAndRedirectedContent(t *testing.T) {
	for _, kind := range []string{"dedicated", "redirected", "same-as-library", "same-as-enabled"} {
		t.Run(kind, func(t *testing.T) {
			root := t.TempDir()
			skills, tmp := filepath.Join(root, "skills"), filepath.Join(root, ".tmp")
			if err := os.Mkdir(skills, 0700); err != nil {
				t.Fatal(err)
			}
			switch kind {
			case "redirected":
				target := filepath.Join(root, "personal")
				if err := os.Mkdir(target, 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(target, tmp); err != nil {
					t.Fatal(err)
				}
			case "same-as-library":
				tmp = skills
			default:
				if err := os.Mkdir(tmp, 0700); err != nil {
					t.Fatal(err)
				}
			}
			var keep, remove []string
			for _, name := range []string{"fetch-123", "install-456", "update-789"} {
				if kind == "dedicated" {
					remove = append(remove, filepath.Join(tmp, name))
				} else {
					keep = append(keep, filepath.Join(tmp, name))
				}
			}
			for _, name := range []string{"foreign", "fetch-my-documents", "fetch-01", "install-000000000000001", "update-4294967296"} {
				keep = append(keep, filepath.Join(tmp, name))
			}
			for _, name := range []string{".staging-mine", ".update-notes", ".update-0001", ".staging-000000000000000001"} {
				keep = append(keep, filepath.Join(skills, name))
			}
			for _, path := range append(keep, remove...) {
				if err := os.Mkdir(path, 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(path, "mine"), []byte("data"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			regular := filepath.Join(tmp, "fetch-222")
			if err := os.WriteFile(regular, []byte("notes"), 0600); err != nil {
				t.Fatal(err)
			}
			link := filepath.Join(tmp, "update-3")
			if err := os.Symlink(keep[0], link); err != nil {
				t.Fatal(err)
			}
			cfg := Config{Root: skills, Tmp: tmp + string(filepath.Separator), DBPath: filepath.Join(root, "db"), Installer: twoSkills()}
			if kind == "same-as-enabled" {
				cfg.EnabledDir = tmp
			}
			l, err := New(cfg)
			if err != nil {
				t.Fatal(err)
			}
			defer l.Close()
			for _, path := range keep {
				if b, err := os.ReadFile(filepath.Join(path, "mine")); err != nil || string(b) != "data" {
					t.Errorf("removed %s", filepath.Base(path))
				}
			}
			for _, path := range remove {
				if _, err := os.Lstat(path); !os.IsNotExist(err) {
					t.Errorf("abandoned download remains: %v", path)
				}
			}
			if b, err := os.ReadFile(regular); err != nil || string(b) != "notes" {
				t.Error("removed a plain file")
			}
			if got, err := os.Readlink(link); err != nil || got != keep[0] {
				t.Error("removed a symbolic link")
			}
		})
	}
}

func TestStartupCleanupKeepsTreesUsedByConfiguredPaths(t *testing.T) {
	for _, kind := range []string{"root", "enabled", "database", "staged-enabled", "staged-temp", "intermediate-link", "offline-alias"} {
		t.Run(kind, func(t *testing.T) {
			base := t.TempDir()
			cfg := Config{Root: filepath.Join(base, "skills"), Tmp: filepath.Join(base, "tmp"), EnabledDir: filepath.Join(base, "enabled"), DBPath: filepath.Join(base, "index.db"), Installer: twoSkills()}
			work := filepath.Join(cfg.Tmp, "fetch-123")
			if strings.HasPrefix(kind, "staged-") {
				work = filepath.Join(cfg.Root, ".staging-123")
			}
			data := filepath.Join(work, "data")
			if err := os.MkdirAll(data, 0700); err != nil {
				t.Fatal(err)
			}
			marker := filepath.Join(data, "mine")
			if err := os.WriteFile(marker, []byte("preserve"), 0600); err != nil {
				t.Fatal(err)
			}
			symlink := func(target, link string) {
				t.Helper()
				if err := os.Symlink(target, link); err != nil {
					t.Fatal(err)
				}
			}
			switch kind {
			case "root":
				symlink(work, cfg.Root)
			case "enabled", "staged-enabled":
				symlink(data, cfg.EnabledDir)
			case "database":
				cfg.DBPath = filepath.Join(data, "index.db")
			case "staged-temp":
				symlink(data, cfg.Tmp)
			case "offline-alias":
				symlink(filepath.Join(base, "offline"), cfg.EnabledDir)
			case "intermediate-link":
				shared := filepath.Join(base, "shared")
				if err := os.Mkdir(shared, 0700); err != nil {
					t.Fatal(err)
				}
				via := filepath.Join(data, "via")
				symlink(shared, via)
				symlink(via, cfg.EnabledDir)
			}
			l, err := New(cfg)
			if err != nil {
				t.Fatal(err)
			}
			defer l.Close()
			if body, err := os.ReadFile(marker); err != nil || string(body) != "preserve" {
				t.Errorf("deleted managed tree: %q %v", body, err)
			}
		})
	}
}
