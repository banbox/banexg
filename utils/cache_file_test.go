package utils

import (
	"runtime"
	"testing"
)

// A process with a new, empty home directory (a service or container account) has no user cache directory yet.
func TestWriteCacheFileCreatesTheCacheDirectory(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", "")
	if runtime.GOOS == "windows" {
		t.Setenv("USERPROFILE", home)
	}
	if err := WriteCacheFile("markets", "content", 60); err != nil {
		t.Fatal(err)
	}
	if got, err := ReadCacheFile("markets"); err != nil || got != "content" {
		t.Fatalf("read back %q, %v", got, err)
	}
}
