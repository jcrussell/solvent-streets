//go:build integration

package resource_test

import (
	"testing"

	"github.com/jcrussell/solvent-streets/internal/corpustest"
)

func TestMain(m *testing.M) { corpustest.Main(m) }
