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

// automaticUpdatesURL is the page of Docs on the automatic updates of a site.
const automaticUpdatesURL = "https://docs.umono.dev/getting-started/automatic-updates/"

// updateCheckNotice tells that the site sends requests to GitHub for its
// update check, that the check can be turned off and where to read more.
const updateCheckNotice = "ℹ️  The site sends regular requests to GitHub to check for Umono updates. You can turn the check off in the admin panel. More: " + automaticUpdatesURL

// UpdateCheckNotice returns what umono create tells at the end of its output
// about the update check of the release tag that it installed. A release
// older than v0.11.0 has no update check, so it returns "" for it. Any other
// tag, a later release or a tag that is not a version, gets the notice.
func UpdateCheckNotice(tag string) string {
	if installedVersion.MatchString(strings.TrimPrefix(tag, "v")) && unsignedRelease(tag) {
		return ""
	}
	return updateCheckNotice
}
