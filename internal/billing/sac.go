package billing

import (
	"errors"
	"fmt"
	"sort"
	"strings"
)

// ─────────────────────────────────────────────────────────────────────────────
// The SAC and rate catalogue
//
// This file is the ONE place a services accounting code or a GST rate enters
// the tool, and it ships EMPTY. That is deliberate and it is the most important
// design decision in the whole tool.
//
// Wrong SAC codes on a field-service invoice are the problem this tool exists
// to help with. A tool that guessed the code would be the cause of the problem
// rather than a help with it. The six-digit sub-code that applies to a given
// job, and the rate that goes with it, depend on what the service actually is,
// on who it is supplied to, and on notifications that have been amended more
// than once. None of that can be settled inside a program that cannot read the
// current notifications.
//
// So the catalogue is the operator's own. They enter each service they bill,
// with the code and rate they or their accountant have checked, the
// notification or circular they checked it against, and the date from which it
// applies. Until a row is marked confirmed, every invoice that uses it is
// stamped DRAFT and cannot be prepared for the portal.
//
// A service that is not in the catalogue reports "no SAC mapped". It never gets
// a default code and never gets a default rate.
// ─────────────────────────────────────────────────────────────────────────────

// ErrNoSACMapped is returned when a line names a service the catalogue does not
// hold. It is an error and not a fallback on purpose: an invoice that went out
// with a guessed code is the failure this tool is meant to prevent.
var ErrNoSACMapped = errors.New("no SAC mapped")

// Service is one row of the operator's catalogue: a kind of work they bill,
// with the code and rate they have decided apply to it.
type Service struct {
	// Key is the operator's own name for the work — "AMC quarterly visit",
	// "DB board rewiring", "emergency plumbing call-out". It is what a line
	// refers to, and it is matched case-insensitively.
	Key string `json:"key"`
	// SAC is the services accounting code the operator entered. This tool
	// checks its shape and that it sits under a services chapter; it does not
	// and cannot check that it is the right code for the work.
	SAC string `json:"sac"`
	// Rate is the GST rate in basis points, as the operator entered it.
	Rate RateBP `json:"rate"`
	// Source is the notification, circular or advice the operator checked the
	// row against. It is required before a row can be confirmed, because an
	// unsourced figure is a guess with a tidier font.
	Source string `json:"source"`
	// EffectiveFrom is the date the operator's figure applies from, as
	// yyyy-mm-dd. Rates change by notification and an invoice dated before a
	// change is not governed by the figure after it.
	EffectiveFrom string `json:"effectiveFrom"`
	// Confirmed is set by the operator once they have checked the row. An
	// unconfirmed row is usable for a draft and blocks preparation for the
	// portal.
	Confirmed bool   `json:"confirmed"`
	Note      string `json:"note,omitempty"`
}

// Normalise tidies a row as it comes off the form.
func (s Service) Normalise() Service {
	s.Key = strings.Join(strings.Fields(s.Key), " ")
	s.SAC = strings.TrimSpace(s.SAC)
	s.Source = strings.TrimSpace(s.Source)
	s.EffectiveFrom = strings.TrimSpace(s.EffectiveFrom)
	s.Note = strings.TrimSpace(s.Note)
	return s
}

// Validate checks what can be checked about a row without knowing the law: the
// name is there, the code has the shape of a services code, the rate is in
// range, and a confirmed row names the source it was confirmed against.
func (s Service) Validate() error {
	if s.Key == "" {
		return errors.New("give the work a name you will recognise on a job sheet")
	}
	if err := ValidateSAC(s.SAC); err != nil {
		return err
	}
	if s.Rate < 0 || s.Rate > 10000 {
		return fmt.Errorf("%s%% is not a GST rate this tool will accept", s.Rate.Percent())
	}
	if _, err := ParseDay(s.EffectiveFrom); err != nil {
		return fmt.Errorf("effective-from date: %w", err)
	}
	if s.Confirmed && s.Source == "" {
		return errors.New("a confirmed row has to name the notification or advice it was checked against — that is what confirming it means")
	}
	return nil
}

