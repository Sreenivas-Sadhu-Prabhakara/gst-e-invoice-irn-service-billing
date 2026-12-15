package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// irnShaped matches a 64-character hexadecimal run — the shape of an IRN.
var irnShaped = regexp.MustCompile(`\b[0-9a-fA-F]{64}\b`)

func newTestServer(t *testing.T) (*Server, *Store) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "register.json")
	store, err := OpenStore(path)
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	s := NewServer(store, os.DirFS("web"))
	s.now = func() time.Time { return time.Date(2026, time.December, 15, 10, 0, 0, 0, time.UTC) }
	return s, store
}

func call(t *testing.T, s *Server, method, path string, body any) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	var reader *bytes.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshalling the request: %v", err)
		}
		reader = bytes.NewReader(raw)
	} else {
		reader = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, reader)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	var parsed map[string]any
	if rec.Body.Len() > 0 && strings.HasPrefix(rec.Header().Get("Content-Type"), "application/json") {
		if err := json.Unmarshal(rec.Body.Bytes(), &parsed); err != nil {
			parsed = nil
		}
	}
	return rec, parsed
}

// setUp walks the API through the setup an operator has to do before an invoice
// can leave draft, which is itself the proof that the setup is required.
func setUp(t *testing.T, s *Server) {
	t.Helper()
	rec, _ := call(t, s, "PUT", "/api/settings", map[string]any{
		"supplier": map[string]any{
			"name": "Surya Electricals and Services", "gstin": "29AABCU9603R1ZX", "stateCode": "29",
			"address1": "14, 3rd Cross, Rajajinagar", "city": "Bengaluru", "pincode": "560010",
		},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("saving the supplier: %d %s", rec.Code, rec.Body.String())
	}
	rec, _ = call(t, s, "PUT", "/api/settings", map[string]any{
		"params": map[string]any{
			"eInvoiceTurnover": map[string]any{
				"value": 5000000000, "set": true, "confirmed": true,
				"source": "checked by our accountant", "effectiveFrom": "2023-08-01",
			},
			"reportingWindowDays": map[string]any{"value": 0, "set": false, "effectiveFrom": ""},
			"turnoverPaise":       8200000000,
			"turnoverSet":         true,
			"turnoverBasis":       "FY 2024-25",
		},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("saving the parameters: %d %s", rec.Code, rec.Body.String())
	}
	rec, _ = call(t, s, "PUT", "/api/service", map[string]any{
		"key": "AMC quarterly visit", "sac": "998719", "rate": 1800,
		"source": "checked by our accountant", "effectiveFrom": "2022-07-18", "confirmed": true,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("saving the service: %d %s", rec.Code, rec.Body.String())
	}
}

func sampleBody() map[string]any {
	return map[string]any{
		"number": "SE/2026-27/0041",
		"date":   "2026-12-10",
		"recipient": map[string]any{
			"name": "Nandi Foods Private Limited", "gstin": "29AAACI1681G1ZB", "stateCode": "29",
			"address1": "Plot 22, Peenya", "city": "Bengaluru", "pincode": "560058",
		},
		"basis":         "immovable-property",
		"placeOfSupply": "29",
		"siteAddress":   "Plot 22, Peenya Industrial Area",
		"lines": []map[string]any{
			{"service": "AMC quarterly visit", "description": "Quarterly maintenance of 3 boards",
				"unit": "NOS", "qty": 1000, "unitRate": 1200000, "discount": 0},
		},
	}
}

// A brand-new register has nothing in it and says what is missing, rather than
// offering a working-looking tool with guessed figures behind it.
func TestAFreshRegisterSaysWhatIsMissing(t *testing.T) {
	s, _ := newTestServer(t)
	rec, body := call(t, s, "GET", "/api/state", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/state = %d", rec.Code)
	}
	if services, ok := body["services"].([]any); !ok || len(services) != 0 {
		t.Errorf("a fresh register ships with services: %v", body["services"])
	}
	unconfirmed, _ := body["unconfirmed"].([]any)
	if len(unconfirmed) == 0 {
		t.Error("a fresh register does not say what is unconfirmed")
	}
	params, _ := body["params"].(map[string]any)
	threshold, _ := params["eInvoiceTurnover"].(map[string]any)
	if threshold["set"] == true {
		t.Error("the turnover threshold ships set; it must ship unset")
	}
	notices, _ := body["notices"].(map[string]any)
	for _, key := range []string{"irn", "payload", "gstr1", "sac", "rounding"} {
		if text, _ := notices[key].(string); text == "" {
			t.Errorf("the %q notice is empty", key)
		}
	}
	if irn, _ := notices["irn"].(string); !strings.Contains(irn, "does not create an IRN") {
		t.Errorf("the IRN notice does not say the tool creates none: %q", irn)
	}
}

// The whole flow over the API, with the IRN coming in from outside at the one
// point it is allowed to.
func TestTheWholeFlowOverTheAPI(t *testing.T) {
	s, _ := newTestServer(t)
	setUp(t, s)

	rec, body := call(t, s, "PUT", "/api/invoice", sampleBody())
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT /api/invoice = %d %s", rec.Code, rec.Body.String())
	}
	costed, _ := body["costed"].(map[string]any)
	if costed["draft"] == true {
		t.Fatalf("the invoice is a draft after a complete setup: %v", costed["blockers"])
	}
	// ₹12,000 at 18% intra-state: ₹1,080 CGST + ₹1,080 SGST, total ₹14,160.
	if total, _ := costed["total"].(float64); int64(total) != 1416000 {
		t.Errorf("total = %v paise, want 1416000", total)
	}
	if body["payload"] == nil || body["payload"] == "" {
		t.Error("no payload preview came back")
	}

	// Preparing writes a payload and nothing more.
	rec, prepared := call(t, s, "POST", "/api/prepare?number=SE%2F2026-27%2F0041", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/prepare = %d %s", rec.Code, rec.Body.String())
	}
	if prepared["status"] != "prepared" {
		t.Errorf("status after preparing = %v, want prepared", prepared["status"])
	}
	if payload, _ := prepared["payload"].(string); irnShaped.MatchString(payload) {
		t.Error("the prepared payload contains something IRN-shaped")
	}

	// The reply cannot be recorded before the operator says they uploaded.
	irn := strings.Repeat("ab", 32)
	reply := map[string]any{
		"number": "SE/2026-27/0041",
		"reply": map[string]any{
			"irn": irn, "ackNo": "112410000000001", "ackDate": "2026-12-15 11:04:00",
			"signedQr": "header.payload.signature", "channel": "our GSP",
		},
	}
	if rec, _ := call(t, s, "POST", "/api/portal-reply", reply); rec.Code == http.StatusOK {
		t.Fatal("recording an IRN before the upload was marked should be refused")
	}

	rec, _ = call(t, s, "POST", "/api/uploaded", map[string]any{
		"number": "SE/2026-27/0041", "uploadedOn": "2026-12-12", "channel": "our GSP",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/uploaded = %d %s", rec.Code, rec.Body.String())
	}

	rec, after := call(t, s, "POST", "/api/portal-reply", reply)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/portal-reply = %d %s", rec.Code, rec.Body.String())
	}
	costed, _ = after["costed"].(map[string]any)
	invoice, _ := costed["invoice"].(map[string]any)
	portal, _ := invoice["portal"].(map[string]any)
	if portal["irn"] != irn {
		t.Errorf("stored IRN = %v, want the one posted in", portal["irn"])
	}
	if invoice["status"] != "irn-recorded" {
		t.Errorf("status = %v, want irn-recorded", invoice["status"])
	}

	// And it is locked.
	if rec, _ := call(t, s, "PUT", "/api/invoice", sampleBody()); rec.Code == http.StatusOK {
		t.Error("an invoice carrying an IRN must not be editable over the API")
	}
	if rec, _ := call(t, s, "DELETE", "/api/invoice?number=SE%2F2026-27%2F0041", nil); rec.Code == http.StatusOK {
		t.Error("an invoice carrying an IRN must not be deletable over the API")
	}
}

// Nothing the API hands out before an operator records a reply contains an IRN.
func TestTheAPIHandsOutNoIRNOfItsOwn(t *testing.T) {
	s, _ := newTestServer(t)
	setUp(t, s)
	if rec, _ := call(t, s, "PUT", "/api/invoice", sampleBody()); rec.Code != http.StatusOK {
		t.Fatalf("PUT /api/invoice = %d %s", rec.Code, rec.Body.String())
	}
	if rec, _ := call(t, s, "POST", "/api/prepare?number=SE%2F2026-27%2F0041", nil); rec.Code != http.StatusOK {
		t.Fatal("prepare failed")
	}
	for _, path := range []string{
		"/api/state",
		"/api/invoice?number=SE%2F2026-27%2F0041",
		"/api/payload.json?number=SE%2F2026-27%2F0041",
		"/api/gstr1?period=2026-12",
		"/api/gstr1.json?period=2026-12",
	} {
		rec, _ := call(t, s, "GET", path, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s = %d %s", path, rec.Code, rec.Body.String())
		}
		if match := irnShaped.Find(rec.Body.Bytes()); match != nil {
			t.Errorf("GET %s returned something IRN-shaped: %q", path, match)
		}
	}
}

func TestAnUnknownServiceOnALineIsRefusedLoudly(t *testing.T) {
	s, _ := newTestServer(t)
	setUp(t, s)
	body := sampleBody()
	body["lines"].([]map[string]any)[0]["service"] = "Pressure washing"
	rec, parsed := call(t, s, "PUT", "/api/invoice", body)
	if rec.Code == http.StatusOK {
		t.Fatal("a line naming a service the catalogue does not hold must be refused")
	}
	if message, _ := parsed["error"].(string); !strings.Contains(message, "no SAC mapped") {
		t.Errorf("the error does not say what is wrong: %q", message)
	}
}

func TestADraftInvoiceWillNotPrepare(t *testing.T) {
	s, _ := newTestServer(t)
	// Supplier and catalogue, but no threshold: the applicability check cannot
	// decide, so the invoice stays a draft.
	if rec, _ := call(t, s, "PUT", "/api/settings", map[string]any{
		"supplier": map[string]any{
			"name": "Surya Electricals", "gstin": "29AABCU9603R1ZX", "stateCode": "29",
			"address1": "a", "city": "Bengaluru", "pincode": "560010",
		},
	}); rec.Code != http.StatusOK {
		t.Fatal("saving the supplier failed")
	}
	if rec, _ := call(t, s, "PUT", "/api/service", map[string]any{
		"key": "AMC quarterly visit", "sac": "998719", "rate": 1800,
		"source": "checked", "effectiveFrom": "2022-07-18", "confirmed": true,
	}); rec.Code != http.StatusOK {
		t.Fatal("saving the service failed")
	}

	rec, body := call(t, s, "PUT", "/api/invoice", sampleBody())
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT /api/invoice = %d %s", rec.Code, rec.Body.String())
	}
	costed, _ := body["costed"].(map[string]any)
	if costed["draft"] != true {
		t.Fatal("without a threshold the invoice must stay a draft")
	}
	einvoice, _ := costed["eInvoice"].(map[string]any)
	if einvoice["decision"] != "cannot-decide" {
		t.Errorf("decision = %v, want cannot-decide", einvoice["decision"])
	}
	if body["payloadError"] == nil || body["payloadError"] == "" {
		t.Error("a draft invoice should come back with the reason no payload was built")
	}
	if rec, _ := call(t, s, "POST", "/api/prepare?number=SE%2F2026-27%2F0041", nil); rec.Code == http.StatusOK {
		t.Error("a draft invoice must not prepare")
	}
}

// The data file is written readable by its owner and nobody else: it holds
// clients' GSTINs and the IRNs the portal issued.
func TestTheDataFileIsOwnerOnly(t *testing.T) {
	s, store := newTestServer(t)
	setUp(t, s)
	info, err := os.Stat(store.Path())
	if err != nil {
		t.Fatalf("the data file was not written: %v", err)
	}
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Errorf("the data file is mode %o, want 600", mode)
	}
}

func TestTheRegisterSurvivesARestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "register.json")
	store, err := OpenStore(path)
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	s := NewServer(store, os.DirFS("web"))
	s.now = func() time.Time { return time.Date(2026, time.December, 15, 10, 0, 0, 0, time.UTC) }
	setUp(t, s)
	if rec, _ := call(t, s, "PUT", "/api/invoice", sampleBody()); rec.Code != http.StatusOK {
		t.Fatal("saving the invoice failed")
	}

	reopened, err := OpenStore(path)
	if err != nil {
		t.Fatalf("reopening: %v", err)
	}
	again := NewServer(reopened, os.DirFS("web"))
	rec, body := call(t, again, "GET", "/api/state", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/state = %d", rec.Code)
	}
	invoices, _ := body["invoices"].([]any)
	if len(invoices) != 1 {
		t.Fatalf("after a restart the register holds %d invoices, want 1", len(invoices))
	}
	services, _ := body["services"].([]any)
	if len(services) != 1 {
		t.Errorf("after a restart the catalogue holds %d rows, want 1", len(services))
	}
}

func TestTheInterfaceIsServedAndHasNoExternalReferences(t *testing.T) {
	s, _ := newTestServer(t)
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET / = %d", rec.Code)
	}
	page := rec.Body.String()
	if !strings.Contains(page, "<title>") {
		t.Error("the page has no title")
	}
	for _, forbidden := range []string{"http://", "https://cdn", "//fonts.", "integrity="} {
		if forbidden == "http://" && strings.Contains(page, "http-equiv") {
			continue
		}
		if strings.Contains(page, forbidden) {
			t.Errorf("the page references %q; the interface must be self-contained", forbidden)
		}
	}
	// The only outward link is the hub, in the footer, which the operator
	// clicks. Nothing is fetched.
	if strings.Count(page, "https://") > 1 {
		t.Errorf("the page has %d https references; only the hub link belongs", strings.Count(page, "https://"))
	}
}

