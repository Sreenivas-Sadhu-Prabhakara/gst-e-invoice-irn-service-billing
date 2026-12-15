package billing

import (
	"errors"
	"fmt"
	"strings"
)

// ─────────────────────────────────────────────────────────────────────────────
// Which tax applies, and how much of it
//
// This is the part of the tool that is real, testable law-shaped arithmetic
// rather than reference data somebody has to verify. Two decisions:
//
//  1. Where is the place of supply? For field service that is not the default
//     anybody assumes. A maintenance or repair job done at a client's premises
//     is a service in relation to an immovable property, and the place of
//     supply is where the property is — which can be a different state from the
//     one on the client's GSTIN. A pump brought back to the workshop is not.
//
//  2. Is the place of supply in the supplier's own state? If it is, the supply
//     is intra-state and carries CGST plus SGST (or UTGST). If it is not, it is
//     inter-state and carries IGST. That is an equality test on two state
//     codes, and it is the whole of the CGST/SGST versus IGST question.
//
// Tax is computed PER LINE. Each line's taxable value is rounded to the paise,
// then each tax component on that line is rounded to the paise separately. The
// invoice totals are the exact sums of the line components. This means CGST
// plus SGST on a line can differ by one paise from IGST on the same value, and
// that is correct, not a bug: each half is a separate levy and rounds on its
// own. The alternative — rounding the whole and halving it — produces halves
// that do not match what each government is owed.
// ─────────────────────────────────────────────────────────────────────────────

// Caps that keep the integer arithmetic inside int64 with room to spare. A
// field-service invoice does not come near them; an operator who types an
// extra six noughts does, and gets told so rather than getting a wrapped
// negative total.
const (
	maxQtyMilli  Milli = 1_000_000_000     // 1,000,000.000 units
	maxUnitPaise Paise = 1_000_000_000     // ₹1,00,00,000.00 per unit
	maxLinePaise Paise = 1_000_000_000_000 // ₹1,000 crore on one line
)

// PosBasis is the ground on which the place of supply was decided. The operator
// chooses it per invoice, because only they know whether the work was done to a
// building or to a machine, and the choice is shown on every verdict with the
// provision it rests on.
type PosBasis string

const (
	// PosImmovable: services in relation to an immovable property, including
	// work on the property itself and services ancillary to it. Place of supply
	// is where the property is. Section 12(3) IGST Act.
	PosImmovable PosBasis = "immovable-property"
	// PosRecipient: the general rule for a supply to a registered person —
	// place of supply is the recipient's location. Section 12(2)(a) IGST Act.
	PosRecipient PosBasis = "registered-recipient"
	// PosAddressOnRecord: supply to an unregistered person — place of supply is
	// the address on record where there is one, otherwise the supplier's
	// location. Section 12(2)(b) IGST Act.
	PosAddressOnRecord PosBasis = "address-on-record"
)

// Label is how the basis reads in the interface.
func (b PosBasis) Label() string {
	switch b {
	case PosImmovable:
		return "Work done to an immovable property — place of supply is where the property is"
	case PosRecipient:
		return "Supply to a registered person — place of supply is the recipient's location"
	case PosAddressOnRecord:
		return "Supply to an unregistered person — place of supply is the address on record"
	}
	return string(b)
}

// Rule is the provision the basis rests on, shown beside every verdict.
func (b PosBasis) Rule() string {
	switch b {
	case PosImmovable:
		return "Section 12(3) IGST Act"
	case PosRecipient:
		return "Section 12(2)(a) IGST Act"
	case PosAddressOnRecord:
		return "Section 12(2)(b) IGST Act"
	}
	return ""
}

// ParsePosBasis reads the basis off the form, refusing anything it does not
// know rather than falling back to a default. A silently defaulted place of
// supply is a silently wrong tax.
func ParsePosBasis(raw string) (PosBasis, error) {
	switch PosBasis(strings.TrimSpace(raw)) {
	case PosImmovable:
		return PosImmovable, nil
	case PosRecipient:
		return PosRecipient, nil
	case PosAddressOnRecord:
		return PosAddressOnRecord, nil
	case "":
		return "", errors.New("choose how the place of supply was decided — this tool does not assume one")
	}
	return "", fmt.Errorf("%q is not a place-of-supply basis this tool knows", strings.TrimSpace(raw))
}

// AllPosBases is the list the interface offers. Every option in the interface
// carries an explicit value taken from these constants; no option submits its
// own label.
func AllPosBases() []PosBasis { return []PosBasis{PosImmovable, PosRecipient, PosAddressOnRecord} }

