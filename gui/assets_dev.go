//go:build !production

package main

import "os"

// Tests and Wails dev do not require a generated frontend at compile time.
var assets = os.DirFS("frontend/dist")
