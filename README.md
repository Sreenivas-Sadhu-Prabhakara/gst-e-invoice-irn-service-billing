# GST E-Invoice Service Billing (B2B field service)

GST billing for Indian field-service firms — electrical, plumbing, HVAC, lifts, generators, AMC —
that bill registered businesses. It works out CGST and SGST against IGST from the **place of
supply**, which for work done at a client's premises is where the premises are and not where the
client is registered; it keeps the invoice register; it **prepares** the e-invoice payload for you
to upload yourself; and it **records** the IRN and signed QR code the portal gives back.

One Go binary, no dependencies outside the standard library, no network access, one JSON file on
your own machine.

Explainer: <https://sreenivas-sadhu-prabhakara.github.io/gst-e-invoice-irn-service-billing/>

Part of [Open MSME](https://sreenivas-sadhu-prabhakara.github.io/openmsme/) — free, open-source
tools for micro and small businesses in India and the Philippines.

## This tool does not create an IRN

**It cannot, and it never appears to.** An Invoice Reference Number is issued by the government
Invoice Registration Portal, and the e-invoice QR code is signed by the portal with the portal's own
key. Neither can be produced anywhere else. This tool holds no GSP credentials, contains no signing
code, and makes **no outbound network connection of any kind**.

A locally generated IRN would be a fake. A B2B invoice carrying a fake IRN costs the recipient the
input tax credit the whole mechanism exists to give them, and exposes the issuer.

So the tool does the two halves that can honestly be done on a laptop. It **prepares** the payload
as a file you upload through your own GSP, your ERP or the portal's offline utility, and it
**records** the IRN, the acknowledgement and the signed QR when you bring them back.

An invoice moves through four stages and **nothing moves it forward by itself**:

| Stage | What it means |
|---|---|
| `draft` | Being worked on. Something it depends on is not settled yet. |
| `payload prepared` | A file has been written for you. **Nothing has been sent.** |
| `marked uploaded by you` | *Your* assertion that you uploaded it elsewhere. The tool cannot verify it. |
| `IRN recorded` | The portal's reply is on the record. The invoice is locked from here. |

The IRN field cannot be typed into until you have marked the upload. Once an IRN is recorded the
invoice cannot be edited or deleted: a correction is a fresh document that references it.

`internal/billing/nomint_test.go` fails the build if any source file imports `crypto/sha256` or
anything else a hash or signature could be made with, if any function is named as though it mints an
IRN, or if anything the tool produces contains a 64-character hexadecimal run before an operator has
pasted one in.

## What it does

- **CGST + SGST or IGST, decided properly.** You choose the basis — work on an immovable property,
  the general rule for a registered recipient, or the address on record — and the tool compares the
  place-of-supply code with your own state code and tells you what follows, showing both codes and
  naming the provision. A place of supply that contradicts the basis you chose is refused, not
  quietly resolved.
- **A union-territory case.** Whether the state half of an intra-state supply is **SGST** or
  **UTGST** comes from an editable, unverified state table. A code the table does not hold still
  produces an intra/inter decision — that comparison does not need the table — but the tool says it
  cannot name the half, instead of guessing.
- **Money in whole paise.** No amount is ever a binary float. Quantities are in thousandths.
- **An invoice register** with Rule 46 number shapes, uniqueness within the financial year, a
  next-number suggestion that does not allocate, and superseding that leaves the original untouched.
- **An applicability verdict** that shows the threshold it compared against, where you got it, when
  it takes effect, and whether you have confirmed it — or reports that it **cannot decide**.
- **A reply check** that decodes the signed QR and compares it with the invoice, catching a genuine
  IRN recorded against the wrong invoice. It never claims to have verified the signature.
- **A GSTR-1 B2B working file** for a month, grouped by client and rolled up by rate.

## Who it's for

GST-registered electrical, plumbing, HVAC, lift, generator, fire-system and general AMC contractors
in India doing maintenance and repair for business clients — the firms whose clients' accounts
departments push back on the SAC and on a missing IRN, and whose billing package handles neither the
place-of-supply rule for site work nor the e-invoice payload. It is not an ERP.

## The named rules it implements

| Rule | What the tool does with it | Figure |
|---|---|---|
| Section 12(3) IGST Act | Place of supply of a service in relation to an immovable property is where the property is — the basis for work at a client's site | — |
| Section 12(2)(a) IGST Act | General rule for a registered recipient: their location | — |
| Section 12(2)(b) IGST Act | Supply to an unregistered person: the address on record | — |
| Intra-state vs inter-state | Compares the place-of-supply state code with the supplier's; equal is CGST + SGST (or UTGST), unequal is IGST | — |
| Rule 46 CGST Rules | Invoice number: consecutive, ≤16 characters, letters/digits/hyphen/slash, unique for a financial year; description of the service required on every line | — |
| Rule 48(4) CGST Rules, with the notifications under it | E-invoicing applies to a supply to a registered person for a notified class of registered persons; the tool runs the registration test, then the turnover test | **threshold: yours, shipped unset** |
| Rule 48(5) CGST Rules | An invoice that should have gone through the portal and did not is flagged as blocking in the GSTR-1 export | — |
| Portal reporting time limit | Warns when an invoice is older than the window — only if you have entered one | **window: yours, optional** |
| FORM GST INV-01 schema version — [Notification 05/2026-Central Tax, para 67](https://taxguru.in/wp-content/uploads/2026/10/central-tax-notification-no-05-2026-gst-rules-amended-for-2026-27.pdf) (checked 22 December 2026) | The payload's `Version` field follows the **invoice date**: `1.1` for documents dated up to 31 December 2026, `1.2` from 1 January 2027. No portal notice was found on whether the portal goes by the document date or the upload date, or on whether 1.1 is still accepted after that date (a December 2026 invoice uploaded in January is the case to watch); if the portal refuses a file, check the IRP release notes | **1.1 / 1.2, dated table in `internal/billing/payload.go`** |

**Every statutory figure is yours.** They live in one file, `internal/billing/params.go`, each with
the source you entered and the date it takes effect, and each shown as unconfirmed in the interface
until you confirm it. An unconfirmed figure leaves every invoice that depends on it a **draft**, and
a draft invoice cannot have a payload prepared at all. The caveat blocks; it is not small print.

### SAC codes and rates: the catalogue ships empty

A wrong SAC is the problem this tool exists to help with, so **it will not supply one**. The
six-digit sub-code that applies to a job, and the rate with it, depend on what the service actually
is and on notifications that have been amended more than once.

The headings **9987** (maintenance, repair and installation services) and **9954** (construction
services) are shown as a place to start your own research — **no rate is attached to either and
neither is mapped to any service**. You enter each kind of work you bill with the code and rate you
or your accountant have checked, the notification you checked them against, and the date it applies
from. A row cannot be marked confirmed without naming its source.

A line naming a service the catalogue does not hold reports **"no SAC mapped"** and the invoice will
not cost at all. There is no default and no fallback.

### Two layouts this tool wrote itself

The e-invoice payload and the GSTR-1 export follow published schemas, but **this tool cannot fetch
either schema and cannot verify it**. Both are **this tool's own working layout**, each defined in
exactly one file — `internal/billing/payload.go` and `internal/billing/gstr1.go` — and the interface
says so on the screen where each appears.

**Check the payload against the schema your portal or GSP is on before you upload it, and the export
against the schema your offline utility is on before you file.** Neither is a filed return and this
tool files nothing.

### Rounding and the tax basis

Tax is computed **per line**. Each line's taxable value is `quantity × unit rate` rounded to the
paise, less any discount on the line. Each tax component is then rounded **half away from zero, to
the paise, separately** — CGST and SGST are each half the rate applied to the taxable value and
rounded on their own, not a whole rounded then halved.

Invoice totals are the **exact sums** of the line figures, never recomputed on the total. This means
CGST + SGST on a line can be one paise different from IGST on the same value; that is correct, and
`TestLineTaxTheRoundingRule` and `TestLinesReconcileToTheInvoiceTotal` pin both down.

## Install and run

Go 1.25 or later. The standard library is the only dependency.

```sh
go build -o gst-e-invoice-irn-service-billing .
./gst-e-invoice-irn-service-billing                    # http://127.0.0.1:8080/
./gst-e-invoice-irn-service-billing -addr 127.0.0.1:20328 -data ~/invoices.json
go test ./...
```

Start under **Settings**: your name, GSTIN and state, then the e-invoicing threshold and your
aggregate turnover. Then build your **service catalogue**. Only then raise an invoice. The interface
lists what is still missing until it is done.

## What it stores, and who can read it

One JSON file at the `-data` path, printed at startup and shown in the interface. It holds your
business details, your catalogue, your statutory figures, your invoices, your clients' names and
GSTINs, and the IRNs the portal issued. It is written **mode 0600 — readable by the account that
runs the tool and by nobody else** — and written atomically, so an interrupted write cannot corrupt
what you had.

**Anyone who can read that file, or a backup of it, can read all of it.** There is no encryption and
no password. Downloaded file names carry the invoice number only — no GSTIN, no client name. The
tool binds to loopback and makes **no outbound network call of any kind**.

## Scope and accuracy (what it does NOT do)

- **It does not call the portal or any GSP.** You upload; you bring the reply back.
- **It does not verify the portal's signature.** It decodes the signed QR to compare fields with the
  invoice; it holds no portal key and contains no signature-checking code. Every report it produces
  says so. A reply that reads correctly here has **not** been shown to be genuine.
- **It does not verify a GSTIN check digit** and cannot tell you a registration is live. It checks
  the shape only. A well-formed GSTIN can belong to nobody.
- **Domestic B2B forward charge only.** No exports, SEZ supplies, deemed exports, reverse charge,
  B2C dynamic QR, e-way bills, or credit/debit note document types. A correction is a fresh invoice
  referencing the original. **From 1 January 2027 self-invoices on reverse-charge purchases from
  unregistered persons (`RCMDOM`) and on imports of services (`RCMIMP`) also need an IRN** for
  businesses already in the e-invoice net (Notifications 04/2026-CT and 05/2026-CT). This tool does
  not prepare those.
- **It prints no invoice.** It produces the figures, the payload and the export.
- **It does not cancel an IRN.** That happens on the portal, inside the portal's own window.
- **The state-code table is seeded unverified** and is the operator's to correct. The intra/inter
  decision does not depend on it; the SGST-versus-UTGST label does.
- **It is not tax advice**, and nothing in it says you are compliant. Every figure is one you
  entered, and every verdict says what was compared.

## Sibling tools

- [Freight E-Invoice IRN Maker (GTA)](https://sreenivas-sadhu-prabhakara.github.io/freight-e-invoice-irn-maker-gta/)
  — the same prepare-and-record approach for **goods transport**: SAC 9965/9967 and the GTA reverse
  charge.
- [Offline HSN/SAC + GST-rate finder](https://sreenivas-sadhu-prabhakara.github.io/offline-hsn-sac-gst-rate-finder/)
  — for **researching** a code before you enter it here, with misclassification warnings.
- [EOPT-Compliant Sales Invoice Generator (PH)](https://sreenivas-sadhu-prabhakara.github.io/eopt-compliant-sales-invoice-generator/)
  — the Philippine equivalent problem.

## Layout

`internal/billing` is the whole of the logic, all pure: `money.go` and `day.go` (integer paise,
exact dates), `states.go` (the editable state table), `sac.go` (the operator's catalogue),
`params.go` (every statutory figure, in one file), `tax.go` (place of supply and the arithmetic),
`invoice.go` and `register.go` (the register and its state machine), `applicability.go` (the IRN
verdict), `irn.go` (recording the portal's reply — and nothing that produces one), `payload.go` and
`gstr1.go` (the two working layouts, one file each), `words.go` (the amount in words).
`server.go` and `store.go` hold the local API and the JSON file, `web/` the interface, `docs/` the
explainer site.

MIT licensed.
