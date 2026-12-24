package main

type Config struct {
	People  People
	Routing Routing
}
type Catalog struct {
	Users     []User
	Queues    []Queue
	Resources []Resource
	Workflows []Workflow
}
type User struct{ ID, Name, Email, Role, ProfileRevision string }
type Queue struct {
	ID, Name string
	Members  []string
}
type Resource struct{ ID, Kind, Name, Number, Domain, Revision string }
type Workflow struct{ ID, Name, Channel, Role, Revision string }
