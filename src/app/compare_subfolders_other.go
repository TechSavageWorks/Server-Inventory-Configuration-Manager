//go:build !windows

package main

import "os"

func aclIsLink(fi os.FileInfo) bool { return fi.Mode()&os.ModeSymlink != 0 }
