// Package billing holds the whole of this tool's logic: the SAC catalogue the
// operator owns, the place-of-supply decision, the tax arithmetic, the invoice
// register, the e-invoice payload this tool prepares for upload, the IRN the
// operator brings back from the portal, and the GSTR-1 working layout.
//
// Nothing in this package reaches the network, and nothing in it produces an
// IRN or a signed QR code. Both of those are issued by the government Invoice
// Registration Portal; see irn.go.
package billing

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// Paise is an amount of money in whole paise: 1 rupee is 100 paise. Every
// amount in this tool is an integer number of paise from the moment it is read
// until the moment it is printed. No amount is ever held in a float64, because
// a binary float cannot hold 0.1 rupees and an invoice that is out by a paise
// is an invoice the recipient's accounts department rejects.
type Paise int64

// Milli is a quantity in thousandths of a unit: 1.500 hours is 1500. The GST
// invoice rules allow a quantity to three decimal places, which is what a
// field-service bill needs — 1.5 hours of labour, 2.75 metres of conduit — and
// three decimals is where this tool stops.
type Milli int64

// RateBP is a tax rate in basis points: 18% is 1800, 0.25% is 25. Rates are
// integers for the same reason amounts are.
type RateBP int32

// Rupees renders an amount the way an invoice shows it: a whole number of
// rupees, a decimal point, exactly two digits of paise. A negative amount
// carries its sign in front of the rupees, not inside them.
func (p Paise) Rupees() string {
	negative := p < 0
	value := int64(p)
	if negative {
		value = -value
	}
	out := fmt.Sprintf("%d.%02d", value/100, value%100)
	if negative {
		return "-" + out
	}
	return out
}

// String is Rupees, so an amount never prints as a bare count of paise by
// accident in a log line or an error message.
func (p Paise) String() string { return p.Rupees() }

// Units renders a quantity with three decimals, which is how it goes on the
// invoice and into the payload.
func (m Milli) Units() string {
	negative := m < 0
	value := int64(m)
	if negative {
		value = -value
	}
	out := fmt.Sprintf("%d.%03d", value/1000, value%1000)
	if negative {
		return "-" + out
	}
	return out
}

// Percent renders a rate the way the invoice shows it, without trailing noughts
// where it does not need them: 1800 is "18", 25 is "0.25", 250 is "2.5".
func (r RateBP) Percent() string {
	negative := r < 0
	value := int64(r)
	if negative {
		value = -value
	}
	whole, fraction := value/100, value%100
	out := strconv.FormatInt(whole, 10)
	switch {
	case fraction%10 == 0 && fraction != 0:
		out += "." + strconv.FormatInt(fraction/10, 10)
	case fraction != 0:
		out += fmt.Sprintf(".%02d", fraction)
	}
	if negative {
		return "-" + out
	}
	return out
}

// errNegativeDivisor guards the rounding helper against a caller mistake rather
// than a user mistake; it is not reachable from any input.
var errNegativeDivisor = errors.New("internal: rounding divisor must be positive")

// divRoundHalfUp divides and rounds half away from zero, which is the rounding
// mode this tool uses everywhere and says so in the interface, the README and
// the explainer. Half away from zero means 0.5 goes to 1 and -0.5 goes to -1,
// so a credit note rounds by the same magnitude as the invoice it reverses and
// the two cancel exactly.
//
// It is integer arithmetic throughout: there is no point in the pipeline where
// a value becomes a float and comes back rounded differently.
func divRoundHalfUp(numerator, divisor int64) int64 {
	if divisor <= 0 {
		panic(errNegativeDivisor)
	}
	if numerator >= 0 {
		return (numerator + divisor/2) / divisor
	}
	return -((-numerator + divisor/2) / divisor)
}

