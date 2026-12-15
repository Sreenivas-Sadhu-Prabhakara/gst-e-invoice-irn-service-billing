package billing

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// ───────── the e-invoice payload ─────────

func TestPayloadAmountsAreExactDecimalsNotFloats(t *testing.T) {
	r := confirmedRegister(t)
	inv := sampleInvoice()
	// 1.005 units at ₹1.00 is where a float would show 1.0049999999999999.
	inv.Lines = []Line{{Service: "AMC quarterly visit", Description: "Odd line", Unit: "NOS", Qty: 1005, UnitRate: 100}}
	saved, err := r.Put(inv, time.Now())
	if err != nil {
		t.Fatalf("Put: %v", err)
	}
	costed, err := Cost(saved, r.Supplier, &r.Catalogue, r.Params, r.States(), NewDay(2026, time.December, 15))
	if err != nil {
		t.Fatalf("Cost: %v", err)
	}
	payload, err := BuildPayload(costed)
	if err != nil {
		t.Fatalf("BuildPayload: %v", err)
	}
	raw, err := payload.Encode()
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	text := string(raw)
	for _, want := range []string{`"Qty": 1.005`, `"UnitPrice": 1.00`, `"AssAmt": 1.01`, `"GstRt": 18`} {
		if !strings.Contains(text, want) {
			t.Errorf("the payload does not contain %s\n%s", want, text)
		}
	}
	if strings.Contains(text, "9999999") || strings.Contains(text, "e-0") {
		t.Errorf("the payload shows float noise:\n%s", text)
	}
	// It has to be valid JSON with numbers where numbers belong.
	var back map[string]any
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatalf("the payload is not valid JSON: %v", err)
	}
}

func TestPayloadCarriesNoIRNField(t *testing.T) {
	r := confirmedRegister(t)
	saved, err := r.Put(sampleInvoice(), time.Now())
	if err != nil {
		t.Fatalf("Put: %v", err)
	}
	costed, err := Cost(saved, r.Supplier, &r.Catalogue, r.Params, r.States(), NewDay(2026, time.December, 15))
	if err != nil {
		t.Fatalf("Cost: %v", err)
	}
	payload, err := BuildPayload(costed)
	if err != nil {
		t.Fatalf("BuildPayload: %v", err)
	}
	raw, err := payload.Encode()
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	var back map[string]json.RawMessage
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	for key := range back {
		if strings.Contains(strings.ToLower(key), "irn") || strings.Contains(strings.ToLower(key), "qr") {
			t.Errorf("the payload prepared for upload carries a %q field; at that point no IRN exists", key)
		}
	}
	if PayloadNotice == "" || !strings.Contains(PayloadNotice, "own working layout") {
		t.Error("the payload notice no longer says the layout is this tool's own")
	}
	if !strings.Contains(PayloadNotice, "makes no outbound connection") {
		t.Error("the payload notice no longer says that preparing it sends nothing")
	}
}

func TestPayloadTotalsMatchTheInvoice(t *testing.T) {
	r := confirmedRegister(t)
	inv := sampleInvoice()
	inv.Recipient = clientMaharashtra()
	inv.PlaceOfSupply = "27"
	saved, err := r.Put(inv, time.Now())
	if err != nil {
		t.Fatalf("Put: %v", err)
	}
	costed, err := Cost(saved, r.Supplier, &r.Catalogue, r.Params, r.States(), NewDay(2026, time.December, 15))
	if err != nil {
		t.Fatalf("Cost: %v", err)
	}
	payload, err := BuildPayload(costed)
	if err != nil {
		t.Fatalf("BuildPayload: %v", err)
	}
	if Paise(payload.ValDtls.TotInvVal) != costed.Total {
		t.Errorf("payload total %s does not match the invoice total %s", Paise(payload.ValDtls.TotInvVal), costed.Total)
	}
	if Paise(payload.ValDtls.IgstVal) != costed.Tax.IGST {
		t.Errorf("payload IGST %s does not match the invoice %s", Paise(payload.ValDtls.IgstVal), costed.Tax.IGST)
	}
	if payload.Buyer.Pos != "27" {
		t.Errorf("payload place of supply = %q, want 27", payload.Buyer.Pos)
	}
	if payload.DocDtls.Dt != "10/12/2026" {
		t.Errorf("payload document date = %q, want 10/12/2026", payload.DocDtls.Dt)
	}
	var itemTotal Paise
	for _, item := range payload.ItemList {
		itemTotal += Paise(item.TotItemVal)
	}
	if itemTotal != costed.Total {
		t.Errorf("payload item totals sum to %s, invoice total %s", itemTotal, costed.Total)
	}
}

// ───────── the GSTR-1 export ─────────

