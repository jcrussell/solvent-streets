package cmdutil

import (
	"context"

	"github.com/jcrussell/solvent-streets/internal/config"
	"github.com/jcrussell/solvent-streets/internal/db"
)

// CityScope is the part of a Factory that a per-city command reads: the
// config, the city it runs for and that city's store. Per-city Options embed
// it, and a ForEachCity callback refills it from the city's Factory with
// Factory.CityScope.
type CityScope struct {
	Config      func() (*config.Config, error)
	CurrentCity func() (*config.CityConfig, error)
	CityDB      func(context.Context) (db.Store, error)
}

// CityScope returns f's config, current city and city store accessors.
func (f *Factory) CityScope() CityScope {
	return CityScope{Config: f.Config, CurrentCity: f.CurrentCity, CityDB: f.CityDB}
}

// ReadCityScope is CityScope with the store a command that only reads uses
// (ReadCityDB), which writes nothing.
func (f *Factory) ReadCityScope() CityScope {
	return CityScope{Config: f.Config, CurrentCity: f.CurrentCity, CityDB: f.ReadCityDB}
}

// Load resolves the config, the city and the city's store, in that order,
// and stops at the first error.
func (s CityScope) Load(ctx context.Context) (*config.Config, *config.CityConfig, db.Store, error) {
	cfg, err := s.Config()
	if err != nil {
		return nil, nil, nil, err
	}
	city, err := s.CurrentCity()
	if err != nil {
		return nil, nil, nil, err
	}
	store, err := s.CityDB(ctx)
	if err != nil {
		return nil, nil, nil, err
	}
	return cfg, city, store, nil
}
