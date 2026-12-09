package prompt

import (
	"context"
	"fmt"
)

// Stub is a scripted Prompter for tests. Confirm pops the head of
// Confirms; running out panics so a missing expectation surfaces
// immediately instead of returning the zero value and silently passing the
// test. The stub deliberately ignores ctx — tests don't cancel mid-prompt.
type Stub struct {
	Confirms []bool
}

func (s *Stub) Confirm(_ context.Context, msg string, _ bool) (bool, error) {
	if len(s.Confirms) == 0 {
		panic(fmt.Sprintf("prompt.Stub: no Confirms queued for %q", msg))
	}
	v := s.Confirms[0]
	s.Confirms = s.Confirms[1:]
	return v, nil
}
