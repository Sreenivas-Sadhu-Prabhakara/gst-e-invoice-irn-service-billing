package billing

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// ─────────────────────────────────────────────────────────────────────────────
// The e-invoice payload prepared for upload
//
// THIS FILE IS THE ONLY PLACE THE PAYLOAD LAYOUT IS DEFINED. If the layout has
// to change, it changes here and nowhere else.
//
// The layout below is THIS TOOL'S OWN WORKING LAYOUT. It follows the published
// e-invoice schema as this tool reads it, but this tool cannot fetch the schema
// and cannot verify it, so the field names, the document-type codes and the
// arithmetic the portal checks may differ from the current version. Check the
// payload against the schema your portal or GSP is on before you upload it.
// PayloadNotice below says this in the interface too, and the README and the
// explainer repeat it.
//
// Preparing a payload sends nothing. This tool makes no outbound connection.
// The operator uploads the file themselves and brings the reply back.
// ─────────────────────────────────────────────────────────────────────────────

// PayloadNotice is shown in the interface wherever the payload appears. It is a
// constant in this file so it cannot drift away from the layout it describes.
const PayloadNotice = "This payload is this tool's own working layout, not a copy of the published e-invoice schema, which this tool cannot fetch or verify. Check it against the schema your portal or GSP is on before uploading. Preparing it sends nothing: this tool makes no outbound connection. No IRN and no signed QR code exists until the portal returns them and you record them here."

// PayloadLayoutVersion names the layout this file writes, so a payload saved
// today can be told apart from one saved after the layout changes.
const PayloadLayoutVersion = "openmsme-field-service-einvoice-working-layout-v1"

// SchemaVersion is one version of FORM GST INV-01 and the first document date
// it applies to. The table is the only place the "Version" field is decided.
type SchemaVersion struct {
	From    Day    // first document date this version applies to; zero = from the start
	Version string // the value written into the payload's "Version" field
	Source  string
}

// schemaVersions, oldest first. Checked 22 December 2026. Notification
// 05/2026-Central Tax, para 67, makes FORM GST INV-01 "Schema (Version 1.2)"
// with effect from 1 January 2027 and changes the sample Version value from 1.1
// to 1.2. No portal notice was found on whether 1.1 is still accepted after
// that date, so the version follows the document date and SchemaNote tells the
// operator what to do if the portal refuses the file.
var schemaVersions = []SchemaVersion{
	{Version: "1.1", Source: "FORM GST INV-01, schema version 1.1, for documents dated up to 31 December 2026"},
	{From: NewDay(2027, time.January, 1), Version: "1.2",
		Source: "Notification 05/2026-Central Tax, para 67, from 1 January 2027: https://taxguru.in/wp-content/uploads/2026/10/central-tax-notification-no-05-2026-gst-rules-amended-for-2026-27.pdf"},
}

// SchemaFor returns the schema version for a document dated d.
func SchemaFor(d Day) SchemaVersion {
	out := schemaVersions[0]
	for _, v := range schemaVersions[1:] {
		if !d.Before(v.From) {
			out = v
		}
	}
	return out
}

// SchemaNote is shown beside a payload: which version it carries, and why.
func SchemaNote(d Day) string {
	v := SchemaFor(d)
	return "Schema version " + v.Version + ", chosen by the invoice date (" + v.Source + "). " +
		"No portal notice was found on whether the portal goes by the document date or the upload date, or on whether version 1.1 is still accepted after 31 December 2026: if the portal refuses this file, check the Invoice Registration Portal's release notes."
}

// amount is a money figure written into the payload as an exact JSON number
// with two decimals. It is marshalled from integer paise, so no amount in the
// payload has ever been a binary float.
type amount Paise

func (a amount) MarshalJSON() ([]byte, error) { return []byte(Paise(a).Rupees()), nil }

// quantity is a quantity written as an exact JSON number with three decimals.
type quantity Milli