// ValidateSAC checks the shape of a services accounting code and nothing more.
// A services code is six digits opening with 99; the four-digit heading and the
// five-digit group are accepted too, because an operator may legitimately hold
// only the heading while they settle the sub-code — but a line billed on a
// four-digit heading is flagged on the invoice, since the e-invoice schema and
// the GSTR-1 return expect the code at the level the turnover requires.
//
// This function cannot tell a right code from a wrong one. Nothing in this
// tool can.
func ValidateSAC(raw string) error {
	code := strings.TrimSpace(raw)
	if code == "" {
		return errors.New("enter the SAC you have checked for this work — this tool will not supply one")
	}
	for _, r := range code {
		if r < '0' || r > '9' {
			return fmt.Errorf("%q is not a SAC: a services accounting code is digits only", code)
		}
	}
	switch len(code) {
	case 4, 5, 6:
	default:
		return fmt.Errorf("%q is %d digits: a SAC is the 4-digit heading, the 5-digit group or the 6-digit code", code, len(code))
	}
	if !strings.HasPrefix(code, "99") {
		return fmt.Errorf("%q does not open with 99, so it is not a services code — goods take an HSN, not a SAC", code)
	}
	return nil
}

// SACLevel reports how specific a code is, so the invoice can flag a line that
// is still on a heading.
func SACLevel(code string) string {
	switch len(strings.TrimSpace(code)) {
	case 4:
		return "heading"
	case 5:
		return "group"
	case 6:
		return "code"
	}
	return "unknown"
}

// FieldServiceHeadings are the two chapter headings the catalogue entry for
// this tool names. They are offered in the interface as a STARTING POINT FOR
// THE OPERATOR'S OWN RESEARCH and nothing else: no rate is attached to either,
// neither is pre-mapped to any service, and selecting one does not populate a
// line. The sub-code and the rate under a heading depend on the service and
// have been amended; both are the operator's to establish.
var FieldServiceHeadings = []Heading{
	{
		Code: "9987",
		// Deliberately a description of where to look, not a classification.
		Label: "Maintenance, repair and installation services (except construction)",
		Note:  "Where repair, maintenance and installation work on plant, equipment and fittings is generally looked for. The six-digit sub-code and the rate depend on what is being maintained and are not supplied by this tool.",
	},
	{
		Code:  "9954",
		Label: "Construction services",
		Note:  "Where construction, and works-contract services for an immovable property, are generally looked for. Several rates have applied under this heading at different times and to different recipients; the applicable one is not supplied by this tool.",
	},
}

// Heading is a chapter heading offered as a research starting point. It carries
// no rate, by design.
type Heading struct {
	Code  string `json:"code"`
	Label string `json:"label"`
	Note  string `json:"note"`
}

// Catalogue is the operator's service list.
type Catalogue struct {
	Services []Service `json:"services"`
}

// Lookup finds a service by the operator's own name for it.
//
// A miss is an error naming the service, never a default row. This is the
// lookup that would have been the tool's worst bug: returning "9987 at 18%" for
// an unknown service would read as an answer, go out on an invoice, and cost
// the recipient the input tax credit this tool is supposed to protect.
func (c *Catalogue) Lookup(key string) (Service, error) {
	want := strings.ToLower(strings.Join(strings.Fields(key), " "))
	if want == "" {
		return Service{}, fmt.Errorf("%w: the line does not say what work it is for", ErrNoSACMapped)
	}
	for _, s := range c.Services {
		if strings.ToLower(s.Key) == want {
			return s, nil
		}
	}
	return Service{}, fmt.Errorf("%w for %q — add it to the service catalogue with the code and rate you have checked", ErrNoSACMapped, strings.TrimSpace(key))
}

// Put adds or replaces a row by name and returns what was stored.
func (c *Catalogue) Put(in Service) (Service, error) {
	in = in.Normalise()
	if err := in.Validate(); err != nil {
		return Service{}, err
	}
	for i, existing := range c.Services {
		if strings.EqualFold(existing.Key, in.Key) {
			c.Services[i] = in
			return in, nil
		}
	}
	c.Services = append(c.Services, in)
	c.sort()
	return in, nil
}

// Remove drops a row. It reports whether there was one, so the interface can
// say "there was no such service" rather than claiming a deletion that did not
// happen.
func (c *Catalogue) Remove(key string) bool {
	for i, existing := range c.Services {
		if strings.EqualFold(existing.Key, strings.Join(strings.Fields(key), " ")) {
			c.Services = append(c.Services[:i], c.Services[i+1:]...)
			return true
		}
	}
	return false
}

// Unconfirmed lists the rows the operator has not yet checked, so the interface
// can show the count without walking the list itself.
func (c *Catalogue) Unconfirmed() []string {
	var out []string
	for _, s := range c.Services {
		if !s.Confirmed {
			out = append(out, s.Key)
		}
	}
	sort.Strings(out)
	return out
}

func (c *Catalogue) sort() {
	sort.Slice(c.Services, func(i, j int) bool {
		return strings.ToLower(c.Services[i].Key) < strings.ToLower(c.Services[j].Key)
	})
}
