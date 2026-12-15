package billing

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// ─────────────────────────────────────────────────────────────────────────────
// The IRN and the signed QR code
//
// READ THIS BEFORE CHANGING ANYTHING IN THIS FILE.
//
// An Invoice Reference Number is issued by the government Invoice Registration
// Portal. The e-invoice QR code is signed by the portal with the portal's own
// key. Neither can be produced anywhere else, and this tool does not try:
//
//   - This tool NEVER generates an IRN. There is no code path that computes,
//     derives, hashes or otherwise invents one. nomint_test.go asserts this
//     and will fail the build if it stops being true.
//   - This tool NEVER signs a QR code. It holds no key and no signing code.
//   - This tool makes NO outbound network connection. It does not talk to the
//     portal, to a GST Suvidha Provider, or to anything else.
//
// What it does is the honest half of the job. It PREPARES the payload for the
// operator to upload through their own portal access, GSP or ERP, and it
// RECORDS what the portal gave back when the operator brings it over.
//
// A locally generated IRN would be a fake. A business-to-business invoice
// carrying a fake IRN costs the recipient the input tax credit this tool is
// meant to protect, and exposes the issuer. That is why this file only ever
// reads an IRN from the operator and never writes one.
// ─────────────────────────────────────────────────────────────────────────────

// PortalRecord is what the Invoice Registration Portal returned, as the
// operator brought it back. Every field in it came from outside this tool.
type PortalRecord struct {
	// IRN is the 64-character Invoice Reference Number the portal issued.
	IRN string `json:"irn"`
	// AckNo and AckDate are the portal's acknowledgement.
	AckNo   string `json:"ackNo"`
	AckDate string `json:"ackDate"`
	// SignedQR is the signed QR code string the portal returned, kept exactly
	// as it was given. It is printed on the invoice as a QR code by whatever
	// prints the invoice; this tool stores it and does not re-encode it.
	SignedQR string `json:"signedQr"`
	// SignedInvoice is the portal's signed invoice string, where the operator
	// has it. Optional.
	SignedInvoice string `json:"signedInvoice,omitempty"`
	// Channel is how the operator uploaded and retrieved — which GSP, which
	// ERP, or the portal's own offline utility. Their words.
	Channel string `json:"channel,omitempty"`
	// RecordedAt is when this tool was told, by the clock on this machine. It
	// is NOT when the portal issued the IRN: that is AckDate, which came from
	// the portal.
	RecordedAt time.Time `json:"recordedAt"`
	// Checks is what this tool could and could not check about the reply.
	Checks []Finding `json:"checks"`
	Note   string    `json:"note,omitempty"`
}

// ValidateIRN checks the SHAPE of an IRN the operator pasted: 64 hexadecimal
// characters. It cannot check that the IRN is genuine — only the portal can —
// and the interface says so beside the field.
func ValidateIRN(raw string) (string, error) {
	irn := strings.TrimSpace(raw)
	if irn == "" {
		return "", errors.New("paste the IRN the portal returned; this tool does not produce one")
	}
	if len(irn) != 64 {
		return "", fmt.Errorf("that IRN is %d characters; an IRN from the portal is 64", len(irn))
	}
	for _, r := range irn {
		switch {
		case r >= '0' && r <= '9', r >= 'a' && r <= 'f', r >= 'A' && r <= 'F':
		default:
			return "", fmt.Errorf("that IRN contains %q; an IRN from the portal is hexadecimal", string(r))
		}
	}
	return strings.ToLower(irn), nil
}

// MarkUploaded records that the OPERATOR uploaded the prepared payload. It is
// the operator's assertion about something they did elsewhere, and the tool
// says so wherever the status is shown. Nothing moves an invoice into this
// state by itself.
func MarkUploaded(inv *Invoice, uploadedOn Day, channel string, now time.Time) error {
	switch inv.Status {
	case StatusPrepared:
	case StatusDraft:
		return errors.New("prepare the payload first — there is nothing to have uploaded yet")
	case StatusUploaded:
		return errors.New("this invoice is already marked uploaded")
	case StatusIRNRecorded:
		return errors.New("this invoice already carries an IRN from the portal and cannot be changed")
	default:
		return fmt.Errorf("an invoice at %q cannot be marked uploaded", inv.Status)
	}
	if uploadedOn.Zero() {
		return errors.New("give the day you uploaded it")
	}
	if channel = strings.TrimSpace(channel); channel == "" {
		return errors.New("say how you uploaded it — your GSP, your ERP, or the portal's offline utility")
	}
	marked := now
	inv.Status = StatusUploaded
	inv.UploadedOn = uploadedOn
	inv.UploadMarkedAt = &marked
	inv.UploadChannel = channel
	return nil
}

