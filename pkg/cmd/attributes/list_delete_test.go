package attributes

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/jcrussell/solvent-streets/pkg/cmd/prompt"
	"github.com/jcrussell/solvent-streets/pkg/cmdutil"
)

func (fx *fixture) importWidths(t *testing.T, csv string) {
	t.Helper()
	if err := fx.run("import", "width", writeCSV(t, csv), "--source", "s", "--observed", "2024-05-15"); err != nil {
		t.Fatalf("import: %v\n%s", err, fx.stderr)
	}
}

func TestList(t *testing.T) {
	fx := newFixture(t)
	if err := fx.run("list"); err != nil {
		t.Fatal(err)
	}
	if fx.stdout.Len() != 0 || !strings.Contains(fx.stderr.String(), "Test City has no attributes stored") {
		t.Errorf("nothing stored: stdout %q, stderr %q", fx.stdout, fx.stderr)
	}
	if err := fx.run("list", "--json", "city,value_count"); err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(fx.stdout.String()); got != "" && got != "[]" && got != "null" {
		t.Errorf("nothing stored, --json: %q", got)
	}

	fx.importWidths(t, "id,width,observed,represents\nw1,9,2023-04-01,250\nw2,10,,\ngone,8,,\n")
	if err := fx.run("list"); err != nil {
		t.Fatal(err)
	}
	if out := fx.stdout.String(); !strings.Contains(out, "test-city  roads width  3 values, 2 on stored features, 1 with represents  observed 2023-04-01 to 2024-05-15") {
		t.Errorf("list: %q", out)
	}
	if err := fx.run("list", "--json", strings.Join(listFields.Names(), ",")); err != nil {
		t.Fatal(err)
	}
	var rows []map[string]any
	if err := json.Unmarshal(fx.stdout.Bytes(), &rows); err != nil || len(rows) != 1 {
		t.Fatalf("--json: %v, %s", err, fx.stdout)
	}
	want := map[string]any{"city": "test-city", "resource_type": "roads", "attribute": "width", "value_count": 3.0,
		"matched_count": 2.0, "represents_count": 1.0, "first_observed_date": "2023-04-01", "last_observed_date": "2024-05-15"}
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
	if !strings.Contains(fx.stdout.String(), "Test City has no roads width values stored") {
		t.Errorf("nothing stored: %q", fx.stdout)
	}

	fx.importWidths(t, "id,width\nw1,9\nw2,10\n")
	if err := fx.run("delete", "width", "--dry-run"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(fx.stdout.String(), "would delete 2 roads width values of Test City") || len(fx.widths(t)) != 2 {
		t.Errorf("dry run: %q, stored %v", fx.stdout, fx.widths(t))
	}

	// Off a TTY without --yes it refuses, as a usage error.
	err := fx.run("delete", "width")
	if _, ok := errors.AsType[*cmdutil.FlagError](err); !ok || len(fx.widths(t)) != 2 {
		t.Errorf("no --yes off a TTY: error %v, stored %v", err, fx.widths(t))
	}
	// On a TTY a "no" cancels.
	fx.f.IOStreams.SetStdinTTY(true)
	fx.f.Prompter = &prompt.Stub{Confirms: []bool{false}}
	if err := fx.run("delete", "width"); !errors.Is(err, cmdutil.ErrCancel) || len(fx.widths(t)) != 2 {
		t.Errorf("declined: error %v, stored %v", err, fx.widths(t))
	}
	fx.f.Prompter = &prompt.Stub{Confirms: []bool{true}}
	if err := fx.run("delete", "width", "--json"); err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(fx.stdout.Bytes(), &doc); err != nil {
		t.Fatalf("--json: %v\n%s", err, fx.stdout)
	}
	if doc["deleted"] != true || doc["value_count"] != 2.0 || len(fx.widths(t)) != 0 {
		t.Errorf("confirmed: %v, stored %v", doc, fx.widths(t))
	}
	if !strings.Contains(fx.stderr.String(), "'pvmt --city test-city all compute'") {
		t.Errorf("stderr lacks the compute hint: %q", fx.stderr)
	}
	if digests, _ := fx.store.InputDigests(context.Background(), "attr:roads:width"); digests["attr:roads:width"] != "" {
		t.Errorf("the width input still has a digest after the delete: %v", digests)
	}

	if err := fx.run("delete", "pci", "--yes"); err == nil || !strings.Contains(err.Error(), `unknown roads attribute "pci"`) {
		t.Errorf("unknown attribute: %v", err)
	}
}

func TestNewCmdListDelete_RunFInjection(t *testing.T) {
	fx := newFixture(t)
	listed := false
	list := NewCmdList(fx.f, func(_ context.Context, o *ListOptions) error {
		listed = o.CityDB != nil && o.CurrentCity != nil
		return nil
	})
	list.SetArgs(nil)
	if err := list.Execute(); err != nil || !listed {
		t.Errorf("list runF: %v, called with a city %v", err, listed)
	}
	var got *DeleteOptions
	del := NewCmdDelete(fx.f, func(_ context.Context, o *DeleteOptions) error { got = o; return nil })
	del.SetArgs([]string{"width", "--yes", "--dry-run"})
	if err := del.Execute(); err != nil || got == nil || got.Attribute != "width" || !got.Yes || !got.DryRun || got.Resource != "roads" {
		t.Errorf("delete runF: %v, options %+v", err, got)
	}
}
