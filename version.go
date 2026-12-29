package fh

import (
	"github.com/maloquacious/semver"
)

var (
	version = semver.Version{
		Major: 0,
		Minor: 153,
		Patch: 4,
		Build: semver.Commit(),
	}
)

func Version() semver.Version {
	return version
}
