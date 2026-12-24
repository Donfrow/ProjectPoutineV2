// Package recoverpark binds each recovery gate to the same immutable facts
// used by the independent post-drain query.
package recoverpark

import (
	_ "embed"
	"strings"
)

//go:embed closed.sql
var closed string

//go:embed closed09.sql
var closed09 string

func Original() string {
	return beforeDrain(closed)
}

func Eligible09() string {
	return beforeDrain(closed09)
}

func beforeDrain(closed string) string {
	before, _, ok := strings.Cut(strings.ReplaceAll(closed, "\r\n", "\n"), ") AND EXISTS (\n SELECT FROM v2_voice.callback_reservations r")
	if !ok {
		return "SELECT false"
	}
	return before + ")"
}
