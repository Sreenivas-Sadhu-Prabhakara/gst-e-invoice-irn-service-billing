package billing

import (
	"strings"
	"testing"
	"time"
)

// TestDecideTax is the table the whole CGST/SGST-versus-IGST question rests on.
// Five shapes a field-service firm actually meets, plus the union-territory
// case and the code the table does not hold.
func TestDecideTax(t *testing.T) {
	table := NewStateTable(nil)

	cases := []struct {
		name           string
		supplier       string
		pos            string
		basis          PosBasis
		wantInterstate bool
		wantLevy       string
		wantStateHalf  string
		wantBlocking   bool
	}{
		{
			name:     "intra-state: Bengaluru firm, Bengaluru client, work at the client's plant",
			supplier: "29", pos: "29", basis: PosImmovable,
			wantInterstate: false, wantLevy: "CGST + SGST", wantStateHalf: "SGST",
		},
		{
			name:     "inter-state: Bengaluru firm, work at a plant in Maharashtra",
			supplier: "29", pos: "27", basis: PosImmovable,
			wantInterstate: true, wantLevy: "IGST", wantStateHalf: "",
		},
		{
			name:     "inter-state on the general rule: client registered in Maharashtra",
			supplier: "29", pos: "27", basis: PosRecipient,
			wantInterstate: true, wantLevy: "IGST", wantStateHalf: "",
		},
		{
			name:     "intra-state to an unregistered client at their flat",
			supplier: "29", pos: "29", basis: PosAddressOnRecord,
			wantInterstate: false, wantLevy: "CGST + SGST", wantStateHalf: "SGST",
		},
		{
			name:     "union territory: Chandigarh firm, work in Chandigarh",
			supplier: "04", pos: "04", basis: PosImmovable,
			wantInterstate: false, wantLevy: "CGST + UTGST", wantStateHalf: "UTGST",
		},
		{
			name:     "union territory with its own legislature: Delhi is SGST",
			supplier: "07", pos: "07", basis: PosImmovable,
			wantInterstate: false, wantLevy: "CGST + SGST", wantStateHalf: "SGST",
		},
		{
			name:     "a union territory supplier billing a mainland site is inter-state",
			supplier: "04", pos: "29", basis: PosImmovable,
			wantInterstate: true, wantLevy: "IGST", wantStateHalf: "",
		},
		{
			name:     "a code the table does not hold, intra-state: decided, but the half is not named",
			supplier: "49", pos: "49", basis: PosImmovable,
			wantInterstate: false, wantLevy: "CGST + SGST or UTGST", wantStateHalf: "SGST or UTGST",
			wantBlocking: true,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := DecideTax(c.supplier, c.pos, c.basis, table)
			if err != nil {
				t.Fatalf("DecideTax: %v", err)
			}
			if got.Interstate != c.wantInterstate {
				t.Errorf("Interstate = %v, want %v", got.Interstate, c.wantInterstate)
			}
			if got.Levy != c.wantLevy {
				t.Errorf("Levy = %q, want %q", got.Levy, c.wantLevy)
			}
			if got.StateHalf != c.wantStateHalf {
				t.Errorf("StateHalf = %q, want %q", got.StateHalf, c.wantStateHalf)
			}
			// Trap 10: never a bare verdict. Every answer shows both codes, the
			// basis and the provision it rests on.
			if got.SupplierState == "" || got.PlaceOfSupply == "" {
				t.Error("the verdict does not show the codes it compared")
			}
			if got.Rule == "" {
				t.Error("the verdict does not name the provision the basis rests on")
			}
			if got.Reason == "" {
				t.Error("the verdict carries no reason")
			}
			blocking := false
			for _, f := range got.Findings {
				if f.Level == Fix {
					blocking = true
				}
			}
			if blocking != c.wantBlocking {
				t.Errorf("blocking finding = %v, want %v (findings: %+v)", blocking, c.wantBlocking, got.Findings)
			}
		})
	}
}

