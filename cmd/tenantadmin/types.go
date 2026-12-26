package main

import (
	"encoding/json"

	"projectpoutinev2/internal/dialplan"
)

type Config struct {
	// nil denotes legacy setup. An empty object explicitly grants nothing.
	Accounts  map[string][]string
	People    People
	Routing   Routing
	Dialing   dialplan.Policy
	Variables []Variable
	Defaults  map[string]json.RawMessage
}
type Catalog struct {
	Users     []User
	Queues    []Queue
	Resources []Resource
	Workflows []Workflow
}
type User struct{ ID, Name, Email, Role, ProfileRevision, LoginID string }
type Queue struct {
	ID, Name string
	Members  []string
}
type Resource struct{ ID, Kind, Name, Number, Domain, Revision string }
type Workflow struct{ ID, Name, Channel, Role, Revision string }
