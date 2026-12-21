package qrcode

import (
	"bytes"
	"encoding/base64"
	"image/png"
	"strings"
	"testing"
)

func TestPNGDataURLDecodesAsPNG(t *testing.T) {
	t.Parallel()
	dataURL, err := PNGDataURL("https://forge.example.com/-/invite#secret")
	if err != nil {
		t.Fatal(err)
	}
	const prefix = "data:image/png;base64,"
	if !strings.HasPrefix(dataURL, prefix) {
		t.Fatalf("data URL = %q, want prefix %q", dataURL, prefix)
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(dataURL, prefix))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(raw, []byte("\x89PNG\r\n\x1a\n")) {
		t.Fatal("decoded QR data is not a PNG")
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Width == 0 || cfg.Width != cfg.Height {
		t.Fatalf("QR image size = %dx%d, want a non-empty square", cfg.Width, cfg.Height)
	}
}

func TestTerminalDrawsSquareQRWithQuietZone(t *testing.T) {
	t.Parallel()
	out, err := Terminal("https://forge.example.com/-/invite#secret")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "\x1b[30;47m") || !strings.Contains(out, "\x1b[0m") {
		t.Fatal("terminal QR does not set explicit black-on-white colours")
	}
	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	if len(lines) < 17 {
		t.Fatalf("terminal QR has only %d rows", len(lines))
	}
	width := -1
	for i, line := range lines {
		plain := strings.TrimSuffix(strings.TrimPrefix(line, "\x1b[30;47m"), "\x1b[0m")
		if width == -1 {
			width = len([]rune(plain))
		}
		if len([]rune(plain)) != width {
			t.Fatalf("row %d width = %d, want %d", i, len([]rune(plain)), width)
		}
	}
	if width < 21 {
		t.Fatalf("terminal QR width = %d, want at least 21 cells", width)
	}
	if !strings.ContainsAny(out, "█▀▄") {
		t.Fatal("terminal QR has no modules")
	}
	first := strings.TrimSuffix(strings.TrimPrefix(lines[0], "\x1b[30;47m"), "\x1b[0m")
	if strings.TrimSpace(first) != "" {
		t.Fatal("terminal QR has no white quiet zone at the top")
	}
}