func TestDecideTaxRefusesWhatItCannotDecide(t *testing.T) {
	table := NewStateTable(nil)
	for _, c := range []struct{ name, supplier, pos, basis string }{
		{"no supplier state", "", "29", string(PosImmovable)},
		{"no place of supply", "29", "", string(PosImmovable)},
		{"place of supply not two digits", "29", "KA", string(PosImmovable)},
		{"no basis", "29", "29", ""},
		{"unknown basis", "29", "29", "whatever-the-form-sent"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if _, err := DecideTax(c.supplier, c.pos, PosBasis(c.basis), table); err == nil {
				t.Error("want an error, got none — a defaulted place of supply is a silently wrong tax")
			}
		})
	}
}

func TestLineTaxable(t *testing.T) {
	cases := []struct {
		name     string
		qty      Milli
		unit     Paise
		discount Paise
		want     Paise
		wantErr  bool
	}{
		{"one visit at ₹12,000", 1000, 1200000, 0, 1200000, false},
		{"two and a half hours at ₹900", 2500, 90000, 0, 225000, false},
		{"a third of an hour rounds half away from zero", 333, 100000, 0, 33300, false},
		{"1.005 units at ₹1.00 is 1.005 paise rounded to 1.01", 1005, 100, 0, 101, false},
		{"0.005 of a unit at 1 paise rounds to nought", 5, 1, 0, 0, false},
		{"discount comes off the line", 1000, 1200000, 200000, 1000000, false},
		{"a discount bigger than the line is refused", 1000, 100000, 200000, 0, true},
		{"a negative quantity is refused", -1, 100, 0, 0, true},
		{"a negative discount is refused", 1000, 100000, -1, 0, true},
		{"an absurd quantity is refused rather than overflowing", maxQtyMilli + 1, 100, 0, 0, true},
		{"an absurd unit rate is refused rather than overflowing", 1000, maxUnitPaise + 1, 0, 0, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := LineTaxable(c.qty, c.unit, c.discount)
			if c.wantErr != (err != nil) {
				t.Fatalf("LineTaxable error = %v, wantErr %v", err, c.wantErr)
			}
			if !c.wantErr && got != c.want {
				t.Errorf("LineTaxable = %s, want %s", got, c.want)
			}
		})
	}
}

// TestLineTaxRoundsEachComponentSeparately pins the rounding rule down, because
// it is the one a recipient's accounts department will query.
func TestLineTaxTheRoundingRule(t *testing.T) {
	intra := TaxVerdict{Interstate: false, StateHalf: "SGST"}
	inter := TaxVerdict{Interstate: true}

	cases := []struct {
		name     string
		taxable  Paise
		rate     RateBP
		verdict  TaxVerdict
		wantCGST Paise
		wantSGST Paise
		wantIGST Paise
	}{
		{"₹1,200.00 at 18% intra", 120000, 1800, intra, 10800, 10800, 0},
		{"₹1,200.00 at 18% inter", 120000, 1800, inter, 0, 0, 21600},
		{"₹100.05 at 18%: each half rounds on its own", 10005, 1800, intra, 900, 900, 0},
		{"₹100.05 at 18% as IGST is not twice the half", 10005, 1800, inter, 0, 0, 1801},
		{"₹0.01 at 18% intra rounds both halves to nought", 1, 1800, intra, 0, 0, 0},
		{"₹0.01 at 18% inter rounds to nought", 1, 1800, inter, 0, 0, 0},
		{"a nil-rated line carries no tax", 500000, 0, intra, 0, 0, 0},
		{"5% intra on ₹333.33", 33333, 500, intra, 833, 833, 0},
		{"5% inter on ₹333.33", 33333, 500, inter, 0, 0, 1667},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := LineTax(c.taxable, c.rate, c.verdict)
			if err != nil {
				t.Fatalf("LineTax: %v", err)
			}
			if got.CGST != c.wantCGST || got.SGST != c.wantSGST || got.IGST != c.wantIGST {
				t.Errorf("LineTax = CGST %s / SGST %s / IGST %s, want %s / %s / %s",
					got.CGST, got.SGST, got.IGST, c.wantCGST, c.wantSGST, c.wantIGST)
			}
			// Exactly one side of the split carries a figure.
			if got.IGST != 0 && (got.CGST != 0 || got.SGST != 0) {
				t.Error("a line cannot carry IGST and CGST/SGST at once")
			}
		})
	}
}

