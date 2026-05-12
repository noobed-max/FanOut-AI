package handler

import (
	"strings"

	"github.com/google/uuid"
)

// slugify converts a title into a URL-safe slug.
// Rules: lowercase, spaces→hyphens, non-alphanumeric stripped.
// A short UUID suffix is appended by callers to ensure uniqueness.
func slugify(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.ReplaceAll(s, " ", "-")
	var b strings.Builder
	for _, c := range s {
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' {
			b.WriteRune(c)
		}
	}
	// Trim leading/trailing hyphens
	return strings.Trim(b.String(), "-")
}

// uniqueSlug produces a slug with an 8-char UUID suffix to avoid collisions.
func uniqueSlug(title string) string {
	base := slugify(title)
	if base == "" {
		base = "post"
	}
	return base + "-" + uuid.NewString()[:8]
}

// extractText does a depth-first walk of a Tiptap JSON document
// and collects all "text" node values into a single space-separated string.
// Used for full-text search indexing and CDC change data capture.
func extractText(doc map[string]interface{}) string {
	var b strings.Builder
	walkTiptap(doc, &b)
	return strings.TrimSpace(b.String())
}

// walkTiptap recursively traverses Tiptap JSON nodes.
// Tiptap structure: { type: "doc", content: [ { type: "paragraph", content: [ { type: "text", text: "..." } ] } ] }
func walkTiptap(node map[string]interface{}, b *strings.Builder) {
	if text, ok := node["text"].(string); ok && text != "" {
		b.WriteString(text)
		b.WriteRune(' ')
	}
	if children, ok := node["content"].([]interface{}); ok {
		for _, child := range children {
			if m, ok := child.(map[string]interface{}); ok {
				walkTiptap(m, b)
			}
		}
	}
}

// extensionFromMime maps common media MIME types to file extensions.
func extensionFromMime(mime string) string {
	mime = strings.ToLower(mime)
	switch {
	case strings.Contains(mime, "jpeg") || strings.Contains(mime, "jpg"):
		return ".jpg"
	case strings.Contains(mime, "png"):
		return ".png"
	case strings.Contains(mime, "gif"):
		return ".gif"
	case strings.Contains(mime, "webp"):
		return ".webp"
	case strings.Contains(mime, "mp4"):
		return ".mp4"
	case strings.Contains(mime, "pdf"):
		return ".pdf"
	default:
		return ".bin"
	}
}

// ─── Exported Test Shims ──────────────────────────────────────────────────────
// These allow handler_test (external test package) to test unexported functions.

// TestSlugify exposes slugify for testing.
var TestSlugify = slugify

// TestUniqueSlug exposes uniqueSlug for testing.
var TestUniqueSlug = uniqueSlug

// TestExtractText exposes extractText for testing.
var TestExtractText = extractText

// TestExtensionFromMime exposes extensionFromMime for testing.
var TestExtensionFromMime = extensionFromMime

