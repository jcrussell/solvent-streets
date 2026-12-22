// Package services implements `pvmt services`: facility ingest, response-time
// coverage compute, status and list for a service (fire stations first), built on
// the same resource command group as roads/parking/sidewalks.
package services

import (
	"context"
	"strings"

	"github.com/jcrussell/solvent-streets/internal/resource"
	"github.com/jcrussell/solvent-streets/internal/services"
	"github.com/jcrussell/solvent-streets/pkg/cmd/resourcecmd"
	"github.com/jcrussell/solvent-streets/pkg/cmdutil"

	"github.com/spf13/cobra"
)

// NewCmdServices builds the `services` group. --service (default fire) is a
// persistent flag; the facility Source the subcommands share is resolved
// from it before each subcommand runs, so one group serves every registered
// service without re-parsing flags through nested commands.
func NewCmdServices(f *cmdutil.Factory) *cobra.Command {
	fac := &resource.Facility{Service: services.DefaultService}
	if spec, ok := services.Lookup(services.DefaultService); ok {
		fac.Selectors = spec.OSMSelector
	}
	var service string
	cmd := resourcecmd.New(f, fac, resourcecmd.Spec{
		Use:   "services",
		Noun:  "service facilities",
		Short: "Ingest service facilities and compute response coverage",
		Long: `Ingest the facilities of a public service (fire stations, from
OpenStreetMap), compute how long that service takes to reach each hex over
the road network, and view status. The coverage lands as a per-hex metric
(fire_response_s) that the dashboard offers under "Color by".

fire is the one registered service. [[services]] in pvmt.toml overrides its
turnout and threshold, and [[cities.facilities]] adds hand-placed stations:
` + cmdutil.HelpTopic("configuration", "services") + ``,
		Example: `  # Pull fire stations from OpenStreetMap for every configured city
  pvmt services ingest

  # Route from every station and store per-hex response seconds
  pvmt services compute

  # Show station counts and last ingest
  pvmt services status

  # List the stations compute routes from
  pvmt services list`,
		Compute: func(f *cmdutil.Factory, _ resource.Source) *cobra.Command {
			return NewCmdCompute(f, &service, nil)
		},
	})
	cmd.AddCommand(NewCmdList(f, &service, nil))
	cmd.PersistentFlags().StringVar(&service, "service", services.DefaultService,
		"Service to act on ("+strings.Join(services.Names(), "|")+")")
	cmdutil.MustRegisterFlagCompletion(cmd, "service", func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
		return services.Names(), cobra.ShellCompDirectiveNoFileComp
	})
	// Resolve --service into the shared Facility before any subcommand runs.
	// Wrapping each RunE (rather than a PersistentPreRunE here) keeps the root
	// command's own PersistentPreRunE middleware in force — cobra runs only the
	// nearest persistent hook.
	for _, sub := range cmd.Commands() {
		orig := sub.RunE
		if orig == nil {
			continue
		}
		sub.RunE = func(c *cobra.Command, args []string) error {
			spec, err := lookupService(service)
			if err != nil {
				return err
			}
			fac.Service = spec.Name
			fac.Selectors = spec.OSMSelector
			return orig(c, args)
		}
	}
	return cmd
}

// lookupService resolves a --service value, mapping an unknown name to a
// flag error (exit 2) that lists the registered services.
func lookupService(name string) (services.Spec, error) {
	spec, ok := services.Lookup(name)
	if !ok {
		return services.Spec{}, cmdutil.UnknownValueErrorf("service", name, services.Names())
	}
	return spec, nil
}

// facilitySource is the Source facility ingest and status run against for a
// service.
func facilitySource(spec services.Spec) *resource.Facility {
	return &resource.Facility{Service: spec.Name, Selectors: spec.OSMSelector}
}

// RunIngestForCity ingests a service's facilities against the city-scoped
// factory cf — `pvmt all ingest` calls it in-process after the pavement
// resources, the same way it calls ingest.RunResourceForCity.
func RunIngestForCity(ctx context.Context, cf *cmdutil.Factory, service string) error {
	spec, err := lookupService(service)
	if err != nil {
		return err
	}
	return ingestRunResourceForCity(ctx, cf, facilitySource(spec))
}
