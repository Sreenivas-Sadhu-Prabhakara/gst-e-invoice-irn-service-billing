package billing

import "fmt"

// ─────────────────────────────────────────────────────────────────────────────
// Does this invoice need an IRN?
//
// Three outcomes, not two. "Required" and "not required" are both answers;
// "cannot be decided" is the third and it is the one that ships, because the
// turnover threshold is a figure this tool does not hold until the operator
// enters it.
//
// Every outcome shows the checks it ran, the figures it compared, the provision
// each check rests on, and whether the figure has been confirmed. There is no
// bare yes or no anywhere in this file, and nothing here says the operator is
// compliant: it says what this tool compared and what it found.
// ─────────────────────────────────────────────────────────────────────────────

// Decision values.
const (
	DecisionRequired     = "required"
	DecisionNotRequired  = "not-required"
	DecisionCannotDecide = "cannot-decide"
)

// Check is one step of the applicability test, with what it compared.
type Check struct {
	Name string `json:"name"`
	// Outcome is "pass", "fail" or "unknown" from the point of view of the
	// check, not of the operator.
	Outcome  string `json:"outcome"`
	Detail   string `json:"detail"`
	Rule     string `json:"rule"`
	Figure   string `json:"figure,omitempty"`
	Verified bool   `json:"verified"`
}

// Verdict is the answer to whether an IRN is needed for this invoice.
type Verdict struct {
	Decision string  `json:"decision"`
	Headline string  `json:"headline"`
	Checks   []Check `json:"checks"`
	// ThresholdCompared is the figure the turnover was measured against,
	// written out, with its source and effective date, or a plain statement
	// that there was no figure to compare against.
	ThresholdCompared string    `json:"thresholdCompared"`
	Findings          []Finding `json:"findings"`
}

