// Package schemas contains the versioned interchange schemas.
package schemas

import "embed"

// Files includes the JSON Schema documents distributed with mtpm and mtmod.
//
//go:embed *.schema.json
var Files embed.FS
