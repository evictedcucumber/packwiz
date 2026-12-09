package cmdshared

import "strings"

// GetRawForgeVersion strips the Minecraft version from a "<mc>-<loader>" version.
func GetRawForgeVersion(version string) string {
	var wantedVersion string
	if strings.Contains(version, "-") {
		wantedVersion = strings.Split(version, "-")[1]
	} else {
		wantedVersion = version
	}
	return wantedVersion
}