// ParsePaise reads an amount typed as rupees — "1250", "1250.50", "₹1,250.50",
// "-40.05" — and returns whole paise. It refuses more than two decimal places
// rather than silently dropping the third, because an amount the operator typed
// and an amount the invoice carries have to be the same number.
func ParsePaise(raw string) (Paise, error) {
	text, negative, err := cleanNumeric(raw, "amount")
	if err != nil {
		return 0, err
	}
	whole, fraction, err := splitDecimal(text, 2, "amount")
	if err != nil {
		return 0, err
	}
	value := whole*100 + fraction
	if negative {
		value = -value
	}
	return Paise(value), nil
}

// ParseMilli reads a quantity typed as units — "1", "1.5", "2.750" — and
// returns thousandths. Quantities on a GST invoice are not negative, and a
// negative one is refused here rather than producing a negative line.
func ParseMilli(raw string) (Milli, error) {
	text, negative, err := cleanNumeric(raw, "quantity")
	if err != nil {
		return 0, err
	}
	if negative {
		return 0, fmt.Errorf("a quantity cannot be negative: %q", strings.TrimSpace(raw))
	}
	whole, fraction, err := splitDecimal(text, 3, "quantity")
	if err != nil {
		return 0, err
	}
	return Milli(whole*1000 + fraction), nil
}

// ParseRateBP reads a rate typed as a percentage — "18", "18%", "0.25", "2.5" —
// and returns basis points. A rate above 100% is refused: it is nearly always a
// rate typed in basis points by somebody who meant per cent.
func ParseRateBP(raw string) (RateBP, error) {
	text, negative, err := cleanNumeric(raw, "rate")
	if err != nil {
		return 0, err
	}
	if negative {
		return 0, fmt.Errorf("a GST rate cannot be negative: %q", strings.TrimSpace(raw))
	}
	whole, fraction, err := splitDecimal(text, 2, "rate")
	if err != nil {
		return 0, err
	}
	value := whole*100 + fraction
	if value > 10000 {
		return 0, fmt.Errorf("%s%% is above 100%% — enter the rate as a percentage, not basis points", strings.TrimSpace(raw))
	}
	return RateBP(value), nil
}

// cleanNumeric strips the decoration people type around a figure — the rupee
// sign, Indian digit grouping, a per-cent sign, spaces — and lifts out the sign.
func cleanNumeric(raw, what string) (text string, negative bool, err error) {
	text = strings.TrimSpace(raw)
	text = strings.NewReplacer("₹", "", ",", "", " ", "", "%", "", " ", "").Replace(text)
	if text == "" {
		return "", false, fmt.Errorf("that %s is blank", what)
	}
	switch text[0] {
	case '-':
		negative, text = true, text[1:]
	case '+':
		text = text[1:]
	}
	if text == "" {
		return "", false, fmt.Errorf("%q is not %s %s", strings.TrimSpace(raw), article(what), what)
	}
	return text, negative, nil
}

func article(what string) string {
	if what == "amount" {
		return "an"
	}
	return "a"
}

// splitDecimal breaks "1250.50" into 1250 and 50, padding or refusing the
// fraction according to how many places the caller allows.
func splitDecimal(text string, places int, what string) (whole, fraction int64, err error) {
	wholeText, fractionText, hasPoint := strings.Cut(text, ".")
	if strings.Contains(fractionText, ".") {
		return 0, 0, fmt.Errorf("%q has two decimal points", text)
	}
	if wholeText == "" {
		wholeText = "0"
	}
	whole, err = strconv.ParseInt(wholeText, 10, 64)
	if err != nil {
		return 0, 0, fmt.Errorf("%q is not %s %s", text, article(what), what)
	}
	if !hasPoint || fractionText == "" {
		return whole, 0, nil
	}
	if len(fractionText) > places {
		return 0, 0, fmt.Errorf("%q has more than %d decimal places; this tool keeps %s to %d", text, places, what+"s", places)
	}
	padded := fractionText + strings.Repeat("0", places-len(fractionText))
	fraction, err = strconv.ParseInt(padded, 10, 64)
	if err != nil {
		return 0, 0, fmt.Errorf("%q is not %s %s", text, article(what), what)
	}
	return whole, fraction, nil
}
