package root

import (
	"errors"
	"log/slog"
	"os"
	"strings"

	"github.com/jcrussell/solvent-streets/internal/build"
	"github.com/jcrussell/solvent-streets/internal/config"
	"github.com/jcrussell/solvent-streets/internal/logs"
	"github.com/jcrussell/solvent-streets/internal/units"
	"github.com/jcrussell/solvent-streets/pkg/cmd/all"
	"github.com/jcrussell/solvent-streets/pkg/cmd/attributes"
	cachecmd "github.com/jcrussell/solvent-streets/pkg/cmd/cache"
	censuscmd "github.com/jcrussell/solvent-streets/pkg/cmd/census"
	"github.com/jcrussell/solvent-streets/pkg/cmd/checksite"
	"github.com/jcrussell/solvent-streets/pkg/cmd/cities"
	configcmd "github.com/jcrussell/solvent-streets/pkg/cmd/config"
	"github.com/jcrussell/solvent-streets/pkg/cmd/export"
	forecastcmd "github.com/jcrussell/solvent-streets/pkg/cmd/forecast"
	"github.com/jcrussell/solvent-streets/pkg/cmd/gc"
	"github.com/jcrussell/solvent-streets/pkg/cmd/helptopic"
	"github.com/jcrussell/solvent-streets/pkg/cmd/parking"
	"github.com/jcrussell/solvent-streets/pkg/cmd/roads"
	"github.com/jcrussell/solvent-streets/pkg/cmd/serve"
	servicescmd "github.com/jcrussell/solvent-streets/pkg/cmd/services"
	"github.com/jcrussell/solvent-streets/pkg/cmd/sidewalks"
	"github.com/jcrussell/solvent-streets/pkg/cmd/snapshots"
	"github.com/jcrussell/solvent-streets/pkg/cmd/status"
	"github.com/jcrussell/solvent-streets/pkg/cmd/validate"
	"github.com/jcrussell/solvent-streets/pkg/cmd/version"
	"github.com/jcrussell/solvent-streets/pkg/cmd/widths"
	"github.com/jcrussell/solvent-streets/pkg/cmdutil"

	"github.com/spf13/cobra"
)

// middleware applies cross-cutting setup once per invocation. Called from
// root.PersistentPreRunE after flag parsing, before any subcommand RunE.
// Not suitable for anything that subcommand Options snapshot from the
// Factory at NewCmdXxx time — those bindings must be in place before
// addSubcommands runs (see wireUnitSystem).
type middleware func(root *cobra.Command, f *cmdutil.Factory) error

// Nothing here may dereference f.Config: the chain runs for every non-exempt
// command, so a config-reading middleware would make config discovery eager
// for all of them and break the "commands that never touch the
// config pay nothing" contract (see configFactory). The config's own load
// warnings are emitted from the lazy Config closure in pkg/cmd/factory for
// exactly that reason.
var middlewares = []middleware{
	warnInvalidEnv,
}

// warnInvalidEnv emits a one-line stderr warning for each PVMT_* env var set
// to a value that is dropped. The config resolvers fall through on invalid
// input, which is safe but gives the user no signal their env was ignored;
// this middleware is the signal. Which values those are is config's to say
// (config.EnvProblems, computed by the functions that apply the overrides), so
// a warning implies the env will be ignored and silence implies it will be
// honored. The log-level variables are the ones read here rather than by config.
func warnInvalidEnv(_ *cobra.Command, f *cmdutil.Factory) error {
	ios := f.IOStreams
	if ios == nil {
		return errors.New("warnInvalidEnv: factory has nil IOStreams")
	}
	warnf := func(format string, args ...any) {
		cmdutil.Warnf(ios, format+"; falling back to config/default", args...)
	}
	for _, p := range config.EnvProblems() {
		warnf("%s=%q %s", p.Variable, p.Value, p.Reason)
	}
	if name, v := logLevelEnv(); v != "" {
		if _, valid := cmdutil.ParseLogLevel(v); !valid {
			warnf("%s=%q is not a valid log level (debug|info|warn|error)", name, v)
		}
	}
	return nil
}

