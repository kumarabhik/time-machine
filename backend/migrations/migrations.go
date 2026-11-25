// Package migrations embeds the control-plane SQL migrations, applied in file-name order.
package migrations

import "embed"

// FS holds every *.sql migration.
//
//go:embed *.sql
var FS embed.FS
