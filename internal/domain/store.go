package domain

import "context"

// Progress is how far an install has got, in the order the stages happen. The
// interface decides what each stage is called on screen.
type Progress int

const (
	// ProgressPreparing is the repository being fetched into the temporary folder.
	ProgressPreparing Progress = iota
	// ProgressMigrating is the fetched skills being written into the library.
	ProgressMigrating
	// ProgressDone is the source installed, migrated and indexed.
	ProgressDone
)

// UpdateProgress is how far updating the library has got.
type UpdateProgress struct {
	// Source is the repository being fetched.
	Source string
	// Done is how many sources are finished, Total how many there are.
	Done, Total int
	// Stage is what the source in flight is doing.
	Stage Progress
}

// UpdateBatch separates catalog-wide failures from the outcome of each
// attempted source. A partial scan can still yield useful updates.
type UpdateBatch struct {
	Results []UpdateResult
	ScanErr error
}

// UpdateResult reports one source, including any pending cleanup.
type UpdateResult struct {
	Source string
	Err    error
}

// Catalog is a detached snapshot in display order. A scan error means that
// missing entries are unknown. ErrLibraryUnavailable marks display-only data.
type Catalog struct {
	Sources []Source
	Err     error
}

// SkillReader is the read-only side shared by the Skills and Projects pages.
type SkillReader interface {
	Catalog() Catalog
	// CanEnable checks the authoritative expiration mark before writing a link.
	CanEnable(source, skill string) error
	// Document reads one file of a skill's directory: what it declares about
	// itself, and its body. The skill's own document is "SKILL.md".
	Document(source, skill, file string) (Document, error)
}

// Store also allows the Skills page to change the library.
type Store interface {
	SkillReader
	// Remove deletes one installed source and its owned enabled links.
	Remove(source string) error
	// Install fetches a remote source (owner/repo or HTTP(S)) into the library, reporting
	// each stage through progress, which may be nil. It blocks for as long as the
	// network does, so the caller runs it off the window thread and cancels it
	// through ctx.
	Install(ctx context.Context, repo string, progress func(Progress)) error
	// UpdateAll fetches every source that has a repository again and replaces what
	// the library holds with it, so the two match: a skill the repository no
	// longer has is gone afterwards. A source that fails keeps what it had and the
	// rest still update. It blocks, so the caller runs it off the window thread and
	// cancels it through ctx.
	UpdateAll(ctx context.Context, progress func(UpdateProgress)) UpdateBatch
	// UpdateSource updates one remote source by its installed directory name.
	UpdateSource(ctx context.Context, name string, progress func(UpdateProgress)) UpdateResult
	// SetEnabled enables one skill, or all skills of a source when skill is empty.
	// Catalog reports the actual state after partial failures.
	SetEnabled(source, skill string, enabled bool) error
	// SetExpired marks a skill as expired and disables it; clearing the mark
	// does not enable it. Marks survive source updates.
	SetExpired(source, skill string, expired bool) error
	// EnabledFolder ensures the directory exposed to agents exists.
	EnabledFolder() (string, error)
	// SkillFolder locates the installed skill, independent of its enabled link.
	SkillFolder(source, skill string) (string, error)
}

// PreparedSkill is one skill an installer left in the folder it was given.
type PreparedSkill struct {
	// Name is the skill's own name, which is also the directory it is installed as.
	Name string
	// Path is where the installer put it.
	Path string
}

// Installer fetches a repository's skills into a directory it is given and
// reports where each one landed. It is an interface so installing can be tested
// without running npx.
type Installer interface {
	Prepare(ctx context.Context, repo, dir string) ([]PreparedSkill, error)
}
