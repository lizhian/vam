package icons

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/tools/iconcompile"
)

// Rebuild in memory with the compiler version from go.mod. This covers
// every source including icons added since the previous release.
func TestTheWindowIconsCompiled(t *testing.T) {
	files, err := filepath.Glob("svg/*.svg")
	if err != nil || len(files) == 0 {
		t.Fatalf("no icon sources: %v", err)
	}
	read := func(name string) []byte {
		t.Helper()
		data, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	icons := make(map[string]gfx.Icon, len(files))
	for _, file := range files {
		name := strings.TrimSuffix(filepath.Base(file), ".svg")
		icon, err := iconcompile.Compile(name, read(file))
		if err != nil {
			t.Fatal(err)
		}
		icons[name] = icon
		t.Run(name, func(t *testing.T) {
			if name == "mit-markdown" {
				if icon.ViewBox != 32 || len(icon.Layers) != 1 || len(icon.Layers[0].Commands) == 0 {
					t.Fatal("invalid filled Markdown glyph")
				}
				return
			}
			if icon.ViewBox != 24 {
				t.Errorf("ViewBox = %v, want Lucide's 24", icon.ViewBox)
			}
			if icon.Stroke != 2 {
				t.Errorf("Stroke = %v, want Lucide's 2", icon.Stroke)
			}
			if len(icon.Commands) == 0 {
				t.Fatal("no commands: the glyph would draw nothing")
			}
			// A stroked glyph is tinted with the theme's colour. A filled layer
			// would carry a colour of its own, which none of these has.
			if len(icon.Layers) != 0 {
				t.Errorf("%d filled layers, want none", len(icon.Layers))
			}
		})
	}
	generated, err := iconcompile.Generate("icons", icons, string(read("LICENSE")))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(read("icons.go"), generated) {
		t.Error("stale icon definitions: run go generate ./internal/icons with the Viva version in go.mod")
	}
}
