package cmdshared

import "strings"

// GetRawForgeVersion strips the Minecraft version from a "<mc>-<loader>" version, keeping any further dashes.
func GetRawForgeVersion(version string) string {
	_, loaderVersion, found := strings.Cut(version, "-")
	if !found {
		return version
	}
	return loaderVersion
}
