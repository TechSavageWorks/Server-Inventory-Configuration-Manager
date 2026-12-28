//go:build drivetoolkit

package main

// Drive Toolkit's releases stand beside the main application's in the same
// repository, under tags of their own, and are never "latest" (rule 440).
const (
	applicationID        = "Drive-Toolkit"
	stableExecutableName = "Drive-Toolkit.exe"
	updateFeedURL        = ""
	binaryIdentityPrefix = "SICM_BINARY_ID|Drive-Toolkit|"
	updateProductName    = "Drive Toolkit"
	updateDataFolder     = "Drive Toolkit"
	repositoryName       = "Server-Inventory-Configuration-Manager"
	releaseTagPrefix     = "drive-toolkit-v"
	updateTagsURL        = "https://api.github.com/repos/TechSavageWorks/Server-Inventory-Configuration-Manager/git/matching-refs/tags/drive-toolkit-v"
)
