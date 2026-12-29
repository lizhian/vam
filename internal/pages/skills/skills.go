// Package skills is the Skills page: the sources skills come from, the skills in
// them, and installing a source from a GitHub repository.
package skills

import (
	"context"
	"errors"
	"fmt"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/components"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"

	"github.com/lizhian/vam/internal/domain"
	"github.com/lizhian/vam/internal/icons"
	"github.com/lizhian/vam/internal/kit"
	"github.com/lizhian/vam/internal/pages"
)

const (
	// searchInset is the gap above the search box, and the same one on either side
	// of it: the pane's own drag strip is exactly that tall.
	searchInset = 12
	// paneWidth is the column's first width; the splitter fits it afterwards.
	paneWidth = 220
	// paneMin is the narrowest the column may get: wide enough for the search box
	// and for a source's name beside the tree's chevron.
	paneMin        = 196
	noticeDuration = 3 * time.Second
)

// pendingUpdate is what an update goroutine published for the window thread to
// apply.
type pendingUpdate struct {
	// started is false when nothing was published.
	started  bool
	progress domain.UpdateProgress
	done     bool
	batch    domain.UpdateBatch
}

// pending is what an install goroutine published for the window thread to apply.
type pending struct {
	// started is false when nothing was published, so a wake asked for by another
	// page costs this one nothing.
	started  bool
	progress domain.Progress
	done     bool
	err      error
}

type notice struct {
	text   string
	failed bool
	until  time.Duration
}

// Page is the Skills page's state: what the store holds, what the search box
// asks for, and what is selected.
type Page struct {
	pages.Base

	tree                       *gfx.Tree
	scope                      gfx.Scope
	store                      domain.Store
	invalidator                *app.Invalidator
	onChange                   func()
	split                      ui.SplitterState
	pane                       pages.Pane
	ids                        ids
	modal                      *kit.Modal
	removeModal                *kit.Modal
	removeSource, removePrompt string
	sources                    []sourceRow
	search                     pages.SearchField
	repo                       ui.Field
	collapsed                  map[string]bool
	foldOverride               bool
	folder                     pages.FolderOpener
	chosen                     *skillRow
	characterLabel             string
	expirySlot                 ui.Box
	expiryVisible              bool

	// installing is true from the press that starts an install until its result
	// has been applied; cancel stops the one in flight.
	installing bool
	progress   domain.Progress
	installErr string
	cancel     context.CancelFunc

	// The skill's own document, and the preview under it. Both draw to the
	// canvas, so both are painted in Overlay rather than declared in Content.
	main    *pages.Reader
	preview *pages.Reader
	// previewFile is what the preview shows, relative to the skill's directory,
	// and empty when the preview is closed.
	previewFile  string
	previewSplit ui.SplitterState
	// bodyHeight is how tall the skill's own body was the last time it was
	// painted with no preview under it, so the preview opens at a fair height.
	bodyHeight float32

	// updating is true from the press that starts an update until its results
	// have been applied; updateCancel stops the one in flight.
	updating        bool
	skillCount      string
	notice          notice
	updateProgress  string
	updateCancelled bool
	updateCancel    context.CancelFunc

	// mu guards what the goroutines write and Wake reads.
	mu            sync.Mutex
	pending       pending
	pendingUpdate pendingUpdate
}

type ids struct {
	search       gfx.ID
	repo         gfx.ID
	install      gfx.ID
	update       gfx.ID
	folder       gfx.ID
	skillFolder  gfx.ID
	remove       gfx.ID
	fold         gfx.ID
	previewSplit gfx.ID
	previewClose gfx.ID
	expired      gfx.ID
	closeNotice  gfx.ID
}

// New builds the page in its own identity scope, reading the store once. The
// invalidator is how the install goroutine asks the window to repaint.
func New(tree *gfx.Tree, scope gfx.Scope, store domain.Store, invalidator *app.Invalidator, onChange func()) *Page {
	p := &Page{tree: tree, scope: scope, store: store, invalidator: invalidator, onChange: onChange}
	p.BindFields(&p.search.Field, &p.repo)
	p.split.Pos = paneWidth
	p.ids = ids{
		search:       tree.ID(scope, "search"),
		expired:      tree.ID(scope, "expired"),
		repo:         tree.ID(scope, "repo"),
		install:      tree.ID(scope, "install"),
		update:       tree.ID(scope, "update"),
		closeNotice:  tree.ID(scope, "close-notice"),
		folder:       tree.ID(scope, "folder"),
		skillFolder:  tree.ID(scope, "skill-folder"),
		remove:       tree.ID(scope, "remove-source"),
		fold:         tree.ID(scope, "fold"),
		previewSplit: tree.ID(scope, "preview-split"),
		previewClose: tree.ID(scope, "preview-close"),
	}
	p.main = p.NewReader(tree.Sub(scope, tree.Name("links")))
	p.preview = p.NewReader(tree.Sub(scope, tree.Name("preview-links")))
	p.modal = p.NewModal(tree, scope, "install")
	p.removeModal = p.NewModal(tree, scope, "remove")
	p.pane = pages.Pane{Split: &p.split, Min: paneMin, Draw: p.drawPane}
	p.collapsed = make(map[string]bool)
	p.reloadSources()
	p.load()
	return p
}