// Split is the tax on one line or on a whole invoice, by component. Exactly one
// of (CGST, SGST) and IGST carries a figure; the other side is nought.
type Split struct {
	CGST Paise `json:"cgst"`
	SGST Paise `json:"sgst"`
	IGST Paise `json:"igst"`
	// StateHalf names what the SGST figure is actually called for this place of
	// supply: "SGST", "UTGST", or "SGST or UTGST" where the tool's state table
	// does not hold the code and cannot say which.
	StateHalf string `json:"stateHalf"`
}

// Total is the tax on the line or invoice.
func (s Split) Total() Paise { return s.CGST + s.SGST + s.IGST }

// Add sums two splits. Used to roll lines up to an invoice total, which is
// therefore the exact sum of what was shown on each line.
func (s Split) Add(other Split) Split {
	out := Split{CGST: s.CGST + other.CGST, SGST: s.SGST + other.SGST, IGST: s.IGST + other.IGST}
	out.StateHalf = s.StateHalf
	if out.StateHalf == "" {
		out.StateHalf = other.StateHalf
	}
	return out
}

// TaxVerdict is the answer to "which tax applies", with the reasoning attached.
// It is never a bare intra/inter flag: the interface shows the two state codes
// it compared, the basis the place of supply came from, and the provision that
// basis rests on.
type TaxVerdict struct {
	// Interstate is the decision. It is derived from the two codes and nothing
	// else.
	Interstate bool `json:"interstate"`
	// Levy reads "CGST + SGST", "CGST + UTGST" or "IGST".
	Levy string `json:"levy"`
	// StateHalf is "SGST", "UTGST" or "SGST or UTGST".
	StateHalf string `json:"stateHalf"`
	// SupplierState and PlaceOfSupply are the codes compared, so the operator
	// can see the comparison rather than trust it.
	SupplierState string `json:"supplierState"`
	PlaceOfSupply string `json:"placeOfSupply"`
	// SupplierStateName and PlaceOfSupplyName come from the state table and
	// are blank where the table does not hold the code.
	SupplierStateName string `json:"supplierStateName"`
	PlaceOfSupplyName string `json:"placeOfSupplyName"`
	// Basis and Rule are how the place of supply was arrived at.
	Basis PosBasis `json:"basis"`
	Rule  string   `json:"rule"`
	// Reason is one sentence an operator can repeat to a client who argues.
	Reason string `json:"reason"`
	// Findings carry anything the operator has to know about the decision,
	// including a code the state table does not hold.
	Findings []Finding `json:"findings"`
}

// Finding is one thing the tool has to say about an invoice. A finding at level
// "fix" blocks preparation for the portal; "warn" and "note" do not.
type Finding struct {
	Level string `json:"level"` // fix · warn · note
	Text  string `json:"text"`
	Basis string `json:"basis,omitempty"`
}

// Finding levels.
const (
	Fix  = "fix"
	Warn = "warn"
	Note = "note"
)

// DecideTax works out which tax applies to a supply.
//
// supplierState and placeOfSupply are two-digit state codes; table is the state
// table in force, used only to name the states and to say whether the state half
// of an intra-state supply is SGST or UTGST. A code the table does not hold
// still produces a decision — the equality test does not need the table — but
// the state half is reported as "SGST or UTGST" and a finding says why, rather
// than a guess being printed as a fact.
func DecideTax(supplierState, placeOfSupply string, basis PosBasis, table *StateTable) (TaxVerdict, error) {
	supplier, err := ValidateStateCode(supplierState)
	if err != nil {
		return TaxVerdict{}, fmt.Errorf("your own state code: %w", err)
	}
	pos, err := ValidateStateCode(placeOfSupply)
	if err != nil {
		return TaxVerdict{}, fmt.Errorf("place of supply: %w", err)
	}
	if _, err := ParsePosBasis(string(basis)); err != nil {
		return TaxVerdict{}, err
	}

	v := TaxVerdict{
		Interstate:    supplier != pos,
		SupplierState: supplier,
		PlaceOfSupply: pos,
		Basis:         basis,
		Rule:          basis.Rule(),
		Findings:      []Finding{},
	}
	if row, found := table.Lookup(supplier); found {
		v.SupplierStateName = row.Name
	} else {
		v.Findings = append(v.Findings, Finding{Warn,
			fmt.Sprintf("State code %s is not in this tool's state table. The intra-state or inter-state decision does not depend on the table, so it still holds; check the code against the current published list.", supplier), ""})
	}
	posRow, posFound := table.Lookup(pos)
	if posFound {
		v.PlaceOfSupplyName = posRow.Name
	} else if pos != supplier {
		v.Findings = append(v.Findings, Finding{Warn,
			fmt.Sprintf("Place-of-supply code %s is not in this tool's state table. Check it against the current published list.", pos), ""})
	}

	switch {
	case v.Interstate:
		v.Levy, v.StateHalf = "IGST", ""
		v.Reason = fmt.Sprintf("The place of supply (%s) is not your state (%s), so the supply is inter-state and carries IGST.",
			describeState(pos, v.PlaceOfSupplyName), describeState(supplier, v.SupplierStateName))
	case !posFound:
		v.Levy, v.StateHalf = "CGST + SGST or UTGST", "SGST or UTGST"
		v.Reason = fmt.Sprintf("The place of supply (%s) is your own state, so the supply is intra-state and carries CGST plus the state half. This tool's state table does not hold code %s, so it cannot say whether that half is SGST or UTGST.", pos, pos)
		v.Findings = append(v.Findings, Finding{Fix,
			fmt.Sprintf("Add state code %s to the state table, marking whether it levies SGST or UTGST, before preparing this invoice.", pos), ""})
	case posRow.LevySGST:
		v.Levy, v.StateHalf = "CGST + SGST", "SGST"
		v.Reason = fmt.Sprintf("The place of supply (%s) is your own state, so the supply is intra-state and carries CGST plus SGST in equal halves.", describeState(pos, posRow.Name))
	default:
		v.Levy, v.StateHalf = "CGST + UTGST", "UTGST"
		v.Reason = fmt.Sprintf("The place of supply (%s) is your own union territory, so the supply is intra-territory and carries CGST plus UTGST in equal halves.", describeState(pos, posRow.Name))
		if !posRow.Verified {
			v.Findings = append(v.Findings, Finding{Warn,
				fmt.Sprintf("The state table has %s down as levying UTGST rather than SGST, and that row has not been confirmed. Union territories with their own legislature levy SGST. Check the row before preparing the invoice.", describeState(pos, posRow.Name)), ""})
		}
	}
	return v, nil
}

