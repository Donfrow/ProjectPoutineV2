package main

import (
	"database/sql"
	"net/http"
)

type coreFixture struct {
	boss, base                                         string
	client                                             *http.Client
	admin, foreign, member, tenant, other, task, queue string
	db                                                 *sql.DB
	call                                               func(cookie, path, body string, status int, result any) http.Header
}