// CheckApplicability runs the test for one invoice.
func CheckApplicability(inv *Invoice, params Params, asOf Day) Verdict {
	v := Verdict{Checks: []Check{}, Findings: []Finding{}}

	// 1. E-invoicing under Rule 48(4) is for a supply to a registered person.
	registered := inv.Recipient.Registered()
	switch {
	case registered:
		v.Checks = append(v.Checks, Check{
			Name:    "The recipient is registered",
			Outcome: "pass",
			Detail:  fmt.Sprintf("GSTIN %s was entered for the recipient. This tool checks the shape of a GSTIN; it does not verify the check digit and cannot tell you the registration is live.", inv.Recipient.GSTIN),
			Rule:    "Rule 48(4) CGST Rules",
		})
	default:
		v.Checks = append(v.Checks, Check{
			Name:    "The recipient is registered",
			Outcome: "fail",
			Detail:  "No GSTIN was entered for the recipient, so this is not a supply to a registered person.",
			Rule:    "Rule 48(4) CGST Rules",
		})
		v.Decision = DecisionNotRequired
		v.Headline = "No IRN is needed for this invoice on the registration test: the recipient is not registered."
		v.ThresholdCompared = "Not reached — the registration test settled it."
		v.Findings = append(v.Findings, Finding{Note,
			"A supply to an unregistered person is outside e-invoicing, but a separate dynamic QR code requirement can apply to business-to-consumer invoices for some suppliers. This tool does not cover that and does not tell you whether it applies to you.", ""})
		return v
	}

	// 2. The figures. Both halves of the comparison have to exist.
	threshold := params.EInvoiceTurnover
	if !threshold.Set || !params.TurnoverSet {
		missing := "the e-invoicing turnover threshold"
		if threshold.Set {
			missing = "your own aggregate turnover"
		} else if params.TurnoverSet {
			missing = "the e-invoicing turnover threshold"
		} else {
			missing = "the e-invoicing turnover threshold and your own aggregate turnover"
		}
		v.Checks = append(v.Checks, Check{
			Name:    "Turnover is above the notified threshold",
			Outcome: "unknown",
			Detail:  "This tool ships with no threshold figure. The class of registered persons that has to use the portal has been widened by notification more than once, so a figure built into this binary would be a figure that is out of date. Enter the current threshold under Settings.",
			Rule:    "Rule 48(4) CGST Rules, with the notifications issued under it",
		})
		v.Decision = DecisionCannotDecide
		v.Headline = "This tool cannot say whether an IRN is needed: " + missing + " has not been entered."
		v.ThresholdCompared = "Nothing was compared: no threshold figure is on file."
		v.Findings = append(v.Findings, Finding{Fix,
			"Enter " + missing + " under Settings, with the notification it comes from and the date it takes effect. Until then this invoice stays a draft.", ""})
		return v
	}

	above := params.TurnoverPaise > threshold.Value
	thresholdText := fmt.Sprintf("₹%s", Paise(threshold.Value).Rupees())
	if threshold.Source != "" {
		thresholdText += ", from " + threshold.Source
	}
	if !threshold.EffectiveFrom.Zero() {
		thresholdText += fmt.Sprintf(", effective from %s", threshold.EffectiveFrom)
	}
	if threshold.Confirmed {
		thresholdText += " — confirmed by you"
	} else {
		thresholdText += " — NOT confirmed by you"
	}
	v.ThresholdCompared = fmt.Sprintf("Your turnover ₹%s compared against %s",
		Paise(params.TurnoverPaise).Rupees(), thresholdText)

	outcome := "fail"
	if above {
		outcome = "pass"
	}
	v.Checks = append(v.Checks, Check{
		Name:     "Turnover is above the notified threshold",
		Outcome:  outcome,
		Detail:   v.ThresholdCompared,
		Rule:     "Rule 48(4) CGST Rules, with the notifications issued under it",
		Figure:   thresholdText,
		Verified: threshold.Confirmed,
	})
	if !threshold.Confirmed {
		v.Findings = append(v.Findings, Finding{Fix,
			fmt.Sprintf("The threshold on file (₹%s) has not been confirmed against the current notification. Confirm it under Settings; until then this invoice stays a draft.", Paise(threshold.Value).Rupees()), ""})
	}
	if !threshold.EffectiveFrom.Zero() && !inv.Date.Zero() && inv.Date.Before(threshold.EffectiveFrom) {
		v.Findings = append(v.Findings, Finding{Warn,
			fmt.Sprintf("The threshold on file takes effect from %s and this invoice is dated %s. A different threshold governed the supply; check which.", threshold.EffectiveFrom, inv.Date), ""})
	}

	if above {
		v.Decision = DecisionRequired
		v.Headline = fmt.Sprintf("On the figures you entered, this invoice needs an IRN: the recipient is registered and your turnover of ₹%s is above the threshold of ₹%s you have on file.",
			Paise(params.TurnoverPaise).Rupees(), Paise(threshold.Value).Rupees())
	} else {
		v.Decision = DecisionNotRequired
		v.Headline = fmt.Sprintf("On the figures you entered, this invoice does not need an IRN: your turnover of ₹%s is not above the threshold of ₹%s you have on file.",
			Paise(params.TurnoverPaise).Rupees(), Paise(threshold.Value).Rupees())
	}

	// 3. The reporting window, where the operator has one on file.
	if window := params.ReportingWindowDays; window.Set && above && !inv.Date.Zero() && !asOf.Zero() {
		age := inv.Date.DaysUntil(asOf)
		windowText := fmt.Sprintf("%d days", window.Value)
		if window.Source != "" {
			windowText += ", from " + window.Source
		}
		switch {
		case int64(age) > window.Value:
			v.Checks = append(v.Checks, Check{
				Name:     "Inside the portal reporting window",
				Outcome:  "fail",
				Detail:   fmt.Sprintf("The invoice is dated %s, which is %d days before %s, and the window on file is %s.", inv.Date, age, asOf, windowText),
				Rule:     "Portal reporting time limit, as notified for the taxpayer class",
				Figure:   windowText,
				Verified: window.Confirmed,
			})
			v.Findings = append(v.Findings, Finding{Warn,
				fmt.Sprintf("This invoice is %d days old and the reporting window on file is %d days. If the limit applies to you, the portal may refuse it. Check before you upload.", age, window.Value), ""})
		default:
			v.Checks = append(v.Checks, Check{
				Name:     "Inside the portal reporting window",
				Outcome:  "pass",
				Detail:   fmt.Sprintf("The invoice is dated %s, %d days before %s, inside the %s on file.", inv.Date, age, asOf, windowText),
				Rule:     "Portal reporting time limit, as notified for the taxpayer class",
				Figure:   windowText,
				Verified: window.Confirmed,
			})
		}
	}

	v.Findings = append(v.Findings, Finding{Note,
		"This is what this tool compared, not advice and not a finding that you are compliant. The figures are the ones you entered.", ""})
	return v
}
