package project

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/umono-cms/cli/internal/umonoproject"
)

// installedVersion matches the version field of umono.json: MAJOR.MINOR.PATCH
// without a leading "v" and without leading zeros.
var installedVersion = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)

// compareInstalled compares the installed version of a project, the version
// field of its umono.json m, with tag, the tag of the latest release, whose
// leading "v" is ignored. It returns -1, 0 or +1 when the installed version
// is older than, the same as or newer than the release. A project without
// the field is older than v0.11.0, the first signed release, so it is older
// than the release: -1. A field that is not a version, like "abc" or
// "v0.11.0", is an error that names the field and its value.
func compareInstalled(m umonoproject.Manifest, tag string) (int, error) {
	if m.Version == nil {
		return -1, nil
	}

	if !installedVersion.MatchString(*m.Version) {
		return 0, fmt.Errorf("umono.json: the version field %q is not a version like 0.11.0", *m.Version)
	}

	release := strings.TrimPrefix(tag, "v")
	if !installedVersion.MatchString(release) {
		return 0, fmt.Errorf("the latest release tag %q is not a version", tag)
	}

	installedParts := strings.Split(*m.Version, ".")
	releaseParts := strings.Split(release, ".")

	for i := 0; i < 3; i++ {
		installed, err := strconv.Atoi(installedParts[i])
		if err != nil {
			return 0, fmt.Errorf("umono.json: the version field %q is not a version like 0.11.0", *m.Version)
		}

		latest, err := strconv.Atoi(releaseParts[i])
		if err != nil {
			return 0, fmt.Errorf("the latest release tag %q is not a version", tag)
		}

		if installed < latest {
			return -1, nil
		}
		if installed > latest {
			return 1, nil
		}
	}

	return 0, nil
}
