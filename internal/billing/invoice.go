package billing

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// Status is where an invoice has got to. The four states are distinct on
// purpose and the tool NEVER moves an invoice forward by itself: each step is
// something the operator did in the world, and the tool records that they say
// they did it.
type Status string

const (
	// StatusDraft: being worked on. Any figure can still change.
	StatusDraft Status = "draft"
	// StatusPrepared: the e-invoice payload has been prepared for upload.
	// Nothing has been sent — this tool makes no outbound connection of any
	// kind. The operator has a file to upload through their own GSP, their ERP
	// or the portal's offline utility.
	StatusPrepared Status = "prepared"
	// StatusUploaded: the operator has marked that they uploaded the payload.
	// This is the operator's assertion about something they did elsewhere. The
	// tool cannot and does not verify it.
	StatusUploaded Status = "uploaded-by-operator"
	// StatusIRNRecorded: the operator has brought back the IRN, the
	// acknowledgement and the signed QR the portal returned, and they are on
	// the record. The invoice is locked from here.
	StatusIRNRecorded Status = "irn-recorded"
)

// Label is how a status reads in the interface — phrased so nobody can read
// "prepared" as "filed".
func (s Status) Label() string {
	switch s {
	case StatusDraft:
		return "Draft"
	case StatusPrepared:
		return "Payload prepared — not uploaded, nothing sent"
	case StatusUploaded:
		return "Marked uploaded by you — awaiting the portal's IRN"
	case StatusIRNRecorded:
		return "IRN recorded from the portal"
	}
	return string(s)
}

// Party is the supplier or the recipient.
type Party struct {
	Name  string `json:"name"`
	GSTIN string `json:"gstin"`
	// StateCode is the two-digit code. For a registered party it has to be the
	// two digits the GSTIN opens with, and this tool refuses the pair if they
	// disagree rather than picking one.
	StateCode string `json:"stateCode"`
	Address1  string `json:"address1"`
	Address2  string `json:"address2,omitempty"`
	City      string `json:"city"`
	Pincode   string `json:"pincode"`
	Phone     string `json:"phone,omitempty"`
	Email     string `json:"email,omitempty"`
}

// Registered reports whether the party gave a GSTIN. E-invoicing under Rule
// 48(4) is for supplies to a registered person, so this is one of the gates in
// the applicability check.
func (p Party) Registered() bool { return strings.TrimSpace(p.GSTIN) != "" }

// Normalise tidies a party as it comes off the form.
func (p Party) Normalise() Party {
	p.Name = strings.Join(strings.Fields(p.Name), " ")
	p.GSTIN = strings.ToUpper(strings.TrimSpace(p.GSTIN))
	p.StateCode = NormaliseStateCode(p.StateCode)
	p.Address1 = strings.TrimSpace(p.Address1)
	p.Address2 = strings.TrimSpace(p.Address2)
	p.City = strings.TrimSpace(p.City)
	p.Pincode = strings.TrimSpace(p.Pincode)
	p.Phone = strings.TrimSpace(p.Phone)
	p.Email = strings.TrimSpace(p.Email)
	return p
}

// Validate checks a party. who is "supplier" or "recipient" and appears in the
// messages, because "the state code is wrong" is useless when there are two.
func (p Party) Validate(who string) error {
	if p.Name == "" {
		return fmt.Errorf("the %s's name is required", who)
	}
	if p.Registered() {
		if err := ValidateGSTIN(p.GSTIN); err != nil {
			return fmt.Errorf("the %s's %w", who, err)
		}
		if p.StateCode == "" {
			p.StateCode = p.GSTIN[:2]
		}
		if p.StateCode != p.GSTIN[:2] {
			return fmt.Errorf("the %s's state code is %s but their GSTIN opens with %s — one of the two is wrong, and this tool will not choose", who, p.StateCode, p.GSTIN[:2])
		}
	}
	if _, err := ValidateStateCode(p.StateCode); err != nil {
		return fmt.Errorf("the %s's state: %w", who, err)
	}
	return nil
}

