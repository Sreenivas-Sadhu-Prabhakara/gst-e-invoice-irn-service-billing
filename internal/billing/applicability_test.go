package billing

import (
	"strings"
	"testing"
	"time"
)

// TestNoThresholdShipsSoNothingCanBeDecided is trap 3 plus trap 11: a tool that
// has no threshold must say it cannot decide, not quietly decide against a
// figure somebody guessed.
func TestNoThresholdShipsSoNothingCanBeDecided(t *testing.T) {
	r := New()
	if r.Params.EInvoiceTurnover.Set {
		t.Fatal("the e-invoicing turnover threshold ships with a figure; it must ship unset")
	}
	if r.Params.TurnoverSet {
		t.Fatal("the operator's own turnover ships with a figure; it must ship unset")
	}

	inv := sampleInvoice()
	v := CheckApplicability(&inv, r.Params, NewDay(2026, time.December, 15))
	if v.Decision != DecisionCannotDecide {
		t.Fatalf("decision = %q, want %q", v.Decision, DecisionCannotDecide)
	}
	if !strings.Contains(v.Headline, "cannot say") {
		t.Errorf("the headline does not say the tool cannot say: %q", v.Headline)
	}
	if !strings.Contains(v.ThresholdCompared, "no threshold") {
		t.Errorf("the verdict does not say nothing was compared: %q", v.ThresholdCompared)
	}
	blocking := false
	for _, f := range v.Findings {
		if f.Level == Fix {
			blocking = true
		}
	}
	if !blocking {
		t.Error("an undecidable applicability check must block the invoice")
	}
}

// TestTheVerdictShowsTheThresholdItComparedAgainst is trap 10.
func TestTheVerdictShowsTheThresholdItComparedAgainst(t *testing.T) {
	cases := []struct {
		name           string
		threshold      int64
		confirmed      bool
		turnover       int64
		registered     bool
		wantDecision   string
		wantInHeadline string
	}{
		{
			name: "above the threshold", threshold: 5000000000, confirmed: true, turnover: 8200000000,
			registered: true, wantDecision: DecisionRequired, wantInHeadline: "needs an IRN",
		},
		{
			name: "below the threshold", threshold: 5000000000, confirmed: true, turnover: 1200000000,
			registered: true, wantDecision: DecisionNotRequired, wantInHeadline: "does not need an IRN",
		},
		{
			name: "exactly on the threshold is not above it", threshold: 5000000000, confirmed: true, turnover: 5000000000,
			registered: true, wantDecision: DecisionNotRequired, wantInHeadline: "not above",
		},
		{
			name: "unregistered recipient settles it first", threshold: 5000000000, confirmed: true, turnover: 8200000000,
			registered: false, wantDecision: DecisionNotRequired, wantInHeadline: "registration test",
		},
		{
			name: "entered but unconfirmed still decides, and blocks", threshold: 5000000000, confirmed: false, turnover: 8200000000,
			registered: true, wantDecision: DecisionRequired, wantInHeadline: "needs an IRN",
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			params := Params{
				EInvoiceTurnover: Parameter{
					Value: c.threshold, Set: true, Confirmed: c.confirmed,
					Source: "checked by the operator", EffectiveFrom: NewDay(2023, time.August, 1),
				},
				TurnoverPaise: c.turnover, TurnoverSet: true,
			}
			inv := sampleInvoice()
			if !c.registered {
				inv.Recipient = clientUnregistered()
			}
			v := CheckApplicability(&inv, params, NewDay(2026, time.December, 15))

			if v.Decision != c.wantDecision {
				t.Errorf("decision = %q, want %q", v.Decision, c.wantDecision)
			}
			if !strings.Contains(v.Headline, c.wantInHeadline) {
				t.Errorf("headline %q does not contain %q", v.Headline, c.wantInHeadline)
			}
			if len(v.Checks) == 0 {
				t.Error("the verdict shows no checks — it is a bare yes/no")
			}
			for _, check := range v.Checks {
				if check.Rule == "" {
					t.Errorf("check %q does not name the rule it came from", check.Name)
				}
			}
			if c.registered {
				// The figure it compared against has to be visible, with its
				// confirmed state.
				if !strings.Contains(v.ThresholdCompared, "50000000.00") {
					t.Errorf("the verdict does not show the threshold it compared: %q", v.ThresholdCompared)
				}
				wantMark := "NOT confirmed"
				if c.confirmed {
					wantMark = "confirmed by you"
				}
				if !strings.Contains(v.ThresholdCompared, wantMark) {
					t.Errorf("the verdict does not mark the threshold as %q: %q", wantMark, v.ThresholdCompared)
				}
			}
		})
	}
}

