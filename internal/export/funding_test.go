package export

import (
	"encoding/json"
	"testing"

	"github.com/jcrussell/solvent-streets/internal/config"
)

func TestNewFundingJSON(t *testing.T) {
	if got := newFundingJSON(nil); got != nil {
		t.Errorf("an undescribed budget exports %+v, want nothing", got)
	}
	got, err := json.Marshal(newFundingJSON(&config.Funding{
		Scope: config.BudgetScopePavement, Partial: true, Years: []int{2026},
		Lines: []config.FundingLine{{Amount: 5, Source: "CIP", URL: "https://example.com", Accessed: "2026-06-14"}},
	}))
	if err != nil {
		t.Fatal(err)
	}
	const want = `{"grade":"C","scope":"pavement","partial":true,"caveat":"one part of its pavement program, so the city may spend more","years":[2026],` +
		`"lines":[{"amount":5,"source":"CIP","url":"https://example.com","accessed":"2026-06-14"}]}`
	if string(got) != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}
