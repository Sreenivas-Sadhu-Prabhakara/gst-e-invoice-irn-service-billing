package billing

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// ─────────────────────────────────────────────────────────────────────────────
// The GSTR-1 export
//
// THIS FILE IS THE ONLY PLACE THE GSTR-1 LAYOUT IS DEFINED. If it has to
// change, it changes here and nowhere else.
//
// The layout below is THIS TOOL'S OWN WORKING LAYOUT. The GST Network publishes
// a return offline-utility schema; this tool cannot fetch it and cannot verify
// it, so these field names and this nesting may differ from the current
// version. The export is a starting point to be checked against the schema the
// offline utility you file with is on. It is NOT a filed return and filing it
// unchecked is not something this tool supports.
//
// GSTR1Notice below says this in the interface; the README and the explainer
// repeat it.
// ─────────────────────────────────────────────────────────────────────────────

// GSTR1Notice appears in the interface wherever the export appears.
const GSTR1Notice = "This export is this tool's own working layout for the B2B section of GSTR-1, NOT a copy of the GST Network's published return schema, which this tool cannot fetch or verify. Check it against the schema your offline utility is on before you file. It is a working file, not a filed return, and this tool files nothing."

// GSTR1LayoutVersion names the layout this file writes.
const GSTR1LayoutVersion = "openmsme-field-service-gstr1-b2b-working-layout-v1"

// GSTR1 is the export document.
type GSTR1 struct {
	Gstin   string      `json:"gstin"`
	FP      string      `json:"fp"`
	Version string      `json:"version"`
	B2B     []gstr1CTIN `json:"b2b"`
}

type gstr1CTIN struct {
	CTIN string     `json:"ctin"`
	Inv  []gstr1Inv `json:"inv"`
}

type gstr1Inv struct {
	Inum   string      `json:"inum"`
	Idt    string      `json:"idt"`
	Val    amount      `json:"val"`
	Pos    string      `json:"pos"`
	Rchrg  string      `json:"rchrg"`
	InvTyp string      `json:"inv_typ"`
	Itms   []gstr1Item `json:"itms"`
}

type gstr1Item struct {
	Num    int           `json:"num"`
	ItmDet gstr1ItemDets `json:"itm_det"`
}

type gstr1ItemDets struct {
	Rt    rate   `json:"rt"`
	Txval amount `json:"txval"`
	Iamt  amount `json:"iamt"`
	Camt  amount `json:"camt"`
	Samt  amount `json:"samt"`
	Csamt amount `json:"csamt"`
}

// GSTR1Result is the export and everything the operator has to be told about it.
type GSTR1Result struct {
	Notice        string    `json:"notice"`
	LayoutVersion string    `json:"layoutVersion"`
	Period        string    `json:"period"`
	Document      *GSTR1    `json:"document"`
	Invoices      int       `json:"invoices"`
	Recipients    int       `json:"recipients"`
	Taxable       Paise     `json:"taxable"`
	Tax           Split     `json:"tax"`
	Total         Paise     `json:"total"`
	Findings      []Finding `json:"findings"`
}

// GSTR1Period turns a yyyy-mm string into the MMYYYY the layout carries, and
// refuses anything else rather than guessing a period.
func GSTR1Period(raw string) (key string, label string, err error) {
	text := strings.TrimSpace(raw)
	if len(text) != 7 || text[4] != '-' {
		return "", "", fmt.Errorf("%q is not a month written as yyyy-mm", text)
	}
	day, err := ParseDay(text + "-01")
	if err != nil {
		return "", "", fmt.Errorf("%q is not a month written as yyyy-mm", text)
	}
	return fmt.Sprintf("%02d%04d", int(day.Month), day.Year), text, nil
}

