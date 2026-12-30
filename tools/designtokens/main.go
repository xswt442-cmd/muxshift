// Command designtokens generates the shared CSS custom properties and the
// desktop's canonical palette and type scale from design/tokens.json.
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"go/format"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

type sizeToken struct {
	Name  string  `json:"name"`
	Value float64 `json:"value"`
}

type color struct {
	Name string `json:"name"`
	Hex  string `json:"hex"`
}

type alphaColor struct {
	Name  string  `json:"name"`
	Hex   string  `json:"hex"`
	Alpha float64 `json:"alpha"`
}

type themeColor struct {
	Name  string  `json:"name"`
	Hex   string  `json:"hex"`
	Alpha float64 `json:"alpha"`
}

type theme struct {
	Name    string       `json:"name"`
	Label   string       `json:"label"`
	LabelZH string       `json:"label-zh"`
	Dark    bool         `json:"dark"`
	Colors  []themeColor `json:"colors"`
}

type typeScale struct {
	Micro    float64 `json:"micro"`
	Caption  float64 `json:"caption"`
	Body     float64 `json:"body"`
	Subtitle float64 `json:"subtitle"`
	Title    float64 `json:"title"`
	Display  float64 `json:"display"`
}

type tokens struct {
	Colors     []color              `json:"colors"`
	Alphas     []alphaColor         `json:"alphas"`
	Radius     []sizeToken          `json:"radius"`
	Space      []sizeToken          `json:"space"`
	Text       []sizeToken          `json:"text"`
	Themes     []theme              `json:"themes"`
	TypeScales map[string]typeScale `json:"type-scales"`
	Font       struct {
		Mono string `json:"mono"`
	} `json:"font"`
}

type generatedFile struct {
	path string
	data []byte
}

type paletteField struct {
	token string
	field string
}

var paletteFields = []paletteField{
	{token: "bg", field: "bg"},
	{token: "bg-soft", field: "bgSoft"},
	{token: "panel", field: "panel"},
	{token: "panel-2", field: "panel2"},
	{token: "hover", field: "hover"},
	{token: "pressed", field: "pressed"},
	{token: "selected", field: "selected"},
	{token: "selected-text", field: "selectedText"},
	{token: "enabled", field: "enabled"},
	{token: "enabled-hover", field: "enabledHover"},
	{token: "enabled-pressed", field: "enabledPressed"},
	{token: "slider-knob", field: "sliderKnob"},
	{token: "input", field: "input"},
	{token: "segment", field: "segment"},
	{token: "row", field: "row"},
	{token: "row-edge", field: "rowEdge"},
	{token: "line", field: "line"},
	{token: "line-soft", field: "lineSoft"},
	{token: "text", field: "text"},
	{token: "text-dim", field: "textDim"},
	{token: "dim", field: "dim"},
	{token: "accent", field: "accent"},
	{token: "accent-text", field: "accentText"},
	{token: "accent-hover", field: "accentHover"},
	{token: "accent-pressed", field: "accentPressed"},
	{token: "sound", field: "sound"},
	{token: "good", field: "good"},
	{token: "warn", field: "warn"},
	{token: "bad", field: "bad"},
	{token: "inverse", field: "inverse"},
	{token: "inverse-text", field: "inverseText"},
	{token: "accent-soft", field: "accentSoft"},
	{token: "sound-soft", field: "soundSoft"},
}

var (
	requiredColors = []string{
		"bg", "bg-soft", "panel", "panel-2", "line", "line-soft", "text",
		"text-dim", "dim", "accent", "sound", "good", "warn", "bad",
	}
	requiredAlphas = []string{"accent-soft", "sound-soft"}
	requiredRadius = []string{"sm", "md", "lg"}
	requiredSpace  = []string{"xs", "sm", "md", "lg", "xl", "xxl"}
	requiredText   = []string{"micro", "small", "body", "large", "title"}
)

