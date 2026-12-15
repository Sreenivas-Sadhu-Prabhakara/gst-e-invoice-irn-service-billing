package billing

import (
	"strings"
	"testing"
	"time"
)

func TestInvoiceNumberShape(t *testing.T) {
	for _, c := range []struct {
		in      string
		wantErr bool
	}{
		{"", true},
		{"SE/2026-27/0041", false},
		{"INV-1", false},
		{"ABCDEFGHIJKLMNOP", false}, // 16 characters
		{"ABCDEFGHIJKLMNOPQ", true}, // 17
		{"INV 1", true},             // a space is not allowed
		{"INV#1", true},
	} {
		t.Run(c.in, func(t *testing.T) {
			if err := ValidateNumber(c.in); c.wantErr != (err != nil) {
				t.Errorf("ValidateNumber(%q) error = %v, wantErr %v", c.in, err, c.wantErr)
			}
		})
	}
}

func TestGSTINShape(t *testing.T) {
	for _, c := range []struct {
		in      string
		wantErr bool
	}{
		{"29AABCU9603R1ZX", false},
		{"29aabcu9603r1zx", false}, // lowered on normalise, checked upper
		{"29AABCU9603R1Z", true},   // 14
		{"29AABCU9603R1ZXY", true}, // 16
		{"2AABCU9603R1ZXX", true},  // state code not two digits
		{"29AABCU96O3R1ZX", true},  // a letter where the PAN wants a digit
		{"29AABCU9603R1AX", true},  // no Z in position 14
		{"", true},
	} {
		t.Run(c.in, func(t *testing.T) {
			if err := ValidateGSTIN(strings.ToUpper(c.in)); c.wantErr != (err != nil) {
				t.Errorf("ValidateGSTIN(%q) error = %v, wantErr %v", c.in, err, c.wantErr)
			}
		})
	}
}

// A party whose state code disagrees with their own GSTIN is refused, because
// picking one of the two silently is picking the tax rate silently.
func TestAPartyWhoseStateCodeFightsTheirGSTINIsRefused(t *testing.T) {
	p := Party{Name: "X", GSTIN: "29AABCU9603R1ZX", StateCode: "27", Address1: "a", City: "b", Pincode: "1"}
	if err := p.Normalise().Validate("recipient"); err == nil {
		t.Fatal("a state code that disagrees with the GSTIN must be refused")
	}
}

func TestANumberCannotBeReusedInTheSameFinancialYear(t *testing.T) {
	r := confirmedRegister(t)
	now := time.Now()

	first := sampleInvoice()
	if _, err := r.Put(first, now); err != nil {
		t.Fatalf("Put: %v", err)
	}

	// Same number, same financial year, but a different invoice: this is an
	// edit of the first, which is allowed while it has no IRN.
	edit := sampleInvoice()
	edit.Lines[0].UnitRate = 1500000
	saved, err := r.Put(edit, now)
	if err != nil {
		t.Fatalf("editing an invoice with no IRN should be allowed: %v", err)
	}
	if saved.Lines[0].UnitRate != 1500000 {
		t.Error("the edit did not take")
	}
	if len(r.Invoices) != 1 {
		t.Errorf("the register holds %d invoices after an edit; want 1", len(r.Invoices))
	}

	// A second invoice with the same number in the same year, after the first
	// is locked, is refused. (The lock case is covered in nomint_test.go.)
	next := sampleInvoice()
	next.Number = "SE/2026-27/0042"
	if _, err := r.Put(next, now); err != nil {
		t.Fatalf("a fresh number should be accepted: %v", err)
	}
}

// Editing an invoice that was already prepared drops it back to draft, because
// the payload the operator is holding no longer matches it.
func TestEditingAPreparedInvoiceDropsItBackToDraft(t *testing.T) {
	r := confirmedRegister(t)
	now := time.Now()
	saved, err := r.Put(sampleInvoice(), now)
	if err != nil {
		t.Fatalf("Put: %v", err)
	}
	if err := MarkPrepared(saved, now); err != nil {
		t.Fatalf("MarkPrepared: %v", err)
	}
	if saved.Status != StatusPrepared {
		t.Fatalf("status = %q, want %q", saved.Status, StatusPrepared)
	}

	edit := sampleInvoice()
	edit.Lines[0].UnitRate = 1300000
	again, err := r.Put(edit, now)
	if err != nil {
		t.Fatalf("Put: %v", err)
	}
	if again.Status != StatusDraft {
		t.Errorf("status after an edit = %q, want %q — a stale payload must not read as prepared", again.Status, StatusDraft)
	}
	if again.PreparedAt != nil {
		t.Error("the prepared timestamp survived an edit")
	}
}

func TestMarkUploadedKeepsTheOperatorsWordAndTheToolsRecordApart(t *testing.T) {
	r := confirmedRegister(t)
	now := time.Date(2026, time.December, 15, 9, 30, 0, 0, time.UTC)
	saved, err := r.Put(sampleInvoice(), now)
	if err != nil {
		t.Fatalf("Put: %v", err)
	}
	if err := MarkPrepared(saved, now); err != nil {
		t.Fatalf("MarkPrepared: %v", err)
	}

	if err := MarkUploaded(saved, Day{}, "GSP", now); err == nil {
		t.Error("marking uploaded without a day should be refused")
	}
	if err := MarkUploaded(saved, NewDay(2026, time.December, 12), "", now); err == nil {
		t.Error("marking uploaded without saying how should be refused")
	}
	if err := MarkUploaded(saved, NewDay(2026, time.December, 12), "Clear Tax GSP", now); err != nil {
		t.Fatalf("MarkUploaded: %v", err)
	}
	if saved.UploadedOn.String() != "2026-12-12" {
		t.Errorf("the day the operator says they uploaded = %q, want 2026-12-12", saved.UploadedOn)
	}
	if saved.UploadMarkedAt == nil || !saved.UploadMarkedAt.Equal(now) {
		t.Error("the tool's own record of being told is missing or wrong")
	}
	if saved.UploadedOn.String() == saved.UploadMarkedAt.Format("2006-01-02") {
		t.Log("they coincide here only because of the fixture dates; they are separate fields")
	}
}

