package handler_test

import (
	"testing"
)

// ─── Tiptap Utility Tests ─────────────────────────────────────────────────────
// These verify the slug and text extraction helpers that affect
// how posts are indexed, routed, and stored.

func TestSlugify_BasicTitle(t *testing.T) {
	cases := []struct{ in, want string }{
		{"Hello World", "hello-world"},
		{"  Trim Me  ", "trim-me"},
		{"UPPERCASE", "uppercase"},
		{"Already-Dashed", "already-dashed"},
		{"go is great", "go-is-great"},
	}
	for _, c := range cases {
		got := slugifyExported(c.in)
		if got != c.want {
			t.Errorf("slugify(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestSlugify_SpecialCharsStripped(t *testing.T) {
	cases := []struct{ in, want string }{
		{"Hello! World?", "hello-world"},
		{"C++ Programming", "c-programming"},
		{"100% Effective", "100-effective"},
		{"foo@bar.com", "foobarcom"},
		{"---leading-dash", "leading-dash"},
	}
	for _, c := range cases {
		got := slugifyExported(c.in)
		if got != c.want {
			t.Errorf("slugify(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestSlugify_EmptyStringReturnsSafeDefault(t *testing.T) {
	// uniqueSlug should fall back to "post" if title is empty
	slug := uniqueSlugExported("")
	if slug == "" {
		t.Error("slug must not be empty even for empty title")
	}
	if len(slug) < 4 {
		t.Errorf("slug too short: %q", slug)
	}
}

func TestExtractText_FlatParagraph(t *testing.T) {
	doc := tiptapDoc("Hello Kafka")
	got := extractTextExported(doc)
	if got != "Hello Kafka" {
		t.Errorf("extractText flat = %q, want %q", got, "Hello Kafka")
	}
}

func TestExtractText_NestedNodes(t *testing.T) {
	doc := map[string]interface{}{
		"type": "doc",
		"content": []interface{}{
			map[string]interface{}{
				"type": "paragraph",
				"content": []interface{}{
					map[string]interface{}{"type": "text", "text": "First"},
					map[string]interface{}{"type": "text", "text": "Second"},
				},
			},
			map[string]interface{}{
				"type": "paragraph",
				"content": []interface{}{
					map[string]interface{}{"type": "text", "text": "Third"},
				},
			},
		},
	}
	got := extractTextExported(doc)
	for _, want := range []string{"First", "Second", "Third"} {
		if !containsStr(got, want) {
			t.Errorf("extractText output %q does not contain %q", got, want)
		}
	}
}

func TestExtractText_EmptyDoc(t *testing.T) {
	doc := map[string]interface{}{"type": "doc"}
	got := extractTextExported(doc)
	if got != "" {
		t.Errorf("empty doc should yield empty text, got %q", got)
	}
}

func TestExtensionFromMime(t *testing.T) {
	cases := []struct{ mime, ext string }{
		{"image/jpeg", ".jpg"},
		{"image/png", ".png"},
		{"image/gif", ".gif"},
		{"image/webp", ".webp"},
		{"video/mp4", ".mp4"},
		{"application/pdf", ".pdf"},
		{"application/octet-stream", ".bin"},
	}
	for _, c := range cases {
		got := extensionFromMimeExported(c.mime)
		if got != c.ext {
			t.Errorf("extensionFromMime(%q) = %q, want %q", c.mime, got, c.ext)
		}
	}
}

func containsStr(s, sub string) bool {
	return len(s) >= len(sub) && (s == sub || len(s) > 0 && containsStr2(s, sub))
}

func containsStr2(s, sub string) bool {
	for i := range s {
		if i+len(sub) <= len(s) && s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