func main() {
	source := flag.String("source", "design/tokens.json", "the token file")
	web := flag.String("web", "web/tokens.css", "the CSS custom property sheet to write")
	panel := flag.String("panel", "desktop/webpanel/tokens.css", "the desktop web panel CSS sheet to write")
	desktopGo := flag.String("desktop-go", "desktop/tokens_base_gen.go", "the generated desktop token baseline")
	check := flag.Bool("check", false, "verify generated CSS and Go files without writing")
	flag.Parse()

	data, err := os.ReadFile(*source)
	if err != nil {
		log.Fatalf("designtokens: read %s: %v", *source, err)
	}
	if bytes.Contains(data, []byte{'\r'}) {
		log.Fatalf("designtokens: %s must use LF line endings", *source)
	}
	var t tokens
	if err := json.Unmarshal(data, &t); err != nil {
		log.Fatalf("designtokens: parse %s: %v", *source, err)
	}
	if err := validate(t); err != nil {
		log.Fatalf("designtokens: %s: %v", *source, err)
	}

	goData, err := desktopGoSource(t, *source)
	if err != nil {
		log.Fatalf("designtokens: generate desktop Go: %v", err)
	}
	files := []generatedFile{
		{path: *web, data: []byte(css(t, *source))},
		{path: *panel, data: []byte(css(t, *source))},
		{path: *desktopGo, data: goData},
	}

	if *check {
		runCheck(files, *source)
		return
	}

	for _, file := range files {
		if err := os.MkdirAll(filepath.Dir(file.path), 0o755); err != nil {
			log.Fatalf("designtokens: make room for %s: %v", file.path, err)
		}
		if err := os.WriteFile(file.path, file.data, 0o644); err != nil {
			log.Fatalf("designtokens: write %s: %v", file.path, err)
		}
	}
	log.Printf("designtokens: wrote %s, %s and %s from %s", *web, *panel, *desktopGo, *source)
}

func validate(t tokens) error {
	if err := requireNames("colors", colorNames(t.Colors), requiredColors); err != nil {
		return err
	}
	if err := requireNames("alphas", alphaNames(t.Alphas), requiredAlphas); err != nil {
		return err
	}
	if err := requireNames("radius", sizeNames(t.Radius), requiredRadius); err != nil {
		return err
	}
	if err := requireNames("space", sizeNames(t.Space), requiredSpace); err != nil {
		return err
	}
	if err := requireNames("text", sizeNames(t.Text), requiredText); err != nil {
		return err
	}
	if t.Font.Mono == "" {
		return fmt.Errorf("font: missing required token %q", "mono")
	}
	for _, c := range t.Colors {
		if _, _, _, err := rgb(c.Hex); err != nil {
			return fmt.Errorf("colors.%s.hex: %w", c.Name, err)
		}
	}
	for _, c := range t.Alphas {
		if _, _, _, err := rgb(c.Hex); err != nil {
			return fmt.Errorf("alphas.%s.hex: %w", c.Name, err)
		}
		if c.Alpha <= 0 || c.Alpha > 1 {
			return fmt.Errorf("alphas.%s.alpha: must be greater than 0 and at most 1", c.Name)
		}
	}

	midnight, ok := findTheme(t, "midnight")
	if !ok {
		return fmt.Errorf("themes: missing required theme %q", "midnight")
	}
	if midnight.Label == "" {
		return fmt.Errorf("themes.midnight.label: missing required value")
	}
	if midnight.LabelZH == "" {
		return fmt.Errorf("themes.midnight.label-zh: missing required value")
	}
	if err := requireNames("themes.midnight.colors", themeColorNames(midnight.Colors), paletteTokenNames()); err != nil {
		return err
	}
	for _, c := range midnight.Colors {
		if _, _, _, err := rgb(c.Hex); err != nil {
			return fmt.Errorf("themes.midnight.colors.%s.hex: %w", c.Name, err)
		}
		if c.Alpha < 0 || c.Alpha > 1 {
			return fmt.Errorf("themes.midnight.colors.%s.alpha: must be between 0 and 1", c.Name)
		}
	}

	standard, ok := t.TypeScales["standard"]
	if !ok {
		return fmt.Errorf("type-scales: missing required scale %q", "standard")
	}
	scaleFields := []struct {
		name  string
		value float64
	}{
		{name: "micro", value: standard.Micro},
		{name: "caption", value: standard.Caption},
		{name: "body", value: standard.Body},
		{name: "subtitle", value: standard.Subtitle},
		{name: "title", value: standard.Title},
		{name: "display", value: standard.Display},
	}
	for _, field := range scaleFields {
		if field.value <= 0 {
			return fmt.Errorf("type-scales.standard.%s: missing or invalid value", field.name)
		}
	}
	return nil
}

