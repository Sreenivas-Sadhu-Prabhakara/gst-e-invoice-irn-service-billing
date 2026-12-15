package billing

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// TestTheCatalogueShipsEmpty is the test that keeps the tool honest about the
// thing it is supposed to help with. A wrong SAC is the stated problem; a tool
// that supplied one would be the cause.
func TestTheCatalogueShipsEmpty(t *testing.T) {
	r := New()
	if len(r.Catalogue.Services) != 0 {
		t.Fatalf("a new register ships with %d catalogue rows; it must ship with none", len(r.Catalogue.Services))
	}
	// The two headings the catalogue entry names are offered as a place to
	// start looking, and they carry no rate.
	if len(FieldServiceHeadings) == 0 {
		t.Fatal("the headings offered as a research starting point have gone")
	}
	for _, h := range FieldServiceHeadings {
		if h.Note == "" {
			t.Errorf("heading %s is offered without the caveat that the sub-code and rate are not supplied", h.Code)
		}
		if len(h.Code) != 4 {
			t.Errorf("heading %s is not a four-digit heading", h.Code)
		}
	}
}

// TestAnUnmappedServiceIsAnErrorNotADefault is trap 11 and trap 6 together.
func TestAnUnmappedServiceIsAnErrorNotADefault(t *testing.T) {
	cat := &Catalogue{}
	for _, key := range []string{"", "AMC visit", "something nobody entered", "9987"} {
		got, err := cat.Lookup(key)
		if err == nil {
			t.Fatalf("Lookup(%q) returned %+v; an unmapped service must be an error", key, got)
		}
		if !errors.Is(err, ErrNoSACMapped) {
			t.Errorf("Lookup(%q) error = %v; want it to wrap ErrNoSACMapped", key, err)
		}
		if got.SAC != "" || got.Rate != 0 {
			t.Errorf("Lookup(%q) returned a code or rate (%+v); it must return neither", key, got)
		}
	}
}

// And an invoice naming an unmapped service does not cost at all — it does not
// quietly cost at nought per cent.
func TestAnInvoiceNamingAnUnmappedServiceWillNotCost(t *testing.T) {
	r := confirmedRegister(t)
	inv := sampleInvoice()
	inv.Lines[0].Service = "Pressure washing"
	saved, err := r.Put(inv, time.Now())
	if err != nil {
		t.Fatalf("Put: %v", err)
	}
	if _, err := Cost(saved, r.Supplier, &r.Catalogue, r.Params, r.States(), NewDay(2026, time.December, 15)); err == nil {
		t.Fatal("costing an invoice with an unmapped service must fail loudly")
	} else if !strings.Contains(err.Error(), "no SAC mapped") {
		t.Errorf("the error does not say what is wrong: %v", err)
	}

	// And it shows up in the register's own count of what will not cost, rather
	// than silently dropping out of the list.
	costed, failures := r.CostAll(NewDay(2026, time.December, 15))
	if len(failures) != 1 {
		t.Errorf("failures = %d, want 1", len(failures))
	}
	if summary := r.Summarise(failures); summary.WillNotCost != 1 {
		t.Errorf("summary.WillNotCost = %d, want 1", summary.WillNotCost)
	}
	if len(costed) != 0 {
		t.Errorf("costed = %d, want 0", len(costed))
	}
}

func TestValidateSAC(t *testing.T) {
	cases := []struct {
		in      string
		wantErr bool
	}{
		{"", true},
		{"9987", false},
		{"99871", false},
		{"998719", false},
		{"998", true},
		{"9987199", true},
		{"8471", true}, // goods take an HSN
		{"99871A", true},
		{"99 8719", true},
	}
	for _, c := range cases {
		t.Run(c.in, func(t *testing.T) {
			if err := ValidateSAC(c.in); c.wantErr != (err != nil) {
				t.Errorf("ValidateSAC(%q) error = %v, wantErr %v", c.in, err, c.wantErr)
			}
		})
	}
	if SACLevel("9987") != "heading" || SACLevel("998719") != "code" || SACLevel("99871") != "group" {
		t.Error("SACLevel does not describe the three depths")
	}
}

// A row cannot be marked confirmed without naming what it was confirmed
// against. That is what stops "confirmed" meaning "clicked".
func TestARowCannotBeConfirmedWithoutASource(t *testing.T) {
	cat := &Catalogue{}
	_, err := cat.Put(Service{Key: "AMC visit", SAC: "998719", Rate: 1800, EffectiveFrom: "2022-07-18", Confirmed: true})
	if err == nil {
		t.Fatal("a confirmed row with no source should be refused")
	}
	saved, err := cat.Put(Service{Key: "AMC visit", SAC: "998719", Rate: 1800, EffectiveFrom: "2022-07-18",
		Source: "Notification checked by the operator", Confirmed: true})
	if err != nil {
		t.Fatalf("Put: %v", err)
	}
	if !saved.Confirmed {
		t.Error("the row did not save as confirmed")
	}
	if got := cat.Unconfirmed(); len(got) != 0 {
		t.Errorf("Unconfirmed = %v, want none", got)
	}
}

// An unconfirmed row blocks the invoice rather than warning on it. This is the
// structurally-blocking behaviour, proved rather than claimed.
func TestAnUnconfirmedCatalogueRowBlocksThePayload(t *testing.T) {
	r := confirmedRegister(t)
	row, err := r.Catalogue.Lookup("AMC quarterly visit")
	if err != nil {
		t.Fatalf("Lookup: %v", err)
	}
	row.Confirmed = false
	if _, err := r.Catalogue.Put(row); err != nil {
		t.Fatalf("Put: %v", err)
	}

	saved, err := r.Put(sampleInvoice(), time.Now())
	if err != nil {
		t.Fatalf("Put: %v", err)
	}
	costed, err := Cost(saved, r.Supplier, &r.Catalogue, r.Params, r.States(), NewDay(2026, time.December, 15))
	if err != nil {
		t.Fatalf("Cost: %v", err)
	}
	if !costed.Draft {
		t.Fatal("an invoice using an unconfirmed catalogue row must be a draft")
	}
	if _, err := BuildPayload(costed); err == nil {
		t.Fatal("a draft invoice must not produce a payload for the portal")
	}
}

func TestCatalogueRemoveReportsWhetherThereWasARow(t *testing.T) {
	cat := &Catalogue{}
	if cat.Remove("nothing") {
		t.Error("Remove claimed to delete a row that was not there")
	}
	if _, err := cat.Put(Service{Key: "Call-out", SAC: "998719", Rate: 1800}); err != nil {
		t.Fatalf("Put: %v", err)
	}
	if !cat.Remove("call-out") {
		t.Error("Remove did not find the row by a differently-cased name")
	}
}