// TestLinesReconcileToTheInvoiceTotal is trap 7: the figures on the lines have
// to add up to the figures at the bottom, exactly, in integer paise.
func TestLinesReconcileToTheInvoiceTotal(t *testing.T) {
	r := confirmedRegister(t)
	now := time.Now()
	asOf := NewDay(2026, time.December, 15)

	// Lines chosen so every one of them lands on a half-paise boundary, which
	// is where a reconciliation goes wrong if the total is computed afresh
	// rather than summed.
	for _, pos := range []string{"29", "27"} {
		inv := sampleInvoice()
		inv.PlaceOfSupply = pos
		if pos == "27" {
			inv.Recipient = clientMaharashtra()
		}
		inv.Lines = []Line{
			{Service: "AMC quarterly visit", Description: "Board A", Unit: "NOS", Qty: 1000, UnitRate: 10005},
			{Service: "AMC quarterly visit", Description: "Board B", Unit: "NOS", Qty: 1000, UnitRate: 10005},
			{Service: "Emergency call-out", Description: "Call-out", Unit: "HUR", Qty: 1333, UnitRate: 75025},
			{Service: "Panel rewiring", Description: "Rewiring", Unit: "MTR", Qty: 12750, UnitRate: 4499},
		}
		saved, err := r.Put(inv, now)
		if err != nil {
			t.Fatalf("Put: %v", err)
		}
		costed, err := Cost(saved, r.Supplier, &r.Catalogue, r.Params, r.States(), asOf)
		if err != nil {
			t.Fatalf("Cost: %v", err)
		}

		var taxable, cgst, sgst, igst, lineTotals Paise
		for _, line := range costed.Lines {
			taxable += line.Taxable
			cgst += line.Tax.CGST
			sgst += line.Tax.SGST
			igst += line.Tax.IGST
			lineTotals += line.Total
			if line.Total != line.Taxable+line.Tax.Total() {
				t.Errorf("line total %s is not its taxable value %s plus its tax %s",
					line.Total, line.Taxable, line.Tax.Total())
			}
		}
		if taxable != costed.Taxable {
			t.Errorf("pos %s: line taxable values sum to %s, invoice shows %s", pos, taxable, costed.Taxable)
		}
		if cgst != costed.Tax.CGST || sgst != costed.Tax.SGST || igst != costed.Tax.IGST {
			t.Errorf("pos %s: line tax sums to %s/%s/%s, invoice shows %s/%s/%s",
				pos, cgst, sgst, igst, costed.Tax.CGST, costed.Tax.SGST, costed.Tax.IGST)
		}
		if lineTotals != costed.Total {
			t.Errorf("pos %s: line totals sum to %s, invoice total is %s", pos, lineTotals, costed.Total)
		}
		if costed.Total != costed.Taxable+costed.Tax.Total() {
			t.Errorf("pos %s: invoice total %s is not taxable %s plus tax %s",
				pos, costed.Total, costed.Taxable, costed.Tax.Total())
		}
		if costed.Rounding == "" {
			t.Error("the costed invoice does not state its rounding mode")
		}
		if err := r.Remove(saved.Number); err != nil {
			t.Fatalf("Remove: %v", err)
		}
	}
}

