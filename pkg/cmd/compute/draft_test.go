package compute

import (
	"context"
	"errors"
	"testing"

	"github.com/jcrussell/solvent-streets/internal/config"
	"github.com/jcrussell/solvent-streets/internal/db"
	"github.com/jcrussell/solvent-streets/internal/db/dbtest"
	"github.com/jcrussell/solvent-streets/pkg/cmdutil"
)

// TestWithDraft_FailedCommitIsNotNoResults: a step that found nothing to do
// (ErrNoResults) but whose commit then failed must report the failure.
// ErrNoResults is matched first everywhere (silent exit 3, "empty city" in a
// multi-city run), so carrying it would hide that the commit failed and the
// old result is still published.
func TestWithDraft_FailedCommitIsNotNoResults(t *testing.T) {
	boom := errors.New("database is locked")
	store := &dbtest.MockStore{
		CommitLatestFunc: func(context.Context, string, map[string]int64) error { return boom },
	}
	err := WithDraft(context.Background(), nil, store, &config.Config{}, &config.CityConfig{Name: "Testville"}, func(d *db.Draft) error {
		d.Drop("service:fire")
		return cmdutil.ErrNoResults
	})
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want the commit failure", err)
	}
	if errors.Is(err, cmdutil.ErrNoResults) {
		t.Errorf("err = %v still matches ErrNoResults, which would hide the failed commit", err)
	}
}

// TestCommitFailed_KeepsRealStepErrors: stripping ErrNoResults keeps the other
// errors of a join.
func TestCommitFailed_KeepsRealStepErrors(t *testing.T) {
	step := errors.New("parking: locked")
	err := CommitFailed(errors.Join(cmdutil.ErrNoResults, step), errors.New("commit"), nil)
	if !errors.Is(err, step) || errors.Is(err, cmdutil.ErrNoResults) {
		t.Errorf("err = %v, want the parking failure kept and ErrNoResults gone", err)
	}
}

// TestWithDraft_PanicDiscardsTheDraft: a producer that panics (a geometry
// library on a malformed shape) leaves none of the draft's runs behind. The
// panic itself carries on to whoever reports it.
func TestWithDraft_PanicDiscardsTheDraft(t *testing.T) {
	var discarded []int64
	store := &dbtest.MockStore{
		DiscardRunFunc: func(_ context.Context, id int64) error {
			discarded = append(discarded, id)
			return nil
		},
	}
	var runID int64
	defer func() {
		if r := recover(); r != "bad ring" {
			t.Errorf("recovered %v, want the producer's own panic", r)
		}
		if len(discarded) != 1 || discarded[0] != runID {
			t.Errorf("discarded runs = %v, want [%d]", discarded, runID)
		}
		if commits := store.Commits; len(commits) != 0 {
			t.Errorf("a panicked producer committed %v", commits)
		}
	}()
	_ = WithDraft(context.Background(), nil, store, &config.Config{}, &config.CityConfig{Name: "Testville"}, func(d *db.Draft) error {
		var err error
		if runID, err = d.NewRun(context.Background(), "roads", nil); err != nil {
			t.Fatal(err)
		}
		panic("bad ring")
	})
	t.Fatal("WithDraft returned from a panicking producer")
}
