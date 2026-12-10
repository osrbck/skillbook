// Package skillbook holds the skills themselves, so that the one binary can install them
// without a clone of the repository and without a network connection.
package skillbook

import "embed"

// Skills is the skills/ folder as it was when the binary was built. `all:` keeps files whose
// names start with an underscore, which the Python helpers of the skills not ported yet need.
//
//go:embed all:skills
var Skills embed.FS
