package billing

import "testing"

func TestParsePaise(t *testing.T) {
	cases := []struct {
		in      string
		want    Paise
		wantErr bool
	}{
		{"0", 0, false},
		{"1250", 125000, false},
		{"1250.50", 125050, false},
		{"1250.5", 125050, false},
		{"₹1,250.50", 125050, false},
		{"1,25,000.00", 12500000, false},
		{"-40.05", -4005, false},
		{".75", 75, false},
		{"", 0, true},
		{"abc", 0, true},
		{"12.345", 0, true}, // a third decimal place is refused, not dropped
		{"1.2.3", 0, true},
		{"-", 0, true},
	}
	for _, c := range cases {
		t.Run(c.in, func(t *testing.T) {
			got, err := ParsePaise(c.in)
			if c.wantErr != (err != nil) {
				t.Fatalf("ParsePaise(%q) error = %v, wantErr %v", c.in, err, c.wantErr)
			}
			if !c.wantErr && got != c.want {
				t.Errorf("ParsePaise(%q) = %d, want %d", c.in, got, c.want)
			}
		})
	}
}

func TestParseMilliAndRate(t *testing.T) {
	for _, c := range []struct {
		in      string
		want    Milli
		wantErr bool
	}{
		{"1", 1000, false},
		{"1.5", 1500, false},
		{"2.750", 2750, false},
		{"0.001", 1, false},
		{"1.0005", 0, true},
		{"-1", 0, true},
	} {
		got, err := ParseMilli(c.in)
		if c.wantErr != (err != nil) {
			t.Fatalf("ParseMilli(%q) error = %v, wantErr %v", c.in, err, c.wantErr)
		}
		if !c.wantErr && got != c.want {
			t.Errorf("ParseMilli(%q) = %d, want %d", c.in, got, c.want)
		}
	}
	for _, c := range []struct {
		in      string
		want    RateBP
		wantErr bool
	}{
		{"18", 1800, false},
		{"18%", 1800, false},
		{"0.25", 25, false},
		{"2.5", 250, false},
		{"0", 0, false},
		{"101", 0, true},  // above 100%
		{"1800", 0, true}, // basis points typed where per cent was wanted
		{"-5", 0, true},
	} {
		got, err := ParseRateBP(c.in)
		if c.wantErr != (err != nil) {
			t.Fatalf("ParseRateBP(%q) error = %v, wantErr %v", c.in, err, c.wantErr)
		}
		if !c.wantErr && got != c.want {
			t.Errorf("ParseRateBP(%q) = %d, want %d", c.in, got, c.want)
		}
	}
}

func TestFormatting(t *testing.T) {
	for _, c := range []struct {
		in   Paise
		want string
	}{
		{0, "0.00"},
		{5, "0.05"},
		{50, "0.50"},
		{125050, "1250.50"},
		{-4005, "-40.05"},
		{-5, "-0.05"},
	} {
		if got := c.in.Rupees(); got != c.want {
			t.Errorf("Paise(%d).Rupees() = %q, want %q", c.in, got, c.want)
		}
	}
	for _, c := range []struct {
		in   Milli
		want string
	}{
		{1000, "1.000"},
		{1500, "1.500"},
		{5, "0.005"},
		{0, "0.000"},
	} {
		if got := c.in.Units(); got != c.want {
			t.Errorf("Milli(%d).Units() = %q, want %q", c.in, got, c.want)
		}
	}
	for _, c := range []struct {
		in   RateBP
		want string
	}{
		{1800, "18"},
		{500, "5"},
		{250, "2.5"},
		{25, "0.25"},
		{0, "0"},
	} {
		if got := c.in.Percent(); got != c.want {
			t.Errorf("RateBP(%d).Percent() = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestDivRoundHalfUp(t *testing.T) {
	for _, c := range []struct {
		num, div, want int64
	}{
		{0, 10, 0},
		{4, 10, 0},
		{5, 10, 1},
		{15, 10, 2},
		{-5, 10, -1}, // half AWAY FROM ZERO, so a credit note mirrors its invoice
		{-4, 10, 0},
		{-15, 10, -2},
		{1800900, 10000, 180}, // ₹100.05 at 18%
	} {
		if got := divRoundHalfUp(c.num, c.div); got != c.want {
			t.Errorf("divRoundHalfUp(%d, %d) = %d, want %d", c.num, c.div, got, c.want)
		}
	}
}

// A credit note that reverses an invoice line has to cancel it exactly. That is
// what "half away from zero" buys, and it is worth a test of its own.
func TestRoundingMirrorsForACreditNote(t *testing.T) {
	verdict := TaxVerdict{Interstate: true}
	for taxable := Paise(1); taxable <= 2000; taxable += 7 {
		forward, err := LineTax(taxable, 1800, verdict)
		if err != nil {
			t.Fatalf("LineTax: %v", err)
		}
		back := Paise(divRoundHalfUp(int64(-taxable)*1800, 10000))
		if forward.IGST+(-back) != forward.IGST*2 {
			t.Fatalf("taxable %s: forward IGST %s does not mirror %s", taxable, forward.IGST, back)
		}
	}
}

func TestParseDay(t *testing.T) {
	for _, c := range []struct {
		in      string
		wantErr bool
		zero    bool
	}{
		{"", false, true},
		{"2026-12-10", false, false},
		{"2026-02-30", true, false},
		{"10/12/2026", true, false},
		{"2026-13-01", true, false},
	} {
		got, err := ParseDay(c.in)
		if c.wantErr != (err != nil) {
			t.Fatalf("ParseDay(%q) error = %v, wantErr %v", c.in, err, c.wantErr)
		}
		if !c.wantErr && got.Zero() != c.zero {
			t.Errorf("ParseDay(%q).Zero() = %v, want %v", c.in, got.Zero(), c.zero)
		}
	}
}

func TestFinancialYear(t *testing.T) {
	for _, c := range []struct {
		in   string
		want string
	}{
		{"2026-04-01", "2026-27"},
		{"2027-03-31", "2026-27"},
		{"2026-03-31", "2025-26"},
		{"2026-12-10", "2026-27"},
	} {
		day, err := ParseDay(c.in)
		if err != nil {
			t.Fatalf("ParseDay(%q): %v", c.in, err)
		}
		if got := day.FinancialYear(); got != c.want {
			t.Errorf("%s financial year = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestRupeesInWords(t *testing.T) {
	for _, c := range []struct {
		in   Paise
		want string
	}{
		{0, "Zero Rupees Only"},
		{100, "One Rupee Only"},
		{12345678, "One Lakh Twenty Three Thousand Four Hundred and Fifty Six Rupees and Seventy Eight Paise Only"},
		{10000000, "One Lakh Rupees Only"},
		{1000000000, "One Crore Rupees Only"},
		{50, "Fifty Paise Only"},
		{-12000, "Minus One Hundred and Twenty Rupees Only"},
		{11000, "One Hundred and Ten Rupees Only"},
		{1500000, "Fifteen Thousand Rupees Only"},
	} {
		if got := RupeesInWords(c.in); got != c.want {
			t.Errorf("RupeesInWords(%d) = %q, want %q", c.in, got, c.want)
		}
	}
}
