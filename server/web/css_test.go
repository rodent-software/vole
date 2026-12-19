package web

// The stylesheet's design tokens are the customization surface and the type
// scale keeps the account page's text-size preference effective. These tests
// catch a misspelled var(), a dead token, or a literal font size that would
// bypass --font-scale.

import (
	"fmt"
	"io/fs"
	"math"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

var (
	cssTokenDefinition = regexp.MustCompile(`(--[a-z0-9-]+)\s*:`)
	cssTokenReference  = regexp.MustCompile(`var\(\s*(--[a-z0-9-]+)`)
	cssLiteralFontSize = regexp.MustCompile(`font-size:\s*(?:calc\()?\d`)
	cssTokenValue      = regexp.MustCompile(`(?m)^\s*(--[a-z0-9-]+)\s*:\s*([^;]+);`)
)

func TestStylesheetDesignTokens(t *testing.T) {
	t.Parallel()
	css, err := fs.ReadFile(staticFS, "static/vole.css")
	if err != nil {
		t.Fatal(err)
	}
	source := string(css)

	defined := map[string]bool{}
	for _, match := range cssTokenDefinition.FindAllStringSubmatch(source, -1) {
		defined[match[1]] = true
	}
	referenced := map[string]bool{}
	for _, match := range cssTokenReference.FindAllStringSubmatch(source, -1) {
		referenced[match[1]] = true
	}

	for name := range referenced {
		if !defined[name] {
			t.Errorf("vole.css uses undefined token %s", name)
		}
	}
	for name := range defined {
		if !referenced[name] {
			t.Errorf("vole.css defines unused token %s", name)
		}
	}

	for _, line := range strings.Split(source, "\n") {
		if cssLiteralFontSize.MatchString(line) {
			t.Errorf("vole.css has a literal font size; use a --text-* token so --font-scale applies: %s", strings.TrimSpace(line))
		}
	}
}

type themeColor struct {
	r, g, b float64
}

func parseThemeTokens(source string) map[string]string {
	tokens := map[string]string{}
	for _, match := range cssTokenValue.FindAllStringSubmatch(source, -1) {
		tokens[match[1]] = strings.TrimSpace(match[2])
	}
	return tokens
}

func resolveThemeColor(tokens map[string]string, name string) (themeColor, error) {
	seen := map[string]bool{}
	for {
		if seen[name] {
			return themeColor{}, fmt.Errorf("token cycle at %s", name)
		}
		seen[name] = true
		value, ok := tokens[name]
		if !ok {
			return themeColor{}, fmt.Errorf("undefined token %s", name)
		}
		if strings.HasPrefix(value, "var(") && strings.HasSuffix(value, ")") {
			name = strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(value, "var("), ")"))
			continue
		}
		if len(value) != 7 || value[0] != '#' {
			return themeColor{}, fmt.Errorf("token %s is not a hex colour: %q", name, value)
		}
		parse := func(start int) (float64, error) {
			n, err := strconv.ParseUint(value[start:start+2], 16, 8)
			if err != nil {
				return 0, err
			}
			return float64(n) / 255, nil
		}
		r, err := parse(1)
		if err != nil {
			return themeColor{}, fmt.Errorf("token %s: %w", name, err)
		}
		g, err := parse(3)
		if err != nil {
			return themeColor{}, fmt.Errorf("token %s: %w", name, err)
		}
		b, err := parse(5)
		if err != nil {
			return themeColor{}, fmt.Errorf("token %s: %w", name, err)
		}
		return themeColor{r: r, g: g, b: b}, nil
	}
}

func channelLuminance(c float64) float64 {
	if c <= 0.04045 {
		return c / 12.92
	}
	return math.Pow((c+0.055)/1.055, 2.4)
}

func themeLuminance(c themeColor) float64 {
	return 0.2126*channelLuminance(c.r) + 0.7152*channelLuminance(c.g) + 0.0722*channelLuminance(c.b)
}

func contrastRatio(a, b themeColor) float64 {
	la, lb := themeLuminance(a), themeLuminance(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

// TestStandardThemeContrast keeps the standard palette legible at normal text
// size. Every text and syntax token clears 4.5:1 on the surfaces it can sit on,
// and filled accent/status controls clear 4.5:1 for their labels.
func TestStandardThemeContrast(t *testing.T) {
	t.Parallel()
	css, err := fs.ReadFile(staticFS, "static/vole.css")
	if err != nil {
		t.Fatal(err)
	}
	tokens := parseThemeTokens(string(css))

	surfaces := []string{"--bg", "--bg-panel", "--bg-raised", "--bg-hover"}
	textTokens := []string{
		"--fg", "--fg-muted", "--fg-faint",
		"--accent", "--good", "--bad", "--warn", "--merged",
		"--syn-comment", "--syn-punctuation", "--syn-operator", "--syn-number",
		"--syn-string", "--syn-keyword", "--syn-function", "--syn-type",
		"--syn-variable", "--syn-added", "--syn-deleted",
	}
	for _, fgName := range textTokens {
		fg, err := resolveThemeColor(tokens, fgName)
		if err != nil {
			t.Fatal(err)
		}
		for _, bgName := range surfaces {
			bg, err := resolveThemeColor(tokens, bgName)
			if err != nil {
				t.Fatal(err)
			}
			if ratio := contrastRatio(fg, bg); ratio < 4.5 {
				t.Errorf("%s on %s contrast is %.2f:1, want at least 4.5:1", fgName, bgName, ratio)
			}
		}
	}

	for _, pair := range []struct {
		fg, bg string
	}{
		{"--accent-fg", "--accent"},
		{"--status-fg", "--good"},
		{"--status-fg", "--bad"},
		{"--status-fg", "--warn"},
		{"--status-fg", "--merged"},
	} {
		fg, err := resolveThemeColor(tokens, pair.fg)
		if err != nil {
			t.Fatal(err)
		}
		bg, err := resolveThemeColor(tokens, pair.bg)
		if err != nil {
			t.Fatal(err)
		}
		if ratio := contrastRatio(fg, bg); ratio < 4.5 {
			t.Errorf("%s on %s contrast is %.2f:1, want at least 4.5:1", pair.fg, pair.bg, ratio)
		}
	}
}

// TestDocumentationThemePaletteMatchesStandardTheme keeps the local docs theme
// on the same palette as the forge instead of drifting into a second theme.
func TestDocumentationThemePaletteMatchesStandardTheme(t *testing.T) {
	t.Parallel()
	css, err := fs.ReadFile(staticFS, "static/vole.css")
	if err != nil {
		t.Fatal(err)
	}
	docsSource, err := os.ReadFile("../../docs-theme/assets/docs.css")
	if err != nil {
		t.Fatal(err)
	}
	standard := parseThemeTokens(string(css))
	docs := parseThemeTokens(string(docsSource))
	for _, name := range []string{
		"--bg", "--bg-panel", "--bg-raised", "--bg-hover", "--bg-active",
		"--border", "--border-strong",
		"--fg", "--fg-muted", "--fg-faint",
		"--accent", "--accent-fg", "--good", "--bad", "--warn", "--merged",
	} {
		want, err := resolveThemeColor(standard, name)
		if err != nil {
			t.Fatal(err)
		}
		got, err := resolveThemeColor(docs, name)
		if err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("docs-theme %s does not match vole.css", name)
		}
	}
}