func TestAnUnconfirmedThresholdBlocksThePayload(t *testing.T) {
	r := confirmedRegister(t)
	r.Params.EInvoiceTurnover.Confirmed = false
	saved, err := r.Put(sampleInvoice(), time.Now())
	if err != nil {
		t.Fatalf("Put: %v", err)
	}
	costed, err := Cost(saved, r.Supplier, &r.Catalogue, r.Params, r.States(), NewDay(2026, time.December, 15))
	if err != nil {
		t.Fatalf("Cost: %v", err)
	}
	if !costed.Draft {
		t.Fatal("an unconfirmed threshold must leave the invoice a draft")
	}
	if _, err := BuildPayload(costed); err == nil {
		t.Fatal("a draft invoice must not produce a payload")
	}
	if got := r.Params.Unconfirmed(); len(got) == 0 {
		t.Error("Unconfirmed does not list the threshold")
	}
}

func TestTheReportingWindowWarnsOnlyWhenTheOperatorHasOneOnFile(t *testing.T) {
	base := confirmedRegister(t)
	inv := sampleInvoice()
	inv.Date = NewDay(2026, time.October, 1)
	asOf := NewDay(2026, time.December, 15)

	// No window on file: nothing is said about it at all.
	v := CheckApplicability(&inv, base.Params, asOf)
	for _, check := range v.Checks {
		if strings.Contains(check.Name, "reporting window") {
			t.Error("a reporting window was checked when none is on file")
		}
	}

	// A window on file, and the invoice is past it.
	params := base.Params
	params.ReportingWindowDays = Parameter{Value: 30, Set: true, Confirmed: true,
		Source: "portal advisory, checked by the operator", EffectiveFrom: NewDay(2025, time.April, 1)}
	v = CheckApplicability(&inv, params, asOf)
	var sawWindow, warned bool
	for _, check := range v.Checks {
		if strings.Contains(check.Name, "reporting window") {
			sawWindow = true
			if check.Outcome != "fail" {
				t.Errorf("a 75-day-old invoice against a 30-day window gave outcome %q", check.Outcome)
			}
			if !strings.Contains(check.Figure, "30 days") {
				t.Errorf("the check does not show the window it compared: %q", check.Figure)
			}
		}
	}
	for _, f := range v.Findings {
		if f.Level == Warn && strings.Contains(f.Text, "reporting window") {
			warned = true
		}
	}
	if !sawWindow || !warned {
		t.Errorf("the overdue reporting window was not surfaced (check %v, warning %v)", sawWindow, warned)
	}
}

func TestParameterValidation(t *testing.T) {
	for _, c := range []struct {
		name    string
		in      Parameter
		wantErr bool
	}{
		{"unset is fine", Parameter{}, false},
		{"set with no source is fine until confirmed", Parameter{Value: 1, Set: true}, false},
		{"confirmed without a source is refused", Parameter{Value: 1, Set: true, Confirmed: true, EffectiveFrom: NewDay(2024, time.April, 1)}, true},
		{"confirmed without an effective date is refused", Parameter{Value: 1, Set: true, Confirmed: true, Source: "x"}, true},
		{"confirmed before being entered is refused", Parameter{Confirmed: true, Source: "x", EffectiveFrom: NewDay(2024, time.April, 1)}, true},
		{"negative is refused", Parameter{Value: -1, Set: true}, true},
		{"fully specified is fine", Parameter{Value: 1, Set: true, Confirmed: true, Source: "x", EffectiveFrom: NewDay(2024, time.April, 1)}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			if err := c.in.Validate("the figure"); c.wantErr != (err != nil) {
				t.Errorf("Validate error = %v, wantErr %v", err, c.wantErr)
			}
		})
	}
}
