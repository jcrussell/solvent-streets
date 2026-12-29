package geotest

// Must is v, for a geometry call a test expects to succeed. It panics on err,
// which fails the test with the error and the line of the call.
func Must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}