// libraryChanged applies a completed operation on the window thread. Partial
// failures can also change the actual links or installed sources.
// Link-only edits preserve the reading position unless the selection changed.
func (p *Page) libraryChanged(contentsChanged bool) {
	previous := p.chosen
	p.reloadSources()
	p.onChange()
	if contentsChanged || previous == nil || p.chosen == nil || previous.SkillRef != p.chosen.SkillRef {
		p.load()
	}
}

// Name is the navigation label.
func (p *Page) Name() string { return "Skills" }

// Title is the selected skill, or the page's own name when nothing is selected.
func (p *Page) Title() string {
	if p.chosen != nil {
		return p.chosen.Name
	}
	return p.Name()
}

// Pane is the page's own column: a search box over the tree of sources.
func (p *Page) Pane() *pages.Pane { return &p.pane }

// Busy reports whether a background install or update is currently running.
func (p *Page) Busy() bool { return p.installing || p.updating }

// Content paints what the chosen skill says about itself and reserves the room
// the bodies take. The bodies are painted in Overlay: the markdown view draws to
// the canvas, and its rectangle is only known once the page is laid out.
func (p *Page) Content(f ui.C, theme gfx.Theme) {
	ui.Column(f).FillWidth().Grow(1).PadSides(8, 28, 28, 28).Gap(14).Children(func() {
		switch {
		case p.main.ErrorText != "":
			ui.Text(f, "读取技能文档失败").FontSize(22).Bold()
			ui.Paragraph(f, p.main.ErrorText, 3).FontSize(13).Color(theme.Danger)
		case p.chosen == nil:
			ui.Text(f, p.Title()).FontSize(22).Bold()
			ui.Paragraph(f, "从左边选一个技能。", 2).FontSize(13).Muted()
		default:
			p.drawDocuments(f, theme)
		}
	})
}

// drawDocuments paints the skill's own document and, when it is open, the
// preview under it.
func (p *Page) drawDocuments(f ui.C, theme gfx.Theme) {
	if p.previewFile == "" {
		p.main.Place(ui.Slot(f).Grow(1).FillWidth())
		return
	}
	p.main.Place(ui.Slot(f).Height(p.previewSplit.Pos).FillWidth())
	ui.Splitter(f, &p.previewSplit).Mins(previewMin, previewMin)
	ui.Column(f).Grow(1).FillWidth().Gap(8).Children(func() {
		ui.Row(f).FillWidth().Items(ui.Center).Gap(8).Children(func() {
			ui.Text(f, p.preview.Title).FontSize(13).Bold().Ellipsis()
			ui.Spacer(f)
			if ui.Button(f, "关闭").Outline().XSmall().Clicked() {
				p.closePreview()
			}
		})
		if p.preview.ErrorText != "" {
			ui.Paragraph(f, p.preview.ErrorText, 3).FontSize(13).Color(theme.Danger)
			return
		}
		p.preview.Place(ui.Slot(f).Grow(1).FillWidth())
	})
}

// Overlay paints the documents into the room Content reserved for them.
func (p *Page) Overlay(canvas *gfx.Canvas, theme gfx.Theme) {
	file := p.PaintReaders(canvas, theme)
	if p.previewFile == "" {
		p.bodyHeight = p.main.Height()
	}
	if file != "" {
		p.openPreview(file)
	}
	p.paintExpiry(canvas, theme)
}

// load reads the chosen skill's own document. It runs when the choice changes and
// after the library is reloaded, so a SKILL.md edited by hand shows up on the
// next click.
func (p *Page) load() {
	p.closePreview()
	if p.chosen == nil {
		p.main.Clear()
		return
	}
	doc, err := p.store.Document(p.chosen.Source, p.chosen.Name, domain.SkillFile)
	p.main.Show(doc.Name, doc.WithHeading(p.chosen.Name), err)
	p.characterLabel = fmt.Sprintf("总字数 %d", doc.CharacterCount)
}

