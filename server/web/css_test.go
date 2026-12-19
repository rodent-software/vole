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
	cssTintValue       = regexp.MustCompile(`^rgba\(\s*(\d+)\s*,\s*(\d+)\s*,\s*(\d+)\s*,\s*([0-9.]+)\s*\)$`)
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

func resolveThemeTint(tokens map[string]string, name string) (themeColor, float64, error) {
	seen := map[string]bool{}
	for {
		if seen[name] {
			return themeColor{}, 0, fmt.Errorf("tint cycle at %s", name)
		}
		seen[name] = true
		value, ok := tokens[name]
		if !ok {
			return themeColor{}, 0, fmt.Errorf("undefined tint token %s", name)
		}
		if strings.HasPrefix(value, "var(") && strings.HasSuffix(value, ")") {
			name = strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(value, "var("), ")"))
			continue
		}
		match := cssTintValue.FindStringSubmatch(value)
		if match == nil {
			return themeColor{}, 0, fmt.Errorf("token %s is not an rgba tint: %q", name, value)
		}
		parseChannel := func(index int) (float64, error) {
			n, err := strconv.Atoi(match[index])
			if err != nil || n < 0 || n > 255 {
				return 0, fmt.Errorf("token %s: bad channel %q", name, match[index])
			}
			return float64(n) / 255, nil
		}
		r, err := parseChannel(1)
		if err != nil {
			return themeColor{}, 0, err
		}
		g, err := parseChannel(2)
		if err != nil {
			return themeColor{}, 0, err
		}
		b, err := parseChannel(3)
		if err != nil {
			return themeColor{}, 0, err
		}
		alpha, err := strconv.ParseFloat(match[4], 64)
		if err != nil || alpha < 0 || alpha > 1 {
			return themeColor{}, 0, fmt.Errorf("token %s: bad alpha %q", name, match[4])
		}
		return themeColor{r: r, g: g, b: b}, alpha, nil
	}
}

func compositeThemeColor(fg themeColor, alpha float64, bg themeColor) themeColor {
	return themeColor{
		r: fg.r*alpha + bg.r*(1-alpha),
		g: fg.g*alpha + bg.g*(1-alpha),
		b: fg.b*alpha + bg.b*(1-alpha),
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
// including the composited soft tints used by status badges, flashes, and diff
// rows, and filled accent/status controls clear 4.5:1 for their labels.
func TestStandardThemeContrast(t *testing.T) {
	t.Parallel()
	css, err := fs.ReadFile(staticFS, "static/vole.css")
	if err != nil {
		t.Fatal(err)
	}
	tokens := parseThemeTokens(string(css))

	surfaces := []string{"--bg", "--bg-panel", "--bg-raised", "--bg-hover", "--bg-active"}
	textTokens := []string{
		"--fg", "--fg-muted", "--fg-faint",
		"--accent", "--running", "--good", "--bad", "--warn", "--merged",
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

	for _, tint := range []struct {
		soft, role string
	}{
		{"--accent-soft", "--accent"},
		{"--good-soft", "--good"},
		{"--bad-soft", "--bad"},
		{"--warn-soft", "--warn"},
		{"--merged-soft", "--merged"},
	} {
		tintColor, alpha, err := resolveThemeTint(tokens, tint.soft)
		if err != nil {
			t.Fatal(err)
		}
		for _, surfaceName := range surfaces {
			surface, err := resolveThemeColor(tokens, surfaceName)
			if err != nil {
				t.Fatal(err)
			}
			composite := compositeThemeColor(tintColor, alpha, surface)
			for _, fgName := range textTokens {
				fg, err := resolveThemeColor(tokens, fgName)
				if err != nil {
					t.Fatal(err)
				}
				if ratio := contrastRatio(fg, composite); ratio < 4.5 {
					t.Errorf("%s on %s over %s contrast is %.2f:1, want at least 4.5:1", fgName, tint.soft, surfaceName, ratio)
				}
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
	for _, name := range []string{"--accent-soft"} {
		want, wantAlpha, err := resolveThemeTint(standard, name)
		if err != nil {
			t.Fatal(err)
		}
		got, gotAlpha, err := resolveThemeTint(docs, name)
		if err != nil {
			t.Fatal(err)
		}
		if got != want || gotAlpha != wantAlpha {
			t.Errorf("docs-theme %s does not match vole.css", name)
		}
	}
}
