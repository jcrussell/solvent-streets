package cmdutil

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"text/template"

	"github.com/jcrussell/solvent-streets/pkg/iostreams"

	"github.com/itchyny/gojq"
	"github.com/spf13/cobra"
)

// Exporter writes pre-shaped rows to an IOStreams output. The rows
// argument must already be filtered to the requested JSON fields —
// callers should reach Exporter through WriteRows, which delegates the
// per-row filtering to RowExporter.ExportData. Taking []map[string]any
// rather than any keeps that contract visible at compile time instead
// of deferring it to runtime checks inside each implementation.
type Exporter interface {
	Fields() []string
	Write(ios *iostreams.IOStreams, rows []map[string]any) error
}

// RowExporter emits a filtered map[string]any for the requested JSON
// fields. Each resource row type implements this to define its JSON
// contract explicitly, rather than relying on json.Marshal reflection.
type RowExporter interface {
	ExportData(fields []string) map[string]any
}

// Field is one --json field of row type R: its name and how to read it from
// a row. Get's ok is false for a field that does not apply to the row, which
// is then omitted rather than emitted as a zero sentinel.
type Field[R any] struct {
	Name string
	Get  func(R) (v any, ok bool)
}

// Fields is a row type's --json contract in display order: Names is the
// valid-field list AddJSONFlags takes and Export is the row's ExportData, so
// the two cannot drift apart.
type Fields[R any] []Field[R]

// Always is a field present on every row.
func Always[R any](name string, get func(R) any) Field[R] {
	return Field[R]{name, func(r R) (any, bool) { return get(r), true }}
}

// OmitZero is a field omitted when its value is the zero value (0, "").
func OmitZero[R any, V comparable](name string, get func(R) V) Field[R] {
	return Field[R]{name, func(r R) (any, bool) {
		v := get(r)
		var zero V
		return v, v != zero
	}}
}

// OmitNil is a field read through a pointer: *p, or omitted when p is nil.
func OmitNil[R, V any](name string, get func(R) *V) Field[R] {
	return Field[R]{name, func(r R) (any, bool) {
		if p := get(r); p != nil {
			return *p, true
		}
		return nil, false
	}}
}

// Names is the fields' names in order.
func (fs Fields[R]) Names() []string {
	out := make([]string, len(fs))
	for i, f := range fs {
		out[i] = f.Name
	}
	return out
}

// Export is r's requested fields (RowExporter.ExportData): unknown names and
// fields that do not apply to r are left out.
func (fs Fields[R]) Export(r R, fields []string) map[string]any {
	out := make(map[string]any, len(fields))
	for _, name := range fields {
		for _, f := range fs {
			if f.Name != name {
				continue
			}
			if v, ok := f.Get(r); ok {
				out[name] = v
			}
			break
		}
	}
	return out
}

// WriteRows shapes rows into the []map[string]any form Exporter expects
// and delegates to the exporter's Write. Factored out so the three
// subcommands that call --json don't each repeat the same loop.
func WriteRows[T RowExporter](ios *iostreams.IOStreams, e Exporter, rows []T) error {
	out := make([]map[string]any, len(rows))
	for i, r := range rows {
		out[i] = r.ExportData(e.Fields())
	}
	return e.Write(ios, out)
}

// RowStream writes an Exporter's rows a batch at a time, so a command that
// produces them a city at a time need not hold them all. Its output is
// byte for byte what one Write of every row would print: --json's array is
// opened by the first row and closed by Close, and --template runs once per
// row anyway. --jq takes the whole array as its input, so under --jq the
// rows are held until Close. Nothing is printed before the first row or
// Close, so a command that fails before either prints nothing.
type RowStream struct {
	ios  *iostreams.IOStreams
	e    Exporter
	n    int              // rows printed into --json's array
	held []map[string]any // --jq's rows
}

// NewRowStream is a RowStream through e.
func NewRowStream(ios *iostreams.IOStreams, e Exporter) *RowStream {
	return &RowStream{ios: ios, e: e}
}

// StreamRows writes rows to s, shaped as WriteRows shapes them.
func StreamRows[T RowExporter](s *RowStream, rows []T) error {
	out := make([]map[string]any, len(rows))
	for i, r := range rows {
		out[i] = r.ExportData(s.e.Fields())
	}
	return s.Write(out)
}