// RecordPortalReply puts the portal's reply on the record against an invoice.
// This is the ONLY way an IRN ever enters this tool, and it reads it from the
// argument. The invoice must already be marked uploaded, because an IRN that
// came back from a portal nobody uploaded to did not come back from a portal.
func RecordPortalReply(costed *Costed, in PortalRecord, now time.Time) error {
	inv := costed.Invoice
	switch inv.Status {
	case StatusUploaded:
	case StatusIRNRecorded:
		return errors.New("this invoice already carries an IRN; a correction is a credit note, not an edit")
	default:
		return fmt.Errorf("mark the invoice uploaded before recording what the portal returned (it is at %q)", inv.Status)
	}

	irn, err := ValidateIRN(in.IRN)
	if err != nil {
		return err
	}
	record := PortalRecord{
		IRN:           irn,
		AckNo:         strings.TrimSpace(in.AckNo),
		AckDate:       strings.TrimSpace(in.AckDate),
		SignedQR:      strings.TrimSpace(in.SignedQR),
		SignedInvoice: strings.TrimSpace(in.SignedInvoice),
		Channel:       strings.TrimSpace(in.Channel),
		Note:          strings.TrimSpace(in.Note),
		RecordedAt:    now,
	}
	if record.AckNo == "" {
		return errors.New("the portal's acknowledgement number is part of the reply; paste it too")
	}
	if record.SignedQR == "" {
		return errors.New("paste the signed QR code the portal returned — this tool cannot produce one, and an invoice without it is not a complete e-invoice")
	}
	if record.Channel == "" {
		record.Channel = inv.UploadChannel
	}
	record.Checks = CheckPortalReply(record, costed)
	inv.Portal = &record
	inv.Status = StatusIRNRecorded
	return nil
}

// CheckPortalReply compares what could be read out of the portal's reply with
// the invoice it is being recorded against. It catches the mistake that matters
// here — the right IRN filed against the wrong invoice — and it is explicit
// about its limits.
//
// It DECODES the signed QR; it does NOT verify the signature. This tool holds no
// portal public key and contains no signature-checking code. A reply that
// decodes cleanly and matches on every field it carries has still not been
// shown to be genuine, and every report from this function says so.
func CheckPortalReply(record PortalRecord, costed *Costed) []Finding {
	out := []Finding{{Note,
		"This tool decoded the reply. It did NOT check the portal's signature: it holds no portal key and no signature-checking code. A reply that reads correctly here has not been shown to be genuine.", ""}}

	payload, ok := decodeSignedQR(record.SignedQR)
	if !ok {
		out = append(out, Finding{Warn,
			"The signed QR code could not be decoded as a three-part signed token, so none of its fields could be compared with this invoice. It has been stored exactly as pasted. Check you copied the whole string.", ""})
		return out
	}

	compared := 0
	absent := []string{}
	compare := func(field, got, want, label string) {
		if strings.TrimSpace(got) == "" {
			absent = append(absent, field)
			return
		}
		compared++
		if !strings.EqualFold(strings.TrimSpace(got), strings.TrimSpace(want)) {
			out = append(out, Finding{Fix,
				fmt.Sprintf("The signed QR says %s is %q; this invoice has %s. The reply does not belong to this invoice, or one of the two is wrong.", label, got, want), ""})
		}
	}
	compare("Irn", payload.IRN, record.IRN, "the IRN")
	compare("SellerGstin", payload.SellerGSTIN, costed.Supplier.GSTIN, "the seller's GSTIN")
	compare("BuyerGstin", payload.BuyerGSTIN, costed.Invoice.Recipient.GSTIN, "the buyer's GSTIN")
	compare("DocNo", payload.DocNo, costed.Invoice.Number, "the document number")
	if strings.TrimSpace(payload.DocDate) == "" {
		absent = append(absent, "DocDt")
	} else {
		compared++
		if !sameDay(payload.DocDate, costed.Invoice.Date) {
			out = append(out, Finding{Fix,
				fmt.Sprintf("The signed QR says the document date is %q; this invoice is dated %s.", payload.DocDate, costed.Invoice.Date), ""})
		}
	}
	if strings.TrimSpace(payload.TotalValue) == "" {
		absent = append(absent, "TotInvVal")
	} else {
		compared++
		if parsed, err := ParsePaise(payload.TotalValue); err != nil {
			out = append(out, Finding{Warn,
				fmt.Sprintf("The signed QR's total value reads %q, which this tool could not read as an amount, so it was not compared.", payload.TotalValue), ""})
		} else if parsed != costed.Total {
			out = append(out, Finding{Fix,
				fmt.Sprintf("The signed QR says the invoice total is ₹%s; this invoice totals ₹%s.", parsed.Rupees(), costed.Total.Rupees()), ""})
		}
	}

	// Never report an empty comparison as a clean one.
	switch {
	case compared == 0:
		out = append(out, Finding{Warn,
			"The signed QR decoded, but it carried none of the fields this tool knows how to compare, so NOTHING about this reply was checked against the invoice. This is not a clean result; it is no result.", ""})
	default:
		detail := fmt.Sprintf("%d field(s) in the signed QR were compared with this invoice.", compared)
		if len(absent) > 0 {
			detail += fmt.Sprintf(" These were not present and so were not compared: %s.", strings.Join(absent, ", "))
		}
		detail += " The field names are this tool's reading of the portal's QR payload and may not match the current version."
		out = append(out, Finding{Note, detail, ""})
	}
	return out
}