// Trap 12: every <option> in the interface carries an explicit value, and the
// interface builder in app.js sets one too.
func TestEveryOptionCarriesAnExplicitValue(t *testing.T) {
	page, err := os.ReadFile(filepath.Join("web", "index.html"))
	if err != nil {
		t.Fatalf("reading the page: %v", err)
	}
	options := regexp.MustCompile(`<option[^>]*>`).FindAllString(string(page), -1)
	if len(options) == 0 {
		t.Fatal("no options found; the check is not looking at the right file")
	}
	for _, tag := range options {
		if !strings.Contains(tag, "value=") {
			t.Errorf("an option with no explicit value: %s", tag)
		}
	}
	script, err := os.ReadFile(filepath.Join("web", "assets", "app.js"))
	if err != nil {
		t.Fatalf("reading the script: %v", err)
	}
	if !strings.Contains(string(script), "o.value = String(value)") {
		t.Error("the option builder in app.js no longer sets an explicit value")
	}
}

// The server-side guard behind the form: an unknown selection is refused rather
// than trusted, whatever the browser sent.
func TestAnUnknownSelectionIsRefusedServerSide(t *testing.T) {
	s, _ := newTestServer(t)
	setUp(t, s)
	for _, c := range []struct {
		name  string
		patch func(map[string]any)
	}{
		{"a basis the tool does not know", func(b map[string]any) { b["basis"] = "— not allocated —" }},
		{"an empty basis", func(b map[string]any) { b["basis"] = "" }},
		{"a place of supply that is not a code", func(b map[string]any) { b["placeOfSupply"] = "Karnataka" }},
		{"an empty place of supply", func(b map[string]any) { b["placeOfSupply"] = "" }},
	} {
		t.Run(c.name, func(t *testing.T) {
			body := sampleBody()
			c.patch(body)
			if rec, _ := call(t, s, "PUT", "/api/invoice", body); rec.Code == http.StatusOK {
				t.Error("the server accepted a selection it does not know")
			}
		})
	}
}

func TestDownloadFileNamesCarryNoIdentifiers(t *testing.T) {
	s, _ := newTestServer(t)
	setUp(t, s)
	if rec, _ := call(t, s, "PUT", "/api/invoice", sampleBody()); rec.Code != http.StatusOK {
		t.Fatal("saving the invoice failed")
	}
	rec, _ := call(t, s, "GET", "/api/payload.json?number=SE%2F2026-27%2F0041", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/payload.json = %d %s", rec.Code, rec.Body.String())
	}
	disposition := rec.Header().Get("Content-Disposition")
	for _, identifier := range []string{"29AABCU9603R1ZX", "29AAACI1681G1ZB", "Nandi"} {
		if strings.Contains(disposition, identifier) {
			t.Errorf("the download file name carries %q", identifier)
		}
	}
	if strings.Contains(disposition, "/") {
		t.Errorf("the download file name carries a slash: %q", disposition)
	}
}