// Write prints rows, or under --jq holds them.
func (s *RowStream) Write(rows []map[string]any) error {
	switch s.e.(type) {
	case *jsonExporter:
		for _, row := range rows {
			// MarshalIndent of the whole array indents each element by one
			// level more and starts it on its own line.
			out, err := json.MarshalIndent(row, "  ", "  ")
			if err != nil {
				return fmt.Errorf("marshal JSON: %w", err)
			}
			sep := ",\n  "
			if s.n == 0 {
				sep = "[\n  "
			}
			if _, err := fmt.Fprint(s.ios.Out, sep, string(out)); err != nil {
				return err
			}
			s.n++
		}
		return nil
	case *templateExporter:
		return s.e.Write(s.ios, rows)
	default:
		s.held = append(s.held, rows...)
		return nil
	}
}

// Close ends the output: closes --json's array (an empty one if no row
// came), or runs --jq over every row held.
func (s *RowStream) Close() error {
	switch s.e.(type) {
	case *jsonExporter:
		end := "\n]\n"
		if s.n == 0 {
			end = "[]\n"
		}
		_, err := fmt.Fprint(s.ios.Out, end)
		return err
	case *templateExporter:
		return nil
	default:
		held := s.held
		if held == nil {
			held = []map[string]any{}
		}
		s.held = nil
		return s.e.Write(s.ios, held)
	}
}

// JSONFieldsAnnotation is the cobra annotation key under which AddJSONFlags
// records a command's comma-joined --json field list.
const JSONFieldsAnnotation = "json_fields"

// AddJSONFlags adds --json, --jq, and --template flags to the command.
// When --json is set, creates an exporter stored in *exporter.
// --jq and --template post-process the JSON output and require --json.
// The valid fields are recorded in cmd.Annotations[JSONFieldsAnnotation].
func AddJSONFlags(cmd *cobra.Command, exporter *Exporter, validFields []string) {
	if cmd.Annotations == nil {
		cmd.Annotations = map[string]string{}
	}
	cmd.Annotations[JSONFieldsAnnotation] = strings.Join(validFields, ",")

	var jsonFields string
	var jqExpr string
	var tmplStr string

	cmd.Flags().StringVar(&jsonFields, "json", "", fmt.Sprintf("Output JSON with specified fields (available: %s)", strings.Join(validFields, ",")))
	cmd.Flags().StringVar(&jqExpr, "jq", "", "Filter JSON output using a jq expression (requires --json)")
	cmd.Flags().StringVar(&tmplStr, "template", "", "Format JSON output using a Go template (requires --json)")
	cmd.MarkFlagsMutuallyExclusive("jq", "template")
	_ = cmd.RegisterFlagCompletionFunc("json", jsonFieldCompletion(validFields))
	registerFilterCompletion(cmd)

	oldPreRun := cmd.PreRunE
	cmd.PreRunE = func(cmd *cobra.Command, args []string) error {
		if oldPreRun != nil {
			if err := oldPreRun(cmd, args); err != nil {
				return err
			}
		}
		return buildExporter(jsonFields, jqExpr, tmplStr, validFields, exporter)
	}
}

// jsonFieldCompletion completes a --json field list: the valid fields not yet
// in it, each after the fields already typed ("city,re" offers
// "city,resource_type"), without a trailing space so another ",field" can
// follow.
func jsonFieldCompletion(validFields []string) cobra.CompletionFunc {
	return func(_ *cobra.Command, _ []string, toComplete string) ([]cobra.Completion, cobra.ShellCompDirective) {
		prefix, partial := "", toComplete
		if i := strings.LastIndexByte(toComplete, ','); i >= 0 {
			prefix, partial = toComplete[:i+1], toComplete[i+1:]
		}
		typed := strings.Split(prefix, ",")
		var out []cobra.Completion
		for _, f := range validFields {
			if strings.HasPrefix(f, partial) && !slices.Contains(typed, f) {
				out = append(out, prefix+f)
			}
		}
		return out, cobra.ShellCompDirectiveNoFileComp | cobra.ShellCompDirectiveNoSpace | cobra.ShellCompDirectiveKeepOrder
	}
}