// openPreview shows a file of the chosen skill under its own document.
func (p *Page) openPreview(file string) {
	if file == "" || file == p.previewFile {
		return
	}
	p.previewFile = file
	doc, err := p.store.Document(p.chosen.Source, p.chosen.Name, file)
	if doc.Name == "" && err == nil {
		doc.Name = path.Base(file)
	}
	p.preview.Show(doc.Name, doc.Body, err)
	p.previewSplit.Pos = p.mainTop()
}

// mainTop is how tall the skill's own document stays once the preview opens.
func (p *Page) mainTop() float32 {
	if p.bodyHeight <= previewHeight {
		return previewMin
	}
	return p.bodyHeight - previewHeight
}

// closePreview gives the skill's own document the whole height back.
func (p *Page) closePreview() {
	p.previewFile = ""
	p.preview.Clear()
	p.previewSplit.Pos = 0
}

const (
	previewHeight = 260
	previewMin    = 120
)

// Dialog paints the install dialog while it is open. An install runs for as long
// as the network takes, so the dialog stays open with the stage it has reached
// and the reason it failed, rather than closing and leaving the page silent.
func (p *Page) Dialog(f ui.C, theme gfx.Theme) {
	p.removeModal.Draw(f, kit.ModalSpec{Title: "删除技能来源", Width: 480}, func() {
		ui.Paragraph(f, p.removePrompt, 4).FontSize(13)
	}, func() {
		if ui.Button(f, "取消").Outline().Clicked() {
			p.removeModal.Open = false
		}
		if ui.Button(f, "确认删除").Clicked() {
			err := p.store.Remove(p.removeSource)
			if err != nil {
				p.notice = notice{text: "删除失败：" + err.Error(), failed: true}
			} else {
				p.notice = notice{text: "来源已删除"}
				delete(p.collapsed, p.removeSource)
			}
			p.removeModal.Open = false
			p.libraryChanged(true)
		}
	})

	wasOpen := p.modal.Open
	p.modal.Draw(f, kit.ModalSpec{Title: "安装 Skill 来源", Width: 480, Focus: p.ids.repo},
		func() {
			ui.Column(f).FillWidth().Gap(8).Children(func() {
				ui.TextField(f, &p.repo, "技能来源", "owner/repo 或 https://archify.si", ui.WithID(p.ids.repo)).FillWidth()
				if p.installing {
					ui.Text(f, progressLabel(p.progress)).FontSize(13).Muted()
				} else {
					ui.Paragraph(f, "填写 owner/repo 或 HTTP(S) 网址，需要本机可运行 npx skills。", 3).
						FontSize(13).Muted()
				}
				if p.installErr != "" {
					ui.Text(f, p.installErr).FontSize(13).Color(theme.Danger)
				}
			})
		},
		func() {
			if ui.Button(f, "取消").Outline().Clicked() {
				p.dismiss()
			}
			repo := strings.TrimSpace(p.repo.Text())
			if ui.Button(f, "开始安装").
				Disabled(p.installing || !domain.ValidInstallSource(repo)).Clicked() {
				p.startInstall(repo)
			}
		})
	// The scrim and Escape close the dialog the way the button does, so an
	// install never keeps running behind a dialog the reader has dismissed.
	if wasOpen && !p.modal.Open && p.installing {
		p.cancelInstall()
	}
}

// drawPane paints the page's column at the width the splitter gives it.
func (p *Page) drawPane(f ui.C, theme gfx.Theme, width float32) {
	changed := p.search.Update()
	if changed {
		p.foldOverride = false
		p.filterSources()
	}
	ui.Column(f).Width(width).Background(theme.Card).Children(func() {
		// The buttons sit in the strip the content toolbar occupies, so the two
		// columns read as one band. The row is the window's drag region, and the
		// buttons inside it keep their own presses.
		ui.Row(f).Height(kit.Titlebar).PadSides(0, searchInset, 0, searchInset).
			Items(ui.Center).Gap(6).MovesWindow().Children(func() {
			ui.Text(f, p.skillCount).FontSize(11).Muted().Basis(0).Grow(1).Ellipsis()
			p.buttons(f, theme)
		})
		ui.Column(f).PadSides(0, searchInset, searchInset, searchInset).Children(func() {
			ui.TextField(f, &p.search.Field, "搜索 Skills", "搜索来源或技能…", ui.WithID(p.ids.search)).FillWidth()
		})
		p.drawTree(f, theme, changed)
		p.drawNotice(f, theme)
	})
}

