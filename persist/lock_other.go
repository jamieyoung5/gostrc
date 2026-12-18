//go:build !(darwin || dragonfly || freebsd || linux || netbsd || openbsd)

package persist

import "os"

func lockFile(*os.File) error { return nil }
