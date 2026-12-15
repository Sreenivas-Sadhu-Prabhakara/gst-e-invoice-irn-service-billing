package billing

import (
	"errors"
	"fmt"
)

// ─────────────────────────────────────────────────────────────────────────────
// Statutory parameters
//
// Every threshold, limit and deadline in this tool lives in this one file and
// in no other. Each one is a parameter the operator sets, carries the
// notification or advisory it came from and the date it takes effect, and is
// shown in the interface as unconfirmed until the operator confirms it.
//
// Nothing here ships with a figure. The e-invoicing turnover threshold in
// particular has been lowered more than once since e-invoicing began, and a
// figure baked into a binary built today is a figure that will be wrong. An
// unset threshold makes the applicability check report that it cannot decide —
// which is the honest answer — rather than quietly comparing against a number
// somebody guessed in 2020.
// ─────────────────────────────────────────────────────────────────────────────

// Parameter is one statutory figure the operator owns.
type Parameter struct {
	// Value is the figure. Its unit depends on the parameter: paise for the
	// turnover threshold, whole days for the reporting window.
	Value int64 `json:"value"`
	// Set distinguishes "the operator entered nought" from "the operator has
	// not entered anything". Nought is a meaningful threshold; not knowing is
	// not the same thing.
	Set bool `json:"set"`
	// Source names the notification, rule or advisory the figure came from.
	Source string `json:"source"`
	// EffectiveFrom is the date the figure applies from.
	EffectiveFrom Day `json:"effectiveFrom"`
	// Confirmed is the operator saying they have checked the figure against
	// the current rules. Until it is true, output that depends on the figure
	// is stamped DRAFT and cannot be prepared for the portal.
	Confirmed bool   `json:"confirmed"`
	Note      string `json:"note,omitempty"`
}

// Validate refuses a figure that cannot be meant, and refuses to let a
// parameter be confirmed without the source it was confirmed against.
func (p Parameter) Validate(what string) error {
	if p.Set && p.Value < 0 {
		return fmt.Errorf("%s cannot be negative", what)
	}
	if p.Confirmed && !p.Set {
		return fmt.Errorf("%s cannot be confirmed before it has been entered", what)
	}
	if p.Confirmed && p.Source == "" {
		return fmt.Errorf("%s has to name the notification or advisory it was checked against before it can be confirmed", what)
	}
	if p.Confirmed && p.EffectiveFrom.Zero() {
		return fmt.Errorf("%s has to carry the date it takes effect before it can be confirmed", what)
	}
	return nil
}

// Params holds every statutory figure in the tool.
type Params struct {
	// EInvoiceTurnover is the aggregate turnover above which e-invoicing
	// applies, in paise. Rule 48(4) of the CGST Rules requires an invoice for a
	// supply to a registered person to be prepared through the Invoice
	// Registration Portal for a class of registered persons notified by the
	// Government, and that class has been widened by notification several
	// times. The figure is the operator's.
	EInvoiceTurnover Parameter `json:"eInvoiceTurnover"`
	// ReportingWindowDays is the number of days after the document date within
	// which a document has to be reported to the portal, where that limit
	// applies to the operator. Optional: left unset, the tool does not warn.
	ReportingWindowDays Parameter `json:"reportingWindowDays"`
	// TurnoverPaise is the operator's own highest aggregate turnover in any
	// financial year since e-invoicing began, which is what the threshold is
	// compared against. It is a fact about the business, not a statutory
	// figure, but it lives here because it is one half of the comparison.
	TurnoverPaise int64 `json:"turnoverPaise"`
	TurnoverSet   bool  `json:"turnoverSet"`
	// TurnoverBasis is the operator's note on which year and which figure they
	// used, because "aggregate turnover" is a defined term and the figure that
	// matters is not always the one on the profit and loss account.
	TurnoverBasis string `json:"turnoverBasis,omitempty"`
}

// RoundingMode is fixed, not a parameter, and is stated wherever a figure is
// shown: this tool rounds half away from zero to the paise, on each line, with
// each tax component rounded separately.
const RoundingMode = "half away from zero, to the paise, per line, each tax component rounded separately"

// Validate checks every parameter.
func (p Params) Validate() error {
	if err := p.EInvoiceTurnover.Validate("the e-invoicing turnover threshold"); err != nil {
		return err
	}
	if err := p.ReportingWindowDays.Validate("the portal reporting window"); err != nil {
		return err
	}
	if p.ReportingWindowDays.Set && p.ReportingWindowDays.Value > 3650 {
		return errors.New("a reporting window of more than ten years is not a reporting window")
	}
	if p.TurnoverSet && p.TurnoverPaise < 0 {
		return errors.New("turnover cannot be negative")
	}
	return nil
}

// Unconfirmed names the parameters the operator has not yet confirmed. The
// interface shows this list and the invoice carries it, which is what makes the
// unconfirmed state structurally blocking rather than a line of small print.
func (p Params) Unconfirmed() []string {
	var out []string
	if !p.EInvoiceTurnover.Confirmed {
		if p.EInvoiceTurnover.Set {
			out = append(out, "e-invoicing turnover threshold (entered, not confirmed)")
		} else {
			out = append(out, "e-invoicing turnover threshold (not entered)")
		}
	}
	if p.ReportingWindowDays.Set && !p.ReportingWindowDays.Confirmed {
		out = append(out, "portal reporting window (entered, not confirmed)")
	}
	if !p.TurnoverSet {
		out = append(out, "your own highest aggregate turnover (not entered)")
	}
	return out
}
