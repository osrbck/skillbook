// Package buildinfo holds the one version of the program. The installer and every skill's helper
// report it: a skill has no version of its own.
package buildinfo

import "runtime/debug"

var version = "dev"

// Set records the version the program was built with (cmd/skillbook gets it from -ldflags).
// Without one, a build made with `go install …@v1.2.3` takes the version of its module.
func Set(v string) {
	if v == "" || v == "dev" {
		if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
			v = info.Main.Version
		}
	}
	if v != "" {
		version = v
	}
}

// Version is the program's version, like "v1.2.3"; "dev" in a build that was given none.
func Version() string { return version }
