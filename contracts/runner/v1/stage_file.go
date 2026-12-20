package runnerv1

import (
	"mime"
	"net/http"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

var stageFileMediaTypes = map[string]string{
	".css": "text/css", ".go": "text/x-go", ".html": "text/html", ".js": "text/javascript",
	".json": "application/json", ".jsx": "text/jsx", ".md": "text/markdown", ".py": "text/x-python", ".sh": "text/x-shellscript",
	".toml": "application/toml", ".ts": "text/typescript", ".tsx": "text/tsx", ".txt": "text/plain",
	".xml": "application/xml", ".yaml": "application/yaml", ".yml": "application/yaml",
}

var stageFileTextNames = map[string]struct{}{
	".dockerignore": {}, ".editorconfig": {}, ".gitignore": {}, "dockerfile": {}, "license": {}, "makefile": {},
}

// StageFileMediaType returns the stable cross-process media type for a Stage
// file. It must not depend on the host image's optional mime database for
// source formats used by the Console viewer.
func StageFileMediaType(path string) string {
	extension := strings.ToLower(filepath.Ext(path))
	if value, exists := stageFileMediaTypes[extension]; exists {
		return value
	}
	if _, exists := stageFileTextNames[strings.ToLower(filepath.Base(path))]; exists {
		return "text/plain"
	}
	if value := mime.TypeByExtension(extension); value != "" {
		return value
	}
	return "application/octet-stream"
}

func StageFileLikelyTextPath(path string) bool {
	value := StageFileMediaType(path)
	return strings.HasPrefix(value, "text/") || strings.Contains(value, "json") || strings.Contains(value, "yaml") || strings.Contains(value, "javascript") || strings.Contains(value, "toml") || strings.Contains(value, "xml")
}

// StageFileLikelyText combines the stable path classification with a bounded
// content probe so extensionless UTF-8 files remain viewable while NUL-bearing
// or invalid UTF-8 payloads stay download-only.
func StageFileLikelyText(data []byte, path string) bool {
	if len(data) == 0 {
		return StageFileLikelyTextPath(path)
	}
	probe := data
	if len(probe) > 512 {
		probe = probe[:512]
	}
	return !strings.ContainsRune(string(probe), '\x00') && utf8.Valid(probe) && (StageFileLikelyTextPath(path) || strings.HasPrefix(http.DetectContentType(probe), "text/"))
}
