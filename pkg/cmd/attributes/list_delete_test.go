package attributes

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/jcrussell/solvent-streets/pkg/cmd/cmdtest"
	"github.com/jcrussell/solvent-streets/pkg/cmd/prompt"
	"github.com/jcrussell/solvent-streets/pkg/cmdutil"

	"github.com/spf13/cobra"
)

func (fx *fixture) importWidths(t *testing.T, csv string) {
	t.Helper()
	if err := fx.run("import", "width", writeCSV(t, csv), "--source", "s", "--observed", "2024-05-15"); err != nil {
		t.Fatalf("import: %v\n%s", err, fx.Stderr)
	}
}

func TestList(t *testing.T) {
	fx := newFixture(t)
	// Nothing stored is no result (exit 3), as for the other lists.
	if err := fx.run("list"); !errors.Is(err, cmdutil.ErrNoResults) {
		t.Errorf("nothing stored: error %v, want ErrNoResults", err)
	}
	if fx.Stdout.Len() != 0 || !strings.Contains(fx.Stderr.String(), "no attributes stored for Test City") ||
		!strings.Contains(fx.Stderr.String(), "attributes import") {
		t.Errorf("nothing stored: stdout %q, stderr %q", fx.Stdout, fx.Stderr)
	}
	if err := fx.run("list", "--json", "city,value_count"); !errors.Is(err, cmdutil.ErrNoResults) {
		t.Errorf("nothing stored, --json: error %v, want ErrNoResults", err)
	}

	fx.importWidths(t, "id,width,observed,represents\nw1,9,2023-04-01,250\nw2,10,,\ngone,8,,\n")
	if err := fx.run("list"); err != nil {
		t.Fatal(err)
	}
	if out := fx.Stdout.String(); !strings.Contains(out, "test-city  roads width  3 values, 2 on stored features, 1 with represents  observed 2023-04-01 to 2024-05-15") {
		t.Errorf("list: %q", out)
	}
	if err := fx.run("list", "--json", strings.Join(listFields.Names(), ",")); err != nil {
		t.Fatal(err)
	}
	var rows []map[string]any
	if err := json.Unmarshal(fx.Stdout.Bytes(), &rows); err != nil || len(rows) != 1 {
		t.Fatalf("--json: %v, %s", err, fx.Stdout)
	}
	want := map[string]any{"city": "test-city", "resource_type": "roads", "attribute": "width", "value_count": 3.0,
		"matched_count": 2.0, "represents_count": 1.0, "observed_from_date": "2023-04-01", "observed_to_date": "2024-05-15"}
	for k, v := range want {
		if rows[0][k] != v {
			t.Errorf("%s = %v, want %v", k, rows[0][k], v)
		}
	}
	if at, _ := rows[0]["imported_at"].(string); !strings.HasSuffix(at, "Z") {
		t.Errorf("imported_at = %v, want an RFC 3339 UTC time", rows[0]["imported_at"])
	}
}

func TestDelete(t *testing.T) {
	fx := newFixture(t)
	if err := fx.run("delete", "width", "--yes"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(fx.Stdout.String(), "Test City has no roads width values stored") {
		t.Errorf("nothing stored: %q", fx.Stdout)
	}

	fx.importWidths(t, "id,width\nw1,9\nw2,10\n")
	if err := fx.run("delete", "width", "--dry-run"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(fx.Stdout.String(), "would delete 2 roads width values of Test City") || len(fx.widths(t)) != 2 {
		t.Errorf("dry run: %q, stored %v", fx.Stdout, fx.widths(t))
	}

	// Off a TTY without --yes it refuses, as a usage error.
	err := fx.run("delete", "width")
	if _, ok := errors.AsType[*cmdutil.FlagError](err); !ok || len(fx.widths(t)) != 2 {
		t.Errorf("no --yes off a TTY: error %v, stored %v", err, fx.widths(t))
	}
	// On a TTY a "no" cancels.
	fx.F.IOStreams.SetStdinTTY(true)
	fx.F.Prompter = &prompt.Stub{Confirms: []bool{false}}
	if err := fx.run("delete", "width"); !errors.Is(err, cmdutil.ErrCancel) || len(fx.widths(t)) != 2 {
		t.Errorf("declined: error %v, stored %v", err, fx.widths(t))
	}
	fx.F.Prompter = &prompt.Stub{Confirms: []bool{true}}
	if err := fx.run("delete", "width", "--json"); err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(fx.Stdout.Bytes(), &doc); err != nil {
		t.Fatalf("--json: %v\n%s", err, fx.Stdout)
	}
	if doc["deleted"] != true || doc["value_count"] != 2.0 || len(fx.widths(t)) != 0 {
		t.Errorf("confirmed: %v, stored %v", doc, fx.widths(t))
	}
	if !strings.Contains(fx.Stderr.String(), "'pvmt --city test-city all compute'") {
		t.Errorf("stderr lacks the compute hint: %q", fx.Stderr)
	}
	if digests, _ := fx.Store.InputDigests(context.Background(), "attr:roads:width"); digests["attr:roads:width"] != "" {
		t.Errorf("the width input still has a digest after the delete: %v", digests)
	}

	if err := fx.run("delete", "pci", "--yes"); err == nil || !strings.Contains(err.Error(), `unknown roads attribute "pci"`) {
		t.Errorf("unknown attribute: %v", err)
	}
}

// TestNewCmdListDelete_RunFInjection: list hands runF the city's store and
// city, and delete's positional argument is the attribute, on roads unless
// told otherwise.
func TestNewCmdListDelete_RunFInjection(t *testing.T) {
	fx := newFixture(t)
	list, err := cmdtest.Capture(func(runF func(context.Context, *ListOptions) error) *cobra.Command {
		return NewCmdList(fx.F, runF)
	})
	if err != nil || list == nil || list.CityDB == nil || list.CurrentCity == nil {
		t.Errorf("list runF: %v, options %+v", err, list)
	}
	del, err := cmdtest.Capture(func(runF func(context.Context, *DeleteOptions) error) *cobra.Command {
		return NewCmdDelete(fx.F, runF)
	}, "width", "--yes")
	if err != nil || del == nil || del.Attribute != "width" || del.Resource != "roads" {
		t.Errorf("delete runF: %v, options %+v", err, del)
	}
}