// The log-level variables. EnvLogLevel matches the --log-level flag;
// EnvLogLevelShort is its accepted short spelling.
const (
	EnvLogLevel      = "PVMT_LOG_LEVEL"
	EnvLogLevelShort = "PVMT_LOG"
)

// logLevelEnv returns the log-level variable in force and its value:
// PVMT_LOG_LEVEL when set and non-empty, else PVMT_LOG. The value is "" when
// neither is set.
func logLevelEnv() (name, value string) {
	if v := os.Getenv(EnvLogLevel); v != "" {
		return EnvLogLevel, v
	}
	return EnvLogLevelShort, os.Getenv(EnvLogLevelShort)
}

// (display.units needs no warning here: Config.validate hard-rejects an
// unknown value at load time. PVMT_UNITS, which is
// soft-defaulted rather than validated, is covered by warnInvalidEnv.)

func NewCmdRoot(f *cmdutil.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:           "pvmt",
		Short:         "Ingest pavement data, compute coverage and forecast cost",
		Long:          "pvmt ingests pavement (roads, parking lots, sidewalks) from OpenStreetMap and ArcGIS, fire stations from OpenStreetMap and 2020 Census blocks from TIGERweb; computes per-hex paved area, fire response coverage and population; forecasts maintenance cost; and exports or serves the results as a MapLibre dashboard.",
		SilenceErrors: true,
		SilenceUsage:  true,
		Version:       build.Current().Short(),
	}
	cmd.SetVersionTemplate("pvmt {{.Version}}\n")

	// Wrap pflag's flag-parse errors as *FlagError so the top-level runner
	// maps them to exit code 2. Without this, "unknown flag" / "missing
	// argument" come back as plain errors and exit 1, indistinguishable
	// from runtime failures. Pairs with SilenceErrors=true above: the
	// runner owns formatting.
	cmd.SetFlagErrorFunc(func(_ *cobra.Command, err error) error {
		return &cmdutil.FlagError{Err: err}
	})

	cmdutil.AddCityOverride(cmd, f)
	var unitSystem cmdutil.UnitSystem
	cmd.PersistentFlags().Var(&unitSystem, "units", "Display units: metric or imperial (overrides config)")
	_ = cmd.RegisterFlagCompletionFunc("units", cmdutil.UnitSystemCompletion())

	var verbose int
	var logLevel cmdutil.LogLevel
	cmd.PersistentFlags().CountVarP(&verbose, "verbose", "v", "Increase log verbosity (-v=info, -vv=debug)")
	cmd.PersistentFlags().Var(&logLevel, "log-level", "Set the log level (debug|info|warn|error); overrides -v")
	_ = cmd.RegisterFlagCompletionFunc("log-level", cmdutil.LogLevelCompletion())

	// Must run before addSubcommands: subcommands snapshot f.UnitSystem
	// into their Options structs at construction time, and Go function
	// values are copied, not reference-tracked — so the flag-aware
	// closure must replace the factory default before the snapshot.
	wireUnitSystem(cmd, f)

	cmd.PersistentPreRunE = func(c *cobra.Command, args []string) error {
		if skipMiddleware(c) {
			return nil
		}
		applyLogLevel(f, verbose, &logLevel)
		c.SetContext(logs.WithLogger(c.Context(), f.Logger.With("cmd", c.CommandPath())))
		// Install the per-invocation context so lazily-built factory closures
		// (e.g. CityDB) can honor cancellation instead of falling back to
		// context.Background(). Carries the logger + signal ctx.
		f.SetRequestContext(c.Context())
		for _, m := range middlewares {
			if err := m(cmd, f); err != nil {
				return err
			}
		}
		return nil
	}

	// Route cobra's own output (help, usage, completion scripts) through the
	// factory's streams rather than its os.Stdout/os.Stderr defaults, so
	// tests can capture it and the one-entry-point rule holds for cobra too.
	cmd.SetOut(f.IOStreams.Out)
	cmd.SetErr(f.IOStreams.ErrOut)

	addCommandGroups(cmd)
	addSubcommands(cmd, f)
	cmdutil.DefaultNoFileCompletion(cmd)
	refuseUnknownHelpTopics(cmd)
	reflowHelp(cmd)

	return cmd
}

