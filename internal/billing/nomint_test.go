package billing

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// This file is the guard on the single most serious thing this tool could get
// wrong.
//
// An Invoice Reference Number is issued by the government Invoice Registration
// Portal and the e-invoice QR code is signed by the portal. A locally produced
// one would be a fake, and a business-to-business invoice carrying a fake IRN
// costs the recipient the input tax credit the whole mechanism exists to give
// them, while exposing the issuer.
//
// Three tests, from three directions:
//
//  1. No source file in this whole repository imports anything a hash or a
//     signature could be made with.
//  2. Walking an invoice through every step the tool offers, from an empty
//     register to a prepared payload and on through a GSTR-1 export, produces
//     nothing anywhere in any output that has the shape of an IRN.
//  3. The only function that writes an IRN reads it from its argument, and
//     refuses to run until the operator has said they uploaded the payload.

// irnShaped matches a 64-character hexadecimal run, which is the shape of an
// IRN. The word boundaries stop it matching a longer hex string.
var irnShaped = regexp.MustCompile(`\b[0-9a-fA-F]{64}\b`)

// forbiddenImports are the packages an IRN or a signature could be produced
// with. None of them has any business in this tool. If a future change needs
// one of them for something else entirely, that change has to come with a very
// good answer to this test rather than an edit to this list.
var forbiddenImports = []string{
	"crypto/sha256", "crypto/sha512", "crypto/md5", "crypto/sha1",
	"crypto/hmac", "crypto/rsa", "crypto/ecdsa", "crypto/ed25519",
	"crypto/rand", "hash/fnv", "hash/crc32", "hash/crc64", "hash/adler32",
}

func TestNoPackageThatCouldMintAnIRNIsImported(t *testing.T) {
	root := repoRoot(t)
	fset := token.NewFileSet()
	checked := 0

	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			if name := info.Name(); name == ".git" || name == ".tmp" || name == "docs" || name == "web" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		file, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatalf("could not parse %s: %v", path, err)
		}
		checked++
		for _, imported := range file.Imports {
			name := strings.Trim(imported.Path.Value, `"`)
			for _, forbidden := range forbiddenImports {
				if name == forbidden {
					t.Errorf("%s imports %q. This tool must not be able to produce an IRN or a signature of its own.",
						path, name)
				}
			}
		}
		// Belt and braces: nothing anywhere should be named as though it mints
		// one.
		if ast.IsExported(file.Name.Name) {
			_ = file.Name
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walking the repository: %v", err)
	}
	if checked < 5 {
		t.Fatalf("only %d non-test Go files were checked; the walk is not finding the source", checked)
	}
}