func (q quantity) MarshalJSON() ([]byte, error) { return []byte(Milli(q).Units()), nil }

// rate is a GST rate written as an exact JSON number.
type rate RateBP

func (r rate) MarshalJSON() ([]byte, error) { return []byte(RateBP(r).Percent()), nil }

// Payload is the e-invoice document this tool prepares.
type Payload struct {
	Version  string        `json:"Version"`
	TranDtls tranDetails   `json:"TranDtls"`
	DocDtls  docDetails    `json:"DocDtls"`
	Seller   partyDetails  `json:"SellerDtls"`
	Buyer    buyerDetails  `json:"BuyerDtls"`
	ItemList []payloadItem `json:"ItemList"`
	ValDtls  valueDetails  `json:"ValDtls"`
}

type tranDetails struct {
	TaxSch      string `json:"TaxSch"`
	SupTyp      string `json:"SupTyp"`
	RegRev      string `json:"RegRev"`
	IgstOnIntra string `json:"IgstOnIntra"`
}

type docDetails struct {
	Typ string `json:"Typ"`
	No  string `json:"No"`
	Dt  string `json:"Dt"`
}

type partyDetails struct {
	Gstin string `json:"Gstin"`
	LglNm string `json:"LglNm"`
	Addr1 string `json:"Addr1"`
	Addr2 string `json:"Addr2,omitempty"`
	Loc   string `json:"Loc"`
	Pin   string `json:"Pin"`
	Stcd  string `json:"Stcd"`
	Ph    string `json:"Ph,omitempty"`
	Em    string `json:"Em,omitempty"`
}

type buyerDetails struct {
	partyDetails
	Pos string `json:"Pos"`
}

type payloadItem struct {
	SlNo       string   `json:"SlNo"`
	PrdDesc    string   `json:"PrdDesc"`
	IsServc    string   `json:"IsServc"`
	HsnCd      string   `json:"HsnCd"`
	Qty        quantity `json:"Qty"`
	Unit       string   `json:"Unit"`
	UnitPrice  amount   `json:"UnitPrice"`
	TotAmt     amount   `json:"TotAmt"`
	Discount   amount   `json:"Discount"`
	AssAmt     amount   `json:"AssAmt"`
	GstRt      rate     `json:"GstRt"`
	IgstAmt    amount   `json:"IgstAmt"`
	CgstAmt    amount   `json:"CgstAmt"`
	SgstAmt    amount   `json:"SgstAmt"`
	TotItemVal amount   `json:"TotItemVal"`
}

type valueDetails struct {
	AssVal    amount `json:"AssVal"`
	CgstVal   amount `json:"CgstVal"`
	SgstVal   amount `json:"SgstVal"`
	IgstVal   amount `json:"IgstVal"`
	RndOffAmt amount `json:"RndOffAmt"`
	TotInvVal amount `json:"TotInvVal"`
}

