package project

import (
	"fmt"
	"strconv"
	"strings"
)

// firstSignedRelease is the first signed Umono release. umono create
// --version installs an older release without a signature.
const firstSignedRelease = "v0.11.0"

// ReleaseTag returns the tag of the Umono release that version, the value of
// umono create --version, names: "0.10.3" and "v0.10.3" are both "v0.10.3".
// A version that is not MAJOR.MINOR.PATCH is an error.
func ReleaseTag(version string) (string, error) {
	v := strings.TrimPrefix(version, "v")
	if !installedVersion.MatchString(v) {
		return "", fmt.Errorf("--version %q is not a version like v0.10.3", version)
	}
	return "v" + v, nil
}

// unsignedRelease reports whether tag, a tag that ReleaseTag returned, names
// a release older than firstSignedRelease.
func unsignedRelease(tag string) bool {
	return compareVersions(strings.TrimPrefix(tag, "v"), strings.TrimPrefix(firstSignedRelease, "v")) < 0
}

// compareVersions returns -1, 0 or +1 when a is older than, the same as or
// newer than b. Both are MAJOR.MINOR.PATCH without a leading "v".
func compareVersions(a, b string) int {
	aParts := strings.Split(a, ".")
	bParts := strings.Split(b, ".")
	for i := 0; i < 3; i++ {
		x, _ := strconv.Atoi(aParts[i])
		y, _ := strconv.Atoi(bParts[i])
		if x < y {
			return -1
		}
		if x > y {
			return 1
		}
	}
	return 0
}