// reflowHelp wraps the Long of cmd and of every command under it to
// cmdutil.HelpWidth. It runs once over the finished tree, so no command
// wraps its own help and a phrase substituted into a Long cannot push a
// line over the width.
func reflowHelp(cmd *cobra.Command) {
	cmd.Long = cmdutil.Reflow(cmd.Long, cmdutil.HelpWidth)
	for _, c := range cmd.Commands() {
		reflowHelp(c)
	}
}

// completionCmdName is the name cobra gives the completion command it adds.
const completionCmdName = "completion"

// RefuseUnknownShells makes `pvmt completion <typo>` a usage error (exit 2).
// Cobra adds the completion command lazily, as a parent with no RunE, so
// without this a typo'd shell prints its help and exits 0: cmdutil.MarkGroup
// cannot cover a command added that late. Call it right
// before Execute, once the command's output is final: cobra's completion
// subcommands write to the output root had when the command was added.
func RefuseUnknownShells(root *cobra.Command) {
	root.InitDefaultCompletionCmd()
	for _, c := range root.Commands() {
		if c.Name() == completionCmdName {
			cmdutil.MarkGroup(c)
		}
	}
}

// refuseUnknownHelpTopics makes `pvmt help <typo>` a usage error (exit 2)
// while leaving cobra's help text and completion untouched. Cobra's help
// command reports an unknown topic only by printing to stdout with a nil
// error, so without this `pvmt help biuld` would exit 0. A topic is unknown when Find
// fails (`help biuld`) or stops at a group with arguments left over
// (`help cache biuld`). Leftovers after a leaf are that command's own
// positional arguments (`help snapshots delete 5`), so its help is shown.
//
// The root itself deliberately stays non-runnable with no Args: cobra's
// legacy arg check then rejects `pvmt biuld` with a "Did you mean"
// suggestion, which an explicit NoArgs would drop.
func refuseUnknownHelpTopics(root *cobra.Command) {
	root.InitDefaultHelpCmd()
	help, _, err := root.Find([]string{"help"})
	if err != nil || help == root || help.Run == nil {
		return // TestRun_TyposExitTwo notices
	}
	show := help.Run
	help.Run = nil
	help.RunE = func(c *cobra.Command, args []string) error {
		if target, rest, ferr := c.Root().Find(args); ferr != nil || (len(rest) > 0 && target.HasSubCommands()) {
			return cmdutil.FlagErrorf("unknown help topic %q", strings.Join(args, " "))
		}
		show(c, args)
		return nil
	}
}

// applyLogLevel implements the log-level precedence ladder:
//
//	--log-level   (explicit; wins when set)
//	-v / -vv      (Info / Debug; loses to --log-level)
//	PVMT_LOG_LEVEL / PVMT_LOG  (env; loses to both flags, beats the default)
//	default       (Warn)
//
// Direction is deliberately opposite to config's env > file > default:
// logging verbosity is per-invocation, so a -vv on the command line must
// not be silenced by a stale PVMT_LOG_LEVEL=warn in the environment.
//
// The flag path is strict (validated at parse time by cmdutil.LogLevel), but
// the env path is lenient: an unparseable value silently lands on Warn
// rather than failing the invocation, matching the other PVMT_ env vars.
func applyLogLevel(f *cmdutil.Factory, verbose int, logLevel *cmdutil.LogLevel) {
	if f == nil || f.LogLevel == nil {
		return
	}
	switch {
	case logLevel.IsSet():
		f.LogLevel.Set(logLevel.Level())
	case verbose >= 2:
		f.LogLevel.Set(slog.LevelDebug)
	case verbose == 1:
		f.LogLevel.Set(slog.LevelInfo)
	default:
		if _, v := logLevelEnv(); v != "" {
			level, _ := cmdutil.ParseLogLevel(v)
			f.LogLevel.Set(level)
		}
	}
}

