package migrations

import "embed"

// FS embeds all PostgreSQL SQL migration files in lexical order.
//
//go:embed *.sql
var FS embed.FS