func (p *Page) drawNotice(f ui.C, theme gfx.Theme) {
	message := p.notice
	switch {
	case p.updating:
		message = notice{text: p.updateProgress}
	case message.text == "":
		return
	case !message.failed:
		now := f.Canvas().Now()
		if p.notice.until == 0 {
			p.notice.until = now + noticeDuration
		}
		remaining := p.notice.until - now
		if remaining <= 0 {
			p.notice = notice{}
			return
		}
		f.Canvas().RequestFrameIn(remaining)
	}
	color := theme.MutedForeground
	if message.failed {
		color = theme.Danger
	}
	ui.Row(f).FillWidth().Shrink(0).PadSides(4, searchInset, 4, searchInset).
		Items(ui.Center).Gap(4).Children(func() {
		ui.Paragraph(f, message.text, 4).FontSize(11).Color(color).Basis(0).Grow(1)
		if message.failed && kit.IconButton(f, theme, kit.IconButtonSpec{
			ID: p.ids.closeNotice, Label: "关闭提示", Icon: icons.X,
		}) {
			f.After(func() { p.notice = notice{} })
		}
	})
}

// buttons draws what can be done to the library as a whole. Each one is a glyph,
// so its name is what a screen reader announces rather than anything on screen.
func (p *Page) buttons(f ui.C, theme gfx.Theme) {
	install := kit.IconButtonSpec{ID: p.ids.install, Label: "安装", Icon: icons.Plus, Disabled: p.updating}
	if kit.IconButton(f, theme, install) {
		p.openDialog()
	}
	// While the library updates, the same button stops it: a run that takes half a
	// minute needs a way out.
	update := kit.IconButtonSpec{ID: p.ids.update, Label: "更新", Icon: icons.RefreshCw, Disabled: p.installing}
	if p.updating {
		update.Label, update.Icon = "取消", icons.X
	}
	if kit.IconButton(f, theme, update) {
		if p.updating {
			p.cancelUpdate()
		} else {
			p.startUpdate("")
		}
	}
	folder := kit.IconButtonSpec{ID: p.ids.folder, Label: "本地文件夹", Icon: icons.FolderOpen, Disabled: p.folder.Busy()}
	if kit.IconButton(f, theme, folder) {
		p.folder.Open(p.invalidator, p.store.EnabledFolder)
	}
	fold := kit.IconButtonSpec{ID: p.ids.fold, Label: "全部展开", Icon: icons.ChevronsUpDown, Disabled: len(p.sources) == 0}
	anyOpen := false
	for i := range p.sources {
		if p.branchOpen(p.sources[i].name) {
			anyOpen = true
			break
		}
	}
	if anyOpen {
		fold.Label, fold.Icon = "全部收起", icons.ChevronsDownUp
	}
	if kit.IconButton(f, theme, fold) {
		p.foldOverride = true
		for i := range p.sources {
			p.collapsed[p.sources[i].name] = anyOpen
		}
	}
}

// openDialog shows the dialog with a clean slate.
func (p *Page) openDialog() {
	p.installErr = ""
	p.modal.Open = true
}

// dismiss closes the dialog, stopping an install that is still running.
func (p *Page) dismiss() {
	if p.installing {
		p.cancelInstall()
		return
	}
	p.modal.Open = false
}