func describeState(code, name string) string {
	if name == "" {
		return code
	}
	return name + " (" + code + ")"
}

// LineTaxable is the taxable value of one line: quantity times unit rate,
// rounded to the paise, less the discount on the line.
//
// The multiplication is done in integers and rounded once. Quantity is in
// thousandths and the unit rate in paise, so the product is in thousandths of a
// paise and is divided by 1000, half away from zero.
func LineTaxable(qty Milli, unit Paise, discount Paise) (Paise, error) {
	if qty < 0 {
		return 0, errors.New("a quantity cannot be negative")
	}
	if qty > maxQtyMilli {
		return 0, fmt.Errorf("a quantity of %s is beyond what this tool will bill on one line", qty.Units())
	}
	if unit < 0 {
		return 0, errors.New("a unit rate cannot be negative")
	}
	if unit > maxUnitPaise {
		return 0, fmt.Errorf("a unit rate of ₹%s is beyond what this tool will bill on one line", unit.Rupees())
	}
	gross := Paise(divRoundHalfUp(int64(qty)*int64(unit), 1000))
	if gross > maxLinePaise {
		return 0, fmt.Errorf("a line of ₹%s is beyond what this tool will bill; split it", gross.Rupees())
	}
	if discount < 0 {
		return 0, errors.New("a discount cannot be negative; reduce the rate instead")
	}
	if discount > gross {
		return 0, fmt.Errorf("the discount (₹%s) is more than the line (₹%s)", discount.Rupees(), gross.Rupees())
	}
	return gross - discount, nil
}

// LineTax is the tax on one line.
//
// Inter-state: IGST is the taxable value times the rate, rounded half away from
// zero to the paise.
//
// Intra-state: CGST and SGST are each HALF the rate applied to the taxable
// value and each rounded separately, which is why the function divides by twice
// the basis-point scale rather than computing the whole and halving it. On
// ₹100.05 at 18% that gives 9.00 and 9.00 rather than 9.00 and 9.01, and each
// government gets what the arithmetic says it is owed.
func LineTax(taxable Paise, rate RateBP, verdict TaxVerdict) (Split, error) {
	if taxable < 0 {
		return Split{}, errors.New("a taxable value cannot be negative")
	}
	if taxable > maxLinePaise {
		return Split{}, fmt.Errorf("a taxable value of ₹%s is beyond what this tool will bill on one line", taxable.Rupees())
	}
	if rate < 0 || rate > 10000 {
		return Split{}, fmt.Errorf("%s%% is not a GST rate this tool will apply", rate.Percent())
	}
	if verdict.Interstate {
		return Split{IGST: Paise(divRoundHalfUp(int64(taxable)*int64(rate), 10000))}, nil
	}
	half := Paise(divRoundHalfUp(int64(taxable)*int64(rate), 20000))
	stateHalf := verdict.StateHalf
	if stateHalf == "" {
		stateHalf = "SGST or UTGST"
	}
	return Split{CGST: half, SGST: half, StateHalf: stateHalf}, nil
}
