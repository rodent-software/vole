package web

import (
	"testing"

	"rodent.software/vole/internal/lang"
)

func TestFileIconsChooseByExtension(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, icon, class string
	}{
		{"main.go", "file-code", "lang-go"},
		{"src/lib.rs", "file-code", "lang-rust"},
		{"docs/readme.md", "book-open", "lang-text"},
		{"config.yml", "sliders-horizontal", "lang-config"},
		{"run.sh", "terminal", "lang-sh"},
		{"logo.svg", "image", "lang-image"},
		{"parts/bracket.stl", "box", "lang-model"},
		{"go.sum", "file-code", "lang-go"},
		{"Dockerfile", "server", "lang-build"},
		{"player.gd", "file-code", "lang-gd"},
		{"water.gdshader", "file-code", "lang-shader"},
		{"lighting.usf", "file-code", "lang-shader"},
		{"level.tscn", "sliders-horizontal", "lang-gd"},
		{"MyGame.uproject", "sliders-horizontal", "lang-config"},
		{"Level.unity", "sliders-horizontal", "lang-config"},
		{"LICENSE", "file", ""},
	} {
		if got := fileIcon(c.name); got != c.icon {
			t.Errorf("%s icon = %q, want %q", c.name, got, c.icon)
		}
		if got := lang.Class(c.name); got != c.class {
			t.Errorf("%s class = %q, want %q", c.name, got, c.class)
		}
		if _, ok := iconPaths[c.icon]; !ok {
			t.Errorf("%s uses unknown icon %q", c.name, c.icon)
		}
	}
}