// BuildGSTR1 groups the invoices of one month into the B2B section.
//
// An invoice goes in on its own merits: whether it has an IRN or not. Invoices
// that needed an IRN and do not have one recorded are reported as a blocking
// finding, because a return that silently leaves out — or silently includes —
// an invoice in that state is the kind of quiet wrongness that only surfaces in
// a notice months later.
//
// An empty period produces an empty export AND a finding saying the period held
// no invoices. It never reads as a clean month.
func BuildGSTR1(costedInvoices []*Costed, supplier Party, period string) (*GSTR1Result, error) {
	key, label, err := GSTR1Period(period)
	if err != nil {
		return nil, err
	}
	if err := supplier.Validate("supplier"); err != nil {
		return nil, err
	}
	if !supplier.Registered() {
		return nil, fmt.Errorf("a GSTR-1 export needs your own GSTIN; none is on file under Settings")
	}

	out := &GSTR1Result{
		Notice:        GSTR1Notice,
		LayoutVersion: GSTR1LayoutVersion,
		Period:        label,
		Document:      &GSTR1{Gstin: supplier.GSTIN, FP: key, Version: GSTR1LayoutVersion},
		Findings:      []Finding{},
	}

	byCTIN := map[string][]gstr1Inv{}
	var missingIRN, draft, unregistered []string

	for _, costed := range costedInvoices {
		inv := costed.Invoice
		if inv.Date.Zero() || fmt.Sprintf("%04d-%02d", inv.Date.Year, int(inv.Date.Month)) != label {
			continue
		}
		if !inv.Recipient.Registered() {
			unregistered = append(unregistered, inv.Number)
			continue
		}
		if costed.Draft {
			draft = append(draft, inv.Number)
		}
		if costed.EInvoice.Decision == DecisionRequired && inv.Portal == nil {
			missingIRN = append(missingIRN, inv.Number)
		}

		row := gstr1Inv{
			Inum:   inv.Number,
			Idt:    portalDate(inv.Date),
			Val:    amount(costed.Total),
			Pos:    inv.PlaceOfSupply,
			Rchrg:  "N",
			InvTyp: "R",
			Itms:   make([]gstr1Item, 0, len(costed.Lines)),
		}
		// GSTR-1 reports by rate, not by line, so lines at the same rate are
		// rolled together. The roll-up sums the line figures exactly; it never
		// recomputes tax on the total, which would not match what the invoice
		// shows.
		type bucket struct {
			taxable Paise
			tax     Split
		}
		buckets := map[RateBP]*bucket{}
		var rates []RateBP
		for _, line := range costed.Lines {
			b, seen := buckets[line.Rate]
			if !seen {
				b = &bucket{}
				buckets[line.Rate] = b
				rates = append(rates, line.Rate)
			}
			b.taxable += line.Taxable
			b.tax = b.tax.Add(line.Tax)
		}
		sort.Slice(rates, func(i, j int) bool { return rates[i] < rates[j] })
		for i, r := range rates {
			b := buckets[r]
			row.Itms = append(row.Itms, gstr1Item{
				Num: i + 1,
				ItmDet: gstr1ItemDets{
					Rt:    rate(r),
					Txval: amount(b.taxable),
					Iamt:  amount(b.tax.IGST),
					Camt:  amount(b.tax.CGST),
					Samt:  amount(b.tax.SGST),
					Csamt: 0,
				},
			})
		}

		byCTIN[inv.Recipient.GSTIN] = append(byCTIN[inv.Recipient.GSTIN], row)
		out.Invoices++
		out.Taxable += costed.Taxable
		out.Tax = out.Tax.Add(costed.Tax)
		out.Total += costed.Total
	}

	ctins := make([]string, 0, len(byCTIN))
	for ctin := range byCTIN {
		ctins = append(ctins, ctin)
	}
	sort.Strings(ctins)
	for _, ctin := range ctins {
		rows := byCTIN[ctin]
		sort.Slice(rows, func(i, j int) bool { return rows[i].Inum < rows[j].Inum })
		out.Document.B2B = append(out.Document.B2B, gstr1CTIN{CTIN: ctin, Inv: rows})
	}
	out.Recipients = len(ctins)
	if out.Document.B2B == nil {
		out.Document.B2B = []gstr1CTIN{}
	}

	out.Findings = append(out.Findings, Finding{Note, GSTR1Notice, ""})
	if out.Invoices == 0 {
		out.Findings = append(out.Findings, Finding{Warn,
			fmt.Sprintf("There are no business-to-business invoices on this register for %s, so this export is empty. An empty export is not a filed nil return and does not mean there is nothing to file: invoices you have not entered here cannot appear in it.", label), ""})
	}
	if len(missingIRN) > 0 {
		out.Findings = append(out.Findings, Finding{Fix,
			fmt.Sprintf("%d invoice(s) in this period need an IRN on this tool's own applicability check and have none recorded: %s. An invoice that needed an IRN and was issued without one is not a valid tax invoice. Settle these before you file.",
				len(missingIRN), strings.Join(missingIRN, ", ")), "Rule 48(5) CGST Rules"})
	}
	if len(draft) > 0 {
		out.Findings = append(out.Findings, Finding{Fix,
			fmt.Sprintf("%d invoice(s) in this period are still drafts and their figures are not settled: %s.", len(draft), strings.Join(draft, ", ")), ""})
	}
	if len(unregistered) > 0 {
		out.Findings = append(out.Findings, Finding{Warn,
			fmt.Sprintf("%d invoice(s) in this period are to unregistered recipients and are NOT in this export: %s. They belong in the B2C sections of the return, which this tool does not produce.",
				len(unregistered), strings.Join(unregistered, ", ")), ""})
	}
	return out, nil
}

// Encode writes the export file. Like the e-invoice payload it is written
// clean, because an extra key would be an extra key the offline utility
// rejects; the notice travels with the interface, the README and the explainer.
func (g *GSTR1) Encode() ([]byte, error) {
	raw, err := json.MarshalIndent(g, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("could not write the GSTR-1 export: %w", err)
	}
	return append(raw, '\n'), nil
}