func requireNames(category string, names, required []string) error {
	seen := make(map[string]bool, len(names))
	for _, name := range names {
		if seen[name] {
			return fmt.Errorf("%s: duplicate token %q", category, name)
		}
		seen[name] = true
	}
	for _, name := range required {
		if !seen[name] {
			return fmt.Errorf("%s: missing required token %q", category, name)
		}
	}
	return nil
}

func colorNames(values []color) []string {
	names := make([]string, len(values))
	for i, value := range values {
		names[i] = value.Name
	}
	return names
}

func alphaNames(values []alphaColor) []string {
	names := make([]string, len(values))
	for i, value := range values {
		names[i] = value.Name
	}
	return names
}

func sizeNames(values []sizeToken) []string {
	names := make([]string, len(values))
	for i, value := range values {
		names[i] = value.Name
	}
	return names
}

func themeColorNames(values []themeColor) []string {
	names := make([]string, len(values))
	for i, value := range values {
		names[i] = value.Name
	}
	return names
}

func paletteTokenNames() []string {
	names := make([]string, len(paletteFields))
	for i, field := range paletteFields {
		names[i] = field.token
	}
	return names
}

func findTheme(t tokens, name string) (theme, bool) {
	for _, candidate := range t.Themes {
		if candidate.Name == name {
			return candidate, true
		}
	}
	return theme{}, false
}

func findThemeColor(values []themeColor, name string) (themeColor, bool) {
	for _, candidate := range values {
		if candidate.Name == name {
			return candidate, true
		}
	}
	return themeColor{}, false
}

func runCheck(files []generatedFile, source string) {
	failed := false
	for _, file := range files {
		if err := compareGenerated(file.path, file.data); err != nil {
			fmt.Fprintf(os.Stderr, "designtokens: %v\n", err)
			failed = true
		}
	}
	if failed {
		fmt.Fprintln(os.Stderr, "designtokens: check failed")
		os.Exit(1)
	}
	log.Printf("designtokens: %s, %s and %s match %s", files[0].path, files[1].path, files[2].path, source)
}

func compareGenerated(path string, want []byte) error {
	got, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read %s: %w", path, err)
	}
	if bytes.Equal(got, want) {
		return nil
	}
	offset := firstDifference(want, got)
	line := bytes.Count(want[:offset], []byte{'\n'}) + 1
	return fmt.Errorf("%s differs from generated output at line %d (byte %d):\n  want: %s\n  got:  %s",
		path, line, offset, lineAt(want, line), lineAt(got, line))
}

func firstDifference(want, got []byte) int {
	limit := len(want)
	if len(got) < limit {
		limit = len(got)
	}
	for i := 0; i < limit; i++ {
		if want[i] != got[i] {
			return i
		}
	}
	return limit
}

func lineAt(data []byte, line int) string {
	if line < 1 {
		return ""
	}
	start := 0
	for current := 1; current < line; current++ {
		next := bytes.IndexByte(data[start:], '\n')
		if next < 0 {
			return "<EOF>"
		}
		start += next + 1
	}
	end := bytes.IndexByte(data[start:], '\n')
	if end < 0 {
		end = len(data) - start
	}
	return string(data[start : start+end])
}