// registerFilterCompletion makes --jq and --template complete nothing: an
// expression is not a file name.
func registerFilterCompletion(cmd *cobra.Command) {
	for _, name := range []string{"jq", "template"} {
		_ = cmd.RegisterFlagCompletionFunc(name, cobra.NoFileCompletions)
	}
}

// filtersNeedJSON rejects --jq or --template given without --json: both
// filter the JSON output, so alone they would silently do nothing.
func filtersNeedJSON(jqExpr, tmplStr string, asJSON bool) error {
	switch {
	case asJSON:
		return nil
	case jqExpr != "":
		return FlagErrorf("--jq requires --json")
	case tmplStr != "":
		return FlagErrorf("--template requires --json")
	}
	return nil
}

func buildExporter(jsonFields, jqExpr, tmplStr string, validFields []string, out *Exporter) error {
	if err := filtersNeedJSON(jqExpr, tmplStr, jsonFields != ""); err != nil {
		return err
	}
	if jsonFields == "" {
		return nil
	}

	fields := strings.Split(jsonFields, ",")
	for i := range fields {
		fields[i] = strings.TrimSpace(fields[i])
		if !slices.Contains(validFields, fields[i]) {
			return UnknownValueErrorf("JSON field", fields[i], validFields)
		}
	}
	base := baseExporter{fields: fields}
	query, tmpl, err := parseFilters(jqExpr, tmplStr)
	if err != nil {
		return err
	}
	switch {
	case query != nil:
		*out = &jqFilterExporter{baseExporter: base, query: query}
	case tmpl != nil:
		*out = &templateExporter{baseExporter: base, tmpl: tmpl}
	default:
		*out = &jsonExporter{baseExporter: base}
	}
	return nil
}

// parseFilters compiles the --jq expression or --template text, whichever is
// set. It runs at build time (PreRunE) so a syntax error surfaces as a
// FlagError (exit 2) before the command body runs, rather than after the
// full compute inside Write (exit 1).
func parseFilters(jqExpr, tmplStr string) (*gojq.Code, *template.Template, error) {
	if jqExpr != "" {
		query, err := gojq.Parse(jqExpr)
		if err != nil {
			return nil, nil, FlagErrorf("invalid jq expression: %w", err)
		}
		// Compile, not just Parse: Parse accepts an undefined function or
		// variable, which would then fail at write time, after the work.
		code, err := gojq.Compile(query)
		if err != nil {
			return nil, nil, FlagErrorf("invalid jq expression: %w", err)
		}
		return code, nil, nil
	}
	if tmplStr != "" {
		tmpl, err := template.New("").Parse(tmplStr)
		if err != nil {
			return nil, nil, FlagErrorf("invalid template: %w", err)
		}
		return nil, tmpl, nil
	}
	return nil, nil, nil
}

// DocumentExporter writes a command's single JSON document (a manifest or a
// report, not a list of rows), applying --jq or --template to the whole
// document. Commands get one from AddDocumentJSONFlags; it is nil when
// --json was not given.
type DocumentExporter struct {
	query *gojq.Code
	tmpl  *template.Template
}

// AddDocumentJSONFlags adds a boolean --json (described by usage) plus --jq
// and --template to a command whose JSON output is one document rather than
// rows, so it takes no field list. When --json is set, PreRunE stores a
// DocumentExporter in *exporter; --jq and --template require --json.
func AddDocumentJSONFlags(cmd *cobra.Command, exporter **DocumentExporter, usage string) {
	var asJSON bool
	var jqExpr string
	var tmplStr string

	cmd.Flags().BoolVar(&asJSON, "json", false, usage)
	cmd.Flags().StringVar(&jqExpr, "jq", "", "Filter JSON output using a jq expression (requires --json)")
	cmd.Flags().StringVar(&tmplStr, "template", "", "Format JSON output using a Go template (requires --json)")
	cmd.MarkFlagsMutuallyExclusive("jq", "template")
	registerFilterCompletion(cmd)

	oldPreRun := cmd.PreRunE
	cmd.PreRunE = func(cmd *cobra.Command, args []string) error {
		if oldPreRun != nil {
			if err := oldPreRun(cmd, args); err != nil {
				return err
			}
		}
		if err := filtersNeedJSON(jqExpr, tmplStr, asJSON); err != nil {
			return err
		}
		if !asJSON {
			*exporter = nil
			return nil
		}
		query, tmpl, err := parseFilters(jqExpr, tmplStr)
		if err != nil {
			return err
		}
		*exporter = &DocumentExporter{query: query, tmpl: tmpl}
		return nil
	}
}

