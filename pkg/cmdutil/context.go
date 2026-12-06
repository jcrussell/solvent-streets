package cmdutil

import "context"

// ContextOr returns ctx, or a background context for a command run without
// one (a test calling its run function directly).
func ContextOr(ctx context.Context) context.Context {
	if ctx == nil {
		return context.Background()
	}
	return ctx
}
