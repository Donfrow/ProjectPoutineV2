package main

import (
	"database/sql"
	"net/http"
)

type coreFixture struct {
	admin, foreign, member, tenant, other, task, queue string
	db                                                 *sql.DB
	call                                               func(cookie, path, body string, status int, result any) http.Header
}
