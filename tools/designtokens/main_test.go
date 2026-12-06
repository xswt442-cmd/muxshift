package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const helperEnvironment = "MUXSHIFT_DESIGNTOKENS_HELPER"

func TestDesignTokensHelperProcess(t *testing.T) {
	if os.Getenv(helperEnvironment) != "1" {
		return
	}
	separator := -1
	for index, arg := range os.Args {
		if arg == "--" {
			separator = index
			break
		}
	}
	if separator < 0 {
		t.Fatal("helper arguments are missing")
	}
	flag.CommandLine = flag.NewFlagSet("designtokens", flag.ExitOnError)
	os.Args = append([]string{"designtokens"}, os.Args[separator+1:]...)
	main()
}

func runDesignTokens(t *testing.T, args ...string) (string, int) {
	t.Helper()
	commandArgs := []string{"-test.run=^TestDesignTokensHelperProcess$", "--"}
	commandArgs = append(commandArgs, args...)
	command := exec.Command(os.Args[0], commandArgs...)
	command.Env = append(os.Environ(), helperEnvironment+"=1")
	output, err := command.CombinedOutput()
	if err == nil {
		return string(output), 0
	}
	exitError, ok := err.(*exec.ExitError)
	if !ok {
		t.Fatalf("run designtokens: %v", err)
	}
	return string(output), exitError.ExitCode()
}

func loadTokenFixture(t *testing.T) (tokens, string) {
	t.Helper()
	path, err := filepath.Abs(filepath.Join("..", "..", "design", "tokens.json"))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read tokens fixture: %v", err)
	}
	var fixture tokens
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatalf("decode tokens fixture: %v", err)
	}
	if err := validate(fixture); err != nil {
		t.Fatalf("validate tokens fixture: %v", err)
	}
	return fixture, path
}

func TestCSSGenerationIsDeterministic(t *testing.T) {
	fixture, source := loadTokenFixture(t)
	first := css(fixture, source)
	second := css(fixture, source)
	if first != second {
		t.Fatal("CSS generation changed between identical runs")
	}
	for _, want := range []string{
		":root {",
		"--font-mono: " + fixture.Font.Mono + ";",
	} {
		if !strings.Contains(first, want) {
			t.Fatalf("generated CSS is missing %q", want)
		}
	}
	if len(fixture.Colors) != 0 {
		want := fmt.Sprintf("  --%s: %s;", fixture.Colors[0].Name, fixture.Colors[0].Hex)
		if !strings.Contains(first, want) {
			t.Fatalf("generated CSS is missing first color %q", want)
		}
	}
}

func TestCheckAcceptsGeneratedFilesAndIdentifiesTampering(t *testing.T) {
	fixture, source := loadTokenFixture(t)
	outputDirectory := t.TempDir()
	generated := []string{
		filepath.Join(outputDirectory, "web.css"),
		filepath.Join(outputDirectory, "panel.css"),
		filepath.Join(outputDirectory, "tokens_base_gen.go"),
	}
	baseArgs := []string{
		"-source", source,
		"-web", generated[0],
		"-panel", generated[1],
		"-desktop-go", generated[2],
	}

	output, code := runDesignTokens(t, baseArgs...)
	if code != 0 {
		t.Fatalf("generate exit code = %d\n%s", code, output)
	}
	cleanCSS, err := os.ReadFile(generated[0])
	if err != nil {
		t.Fatal(err)
	}

	checkArgs := append(append([]string(nil), baseArgs...), "-check")
	output, code = runDesignTokens(t, checkArgs...)
	if code != 0 {
		t.Fatalf("matching --check exit code = %d\n%s", code, output)
	}

	t.Run("color", func(t *testing.T) {
		if len(fixture.Colors) == 0 {
			t.Fatal("tokens fixture has no colors")
		}
		name, value := fixture.Colors[0].Name, fixture.Colors[0].Hex
		original := fmt.Sprintf("  --%s: %s;", name, value)
		replacement := fmt.Sprintf("  --%s: #010203;", name)
		if value == "#010203" {
			replacement = fmt.Sprintf("  --%s: #040506;", name)
		}
		tampered := bytes.Replace(cleanCSS, []byte(original), []byte(replacement), 1)
		if bytes.Equal(tampered, cleanCSS) {
			t.Fatalf("color token %s was not found in generated CSS", name)
		}
		if err := os.WriteFile(generated[0], tampered, 0o644); err != nil {
			t.Fatal(err)
		}
		output, code := runDesignTokens(t, checkArgs...)
		if code == 0 {
			t.Fatalf("tampered color exited 0\n%s", output)
		}
		if !strings.Contains(output, "--"+name+":") {
			t.Fatalf("tampered color report did not identify %q\n%s", name, output)
		}
	})

	t.Run("font stack", func(t *testing.T) {
		original := "  --font-mono: " + fixture.Font.Mono + ";"
		replacement := "  --font-mono: tampered-stack;"
		tampered := bytes.Replace(cleanCSS, []byte(original), []byte(replacement), 1)
		if bytes.Equal(tampered, cleanCSS) {
			t.Fatal("font stack was not found in generated CSS")
		}
		if err := os.WriteFile(generated[0], tampered, 0o644); err != nil {
			t.Fatal(err)
		}
		output, code := runDesignTokens(t, checkArgs...)
		if code == 0 {
			t.Fatalf("tampered font stack exited 0\n%s", output)
		}
		if !strings.Contains(output, "--font-mono:") {
			t.Fatalf("tampered font report did not identify the token\n%s", output)
		}
	})
}
