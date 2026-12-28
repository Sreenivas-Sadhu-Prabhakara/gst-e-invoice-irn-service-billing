package billing

import (
	"strings"
	"testing"
	"time"
)

// Notification 05/2026-CT para 67: FORM GST INV-01 is schema version 1.2 from
// 1 January 2027. The version follows the document date, so an invoice dated
// on the last day of the old schema keeps 1.1 however late it is prepared.
func TestSchemaVersionFollowsTheDocumentDate(t *testing.T) {
	cases := []struct {
		d    Day
		want string
	}{
		{NewDay(2026, time.December, 31), "1.1"},
		{NewDay(2027, time.January, 1), "1.2"},
		{NewDay(2020, time.October, 1), "1.1"},
		{NewDay(2028, time.March, 31), "1.2"},
	}
	for _, c := range cases {
		if got := SchemaFor(c.d).Version; got != c.want {
			t.Errorf("SchemaFor(%s) = %s, want %s", c.d, got, c.want)
		}
	}
	if !strings.Contains(SchemaFor(NewDay(2027, time.January, 1)).Source, "05/2026") {
		t.Error("the 1.2 entry has to name its notification")
	}
	if !strings.Contains(SchemaNote(NewDay(2027, time.January, 1)), "release notes") {
		t.Error("the note has to tell the operator what to do if the portal refuses the file")
	}
}

func TestPayloadVersionEitherSideOfTheSwitch(t *testing.T) {
	for _, c := range []struct {
		d    Day
		want string
	}{{NewDay(2026, time.December, 31), `"Version": "1.1"`}, {NewDay(2027, time.January, 1), `"Version": "1.2"`}} {
		r := confirmedRegister(t)
		inv := sampleInvoice()
		inv.Date = c.d
		now := time.Date(2027, time.January, 2, 10, 0, 0, 0, time.UTC) // prepared after the switch in both cases
		saved, err := r.Put(inv, now)
		if err != nil {
			t.Fatalf("Put: %v", err)
		}
		costed, err := Cost(saved, r.Supplier, &r.Catalogue, r.Params, r.States(), NewDay(2027, time.January, 2))
		if err != nil {
			t.Fatalf("Cost: %v", err)
		}
		p, err := BuildPayload(costed)
		if err != nil {
			t.Fatalf("BuildPayload: %v", err)
		}
		raw, _ := p.Encode()
		if !strings.Contains(string(raw), c.want) {
			t.Errorf("invoice dated %s: payload lacks %s", c.d, c.want)
		}
	}
}

// Review, 29 December 2026: the note beside a December 2026 invoice must warn about
// the case that bites first, a 1.1 file uploaded after 31 December 2026, not only
// about documents dated in 2027.
func TestSchemaNoteWarnsAboutLateUploadOfAnOldVersion(t *testing.T) {
	n := SchemaNote(NewDay(2026, time.December, 31))
	for _, want := range []string{"upload date", "after 31 December 2026", "release notes"} {
		if !strings.Contains(n, want) {
			t.Errorf("SchemaNote for 31 December 2026 lacks %q: %s", want, n)
		}
	}
}
