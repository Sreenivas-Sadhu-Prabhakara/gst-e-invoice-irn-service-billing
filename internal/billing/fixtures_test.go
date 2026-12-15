package billing

import (
	"testing"
	"time"
)

// The figures in these fixtures stand in for what an OPERATOR would enter. They
// are not this tool's data and they are not a claim about the law: the tool
// ships with an empty catalogue and no threshold, and these tests put figures
// in the way an operator would so the arithmetic has something to chew on.

func supplierKarnataka() Party {
	return Party{
		Name:      "Surya Electricals and Services",
		GSTIN:     "29AABCU9603R1ZX",
		StateCode: "29",
		Address1:  "14, 3rd Cross, Rajajinagar",
		City:      "Bengaluru",
		Pincode:   "560010",
		Phone:     "9845000000",
	}.Normalise()
}

func clientKarnataka() Party {
	return Party{
		Name:      "Nandi Foods Private Limited",
		GSTIN:     "29AAACI1681G1ZB",
		StateCode: "29",
		Address1:  "Plot 22, Peenya Industrial Area",
		City:      "Bengaluru",
		Pincode:   "560058",
	}.Normalise()
}

func clientMaharashtra() Party {
	return Party{
		Name:      "Konkan Cold Chain LLP",
		GSTIN:     "27AAACI1681G1ZN",
		StateCode: "27",
		Address1:  "Unit 4, MIDC Andheri",
		City:      "Mumbai",
		Pincode:   "400093",
	}.Normalise()
}

func clientUnregistered() Party {
	return Party{
		Name:      "Shanta Rao",
		StateCode: "29",
		Address1:  "Flat 3B, Jayanagar 4th Block",
		City:      "Bengaluru",
		Pincode:   "560011",
	}.Normalise()
}

// confirmedRegister is a register an operator has already set up: catalogue
// rows checked and confirmed, threshold entered and confirmed, turnover
// entered. It is the state in which invoices stop being drafts.
func confirmedRegister(t *testing.T) *Register {
	t.Helper()
	r := New()
	r.Supplier = supplierKarnataka()
	r.Params = Params{
		EInvoiceTurnover: Parameter{
			Value:         5000000000, // ₹5,00,00,000.00 (₹5 crore), as the operator entered it
			Set:           true,
			Source:        "checked by the operator's accountant against the notifications under Rule 48(4)",
			EffectiveFrom: NewDay(2023, time.August, 1),
			Confirmed:     true,
		},
		TurnoverPaise: 8200000000, // ₹8,20,00,000.00
		TurnoverSet:   true,
		TurnoverBasis: "highest aggregate turnover, FY 2024-25",
	}
	for _, s := range []Service{
		{
			Key:           "AMC quarterly visit",
			SAC:           "998719",
			Rate:          1800,
			Source:        "operator's accountant, checked 2026-12-01",
			EffectiveFrom: "2022-07-18",
			Confirmed:     true,
		},
		{
			Key:           "Emergency call-out",
			SAC:           "998719",
			Rate:          1800,
			Source:        "operator's accountant, checked 2026-12-01",
			EffectiveFrom: "2022-07-18",
			Confirmed:     true,
		},
		{
			Key:           "Panel rewiring",
			SAC:           "995461",
			Rate:          1800,
			Source:        "operator's accountant, checked 2026-12-01",
			EffectiveFrom: "2022-07-18",
			Confirmed:     true,
		},
	} {
		if _, err := r.Catalogue.Put(s); err != nil {
			t.Fatalf("seeding the catalogue: %v", err)
		}
	}
	return r
}

// sampleInvoice is an intra-state AMC invoice with two lines.
func sampleInvoice() Invoice {
	return Invoice{
		Number:        "SE/2026-27/0041",
		Date:          NewDay(2026, time.December, 10),
		Recipient:     clientKarnataka(),
		Basis:         PosImmovable,
		PlaceOfSupply: "29",
		SiteAddress:   "Plot 22, Peenya Industrial Area, Bengaluru 560058",
		Lines: []Line{
			{Service: "AMC quarterly visit", Description: "Quarterly maintenance of 3 distribution boards", Unit: "NOS", Qty: 1000, UnitRate: 1200000},
			{Service: "Emergency call-out", Description: "After-hours attendance, cold-room feeder trip", Unit: "HUR", Qty: 2500, UnitRate: 90000},
		},
	}
}