func desktopGoSource(t tokens, source string) ([]byte, error) {
	midnight, ok := findTheme(t, "midnight")
	if !ok {
		return nil, fmt.Errorf("missing midnight theme")
	}
	standard := t.TypeScales["standard"]

	var b strings.Builder
	fmt.Fprintf(&b, "// Code generated from %s by tools/designtokens. DO NOT EDIT.\n\n", source)
	b.WriteString("package main\n\n")
	b.WriteString("import \"github.com/egoist/mygo/style\"\n\n")
	b.WriteString("var midnightPalette = palette{\n")
	fmt.Fprintf(&b, "\tname: %s, label: %s, labelZH: %s, dark: %t,\n",
		strconv.Quote(midnight.Name), strconv.Quote(midnight.Label), strconv.Quote(midnight.LabelZH), midnight.Dark)
	for _, field := range paletteFields {
		value, ok := findThemeColor(midnight.Colors, field.token)
		if !ok {
			return nil, fmt.Errorf("midnight is missing %s", field.token)
		}
		expression, err := goColorExpression(value)
		if err != nil {
			return nil, fmt.Errorf("midnight %s: %w", field.token, err)
		}
		fmt.Fprintf(&b, "\t%s: %s,\n", field.field, expression)
	}
	b.WriteString("}\n\n")
	b.WriteString("var standardTypeScale = typeScale{\n")
	fmt.Fprintf(&b, "\tname: \"standard\", micro: %s, caption: %s, body: %s,\n",
		trim(standard.Micro), trim(standard.Caption), trim(standard.Body))
	fmt.Fprintf(&b, "\tsubtitle: %s, title: %s, display: %s,\n",
		trim(standard.Subtitle), trim(standard.Title), trim(standard.Display))
	b.WriteString("}\n")

	formatted, err := format.Source([]byte(b.String()))
	if err != nil {
		return nil, fmt.Errorf("format generated Go: %w", err)
	}
	return formatted, nil
}

func goColorExpression(value themeColor) (string, error) {
	r, g, b, err := rgb(value.Hex)
	if err != nil {
		return "", err
	}
	if value.Alpha == 0 {
		return fmt.Sprintf("style.Hex(%s)", strconv.Quote(value.Hex)), nil
	}
	return fmt.Sprintf("style.RGBA(%d, %d, %d, %s)", r, g, b, trim(value.Alpha)), nil
}

func header(source string) string {
	return fmt.Sprintf("/* Generated from %s by tools/designtokens; edit the tokens, not this file.\n */\n", source)
}

func css(t tokens, source string) string {
	var b strings.Builder
	b.WriteString(header(source))
	b.WriteString(":root {\n")
	for _, c := range t.Colors {
		fmt.Fprintf(&b, "  --%s: %s;\n", c.Name, c.Hex)
	}
	for _, c := range t.Alphas {
		r, g, bl, _ := rgb(c.Hex)
		fmt.Fprintf(&b, "  --%s: rgba(%d, %d, %d, %s);\n", c.Name, r, g, bl, trim(c.Alpha))
	}
	for _, r := range t.Radius {
		fmt.Fprintf(&b, "  --radius-%s: %spx;\n", r.Name, trim(r.Value))
	}
	for _, s := range t.Space {
		fmt.Fprintf(&b, "  --space-%s: %spx;\n", s.Name, trim(s.Value))
	}
	for _, s := range t.Text {
		fmt.Fprintf(&b, "  --text-%s: %spx;\n", s.Name, trim(s.Value))
	}
	fmt.Fprintf(&b, "  --font-mono: %s;\n", t.Font.Mono)
	b.WriteString("}\n")
	return b.String()
}

func rgb(hex string) (int, int, int, error) {
	value := strings.TrimPrefix(hex, "#")
	if len(value) != 6 {
		return 0, 0, 0, fmt.Errorf("%q is not a six digit colour", hex)
	}
	number, err := strconv.ParseUint(value, 16, 32)
	if err != nil {
		return 0, 0, 0, fmt.Errorf("%q is not a colour: %w", hex, err)
	}
	return int(number >> 16 & 0xff), int(number >> 8 & 0xff), int(number & 0xff), nil
}

func trim(value float64) string {
	return strconv.FormatFloat(value, 'f', -1, 64)
}
