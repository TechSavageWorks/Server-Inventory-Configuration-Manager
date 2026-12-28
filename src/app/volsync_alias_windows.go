package main

import (
	"path/filepath"

	"golang.org/x/sys/windows"
)

// vsIsAlias looks at the folder entry of a file below root and says whether
// it is an app shortcut (rule 474). It reads the entry only, which also works
// over file sharing, where the file itself cannot be opened. Anything it
// cannot read is not one.
func vsIsAlias(root, rel string) bool {
	if !vsAliasPath(rel) {
		return false
	}
	name, err := windows.UTF16PtrFromString(filepath.Join(root, rel))
	if err != nil {
		return false
	}
	var data windows.Win32finddata
	h, err := windows.FindFirstFile(name, &data)
	if err != nil {
		return false
	}
	_ = windows.FindClose(h)
	return vsAliasEntry(data.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0,
		data.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0,
		data.Reserved0, int64(data.FileSizeHigh)<<32|int64(data.FileSizeLow))
}

// vsAliasOn is vsIsAlias on one system drive; on any other drive nothing is
// an app shortcut of Windows.
func vsAliasOn(root string, p vsPair) func(rel string) bool {
	return func(rel string) bool { return p.System && vsIsAlias(root, rel) }
}
