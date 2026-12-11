package modules

import (
	"path"
	"strings"
)

// languageByExt maps a file extension to the language whose profile gates it.
// A language listed here needs a profile in the kit before its files can be
// merged; adding a row here (and a profile) is how the kit learns a language.
var languageByExt = map[string]string{
	".py": "python", ".pyi": "python",
	".ts": "typescript", ".tsx": "typescript", ".mts": "typescript", ".cts": "typescript",
	".js": "typescript", ".jsx": "typescript", ".mjs": "typescript", ".cjs": "typescript",
	".go":    "go",
	".sh":    "shell",
	".bash":  "shell",
	".rs":    "rust",
	".kt":    "kotlin",
	".kts":   "kotlin",
	".swift": "swift",
	".java":  "java",
}

// assetExt are extensions of files that are never code: images, fonts,
// documents, data tables, media, and *.lock lockfiles. Archives are not
// here: a zip can hold a script, so it needs an explicit nonCode entry.
var assetExt = setOf(
	".png", ".jpg", ".jpeg", ".gif", ".svg", ".ico", ".webp", ".avif", ".bmp", ".tiff",
	".ttf", ".otf", ".woff", ".woff2", ".eot",
	".pdf", ".xlsx", ".xls", ".docx", ".doc", ".pptx", ".ppt",
	".csv", ".tsv",
	".mp3", ".mp4", ".wav", ".mov", ".webm",
	".lock",
)

// assetName are exact base names that are never code: lockfiles with a
// non-.lock name, and the git/editor dotfiles every repo has.
var assetName = setOf(
	"package-lock.json", "pnpm-lock.yaml", "go.sum", "bun.lockb",
	".gitignore", ".gitattributes", ".gitkeep", ".dockerignore", ".editorconfig",
	"LICENSE", "LICENCE",
)

// StaticExt are the only extensions a staticAssets glob may cover: web files
// a browser runs as-is. A .py, .ts or .tsx file needs a module, so the glob
// never switches that rule off.
var StaticExt = setOf(".js", ".mjs", ".cjs", ".css", ".html", ".htm")

func setOf(items ...string) map[string]bool {
	m := make(map[string]bool, len(items))
	for _, i := range items {
		m[i] = true
	}
	return m
}

// extOf is the lower-cased extension of a repo-relative path ("" if none).
func extOf(file string) string {
	return strings.ToLower(path.Ext(path.Base(file)))
}

// isAsset reports whether the file is a built-in non-code asset.
func isAsset(file string) bool {
	base := path.Base(file)
	return assetName[base] || assetExt[extOf(file)]
}

// languageOf returns the language of a code file, or "" for any other file.
func languageOf(file string) string {
	return languageByExt[extOf(file)]
}

// matchesAny reports whether the file matches at least one glob.
func matchesAny(globs []string, file string) bool {
	for _, g := range globs {
		if MatchGlob(g, file) {
			return true
		}
	}
	return false
}
