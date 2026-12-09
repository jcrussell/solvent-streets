package server

import "sync"

// onceCache single-flights a build per key for the server's lifetime: the
// first caller for a key runs build, concurrent callers wait on that same
// run (sync.OnceValues), and a success stays cached until the server
// restarts. An error or a panic evicts the key, so the next call retries
// rather than serving a stale failure: sync.OnceValues makes both sticky,
// and a panic would otherwise re-panic on every later call.
//
// Builds must not depend on the caller's request context: the first
// arriver's build outlives their request and is shared with every waiter.
type onceCache[V any] struct {
	m sync.Map // key -> *onceEntry[V]
}

// onceEntry wraps the thunk so the map holds pointer-comparable values:
// sync.Map.CompareAndDelete compares with ==, which panics on func values.
type onceEntry[V any] struct {
	once func() (V, error)
}

func (c *onceCache[V]) get(key string, build func() (V, error)) (V, error) {
	return evictOnFailure(&c.m, key,
		func() *onceEntry[V] { return &onceEntry[V]{once: sync.OnceValues(build)} },
		func(e *onceEntry[V]) (V, error) { return e.once() })
}

// evictOnFailure runs use on m's value for key, storing newV() first when
// the key is absent, and deletes that value again when use errors or panics,
// so the next caller starts from a fresh one rather than a sticky failure.
// It only deletes the value it used, so a replacement another caller stored
// meanwhile survives. Values must be pointers: CompareAndDelete compares them
// with ==.
func evictOnFailure[P comparable, R any](m *sync.Map, key string, newV func() P, use func(P) (R, error)) (R, error) {
	var v P
	if got, ok := m.Load(key); ok {
		v = got.(P) //nolint:forcetypeassert // each map stores one type, only through here
	} else {
		actual, _ := m.LoadOrStore(key, newV())
		v = actual.(P) //nolint:forcetypeassert // each map stores one type, only through here
	}
	defer func() {
		if r := recover(); r != nil {
			m.CompareAndDelete(key, v)
			panic(r)
		}
	}()
	out, err := use(v)
	if err != nil {
		m.CompareAndDelete(key, v)
	}
	return out, err
}