func skipMiddleware(c *cobra.Command) bool {
	switch c.Name() {
	case "help", completionCmdName, "version":
		return true
	}
	if strings.HasPrefix(c.Name(), "__complete") {
		return true
	}
	if p := c.Parent(); p != nil && p.Name() == completionCmdName {
		return true
	}
	return false
}

// wireUnitSystem makes f.UnitSystem honor --units, falling back to the
// config's unit system.
func wireUnitSystem(root *cobra.Command, f *cmdutil.Factory) {
	f.UnitSystem = func() units.System {
		if fl := root.PersistentFlags().Lookup("units"); fl != nil && fl.Changed {
			return units.ParseSystem(fl.Value.String())
		}
		return cmdutil.ConfigUnitSystem(f.Config)
	}
}

const (
	groupResource    = "resource"
	groupPublish     = "publish"
	groupAnalysis    = "analysis"
	groupMaintenance = "maintenance"
	groupInfo        = "info"
)

func addCommandGroups(cmd *cobra.Command) {
	cmd.AddGroup(&cobra.Group{ID: groupResource, Title: "Resource commands:"})
	cmd.AddGroup(&cobra.Group{ID: groupPublish, Title: "Publish commands:"})
	cmd.AddGroup(&cobra.Group{ID: groupAnalysis, Title: "Analysis commands:"})
	cmd.AddGroup(&cobra.Group{ID: groupMaintenance, Title: "Maintenance commands:"})
	cmd.AddGroup(&cobra.Group{ID: groupInfo, Title: "Info commands:"})
}

func addGroupedCommand(cmd *cobra.Command, sub *cobra.Command, group string) {
	sub.GroupID = group
	cmd.AddCommand(sub)
}

func addSubcommands(cmd *cobra.Command, f *cmdutil.Factory) {
	addGroupedCommand(cmd, roads.NewCmdRoads(f), groupResource)
	addGroupedCommand(cmd, parking.NewCmdParking(f), groupResource)
	addGroupedCommand(cmd, sidewalks.NewCmdSidewalks(f), groupResource)
	addGroupedCommand(cmd, servicescmd.NewCmdServices(f), groupResource)
	addGroupedCommand(cmd, censuscmd.NewCmdCensus(f), groupResource)
	addGroupedCommand(cmd, all.NewCmdAll(f), groupResource)
	addGroupedCommand(cmd, attributes.NewCmdAttributes(f), groupResource)
	addGroupedCommand(cmd, widths.NewCmdWidths(f), groupResource)

	addGroupedCommand(cmd, snapshots.NewCmdSnapshots(f), groupPublish)
	addGroupedCommand(cmd, export.NewCmdExport(f, nil), groupPublish)
	addGroupedCommand(cmd, serve.NewCmdServe(f, nil), groupPublish)
	addGroupedCommand(cmd, checksite.NewCmdCheckSite(f, nil), groupPublish)

	addGroupedCommand(cmd, forecastcmd.NewCmdForecast(f, nil), groupAnalysis)
	addGroupedCommand(cmd, validate.NewCmdValidate(f, nil), groupAnalysis)

	addGroupedCommand(cmd, status.NewCmdStatus(f, nil, nil), groupInfo)
	addGroupedCommand(cmd, cities.NewCmdCities(f, nil), groupInfo)
	addGroupedCommand(cmd, gc.NewCmdGC(f, nil), groupMaintenance)
	addGroupedCommand(cmd, cachecmd.NewCmdCache(f), groupMaintenance)
	addGroupedCommand(cmd, configcmd.NewCmdConfig(f), groupInfo)
	addGroupedCommand(cmd, version.NewCmdVersion(f, nil), groupInfo)

	// The docs pages, as help topics. They are embedded and parsed at
	// startup; helptopic's tests hold that this cannot fail.
	if topics, err := helptopic.Commands(f.IOStreams); err == nil {
		cmd.AddCommand(topics...)
	}
}