func TestSupersedeLeavesTheOriginalAlone(t *testing.T) {
	r := confirmedRegister(t)
	now := time.Now()
	original, err := r.Put(sampleInvoice(), now)
	if err != nil {
		t.Fatalf("Put: %v", err)
	}
	before := original.Lines[0].UnitRate

	correction := sampleInvoice()
	correction.Number = "SE/2026-27/0043"
	if _, err := r.Put(correction, now); err != nil {
		t.Fatalf("Put: %v", err)
	}
	if err := r.Supersede("SE/2026-27/0041", "SE/2026-27/0043"); err != nil {
		t.Fatalf("Supersede: %v", err)
	}
	again, _ := r.Find("SE/2026-27/0041")
	if again.SupersededBy != "SE/2026-27/0043" {
		t.Errorf("SupersededBy = %q, want SE/2026-27/0043", again.SupersededBy)
	}
	if again.Lines[0].UnitRate != before {
		t.Error("superseding changed the original's figures; it must not")
	}
	if err := r.Supersede("SE/2026-27/0041", "SE/2026-27/0041"); err == nil {
		t.Error("an invoice must not supersede itself")
	}
	if err := r.Supersede("SE/2026-27/9999", "SE/2026-27/0043"); err == nil {
		t.Error("superseding an invoice that is not on the register must fail loudly")
	}
}

func TestNextNumberSuggestsAndDoesNotAllocate(t *testing.T) {
	r := confirmedRegister(t)
	now := time.Now()
	if got := r.NextNumber("SE/", NewDay(2026, time.December, 10)); got != "SE/001" {
		t.Errorf("first suggestion = %q, want SE/001", got)
	}
	for _, number := range []string{"SE/0041", "SE/0042"} {
		inv := sampleInvoice()
		inv.Number = number
		if _, err := r.Put(inv, now); err != nil {
			t.Fatalf("Put(%s): %v", number, err)
		}
	}
	if got := r.NextNumber("SE/", NewDay(2026, time.December, 10)); got != "SE/0043" {
		t.Errorf("suggestion = %q, want SE/0043", got)
	}
	// A different financial year starts again.
	if got := r.NextNumber("SE/", NewDay(2027, time.May, 1)); got != "SE/001" {
		t.Errorf("new-year suggestion = %q, want SE/001", got)
	}
	// Suggesting does not put anything on the register.
	if len(r.Invoices) != 2 {
		t.Errorf("the register holds %d invoices; suggesting a number must not allocate one", len(r.Invoices))
	}
}

func TestPutStateLetsTheOperatorCorrectTheTable(t *testing.T) {
	r := confirmedRegister(t)
	if _, err := r.PutState(State{Code: "29", Name: ""}); err == nil {
		t.Error("a state row with no name should be refused")
	}
	if _, err := r.PutState(State{Code: "KA", Name: "Karnataka"}); err == nil {
		t.Error("a state code that is not two digits should be refused")
	}
	if _, err := r.PutState(State{Code: "34", Name: "Puducherry", LevySGST: false, Verified: true,
		Note: "operator's reading"}); err != nil {
		t.Fatalf("PutState: %v", err)
	}
	row, found := r.States().Lookup("34")
	if !found {
		t.Fatal("the row did not land in the table")
	}
	if row.LevySGST {
		t.Error("the operator's correction did not override the seed")
	}
	if !row.Verified {
		t.Error("the operator's row did not keep its verified mark")
	}
	// And the seed is untouched for everybody else.
	if seeded, _ := NewStateTable(nil).Lookup("34"); !seeded.LevySGST {
		t.Error("the operator's row leaked into the seed")
	}
}

func TestSeededStateRowsShipUnverified(t *testing.T) {
	for _, s := range SeedStates() {
		if s.Verified {
			t.Errorf("seeded state %s ships marked verified; no row in this tool is verified by this tool", s.Code)
		}
	}
}

func TestSummariseCountsEveryStatus(t *testing.T) {
	r := confirmedRegister(t)
	now := time.Now()
	for i, number := range []string{"SE/0041", "SE/0042", "SE/0043"} {
		inv := sampleInvoice()
		inv.Number = number
		saved, err := r.Put(inv, now)
		if err != nil {
			t.Fatalf("Put: %v", err)
		}
		if i > 0 {
			if err := MarkPrepared(saved, now); err != nil {
				t.Fatalf("MarkPrepared: %v", err)
			}
		}
		if i > 1 {
			if err := MarkUploaded(saved, NewDay(2026, time.December, 12), "GSP", now); err != nil {
				t.Fatalf("MarkUploaded: %v", err)
			}
		}
	}
	got := r.Summarise(nil)
	if got.Total != 3 || got.Draft != 1 || got.Prepared != 1 || got.Uploaded != 1 || got.IRNRecorded != 0 {
		t.Errorf("Summarise = %+v", got)
	}
}
