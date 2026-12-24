package identity

import _ "embed"

// SystemAccountsSQL supplies the same migration to isolated platform fixtures.
//
//go:embed system_accounts.sql
var SystemAccountsSQL string
