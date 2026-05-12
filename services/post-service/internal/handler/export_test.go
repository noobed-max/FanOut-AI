package handler_test

// export_test.go provides test-only exported wrappers for unexported handler functions.
// This file is only compiled when running tests.

import "post-service/internal/handler"

// Wrap unexported functions via the exported handler package's test helpers.
// We call them via a dummy Handler instance since they're package-level functions.

var slugifyExported = handler.TestSlugify
var uniqueSlugExported = handler.TestUniqueSlug
var extractTextExported = handler.TestExtractText
var extensionFromMimeExported = handler.TestExtensionFromMime