// TestSameStateClientDifferentPlaceOfSupply is the case this tool exists for: a
// client registered in the contractor's own state, with the work done at a site
// in another state. The tax follows the site.
func TestSameStateClientDifferentPlaceOfSupply(t *testing.T) {
	r := confirmedRegister(t)
	asOf := NewDay(2026, time.December, 15)

	inv := sampleInvoice()
	inv.Recipient = clientKarnataka() // registered in 29, the supplier's own state
	inv.Basis = PosImmovable
	inv.PlaceOfSupply = "36" // the work was at their Hyderabad unit

	saved, err := r.Put(inv, time.Now())
	if err != nil {
		t.Fatalf("Put: %v", err)
	}
	costed, err := Cost(saved, r.Supplier, &r.Catalogue, r.Params, r.States(), asOf)
	if err != nil {
		t.Fatalf("Cost: %v", err)
	}
	if !costed.Verdict.Interstate {
		t.Fatal("work at a site in another state is an inter-state supply even when the client is registered here")
	}
	if costed.Tax.IGST == 0 || costed.Tax.CGST != 0 {
		t.Errorf("want IGST only, got CGST %s / SGST %s / IGST %s", costed.Tax.CGST, costed.Tax.SGST, costed.Tax.IGST)
	}
	// And the operator is told why, rather than left to wonder.
	var explained bool
	for _, f := range costed.Findings {
		if strings.Contains(f.Text, "follows the property") {
			explained = true
		}
	}
	if !explained {
		t.Errorf("the operator is not told why the tax followed the site: %+v", costed.Findings)
	}
	if costed.Draft {
		t.Errorf("this invoice should not be a draft: %v", costed.Blockers)
	}
}

// TestGeneralRuleMismatchBlocks: if the operator says the place of supply is
// decided by the client's registration, and then enters a different state, that
// is a contradiction and it blocks rather than quietly picking one.
func TestGeneralRuleMismatchBlocks(t *testing.T) {
	r := confirmedRegister(t)
	inv := sampleInvoice()
	inv.Recipient = clientMaharashtra()
	inv.Basis = PosRecipient
	inv.PlaceOfSupply = "29"

	saved, err := r.Put(inv, time.Now())
	if err != nil {
		t.Fatalf("Put: %v", err)
	}
	costed, err := Cost(saved, r.Supplier, &r.Catalogue, r.Params, r.States(), NewDay(2026, time.December, 15))
	if err != nil {
		t.Fatalf("Cost: %v", err)
	}
	if !costed.Draft {
		t.Fatal("a place of supply that contradicts the stated basis must block")
	}
	if _, err := BuildPayload(costed); err == nil {
		t.Fatal("a draft invoice must not produce a payload")
	}
}

// TestUnregisteredRecipient: no IRN, and the basis has to match.
func TestUnregisteredRecipient(t *testing.T) {
	r := confirmedRegister(t)
	inv := sampleInvoice()
	inv.Number = "SE/2026-27/0042"
	inv.Recipient = clientUnregistered()
	inv.Basis = PosAddressOnRecord
	inv.PlaceOfSupply = "29"

	saved, err := r.Put(inv, time.Now())
	if err != nil {
		t.Fatalf("Put: %v", err)
	}
	costed, err := Cost(saved, r.Supplier, &r.Catalogue, r.Params, r.States(), NewDay(2026, time.December, 15))
	if err != nil {
		t.Fatalf("Cost: %v", err)
	}
	if costed.Verdict.Interstate {
		t.Error("same state, so this is intra-state")
	}
	if costed.EInvoice.Decision != DecisionNotRequired {
		t.Errorf("e-invoice decision = %q, want %q", costed.EInvoice.Decision, DecisionNotRequired)
	}
	if costed.EInvoice.Headline == "" || len(costed.EInvoice.Checks) == 0 {
		t.Error("the verdict is bare: no headline or no checks")
	}
	// And no payload: e-invoicing is for supplies to a registered person.
	if _, err := BuildPayload(costed); err == nil {
		t.Error("an e-invoice payload must not be built for an unregistered recipient")
	}
}
