package seed

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestLoadDocumentRejectsDuplicateItemCodes(t *testing.T) {
	data := []byte(`
framework:
  slug: cis-v8-1
  label: CIS Controls
  version: 8.1.2
groups:
  - code: "1"
    title: "Group"
    summary: "Summary"
items:
  - group_code: "1"
    code: "1.1"
    title: "Item A"
    summary: "Summary A"
    asset_class: "Devices"
    security_function: "Identify"
    tags: ["ig1"]
  - group_code: "1"
    code: "1.1"
    title: "Item B"
    summary: "Summary B"
    asset_class: "Devices"
    security_function: "Detect"
    tags: ["ig2"]
`)

	if _, err := LoadDocument(data); err == nil {
		t.Fatal("expected duplicate item code validation error")
	}
}

func TestSummarizeDescriptionUsesFirstSentence(t *testing.T) {
	text := "First sentence has the detail we want. Second sentence should never appear in the summary because the function should stop at the first sentence."
	got := SummarizeDescription(text)
	want := "First sentence has the detail we want."
	if got != want {
		t.Fatalf("unexpected summary: %q", got)
	}
}

func TestSummarizeDescriptionCapsLengthPreservingUTF8(t *testing.T) {
	text := strings.Repeat("a—", 130)
	got := SummarizeDescription(text)
	if !utf8.ValidString(got) {
		t.Fatalf("summary produced invalid UTF-8: %q", got)
	}
	if !strings.HasSuffix(got, "...") {
		t.Fatalf("expected ellipsis suffix, got %q", got)
	}
	if runes := utf8.RuneCountInString(got); runes > 223 {
		t.Fatalf("expected truncated rune length <= 223, got %d", runes)
	}
}

func TestShippedFrameworkSeedsAreValid(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("..", "..", "seed", "frameworks", "*.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatal("expected shipped framework seed files")
	}

	for _, path := range files {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		if _, err := LoadDocument(data); err != nil {
			t.Fatalf("validate %s: %v", path, err)
		}
	}
}