// Write prints doc as indented JSON, or each jq result, or the template
// executed once over the whole document. --jq and --template see exactly
// what --json prints (see normalizeRows).
func (e *DocumentExporter) Write(ios *iostreams.IOStreams, doc any) error {
	if e.query == nil && e.tmpl == nil {
		out, err := json.MarshalIndent(doc, "", "  ")
		if err != nil {
			return fmt.Errorf("marshal JSON: %w", err)
		}
		_, err = fmt.Fprintln(ios.Out, string(out))
		return err
	}
	generic, err := normalizeJSON[any](doc)
	if err != nil {
		return err
	}
	if e.tmpl != nil {
		if err := e.tmpl.Execute(ios.Out, generic); err != nil {
			return fmt.Errorf("template error: %w", err)
		}
		_, err := fmt.Fprintln(ios.Out)
		return err
	}
	return writeJQ(ios, e.query, generic)
}

// baseExporter holds the shared fields slice for all exporter types.
type baseExporter struct {
	fields []string
}

func (e *baseExporter) Fields() []string {
	return e.fields
}

var (
	_ Exporter = (*jsonExporter)(nil)
	_ Exporter = (*jqFilterExporter)(nil)
	_ Exporter = (*templateExporter)(nil)
)

type jsonExporter struct {
	baseExporter
}

func (e *jsonExporter) Write(ios *iostreams.IOStreams, rows []map[string]any) error {
	out, err := json.MarshalIndent(rows, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal JSON: %w", err)
	}
	_, err = fmt.Fprintln(ios.Out, string(out))
	return err
}

// jqFilterExporter applies a jq expression to the JSON output. The query
// is precompiled in buildExporter so parse errors surface early as a
// FlagError rather than after the command body runs.
type jqFilterExporter struct {
	baseExporter
	query *gojq.Code
}

func (e *jqFilterExporter) Write(ios *iostreams.IOStreams, rows []map[string]any) error {
	generic, err := normalizeRows(rows)
	if err != nil {
		return err
	}
	return writeJQ(ios, e.query, generic)
}

// writeJQ runs query over input and prints each result as indented JSON.
func writeJQ(ios *iostreams.IOStreams, query *gojq.Code, input any) error {
	iter := query.Run(input)
	for {
		v, ok := iter.Next()
		if !ok {
			break
		}
		if err, isErr := v.(error); isErr {
			return fmt.Errorf("jq error: %w", err)
		}
		out, err := json.MarshalIndent(v, "", "  ")
		if err != nil {
			return err
		}
		fmt.Fprintln(ios.Out, string(out))
	}
	return nil
}

// templateExporter applies a Go template to the JSON output. The template
// is precompiled in buildExporter so parse errors surface early as a
// FlagError rather than after the command body runs.
type templateExporter struct {
	baseExporter
	tmpl *template.Template
}

func (e *templateExporter) Write(ios *iostreams.IOStreams, rows []map[string]any) error {
	generic, err := normalizeRows(rows)
	if err != nil {
		return err
	}
	for _, item := range generic {
		if err := e.tmpl.Execute(ios.Out, item); err != nil {
			return fmt.Errorf("template error: %w", err)
		}
		fmt.Fprintln(ios.Out)
	}
	return nil
}

// normalizeRows round-trips rows through encoding/json so --jq and
// --template see exactly what --json prints: nested structs become maps
// keyed by their json tags, named string types become plain strings, and
// numbers become json.Number (which gojq accepts and templates print with
// their JSON spelling, so 1500000 does not render as 1.5e+06). The result
// is a []any of map[string]any, the shapes gojq evaluates.
func normalizeRows(rows []map[string]any) ([]any, error) {
	return normalizeJSON[[]any](rows)
}

// normalizeJSON round-trips v through encoding/json into T (see
// normalizeRows for why).
func normalizeJSON[T any](v any) (T, error) {
	var out T
	raw, err := json.Marshal(v)
	if err != nil {
		return out, fmt.Errorf("marshal JSON: %w", err)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&out); err != nil {
		return out, fmt.Errorf("normalize JSON: %w", err)
	}
	return out, nil
}
