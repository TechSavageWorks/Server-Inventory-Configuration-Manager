//go:build !drivetoolkit

package main

// What the updater accepts as this application. Drive Toolkit is built from
// the same source with its own set (update_product_toolkit.go), so neither
// program can ever take the other's release for its own.
const (
	applicationID        = "Server-Inventory-Configuration-Manager"
	stableExecutableName = "Server-Inventory-Configuration-Manager.exe"
	updateFeedURL        = "https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/releases/latest/download/update-manifest.json"
	binaryIdentityPrefix = "SICM_BINARY_ID|Server-Inventory-Configuration-Manager|"
	// updateProductName is the ProductName in the EXE, and updateDataFolder
	// the folder below LocalAppData.
	updateProductName = "Server Inventory Configuration Manager"
	updateDataFolder  = "Server Inventory Configuration Manager"
	// repositoryName is the repository with this program's releases, under
	// either owner (repositoryOwners).
	repositoryName = "Server-Inventory-Configuration-Manager"
	// releaseTagPrefix stands before the version in this program's tags.
	releaseTagPrefix = "v"
	// updateTagsURL lists this program's tags where the feed is not the
	// repository's latest release (update_tags.go).
	updateTagsURL = ""
)
