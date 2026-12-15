package billing

import "strings"

// RupeesInWords writes an amount the way an Indian invoice writes it: in the
// crore / lakh / thousand system rather than in millions, with the paise spelt
// out and "Only" at the end. "One Lakh Twenty Three Thousand Four Hundred and
// Fifty Six Rupees and Seventy Eight Paise Only".
//
// It is here because the amount in words on an invoice is a check on the amount
// in figures: a recipient who reads one and not the other is the reason the
// convention exists.
func RupeesInWords(p Paise) string {
	if p == 0 {
		return "Zero Rupees Only"
	}
	value := int64(p)
	var parts []string
	if value < 0 {
		parts = append(parts, "Minus")
		value = -value
	}
	rupees, paise := value/100, value%100

	if rupees > 0 {
		parts = append(parts, indianWords(rupees), plural(rupees, "Rupee", "Rupees"))
	}
	if paise > 0 {
		if rupees > 0 {
			parts = append(parts, "and")
		}
		parts = append(parts, indianWords(paise), plural(paise, "Paisa", "Paise"))
	}
	parts = append(parts, "Only")
	return strings.Join(parts, " ")
}

func plural(n int64, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

var ones = []string{"", "One", "Two", "Three", "Four", "Five", "Six", "Seven", "Eight", "Nine",
	"Ten", "Eleven", "Twelve", "Thirteen", "Fourteen", "Fifteen", "Sixteen", "Seventeen",
	"Eighteen", "Nineteen"}

var tens = []string{"", "", "Twenty", "Thirty", "Forty", "Fifty", "Sixty", "Seventy", "Eighty", "Ninety"}

// indianWords spells a non-negative whole number in the Indian grouping. Above
// a hundred crore it keeps counting in crores, which is how the system reads:
// one thousand crore, not one lakh crore divided differently.
func indianWords(n int64) string {
	if n == 0 {
		return "Zero"
	}
	var parts []string
	add := func(value int64, unit string) {
		if value > 0 {
			parts = append(parts, under100(value))
			if unit != "" {
				parts = append(parts, unit)
			}
		}
	}
	add(n/10000000, "Crore")
	n %= 10000000
	add(n/100000, "Lakh")
	n %= 100000
	add(n/1000, "Thousand")
	n %= 1000
	add(n/100, "Hundred")
	n %= 100
	if n > 0 {
		if len(parts) > 0 {
			parts = append(parts, "and")
		}
		parts = append(parts, under100(n))
	}
	return strings.Join(parts, " ")
}

// under100 spells a number below a hundred, and recurses for the crore group
// where that group can itself run into the thousands.
func under100(n int64) string {
	switch {
	case n >= 100:
		return indianWords(n)
	case n < 20:
		return ones[n]
	case n%10 == 0:
		return tens[n/10]
	default:
		return tens[n/10] + " " + ones[n%10]
	}
}
