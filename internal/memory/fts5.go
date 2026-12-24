//go:build !sqlite_fts5

package memory

// Stops the build early instead of failing at the first search.
var _ = BUILD_WITH_TAGS_sqlite_fts5