// ValidateGSTIN checks the SHAPE of a GSTIN: fifteen characters, two digits of
// state code, a ten-character PAN, an entity character, a Z, and a check
// character. It does NOT verify the check digit and does not verify that the
// GSTIN is live, and the README says so. A typed GSTIN can be well-formed and
// belong to nobody.
func ValidateGSTIN(raw string) error {
	gstin := strings.ToUpper(strings.TrimSpace(raw))
	if len(gstin) != 15 {
		return fmt.Errorf("GSTIN %q is %d characters; a GSTIN is 15", gstin, len(gstin))
	}
	digit := func(i int) bool { return gstin[i] >= '0' && gstin[i] <= '9' }
	letter := func(i int) bool { return gstin[i] >= 'A' && gstin[i] <= 'Z' }
	if !digit(0) || !digit(1) {
		return fmt.Errorf("GSTIN %q does not open with a two-digit state code", gstin)
	}
	// Characters 3-12 are the PAN: five letters, four digits, one letter.
	for i := 2; i <= 6; i++ {
		if !letter(i) {
			return fmt.Errorf("GSTIN %q does not carry a PAN in positions 3 to 12", gstin)
		}
	}
	for i := 7; i <= 10; i++ {
		if !digit(i) {
			return fmt.Errorf("GSTIN %q does not carry a PAN in positions 3 to 12", gstin)
		}
	}
	if !letter(11) {
		return fmt.Errorf("GSTIN %q does not carry a PAN in positions 3 to 12", gstin)
	}
	if !digit(12) && !letter(12) {
		return fmt.Errorf("GSTIN %q has no entity character in position 13", gstin)
	}
	if gstin[13] != 'Z' {
		return fmt.Errorf("GSTIN %q does not have Z in position 14", gstin)
	}
	if !digit(14) && !letter(14) {
		return fmt.Errorf("GSTIN %q has no check character in position 15", gstin)
	}
	return nil
}

// Line is one billed item: a labour visit, a part fitted, a call-out charge.
type Line struct {
	// Service is the key in the operator's own catalogue. The SAC and the rate
	// are taken from the catalogue at the time the invoice is costed, and a
	// service the catalogue does not hold is an error, not a default.
	Service string `json:"service"`
	// Description is what goes on the paper — the job, the meter, the flat.
	Description string `json:"description"`
	// Unit is how the quantity is measured: "HUR" for an hour, "NOS" for a
	// count, "MTR" for a metre. It is free text here and the README says the
	// portal expects its own list of unit codes.
	Unit     string `json:"unit"`
	Qty      Milli  `json:"qty"`
	UnitRate Paise  `json:"unitRate"`
	Discount Paise  `json:"discount"`
}

// CostedLine is a line with the catalogue applied and the arithmetic done.
type CostedLine struct {
	Line
	SAC      string    `json:"sac"`
	SACLevel string    `json:"sacLevel"`
	Rate     RateBP    `json:"rate"`
	Taxable  Paise     `json:"taxable"`
	Tax      Split     `json:"tax"`
	Total    Paise     `json:"total"`
	Findings []Finding `json:"findings"`
}

// Invoice is one bill.
type Invoice struct {
	Number    string   `json:"number"`
	Date      Day      `json:"date"`
	Recipient Party    `json:"recipient"`
	Lines     []Line   `json:"lines"`
	Notes     string   `json:"notes,omitempty"`
	Basis     PosBasis `json:"basis"`
	// PlaceOfSupply is the state code the supply is treated as made in. For
	// work at a client's premises this is where the premises are, which the
	// operator enters: it is not derived from the client's GSTIN, because the
	// whole point of section 12(3) is that it can differ from it.
	PlaceOfSupply string `json:"placeOfSupply"`
	// SiteAddress is where the work was done, printed on the invoice. It is
	// free text and is not used in any calculation.
	SiteAddress string `json:"siteAddress,omitempty"`

	Status Status `json:"status"`
	// PreparedAt is when this tool wrote a payload for this invoice, as
	// recorded by the clock on this machine.
	PreparedAt *time.Time `json:"preparedAt,omitempty"`
	// UploadedOn is the day the OPERATOR says they uploaded the payload — an
	// assertion about something that happened elsewhere. UploadMarkedAt is when
	// this tool recorded that assertion. The two are deliberately separate
	// fields with separate labels: one is the operator's word, the other is
	// this tool's record of being told.
	UploadedOn     Day        `json:"uploadedOn,omitempty"`
	UploadMarkedAt *time.Time `json:"uploadMarkedAt,omitempty"`
	UploadChannel  string     `json:"uploadChannel,omitempty"`
	// Portal holds what the portal returned, once the operator has brought it
	// back. Nothing in this tool ever fills it in on its own.
	Portal *PortalRecord `json:"portal,omitempty"`
	// SupersededBy names the invoice or credit note that corrects this one,
	// where there is one. An invoice with an IRN is never edited.
	SupersededBy string `json:"supersededBy,omitempty"`
	// CreatedAt is when the row first entered the register.
	CreatedAt time.Time `json:"createdAt"`
}

// Locked reports whether the invoice can still be changed. Once the portal has
// issued an IRN against a document, the document behind that IRN cannot be
// altered: a correction is a credit note or a fresh invoice that references it.
func (inv *Invoice) Locked() bool { return inv.Status == StatusIRNRecorded }