// qrPayload is the handful of fields this tool looks for in a decoded signed QR
// code. The names are THIS TOOL'S READING of the portal's payload, not a
// verified copy of its schema; a field that is absent is reported as not
// compared, never as agreeing.
type qrPayload struct {
	IRN         string `json:"Irn"`
	SellerGSTIN string `json:"SellerGstin"`
	BuyerGSTIN  string `json:"BuyerGstin"`
	DocNo       string `json:"DocNo"`
	DocDate     string `json:"DocDt"`
	TotalValue  string `json:"TotInvVal"`
}

// decodeSignedQR pulls the payload out of a three-part dot-separated signed
// token. It does not and must not verify anything.
func decodeSignedQR(raw string) (qrPayload, bool) {
	parts := strings.Split(strings.TrimSpace(raw), ".")
	if len(parts) != 3 || parts[1] == "" {
		return qrPayload{}, false
	}
	decoded, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	if err != nil {
		return qrPayload{}, false
	}
	// The portal's payload has been seen both as an object and as an object
	// inside a "data" string, depending on the channel it came through.
	var direct qrPayload
	if err := json.Unmarshal(decoded, &direct); err == nil && direct != (qrPayload{}) {
		return direct, true
	}
	var wrapper struct {
		Data string `json:"data"`
	}
	if err := json.Unmarshal(decoded, &wrapper); err == nil && wrapper.Data != "" {
		var inner qrPayload
		if err := json.Unmarshal([]byte(wrapper.Data), &inner); err == nil {
			return inner, true
		}
	}
	// It decoded but held nothing this tool recognises. That is still a
	// successful decode of an empty comparison, and the caller says so.
	return qrPayload{}, true
}

// sameDay compares the portal's document date, which is written dd/mm/yyyy, with
// the invoice date. A date in a shape this tool does not recognise is reported
// as a mismatch rather than passed over: a date it cannot read is a date it
// cannot agree with.
func sameDay(portalDate string, day Day) bool {
	text := strings.TrimSpace(portalDate)
	for _, layout := range []string{"02/01/2006", "2006-01-02", "02-01-2006"} {
		if parsed, err := time.Parse(layout, text); err == nil {
			return parsed.Year() == day.Year && parsed.Month() == day.Month && parsed.Day() == day.Date
		}
	}
	return false
}
