//go:build !production

package main

import (
	"go/build"
	"strings"
	"testing"
)

func TestDevBuildDoesNotEmbedGeneratedAssets(t *testing.T) {
	pkg, err := build.Default.ImportDir(".", 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, pattern := range pkg.EmbedPatterns {
		if strings.Contains(pattern, "frontend/dist") {
			t.Fatalf("development build requires generated assets: %s", pattern)
		}
	}
}