// startInstall runs the install off the window thread: fetching a repository
// takes as long as the network does, and the window must keep drawing while it
// waits. What it produces comes back through Wake.
func (p *Page) startInstall(repo string) {
	if p.Busy() {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	p.cancel = cancel
	p.installing = true
	p.progress = domain.ProgressPreparing
	p.installErr = ""
	go func() {
		defer cancel()
		err := p.store.Install(ctx, repo, func(progress domain.Progress) {
			p.publish(pending{started: true, progress: progress})
		})
		p.publish(pending{started: true, progress: domain.ProgressDone, done: true, err: err})
	}()
}

// publish hands a result to the window thread and asks for the repaint that
// applies it.
func (p *Page) publish(result pending) {
	p.mu.Lock()
	p.pending = result
	p.mu.Unlock()
	if p.invalidator != nil {
		p.invalidator.Invalidate()
	}
}

// cancelInstall asks the install in flight to stop. It reports back through Wake
// like any other result, so the page has one place where an install ends.
func (p *Page) cancelInstall() {
	if p.cancel != nil {
		p.cancel()
	}
}

// startUpdate fetches the named source, or all sources if name is empty.
func (p *Page) startUpdate(name string) {
	if p.Busy() {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	p.updateCancel = cancel
	p.updating = true
	p.updateCancelled = false
	p.updateProgress = "正在更新…"
	go func() {
		defer cancel()
		report := func(progress domain.UpdateProgress) {
			p.publishUpdate(pendingUpdate{started: true, progress: progress})
		}
		var batch domain.UpdateBatch
		if name == "" {
			batch = p.store.UpdateAll(ctx, report)
		} else {
			batch.Results = []domain.UpdateResult{p.store.UpdateSource(ctx, name, report)}
		}
		p.publishUpdate(pendingUpdate{started: true, done: true, batch: batch})
	}()
}

// publishUpdate hands a result to the window thread and asks for the repaint
// that applies it.
func (p *Page) publishUpdate(result pendingUpdate) {
	p.mu.Lock()
	p.pendingUpdate = result
	p.mu.Unlock()
	if p.invalidator != nil {
		p.invalidator.Invalidate()
	}
}

// cancelUpdate asks the update in flight to stop. The sources it already
// replaced stay replaced.
func (p *Page) cancelUpdate() {
	p.updateCancelled = true
	if p.updateCancel != nil {
		p.updateCancel()
	}
}

// wakeUpdate applies what the update goroutine published.
func (p *Page) wakeUpdate() {
	p.mu.Lock()
	result := p.pendingUpdate
	p.pendingUpdate = pendingUpdate{}
	p.mu.Unlock()
	if !result.started {
		return
	}
	if !result.done {
		p.updateProgress = updateProgressLabel(result.progress)
		return
	}
	p.updating = false
	p.updateCancel = nil
	message, failed := updateResultLabel(result.batch, p.updateCancelled)
	p.notice = notice{text: message, failed: failed}
	p.libraryChanged(true)
}

// updateProgressLabel is what the status line says while the library updates.
func updateProgressLabel(progress domain.UpdateProgress) string {
	return fmt.Sprintf("正在更新 %d/%d · %s", progress.Done+1, progress.Total, progress.Source)
}

// updateResultLabel is what the status line says once the update is over, and
// whether it is bad news.
func updateResultLabel(batch domain.UpdateBatch, cancelled bool) (string, bool) {
	if len(batch.Results) == 0 && batch.ScanErr == nil {
		if cancelled {
			return "已取消", false
		}
		return "没有可更新的来源", false
	}
	var first domain.UpdateResult
	updated, failed := 0, 0
	for _, result := range batch.Results {
		switch {
		case result.Err == nil:
			updated++
		case errors.Is(result.Err, context.Canceled):
			cancelled = true
		default:
			if failed == 0 {
				first = result
			}
			failed++
		}
	}
	message := fmt.Sprintf("%d 个来源已更新", updated)
	if cancelled {
		message = "已取消，" + message
	}
	if failed > 0 {
		message += fmt.Sprintf("，%d 个失败：%s — %s", failed, first.Source, failureMessage(first.Err))
	}
	if batch.ScanErr != nil {
		message += "，读取技能库失败：" + failureMessage(batch.ScanErr)
	}
	return message, failed > 0 || batch.ScanErr != nil
}

// Wake applies whatever the background work published.
func (p *Page) Wake() {
	if err := p.folder.Wake(); err != nil {
		p.notice = notice{text: err.Error(), failed: true}
	}
	p.wakeInstall()
	p.wakeUpdate()
}

// wakeInstall applies what the install goroutine published.
func (p *Page) wakeInstall() {
	p.mu.Lock()
	result := p.pending
	p.pending = pending{}
	p.mu.Unlock()
	if !result.started {
		return
	}
	p.progress = result.progress
	if !result.done {
		return
	}
	p.installing = false
	p.cancel = nil
	switch {
	case errors.Is(result.err, context.Canceled):
		// The reader stopped it; there is nothing to report.
		p.modal.Open = false
	case result.err != nil:
		p.installErr = failureMessage(result.err)
	default:
		p.modal.Open = false
		p.repo.SetText("")
		p.libraryChanged(true)
	}
}

// progressLabel is what the dialog says while an install runs.
func progressLabel(progress domain.Progress) string {
	switch progress {
	case domain.ProgressPreparing:
		return "正在下载仓库…"
	case domain.ProgressMigrating:
		return "正在迁移到技能库…"
	default:
		return "正在完成…"
	}
}

// failureMessage turns a failed install or update into the sentence the reader
// sees. The copy lives here, not in the domain, so the model stays free of it.
func failureMessage(err error) string {
	switch {
	case errors.Is(err, domain.ErrEmptyRepo):
		return "请填写技能来源"
	case errors.Is(err, domain.ErrBadRepo):
		return "来源须为 owner/repo 或有效的 HTTP(S) 网址"
	case errors.Is(err, domain.ErrAlreadyInstalled):
		return "这个来源已经装过了"
	case errors.Is(err, domain.ErrNoSkills):
		return "这个来源没有可安装的技能"
	case errors.Is(err, domain.ErrNpxMissing):
		return "未找到 npx，请安装 Node.js 并检查 PATH"
	default:
		return err.Error()
	}
}

func (p *Page) setEnabled(source, skill string, enabled bool) {
	err := p.store.SetEnabled(source, skill, enabled)
	switch {
	case err != nil:
		p.notice = notice{text: "切换失败：" + err.Error(), failed: true}
	case enabled:
		p.notice = notice{text: "已启用"}
	default:
		p.notice = notice{text: "已关闭"}
	}
	p.libraryChanged(false)
}

// Header stays above the independent document and preview scroll areas.
func (p *Page) Header(f ui.C, theme gfx.Theme) {
	p.expiryVisible = false
	name := p.main.Title
	if name == "" {
		name = p.Title()
	}
	kit.Toolbar(f, theme, kit.ToolbarSpec{Title: name, EndInset: 4, Gap: 12}, func() {
		if p.chosen == nil {
			return
		}
		if kit.IconButton(f, theme, kit.IconButtonSpec{ID: p.ids.skillFolder, Label: "技能文件夹", Icon: icons.FolderOpen, Disabled: p.folder.Busy()}) {
			chosen := p.chosen.SkillRef
			p.folder.Open(p.invalidator, func() (string, error) {
				return p.store.SkillFolder(chosen.Source, chosen.Name)
			})
		}
		if p.main.ErrorText == "" {
			ui.Text(f, p.characterLabel).FontSize(11).Muted().Shrink(0)
		}
		// Keep the label with its control; the switch already reserves a generous hit area.
		ui.Row(f).Shrink(0).Gap(0).Items(ui.Center).Children(func() {
			ui.Text(f, "过期").FontSize(11).Muted().Shrink(0)
			width, height := components.SwitchHitExtent(theme, true)
			p.expirySlot = ui.Slot(f).Size(width, height).Shrink(0).MarginSides(0, 0, 0, -4)
			p.expiryVisible = true
		})
		if kit.IconButton(f, theme, kit.IconButtonSpec{ID: p.ids.remove, Label: "删除来源", Icon: icons.Trash, Disabled: p.Busy()}) {
			p.removeSource = p.chosen.Source
			for _, source := range p.sources {
				if source.name == p.removeSource {
					p.removePrompt = "删除来源「" + source.label + "」及其全部技能，同时移除启用链接。此操作无法撤销。"
					break
				}
			}
			p.removeModal.Open = true
		}
	})
}

// paintExpiry uses Viva's switch with a local danger accent for this state only.
func (p *Page) paintExpiry(canvas *gfx.Canvas, theme gfx.Theme) {
	// The dialog may remove the last source after the header reserved its slot.
	if !p.expiryVisible || p.chosen == nil {
		return
	}
	expired := p.chosen.expired
	area := p.expirySlot.Rect()
	width, height := components.SwitchExtent(theme, true)
	bounds := gfx.Rect{X: area.X + (area.Width-width)/2, Y: area.Y + (area.Height-height)/2, Width: width, Height: height}
	theme.Primary, theme.PrimaryForeground = theme.Danger, theme.DangerForeground
	control := components.BeginSwitch(canvas, theme, p.ids.expired, bounds, expired).Small().Label("过期")
	if p.Busy() {
		control = control.Disabled()
	}
	if !control.Paint().Clicked() || p.Busy() {
		return
	}
	err := p.store.SetExpired(p.chosen.Source, p.chosen.Name, !expired)
	switch {
	case err != nil:
		p.notice = notice{text: "设置过期失败：" + err.Error(), failed: true}
	case expired:
		p.notice = notice{text: "已取消过期，技能保持关闭"}
	default:
		p.notice = notice{text: "已标记过期并停用"}
	}
	p.libraryChanged(false)
}
