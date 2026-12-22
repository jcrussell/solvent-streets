package cmdutil

import (
	"context"
	"fmt"

	"github.com/jcrussell/solvent-streets/internal/config"
	"github.com/jcrussell/solvent-streets/internal/db"
	exportpkg "github.com/jcrussell/solvent-streets/internal/export"
	"github.com/jcrussell/solvent-streets/internal/units"
)

// Site is the part of a Factory that `pvmt export` and `pvmt serve` publish
// from. Their Options embed it, and Factory.Site fills it.
type Site struct {
	RootDB func(context.Context) (*db.RootStore, error)
	Config func() (*config.Config, error)
	Cities func() ([]config.CityConfig, error)
	// UnitSystem is the display unit system the site opens in: --units, else
	// the config's (Factory.UnitSystem).
	UnitSystem func() units.System
}

// Site returns f's accessors for publishing a site.
func (f *Factory) Site() Site {
	return Site{RootDB: f.RootDB, Config: f.Config, Cities: f.Cities, UnitSystem: f.UnitSystem}
}

// Load is how `pvmt export` and `pvmt serve` start: the config, the root
// database, snapshot (when set) checked against it, and one entry per
// selected city, not yet pinned.
func (s Site) Load(ctx context.Context, snapshot string) (*config.Config, []exportpkg.CityEntry, error) {
	cfg, err := s.Config()
	if err != nil {
		return nil, nil, err
	}
	rootDB, err := s.RootDB(ctx)
	if err != nil {
		return nil, nil, err
	}
	if snapshot != "" {
		if _, err := LookupSnapshot(ctx, rootDB, snapshot); err != nil {
			return nil, nil, err
		}
	}
	cities, err := s.Cities()
	if err != nil {
		return nil, nil, fmt.Errorf("cities: %w", err)
	}
	entries, err := exportpkg.BuildCityEntries(ctx, rootDB, cfg, cities)
	if err != nil {
		return nil, nil, err
	}
	return cfg, entries, nil
}
