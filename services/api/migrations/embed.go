package migrations

import "embed"

// Files is embedded into the migrate command so deployed migrations are
// versioned with the application image.
//
//go:embed *.up.sql *.down.sql
var Files embed.FS
