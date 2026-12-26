package operations

import (
	"errors"
	"testing"
)

func TestACD26RejectAmbiguousWorkScopeBeforeRead(t *testing.T) {
	const id = "0bb36091-633d-40aa-88e7-e395f80fa921"
	s := &Store{}
	for _, target := range [][3]string{
		{}, {id, id, ""}, {"not a queue", "", ""}, {"", "not a user", ""},
		{id, "", "active"}, {"", id, "offered"},
	} {
		if _, err := s.SupervisorWork(t.Context(), id, id, target[0], target[1], target[2]); !errors.Is(err, ErrInput) {
			t.Fatalf("invalid target %v returned %v", target, err)
		}
	}
}