// Normalise tidies an invoice as it comes off the form.
func (inv *Invoice) Normalise() {
	inv.Number = strings.ToUpper(strings.TrimSpace(inv.Number))
	inv.Recipient = inv.Recipient.Normalise()
	inv.PlaceOfSupply = NormaliseStateCode(inv.PlaceOfSupply)
	inv.SiteAddress = strings.TrimSpace(inv.SiteAddress)
	inv.Notes = strings.TrimSpace(inv.Notes)
	if inv.Status == "" {
		inv.Status = StatusDraft
	}
	for i := range inv.Lines {
		inv.Lines[i].Service = strings.Join(strings.Fields(inv.Lines[i].Service), " ")
		inv.Lines[i].Description = strings.TrimSpace(inv.Lines[i].Description)
		inv.Lines[i].Unit = strings.ToUpper(strings.TrimSpace(inv.Lines[i].Unit))
	}
}

// ValidateNumber checks an invoice number against the rule in Rule 46 of the
// CGST Rules: a consecutive serial number, not more than sixteen characters, of
// letters, digits, hyphen or slash, unique for a financial year. The uniqueness
// half is the register's job; the shape is checked here.
func ValidateNumber(raw string) error {
	number := strings.ToUpper(strings.TrimSpace(raw))
	if number == "" {
		return errors.New("an invoice number is required")
	}
	if len(number) > 16 {
		return fmt.Errorf("invoice number %q is %d characters; Rule 46 allows up to 16", number, len(number))
	}
	for _, r := range number {
		switch {
		case r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '/':
		default:
			return fmt.Errorf("invoice number %q contains %q; Rule 46 allows letters, digits, hyphen and slash", number, string(r))
		}
	}
	return nil
}

// Costed is a whole invoice with the arithmetic done and everything the
// operator has to be told attached to it.
type Costed struct {
	Invoice  *Invoice     `json:"invoice"`
	Supplier Party        `json:"supplier"`
	Verdict  TaxVerdict   `json:"verdict"`
	Lines    []CostedLine `json:"lines"`
	// Taxable is the sum of the line taxable values. Tax is the exact sum of
	// the line tax components — not a figure computed again on the total, which
	// would not match what the lines show.
	Taxable Paise `json:"taxable"`
	Tax     Split `json:"tax"`
	Total   Paise `json:"total"`
	// Rounding states how the figures were arrived at, in the output as well as
	// in the README, so a recipient's accounts department can reproduce them.
	Rounding string `json:"rounding"`
	// Draft is true while anything the invoice depends on is unconfirmed: an
	// unconfirmed threshold, an unconfirmed catalogue row, a blocking finding.
	// A draft invoice cannot be prepared for the portal. This is what makes the
	// unverified state structurally blocking rather than advisory.
	Draft     bool      `json:"draft"`
	Findings  []Finding `json:"findings"`
	Blockers  []string  `json:"blockers"`
	Warnings  []string  `json:"warnings"`
	EInvoice  Verdict   `json:"eInvoice"`
	AmountOut string    `json:"amountInWords"`
}