func TestGSTR1EmptyPeriodDoesNotReadAsClean(t *testing.T) {
	r := confirmedRegister(t)
	out, err := BuildGSTR1(nil, r.Supplier, "2026-12")
	if err != nil {
		t.Fatalf("BuildGSTR1: %v", err)
	}
	if out.Invoices != 0 {
		t.Fatalf("invoices = %d, want 0", out.Invoices)
	}
	var warned bool
	for _, f := range out.Findings {
		if f.Level == Warn && strings.Contains(f.Text, "no business-to-business invoices") {
			warned = true
		}
	}
	if !warned {
		t.Errorf("an empty export does not say so loudly: %+v", out.Findings)
	}
	if !strings.Contains(out.Notice, "own working layout") {
		t.Error("the export does not carry the working-layout notice")
	}
	if out.Document.B2B == nil {
		t.Error("the b2b array should be present and empty, not absent")
	}
}

func TestGSTR1GroupsByClientAndRollsUpByRate(t *testing.T) {
	r := confirmedRegister(t)
	now := time.Now()
	asOf := NewDay(2026, time.December, 15)

	// Two invoices to the same Karnataka client, one to a Maharashtra client,
	// and one dated in another month that must not appear.
	type spec struct {
		number string
		client Party
		pos    string
		date   Day
	}
	for _, s := range []spec{
		{"SE/0041", clientKarnataka(), "29", NewDay(2026, time.December, 2)},
		{"SE/0042", clientKarnataka(), "29", NewDay(2026, time.December, 20)},
		{"SE/0043", clientMaharashtra(), "27", NewDay(2026, time.December, 9)},
		{"SE/0030", clientKarnataka(), "29", NewDay(2026, time.November, 9)},
	} {
		inv := sampleInvoice()
		inv.Number, inv.Recipient, inv.PlaceOfSupply, inv.Date = s.number, s.client, s.pos, s.date
		if _, err := r.Put(inv, now); err != nil {
			t.Fatalf("Put(%s): %v", s.number, err)
		}
	}

	costed, failures := r.CostAll(asOf)
	if len(failures) != 0 {
		t.Fatalf("failures: %v", failures)
	}
	out, err := BuildGSTR1(costed, r.Supplier, "2026-12")
	if err != nil {
		t.Fatalf("BuildGSTR1: %v", err)
	}
	if out.Invoices != 3 {
		t.Errorf("invoices = %d, want 3 (the November one belongs to another period)", out.Invoices)
	}
	if out.Recipients != 2 {
		t.Errorf("recipients = %d, want 2", out.Recipients)
	}
	for _, ctin := range out.Document.B2B {
		if ctin.CTIN == clientKarnataka().GSTIN && len(ctin.Inv) != 2 {
			t.Errorf("the Karnataka client has %d invoices, want 2", len(ctin.Inv))
		}
		for _, inv := range ctin.Inv {
			// Both fixture lines are at 18%, so they roll into one rate row.
			if len(inv.Itms) != 1 {
				t.Errorf("invoice %s has %d rate rows, want 1", inv.Inum, len(inv.Itms))
			}
			for _, item := range inv.Itms {
				if RateBP(item.ItmDet.Rt) != 1800 {
					t.Errorf("rate row = %s, want 18", RateBP(item.ItmDet.Rt).Percent())
				}
			}
		}
	}

	// The rate roll-up has to reconcile with the invoice it came from.
	var exported Paise
	for _, ctin := range out.Document.B2B {
		for _, inv := range ctin.Inv {
			var rowTax Paise
			var rowTaxable Paise
			for _, item := range inv.Itms {
				rowTaxable += Paise(item.ItmDet.Txval)
				rowTax += Paise(item.ItmDet.Iamt) + Paise(item.ItmDet.Camt) + Paise(item.ItmDet.Samt)
			}
			if rowTaxable+rowTax != Paise(inv.Val) {
				t.Errorf("invoice %s: rate rows sum to %s but the invoice value is %s",
					inv.Inum, rowTaxable+rowTax, Paise(inv.Val))
			}
			exported += Paise(inv.Val)
		}
	}
	if exported != out.Total {
		t.Errorf("the exported invoice values sum to %s, the summary says %s", exported, out.Total)
	}

	raw, err := out.Document.Encode()
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if !strings.Contains(string(raw), `"fp": "122026"`) {
		t.Errorf("the export does not carry the period as the layout writes it:\n%s", raw)
	}
}