// BuildPayload prepares the payload for a costed invoice.
//
// It refuses to build one for a draft. That refusal is the whole point of
// marking rows and thresholds unconfirmed: an unconfirmed figure does not
// produce a warning on a document that goes to the portal anyway, it stops the
// document being produced.
//
// Building a payload does not and cannot produce an IRN. There is no IRN field
// in the structure above, because at this point in the process no IRN exists.
func BuildPayload(costed *Costed) (*Payload, error) {
	if costed == nil || costed.Invoice == nil {
		return nil, errors.New("there is no invoice to prepare")
	}
	if costed.Draft {
		return nil, fmt.Errorf("this invoice is a draft and cannot be prepared for the portal: %s", strings.Join(costed.Blockers, " · "))
	}
	inv := costed.Invoice
	if !inv.Recipient.Registered() {
		return nil, errors.New("the e-invoice payload is for a supply to a registered person; no GSTIN was entered for the recipient")
	}

	p := &Payload{
		Version: SchemaFor(inv.Date).Version,
		TranDtls: tranDetails{
			TaxSch: "GST",
			SupTyp: "B2B",
			// Reverse charge is not within this tool's scope: field service to a
			// registered business is a forward-charge supply. The field is
			// written as N and the README says the tool does not handle the
			// alternative rather than leaving the operator to assume it does.
			RegRev:      "N",
			IgstOnIntra: "N",
		},
		DocDtls: docDetails{Typ: "INV", No: inv.Number, Dt: portalDate(inv.Date)},
		Seller:  payloadParty(costed.Supplier),
		Buyer: buyerDetails{
			partyDetails: payloadParty(inv.Recipient),
			Pos:          inv.PlaceOfSupply,
		},
		ItemList: make([]payloadItem, 0, len(costed.Lines)),
	}

	for i, line := range costed.Lines {
		gross, err := LineTaxable(line.Qty, line.UnitRate, 0)
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", i+1, err)
		}
		p.ItemList = append(p.ItemList, payloadItem{
			SlNo:       fmt.Sprintf("%d", i+1),
			PrdDesc:    line.Description,
			IsServc:    "Y",
			HsnCd:      line.SAC,
			Qty:        quantity(line.Qty),
			Unit:       line.Unit,
			UnitPrice:  amount(line.UnitRate),
			TotAmt:     amount(gross),
			Discount:   amount(line.Discount),
			AssAmt:     amount(line.Taxable),
			GstRt:      rate(line.Rate),
			IgstAmt:    amount(line.Tax.IGST),
			CgstAmt:    amount(line.Tax.CGST),
			SgstAmt:    amount(line.Tax.SGST),
			TotItemVal: amount(line.Total),
		})
	}

	p.ValDtls = valueDetails{
		AssVal:    amount(costed.Taxable),
		CgstVal:   amount(costed.Tax.CGST),
		SgstVal:   amount(costed.Tax.SGST),
		IgstVal:   amount(costed.Tax.IGST),
		RndOffAmt: 0,
		TotInvVal: amount(costed.Total),
	}
	return p, nil
}

func payloadParty(p Party) partyDetails {
	return partyDetails{
		Gstin: p.GSTIN,
		LglNm: p.Name,
		Addr1: p.Address1,
		Addr2: p.Address2,
		Loc:   p.City,
		Pin:   p.Pincode,
		Stcd:  p.StateCode,
		Ph:    p.Phone,
		Em:    p.Email,
	}
}

// portalDate writes a date the way the payload carries it.
func portalDate(d Day) string {
	if d.Zero() {
		return ""
	}
	return fmt.Sprintf("%02d/%02d/%04d", d.Date, int(d.Month), d.Year)
}

// Encode writes the payload as the file the operator uploads. The file is
// written clean, with no note inside it, because a note inside it would be an
// extra key the portal's schema does not allow — the notice travels in the
// interface, the README and the explainer instead.
func (p *Payload) Encode() ([]byte, error) {
	raw, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("could not write the payload: %w", err)
	}
	return append(raw, '\n'), nil
}

// MarkPrepared records that a payload was written for this invoice. It moves
// the invoice from draft to prepared and no further: nothing in this tool marks
// an invoice uploaded, and nothing in it records an IRN. Both of those are the
// operator's to do, once they have actually done the thing.
func MarkPrepared(inv *Invoice, now time.Time) error {
	switch inv.Status {
	case StatusDraft, StatusPrepared:
		at := now
		inv.Status = StatusPrepared
		inv.PreparedAt = &at
		return nil
	case StatusUploaded:
		return errors.New("this invoice is already marked uploaded; prepare it again only if you have not uploaded it, by recording that first")
	case StatusIRNRecorded:
		return errors.New("this invoice already carries an IRN from the portal and cannot be prepared again")
	}
	return fmt.Errorf("an invoice at %q cannot be prepared", inv.Status)
}