// Cost does the arithmetic for one invoice against the settings in force.
//
// It is the single place line figures are produced, so the interface, the
// payload, the GSTR-1 export and the register all show the same numbers.
func Cost(inv *Invoice, supplier Party, cat *Catalogue, params Params, table *StateTable, asOf Day) (*Costed, error) {
	out := &Costed{
		Invoice:  inv,
		Supplier: supplier,
		Lines:    []CostedLine{},
		Rounding: RoundingMode,
		Findings: []Finding{},
		Blockers: []string{},
		Warnings: []string{},
	}

	if err := supplier.Validate("supplier"); err != nil {
		return nil, err
	}
	if err := ValidateNumber(inv.Number); err != nil {
		return nil, err
	}
	if inv.Date.Zero() {
		return nil, errors.New("the invoice needs a date")
	}
	if err := inv.Recipient.Validate("recipient"); err != nil {
		return nil, err
	}
	if len(inv.Lines) == 0 {
		return nil, errors.New("an invoice with no lines is not an invoice")
	}

	// Place of supply. The basis decides what the operator is being asked for,
	// and the tool checks the answer against the basis rather than assuming it.
	basis, err := ParsePosBasis(string(inv.Basis))
	if err != nil {
		return nil, err
	}
	pos := inv.PlaceOfSupply
	if pos == "" {
		return nil, errors.New("the place of supply is required — for work at a client's premises it is the state the premises are in, not the state on their GSTIN")
	}
	verdict, err := DecideTax(supplier.StateCode, pos, basis, table)
	if err != nil {
		return nil, err
	}
	out.Verdict = verdict
	out.Findings = append(out.Findings, verdict.Findings...)

	// A registered recipient whose GSTIN is in a different state from the place
	// of supply is exactly the case a field-service firm gets wrong, so it is
	// called out either way round.
	if basis == PosImmovable && inv.Recipient.Registered() && inv.Recipient.StateCode != pos {
		out.Findings = append(out.Findings, Finding{Note,
			fmt.Sprintf("The client is registered in %s but the work was done to a property in %s, so the place of supply is %s and the tax follows the property, not the GSTIN.",
				inv.Recipient.StateCode, pos, pos), PosImmovable.Rule()})
	}
	if basis == PosRecipient && inv.Recipient.Registered() && inv.Recipient.StateCode != pos {
		out.Findings = append(out.Findings, Finding{Fix,
			fmt.Sprintf("The place of supply is set to %s, but on the general rule for a registered recipient it is their location, %s. Either correct the place of supply or change the basis to work on an immovable property.",
				pos, inv.Recipient.StateCode), PosRecipient.Rule()})
	}
	if basis == PosRecipient && !inv.Recipient.Registered() {
		out.Findings = append(out.Findings, Finding{Fix,
			"The basis says the recipient is registered, but no GSTIN was entered for them. Use the address-on-record basis for an unregistered client.", PosRecipient.Rule()})
	}
	if basis == PosAddressOnRecord && inv.Recipient.Registered() {
		out.Findings = append(out.Findings, Finding{Warn,
			"The basis is the one for an unregistered recipient, but a GSTIN was entered for them.", PosAddressOnRecord.Rule()})
	}

	// Lines.
	for i, line := range inv.Lines {
		costed := CostedLine{Line: line, Findings: []Finding{}}
		service, err := cat.Lookup(line.Service)
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", i+1, err)
		}
		costed.SAC, costed.Rate = service.SAC, service.Rate
		costed.SACLevel = SACLevel(service.SAC)
		if costed.SACLevel == "heading" {
			costed.Findings = append(costed.Findings, Finding{Warn,
				fmt.Sprintf("%q is billed on the four-digit heading %s. A B2B invoice generally has to carry the code at six digits; settle the sub-code before you rely on this line.", line.Service, service.SAC), ""})
		}
		if !service.Confirmed {
			costed.Findings = append(costed.Findings, Finding{Fix,
				fmt.Sprintf("The catalogue row for %q has not been confirmed. Check the SAC and the rate against the notification and mark the row confirmed.", line.Service), ""})
		}
		if service.EffectiveFrom != "" {
			if from, err := ParseDay(service.EffectiveFrom); err == nil && !from.Zero() && inv.Date.Before(from) {
				costed.Findings = append(costed.Findings, Finding{Warn,
					fmt.Sprintf("The rate on %q applies from %s, and this invoice is dated %s. Check which rate governed the supply.", line.Service, from, inv.Date), service.Source})
			}
		}
		if line.Description == "" {
			costed.Findings = append(costed.Findings, Finding{Fix,
				fmt.Sprintf("Line %d has no description of the service. Rule 46 requires the description of the service on the invoice.", i+1), "Rule 46 CGST Rules"})
		}
		if line.Unit == "" {
			costed.Findings = append(costed.Findings, Finding{Warn,
				fmt.Sprintf("Line %d has no unit. The portal's schema expects a unit code from its own list.", i+1), ""})
		}

		costed.Taxable, err = LineTaxable(line.Qty, line.UnitRate, line.Discount)
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", i+1, err)
		}
		costed.Tax, err = LineTax(costed.Taxable, costed.Rate, verdict)
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", i+1, err)
		}
		costed.Total = costed.Taxable + costed.Tax.Total()

		out.Taxable += costed.Taxable
		out.Tax = out.Tax.Add(costed.Tax)
		out.Lines = append(out.Lines, costed)
		out.Findings = append(out.Findings, costed.Findings...)
	}
	out.Total = out.Taxable + out.Tax.Total()
	out.AmountOut = RupeesInWords(out.Total)

	// Does this invoice need an IRN at all?
	out.EInvoice = CheckApplicability(inv, params, asOf)
	out.Findings = append(out.Findings, out.EInvoice.Findings...)

	// A disagreement between a recorded portal reply and the invoice it sits on
	// has to be visible on the invoice, not only inside the portal record. It
	// is raised as a warning and not a blocker because the invoice is locked by
	// then: blocking it would stamp DRAFT on a document the portal has already
	// issued a reference against, which would be its own kind of untruth.
	if inv.Portal != nil {
		for _, check := range inv.Portal.Checks {
			if check.Level != Fix {
				continue
			}
			out.Findings = append(out.Findings, Finding{Warn,
				"The portal reply recorded against this invoice disagrees with it — " + check.Text +
					" The invoice is locked, so settle this through your GSP or with a fresh document.", ""})
		}
	}

	for _, f := range out.Findings {
		switch f.Level {
		case Fix:
			out.Blockers = append(out.Blockers, f.Text)
		case Warn:
			out.Warnings = append(out.Warnings, f.Text)
		}
	}
	out.Draft = len(out.Blockers) > 0
	return out, nil
}