func TestGSTR1FlagsAnInvoiceThatNeededAnIRNAndHasNone(t *testing.T) {
	r := confirmedRegister(t)
	saved, err := r.Put(sampleInvoice(), time.Now())
	if err != nil {
		t.Fatalf("Put: %v", err)
	}
	costed, err := Cost(saved, r.Supplier, &r.Catalogue, r.Params, r.States(), NewDay(2026, time.December, 15))
	if err != nil {
		t.Fatalf("Cost: %v", err)
	}
	if costed.EInvoice.Decision != DecisionRequired {
		t.Fatalf("the fixture should need an IRN; decision = %q", costed.EInvoice.Decision)
	}
	out, err := BuildGSTR1([]*Costed{costed}, r.Supplier, "2026-12")
	if err != nil {
		t.Fatalf("BuildGSTR1: %v", err)
	}
	var blocked bool
	for _, f := range out.Findings {
		if f.Level == Fix && strings.Contains(f.Text, "need an IRN") {
			blocked = true
		}
	}
	if !blocked {
		t.Errorf("an invoice that needed an IRN and has none is not flagged: %+v", out.Findings)
	}
}

func TestGSTR1LeavesOutUnregisteredRecipientsAndSaysSo(t *testing.T) {
	r := confirmedRegister(t)
	inv := sampleInvoice()
	inv.Recipient = clientUnregistered()
	inv.Basis = PosAddressOnRecord
	saved, err := r.Put(inv, time.Now())
	if err != nil {
		t.Fatalf("Put: %v", err)
	}
	costed, err := Cost(saved, r.Supplier, &r.Catalogue, r.Params, r.States(), NewDay(2026, time.December, 15))
	if err != nil {
		t.Fatalf("Cost: %v", err)
	}
	out, err := BuildGSTR1([]*Costed{costed}, r.Supplier, "2026-12")
	if err != nil {
		t.Fatalf("BuildGSTR1: %v", err)
	}
	if out.Invoices != 0 {
		t.Errorf("invoices = %d; a B2C invoice does not belong in the B2B section", out.Invoices)
	}
	var told bool
	for _, f := range out.Findings {
		if strings.Contains(f.Text, "unregistered recipients and are NOT in this export") {
			told = true
		}
	}
	if !told {
		t.Errorf("the operator is not told what was left out: %+v", out.Findings)
	}
}

func TestGSTR1Period(t *testing.T) {
	for _, c := range []struct {
		in      string
		wantKey string
		wantErr bool
	}{
		{"2026-12", "122026", false},
		{"2026-01", "012026", false},
		{"2026-13", "", true},
		{"2026", "", true},
		{"dec-2026", "", true},
		{"", "", true},
	} {
		key, _, err := GSTR1Period(c.in)
		if c.wantErr != (err != nil) {
			t.Fatalf("GSTR1Period(%q) error = %v, wantErr %v", c.in, err, c.wantErr)
		}
		if !c.wantErr && key != c.wantKey {
			t.Errorf("GSTR1Period(%q) = %q, want %q", c.in, key, c.wantKey)
		}
	}
}

// ───────── checking the portal's reply ─────────

func signedQR(t *testing.T, payload map[string]string) string {
	t.Helper()
	body, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshalling the fake reply: %v", err)
	}
	return "eyJhbGciOiJSUzI1NiJ9." + base64.RawURLEncoding.EncodeToString(body) + ".not-a-real-signature"
}

func TestCheckPortalReplyCatchesAReplyFiledAgainstTheWrongInvoice(t *testing.T) {
	r := confirmedRegister(t)
	saved, err := r.Put(sampleInvoice(), time.Now())
	if err != nil {
		t.Fatalf("Put: %v", err)
	}
	costed, err := Cost(saved, r.Supplier, &r.Catalogue, r.Params, r.States(), NewDay(2026, time.December, 15))
	if err != nil {
		t.Fatalf("Cost: %v", err)
	}
	irn := strings.Repeat("ab", 32)

	matching := map[string]string{
		"Irn":         irn,
		"SellerGstin": r.Supplier.GSTIN,
		"BuyerGstin":  saved.Recipient.GSTIN,
		"DocNo":       saved.Number,
		"DocDt":       "10/12/2026",
		"TotInvVal":   costed.Total.Rupees(),
	}
	wrongInvoice := map[string]string{
		"Irn":         irn,
		"SellerGstin": r.Supplier.GSTIN,
		"BuyerGstin":  clientMaharashtra().GSTIN,
		"DocNo":       "SE/2026-27/0099",
		"DocDt":       "11/12/2026",
		"TotInvVal":   "1.00",
	}

	cases := []struct {
		name         string
		qr           string
		wantBlocking int
		wantText     string
	}{
		{"matching reply", signedQR(t, matching), 0, "field(s) in the signed QR were compared"},
		{"reply from another invoice", signedQR(t, wrongInvoice), 4, "does not belong to this invoice"},
		{"not a signed token at all", "just-a-string", 0, "could not be decoded"},
		{"decodes but carries nothing known", signedQR(t, map[string]string{"Foo": "bar"}), 0, "NOTHING about this reply was checked"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			record := PortalRecord{IRN: irn, AckNo: "1", SignedQR: c.qr}
			findings := CheckPortalReply(record, costed)
			blocking := 0
			joined := ""
			for _, f := range findings {
				if f.Level == Fix {
					blocking++
				}
				joined += f.Text + "\n"
			}
			if blocking != c.wantBlocking {
				t.Errorf("blocking findings = %d, want %d:\n%s", blocking, c.wantBlocking, joined)
			}
			if !strings.Contains(joined, c.wantText) {
				t.Errorf("the findings do not say %q:\n%s", c.wantText, joined)
			}
			// Every report says the signature was not checked. Always.
			if !strings.Contains(joined, "did NOT check the portal's signature") {
				t.Errorf("a report that does not disclaim signature checking:\n%s", joined)
			}
		})
	}
}