func TestNoFunctionNameSuggestsMintingAnIRN(t *testing.T) {
	root := repoRoot(t)
	fset := token.NewFileSet()
	banned := []string{"generateirn", "mintirn", "makeirn", "computeirn", "createirn", "deriveirn", "signqr", "signinvoice", "generateqr"}

	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			if info != nil && info.IsDir() {
				if name := info.Name(); name == ".git" || name == ".tmp" {
					return filepath.SkipDir
				}
			}
			return err
		}
		file, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			t.Fatalf("could not parse %s: %v", path, err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			fn, ok := n.(*ast.FuncDecl)
			if !ok {
				return true
			}
			lowered := strings.ToLower(fn.Name.Name)
			for _, bad := range banned {
				if strings.Contains(lowered, bad) {
					t.Errorf("%s declares %s. Nothing in this tool produces an IRN or signs a QR code.", path, fn.Name.Name)
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatalf("walking the repository: %v", err)
	}
}

// TestNothingTheToolProducesContainsAnIRN drives an invoice through the whole
// flow and inspects every byte of every output for something IRN-shaped.
func TestNothingTheToolProducesContainsAnIRN(t *testing.T) {
	r := confirmedRegister(t)
	now := time.Date(2026, time.December, 15, 10, 0, 0, 0, time.UTC)
	asOf := NewDay(2026, time.December, 15)

	inv := sampleInvoice()
	saved, err := r.Put(inv, now)
	if err != nil {
		t.Fatalf("Put: %v", err)
	}

	costed, err := Cost(saved, r.Supplier, &r.Catalogue, r.Params, r.States(), asOf)
	if err != nil {
		t.Fatalf("Cost: %v", err)
	}
	if costed.Draft {
		t.Fatalf("fixture should not be a draft; blockers: %v", costed.Blockers)
	}

	payload, err := BuildPayload(costed)
	if err != nil {
		t.Fatalf("BuildPayload: %v", err)
	}
	payloadBytes, err := payload.Encode()
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if err := MarkPrepared(saved, now); err != nil {
		t.Fatalf("MarkPrepared: %v", err)
	}

	gstr1, err := BuildGSTR1([]*Costed{costed}, r.Supplier, "2026-12")
	if err != nil {
		t.Fatalf("BuildGSTR1: %v", err)
	}
	gstr1Bytes, err := gstr1.Document.Encode()
	if err != nil {
		t.Fatalf("GSTR-1 Encode: %v", err)
	}

	costedBytes, err := json.Marshal(costed)
	if err != nil {
		t.Fatalf("marshalling the costed invoice: %v", err)
	}
	registerBytes, err := json.Marshal(r)
	if err != nil {
		t.Fatalf("marshalling the register: %v", err)
	}

	for name, out := range map[string][]byte{
		"e-invoice payload": payloadBytes,
		"GSTR-1 export":     gstr1Bytes,
		"costed invoice":    costedBytes,
		"whole register":    registerBytes,
	} {
		if match := irnShaped.Find(out); match != nil {
			t.Errorf("the %s contains something IRN-shaped (%q). This tool must never produce one.", name, match)
		}
	}

	// And the invoice itself still has no portal record at all.
	if saved.Portal != nil {
		t.Errorf("preparing a payload left a portal record on the invoice: %+v", saved.Portal)
	}
	if saved.Status != StatusPrepared {
		t.Errorf("after preparing, status is %q; want %q — nothing may advance further on its own", saved.Status, StatusPrepared)
	}
}

// TestAnIRNOnlyEverComesFromTheOperator proves the state machine: an IRN cannot
// be recorded before the operator has said they uploaded, and the value that
// lands on the record is exactly the value that was passed in.
func TestAnIRNOnlyEverComesFromTheOperator(t *testing.T) {
	r := confirmedRegister(t)
	now := time.Date(2026, time.December, 15, 10, 0, 0, 0, time.UTC)
	asOf := NewDay(2026, time.December, 15)
	saved, err := r.Put(sampleInvoice(), now)
	if err != nil {
		t.Fatalf("Put: %v", err)
	}
	costed, err := Cost(saved, r.Supplier, &r.Catalogue, r.Params, r.States(), asOf)
	if err != nil {
		t.Fatalf("Cost: %v", err)
	}

	fromPortal := PortalRecord{
		IRN:      strings.Repeat("ab", 32),
		AckNo:    "112410000000001",
		AckDate:  "2026-12-15 11:04:00",
		SignedQR: "header.payload.signature",
	}

	// Draft: nothing to have uploaded.
	if err := RecordPortalReply(costed, fromPortal, now); err == nil {
		t.Fatal("recording an IRN against a draft invoice should be refused")
	}
	if err := MarkUploaded(saved, asOf, "GSP", now); err == nil {
		t.Fatal("marking a draft uploaded should be refused — there is nothing to have uploaded")
	}

	// Prepared, then marked uploaded by the operator, then the reply.
	if err := MarkPrepared(saved, now); err != nil {
		t.Fatalf("MarkPrepared: %v", err)
	}
	if err := RecordPortalReply(costed, fromPortal, now); err == nil {
		t.Fatal("recording an IRN before the operator marked it uploaded should be refused")
	}
	if err := MarkUploaded(saved, asOf, "GSP", now); err != nil {
		t.Fatalf("MarkUploaded: %v", err)
	}
	if saved.Portal != nil {
		t.Fatal("marking uploaded must not create a portal record")
	}
	if err := RecordPortalReply(costed, fromPortal, now); err != nil {
		t.Fatalf("RecordPortalReply: %v", err)
	}
	if saved.Portal == nil {
		t.Fatal("the portal record was not stored")
	}
	if saved.Portal.IRN != strings.ToLower(fromPortal.IRN) {
		t.Errorf("stored IRN %q is not the one passed in (%q) — it must be recorded, never derived",
			saved.Portal.IRN, fromPortal.IRN)
	}
	if saved.Status != StatusIRNRecorded {
		t.Errorf("status is %q, want %q", saved.Status, StatusIRNRecorded)
	}

	// Locked from here.
	if _, err := r.Put(sampleInvoice(), now); err == nil {
		t.Error("an invoice carrying an IRN must not be editable")
	}
	if err := r.Remove(saved.Number); err == nil {
		t.Error("an invoice carrying an IRN must not be deletable")
	}
	if err := RecordPortalReply(costed, fromPortal, now); err == nil {
		t.Error("an IRN must not be recorded twice")
	}
}

func TestValidateIRNRefusesAnythingButAPortalShapedValue(t *testing.T) {
	cases := []struct {
		name string
		in   string
		ok   bool
	}{
		{"empty", "", false},
		{"too short", strings.Repeat("a", 63), false},
		{"too long", strings.Repeat("a", 65), false},
		{"not hex", strings.Repeat("a", 63) + "z", false},
		{"64 hex", strings.Repeat("0123456789abcdef", 4), true},
		{"upper case is lowered", strings.Repeat("ABCDEF0123456789", 4), true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := ValidateIRN(c.in)
			if c.ok != (err == nil) {
				t.Fatalf("ValidateIRN(%q) error = %v, want ok=%v", c.in, err, c.ok)
			}
			if c.ok && got != strings.ToLower(strings.TrimSpace(c.in)) {
				t.Errorf("ValidateIRN returned %q, want the input lowered", got)
			}
		})
	}
}

// repoRoot walks up from the package directory to the module root.
func repoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	for i := 0; i < 6; i++ {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		dir = filepath.Dir(dir)
	}
	t.Fatal("could not find the module root")
	return ""
}
