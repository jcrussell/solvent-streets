package cmdutil

import (
	"context"
	"testing"
)

type ctxKey struct{}

func TestContextOr(t *testing.T) {
	if ContextOr(nil) == nil { //nolint:staticcheck // a nil context is what it stands in for
		t.Error("ContextOr(nil) is nil, want a background context")
	}
	ctx := context.WithValue(context.Background(), ctxKey{}, 1)
	if ContextOr(ctx) != ctx {
		t.Error("ContextOr(ctx) is not ctx")
	}
}