func TestRecordingAReplyRequiresTheWholeReply(t *testing.T) {
	r := confirmedRegister(t)
	now := time.Now()
	saved, err := r.Put(sampleInvoice(), now)
	if err != nil {
		t.Fatalf("Put: %v", err)
	}
	costed, err := Cost(saved, r.Supplier, &r.Catalogue, r.Params, r.States(), NewDay(2026, time.December, 15))
	if err != nil {
		t.Fatalf("Cost: %v", err)
	}
	if err := MarkPrepared(saved, now); err != nil {
		t.Fatalf("MarkPrepared: %v", err)
	}
	if err := MarkUploaded(saved, NewDay(2026, time.December, 12), "GSP", now); err != nil {
		t.Fatalf("MarkUploaded: %v", err)
	}

	irn := strings.Repeat("cd", 32)
	for _, c := range []struct {
		name string
		in   PortalRecord
	}{
		{"no IRN", PortalRecord{AckNo: "1", SignedQR: "a.b.c"}},
		{"no acknowledgement", PortalRecord{IRN: irn, SignedQR: "a.b.c"}},
		{"no signed QR", PortalRecord{IRN: irn, AckNo: "1"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			if err := RecordPortalReply(costed, c.in, now); err == nil {
				t.Error("an incomplete reply should be refused")
			}
			if saved.Portal != nil {
				t.Fatal("a refused reply left a portal record behind")
			}
			if saved.Status != StatusUploaded {
				t.Fatalf("a refused reply moved the status to %q", saved.Status)
			}
		})
	}
}

// A recorded portal reply that disagrees with its invoice has to be visible on
// the invoice itself, not only inside the portal record — but it must not stamp
// DRAFT on a document the portal has already referenced.
func TestAMismatchedPortalReplyShowsOnTheInvoice(t *testing.T) {
	r := confirmedRegister(t)
	now := time.Now()
	asOf := NewDay(2026, time.December, 15)
	saved, err := r.Put(sampleInvoice(), now)
	if err != nil {
		t.Fatalf("Put: %v", err)
	}
	costed, err := Cost(saved, r.Supplier, &r.Catalogue, r.Params, r.States(), asOf)
	if err != nil {
		t.Fatalf("Cost: %v", err)
	}
	if err := MarkPrepared(saved, now); err != nil {
		t.Fatalf("MarkPrepared: %v", err)
	}
	if err := MarkUploaded(saved, NewDay(2026, time.December, 12), "GSP", now); err != nil {
		t.Fatalf("MarkUploaded: %v", err)
	}
	irn := strings.Repeat("ef", 32)
	wrong := signedQR(t, map[string]string{
		"Irn": irn, "SellerGstin": r.Supplier.GSTIN, "BuyerGstin": clientMaharashtra().GSTIN,
		"DocNo": "SE/2026-27/0099", "DocDt": "11/12/2026", "TotInvVal": "1.00",
	})
	if err := RecordPortalReply(costed, PortalRecord{IRN: irn, AckNo: "1", SignedQR: wrong}, now); err != nil {
		t.Fatalf("RecordPortalReply: %v", err)
	}

	again, err := Cost(saved, r.Supplier, &r.Catalogue, r.Params, r.States(), asOf)
	if err != nil {
		t.Fatalf("Cost: %v", err)
	}
	var surfaced int
	for _, f := range again.Findings {
		if strings.Contains(f.Text, "disagrees with it") {
			surfaced++
			if f.Level != Warn {
				t.Errorf("the disagreement is at level %q; it must warn, not block a locked invoice", f.Level)
			}
		}
	}
	if surfaced == 0 {
		t.Errorf("the disagreement does not show on the invoice: %+v", again.Findings)
	}
	if again.Draft {
		t.Error("an invoice the portal has already referenced must not be stamped DRAFT")
	}
}
