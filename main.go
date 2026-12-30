package main

import (
	"cmp"
	"embed"
	"image"
	"image/draw"
	"image/png"
	"log"
	"os"
	"path/filepath"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"

	"github.com/lizhian/vam/internal/domain"
	"github.com/lizhian/vam/internal/instructions"
	"github.com/lizhian/vam/internal/library"
	"github.com/lizhian/vam/internal/projects"
	"github.com/lizhian/vam/internal/settings"
	"github.com/lizhian/vam/internal/shell"
	"github.com/lizhian/vam/internal/skillinstall"
	"github.com/lizhian/vam/internal/storage"
)

// Keep both notices in every distributed executable, including standalone builds.
//
//go:embed assets/app-icon.png LICENSE internal/icons/LICENSE
var appFiles embed.FS

func main() {
	home, err := os.UserHomeDir()
	if err == nil {
		err = storage.Migrate(home, projects.PathsForMigration)
	}
	var window *shell.Shell
	if err != nil {
		log.Printf("迁移数据目录失败: %v", err)
		window = shell.NewStartupError(err)
	} else {
		window = openWindow(home)
	}
	config := window.Config()
	icon, err := loadAppIcon()
	if err != nil {
		log.Fatal(err)
	}
	config.Icon = icon
	var canvas gfx.Canvas
	if err := app.RunApplication(func(application *app.Application) error {
		nativeWindow, err := application.OpenWindow(config, &canvas)
		if err != nil {
			return err
		}
		application.OnQuitRequest(config.OnCloseRequest)
		window.SetIdleLifecycle(application.PostAfter, nativeWindow.Close)
		return nil
	}); err != nil {
		log.Fatal(err)
	}
}

// openWindow wires the stores only after the data directory migration succeeded.
func openWindow(home string) *shell.Shell {
	paths := storage.Paths(home)
	store := openStore(library.Config{
		Root:       paths.Skills,
		EnabledDir: paths.Enabled,
		Tmp:        filepath.Join(paths.Data, ".tmp"),
		DBPath:     filepath.Join(paths.Data, "sqlite.db"),
		Installer:  skillinstall.Npx{},
	})
	config := projects.Config{
		Home:         home,
		Root:         paths.Projects,
		Skills:       paths.Skills,
		LegacySkills: paths.LegacySkills,
		Codex:        cmp.Or(os.Getenv("CODEX_HOME"), filepath.Join(home, ".codex")),
		Pi:           cmp.Or(os.Getenv("PI_CODING_AGENT_DIR"), filepath.Join(home, ".pi", "agent")),
		Instructions: instructions.Config{
			Root:   filepath.Join(paths.Data, "agentsmd"),
			Target: filepath.Join(home, ".agents", "AGENTS.md"),
		},
	}
	return shell.New(store, config, settings.NewStore(filepath.Join(paths.Data, settings.FileName)))
}

func openStore(config library.Config) domain.Store {
	store, err := library.New(config)
	if err != nil {
		log.Printf("打开技能库失败，改用内存存储: %v", err)
		return domain.NewMemory()
	}
	return store
}

// loadAppIcon supplies straight RGBA pixels to Viva for unbundled development
// runs. Packaged applications use the same PNG through viva.toml.
func loadAppIcon() (app.WindowIcon, error) {
	icon, err := appFiles.Open("assets/app-icon.png")
	if err != nil {
		return app.WindowIcon{}, err
	}
	defer icon.Close()
	source, err := png.Decode(icon)
	if err != nil {
		return app.WindowIcon{}, err
	}
	bounds := source.Bounds()
	pixels := image.NewNRGBA(image.Rect(0, 0, bounds.Dx(), bounds.Dy()))
	draw.Draw(pixels, pixels.Bounds(), source, bounds.Min, draw.Src)
	return app.WindowIcon{Size: bounds.Dx(), RGBA: pixels.Pix}, nil
}
