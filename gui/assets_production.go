//go:build production

package main

import "embed"

//go:embed frontend/dist/index.html all:frontend/dist
var assets embed.FS
