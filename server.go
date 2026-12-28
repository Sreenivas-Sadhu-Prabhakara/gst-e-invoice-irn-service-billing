package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"strings"
	"time"

	"github.com/sreenivas-sadhu-prabhakara/gst-e-invoice-irn-service-billing/internal/billing"
)

// maxBodyBytes caps every request body. The interface never sends anything
// large; a pasted signed QR code is the biggest thing that comes through.
const maxBodyBytes = 1 << 20 // 1 MiB

// Server wires the local interface and the JSON API over one Store. Everything
// is same-origin: the interface is served from the binary and talks to /api on
// the same loopback address. There is no other origin involved and no outbound
// request of any kind.
type Server struct {
	store *Store
	ui    fs.FS
	mux   *http.ServeMux
	now   func() time.Time
}

// NewServer builds the router.
func NewServer(store *Store, ui fs.FS) *Server {
	s := &Server{store: store, ui: ui, mux: http.NewServeMux(), now: time.Now}
	s.routes()
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cache-Control", "no-store")
	s.mux.ServeHTTP(w, r)
}

func (s *Server) routes() {
	s.mux.Handle("GET /", http.FileServerFS(s.ui))

	s.mux.HandleFunc("GET /api/state", s.handleState)
	s.mux.HandleFunc("GET /api/invoice", s.handleGetInvoice)
	s.mux.HandleFunc("GET /api/next-number", s.handleNextNumber)
	s.mux.HandleFunc("GET /api/payload.json", s.handleDownloadPayload)
	s.mux.HandleFunc("GET /api/gstr1", s.handleGSTR1)
	s.mux.HandleFunc("GET /api/gstr1.json", s.handleDownloadGSTR1)

	s.mux.HandleFunc("PUT /api/settings", s.handlePutSettings)
	s.mux.HandleFunc("PUT /api/service", s.handlePutService)
	s.mux.HandleFunc("DELETE /api/service", s.handleDeleteService)
	s.mux.HandleFunc("PUT /api/state-row", s.handlePutStateRow)
	s.mux.HandleFunc("PUT /api/invoice", s.handlePutInvoice)
	s.mux.HandleFunc("DELETE /api/invoice", s.handleDeleteInvoice)
	s.mux.HandleFunc("POST /api/prepare", s.handlePrepare)
	s.mux.HandleFunc("POST /api/uploaded", s.handleMarkUploaded)
	s.mux.HandleFunc("POST /api/portal-reply", s.handlePortalReply)
	s.mux.HandleFunc("POST /api/supersede", s.handleSupersede)
}

// ---------- reads ----------

type stateResponse struct {
	Today       billing.Day       `json:"today"`
	DataFile    string            `json:"dataFile"`
	Supplier    billing.Party     `json:"supplier"`
	Params      billing.Params    `json:"params"`
	Services    []billing.Service `json:"services"`
	States      []billing.State   `json:"states"`
	Headings    []billing.Heading `json:"headings"`
	Bases       []basisOption     `json:"bases"`
	Invoices    []invoiceRow      `json:"invoices"`
	Summary     billing.Summary   `json:"summary"`
	WillNotCost map[string]string `json:"willNotCost"`
	Unconfirmed []string          `json:"unconfirmed"`
	Notices     noticeBlock       `json:"notices"`
}

type basisOption struct {
	Value billing.PosBasis `json:"value"`
	Label string           `json:"label"`
	Rule  string           `json:"rule"`
}

type noticeBlock struct {
	Payload  string `json:"payload"`
	GSTR1    string `json:"gstr1"`
	IRN      string `json:"irn"`
	Rounding string `json:"rounding"`
	SAC      string `json:"sac"`
}

func notices() noticeBlock {
	return noticeBlock{
		Payload:  billing.PayloadNotice,
		GSTR1:    billing.GSTR1Notice,
		IRN:      "This tool does not create an IRN and does not sign a QR code. Both are issued by the government Invoice Registration Portal. It prepares the payload for you to upload through your own portal access, GSP or ERP, and records the IRN and the signed QR when you bring them back. It makes no outbound network connection of any kind.",
		Rounding: "Tax is computed per line and rounded " + billing.RoundingMode + ". Every amount is held in whole paise.",
		SAC:      "The service catalogue ships empty on purpose. A wrong SAC is the problem this tool helps with, so it will not supply one. Enter each service with the code and rate you or your accountant have checked, and the notification you checked them against.",
	}
}

type invoiceRow struct {
	Number      string         `json:"number"`
	Date        billing.Day    `json:"date"`
	Client      string         `json:"client"`
	ClientGSTIN string         `json:"clientGstin"`
	Pos         string         `json:"placeOfSupply"`
	Levy        string         `json:"levy"`
	Total       billing.Paise  `json:"total"`
	TotalText   string         `json:"totalText"`
	Status      billing.Status `json:"status"`
	StatusLabel string         `json:"statusLabel"`
	Draft       bool           `json:"draft"`
	EInvoice    string         `json:"eInvoice"`
	IRN         string         `json:"irn,omitempty"`
	Superseded  string         `json:"supersededBy,omitempty"`
	Blockers    int            `json:"blockers"`
}

func (s *Server) handleState(w http.ResponseWriter, r *http.Request) {
	asOf, err := asOfParam(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	out := stateResponse{
		Today:       billing.Today(),
		DataFile:    s.store.Path(),
		Services:    []billing.Service{},
		Headings:    billing.FieldServiceHeadings,
		Invoices:    []invoiceRow{},
		WillNotCost: map[string]string{},
		Unconfirmed: []string{},
		Notices:     notices(),
	}
	for _, b := range billing.AllPosBases() {
		out.Bases = append(out.Bases, basisOption{Value: b, Label: b.Label(), Rule: b.Rule()})
	}

	s.store.Read(func(reg *billing.Register) {
		out.Supplier = reg.Supplier
		out.Params = reg.Params
		out.Services = append(out.Services, reg.Catalogue.Services...)
		out.States = reg.States().All()
		out.Unconfirmed = append(out.Unconfirmed, reg.Params.Unconfirmed()...)
		for _, key := range reg.Catalogue.Unconfirmed() {
			out.Unconfirmed = append(out.Unconfirmed, "service catalogue row: "+key)
		}

		costed, failures := reg.CostAll(asOf)
		for number, why := range failures {
			out.WillNotCost[number] = why
		}
		for _, c := range costed {
			inv := c.Invoice
			row := invoiceRow{
				Number:      inv.Number,
				Date:        inv.Date,
				Client:      inv.Recipient.Name,
				ClientGSTIN: inv.Recipient.GSTIN,
				Pos:         inv.PlaceOfSupply,
				Levy:        c.Verdict.Levy,
				Total:       c.Total,
				TotalText:   c.Total.Rupees(),
				Status:      inv.Status,
				StatusLabel: inv.Status.Label(),
				Draft:       c.Draft,
				EInvoice:    c.EInvoice.Decision,
				Superseded:  inv.SupersededBy,
				Blockers:    len(c.Blockers),
			}
			if inv.Portal != nil {
				row.IRN = inv.Portal.IRN
			}
			out.Invoices = append(out.Invoices, row)
		}
		out.Summary = reg.Summarise(failures)
	})
	writeJSON(w, http.StatusOK, out)
}

type invoiceResponse struct {
	Costed     *billing.Costed `json:"costed"`
	Payload    string          `json:"payload,omitempty"`
	PayloadErr string          `json:"payloadError,omitempty"`
	SchemaNote string          `json:"schemaNote,omitempty"`
	Notices    noticeBlock     `json:"notices"`
}

func (s *Server) handleGetInvoice(w http.ResponseWriter, r *http.Request) {
	asOf, err := asOfParam(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	number := strings.TrimSpace(r.URL.Query().Get("number"))
	if number == "" {
		writeError(w, http.StatusBadRequest, errors.New("which invoice? give it as ?number="))
		return
	}

	var out invoiceResponse
	var readErr error
	s.store.Read(func(reg *billing.Register) {
		inv, found := reg.Find(number)
		if !found {
			readErr = fmt.Errorf("there is no invoice %s on this register", strings.ToUpper(number))
			return
		}
		costed, err := billing.Cost(inv, reg.Supplier, &reg.Catalogue, reg.Params, reg.States(), asOf)
		if err != nil {
			readErr = err
			return
		}
		out.Costed = costed
		// A preview of what WOULD be uploaded. Producing it changes nothing and
		// sends nothing; the invoice only becomes "prepared" when the operator
		// asks for that explicitly.
		if payload, err := billing.BuildPayload(costed); err != nil {
			out.PayloadErr = err.Error()
		} else if raw, err := payload.Encode(); err != nil {
			out.PayloadErr = err.Error()
		} else {
			out.Payload = string(raw)
			out.SchemaNote = billing.SchemaNote(inv.Date)
		}
	})
	if readErr != nil {
		writeError(w, http.StatusNotFound, readErr)
		return
	}
	out.Notices = notices()
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleNextNumber(w http.ResponseWriter, r *http.Request) {
	prefix := r.URL.Query().Get("prefix")
	on, err := billing.ParseDay(r.URL.Query().Get("date"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if on.Zero() {
		on = billing.Today()
	}
	var suggestion string
	s.store.Read(func(reg *billing.Register) { suggestion = reg.NextNumber(prefix, on) })
	writeJSON(w, http.StatusOK, map[string]string{
		"suggestion": suggestion,
		"note":       "A suggestion only. Nothing is reserved: a number handed out and not used is a gap in a consecutive series.",
	})
}

func (s *Server) handleDownloadPayload(w http.ResponseWriter, r *http.Request) {
	number := strings.TrimSpace(r.URL.Query().Get("number"))
	asOf, err := asOfParam(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	var raw []byte
	var readErr error
	s.store.Read(func(reg *billing.Register) {
		raw, readErr = payloadFor(reg, number, asOf)
	})
	if readErr != nil {
		writeError(w, http.StatusBadRequest, readErr)
		return
	}
	// The file name carries the invoice number, which the operator already has
	// on the invoice; it carries no GSTIN and no client name.
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", "einvoice-"+safeFileName(number)+".json"))
	_, _ = w.Write(raw)
}

func payloadFor(reg *billing.Register, number string, asOf billing.Day) ([]byte, error) {
	inv, found := reg.Find(number)
	if !found {
		return nil, fmt.Errorf("there is no invoice %s on this register", strings.ToUpper(strings.TrimSpace(number)))
	}
	costed, err := billing.Cost(inv, reg.Supplier, &reg.Catalogue, reg.Params, reg.States(), asOf)
	if err != nil {
		return nil, err
	}
	payload, err := billing.BuildPayload(costed)
	if err != nil {
		return nil, err
	}
	return payload.Encode()
}

func (s *Server) handleGSTR1(w http.ResponseWriter, r *http.Request) {
	out, err := s.gstr1(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleDownloadGSTR1(w http.ResponseWriter, r *http.Request) {
	out, err := s.gstr1(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	raw, err := out.Document.Encode()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", "gstr1-b2b-working-"+safeFileName(out.Period)+".json"))
	_, _ = w.Write(raw)
}

func (s *Server) gstr1(r *http.Request) (*billing.GSTR1Result, error) {
	period := strings.TrimSpace(r.URL.Query().Get("period"))
	if period == "" {
		return nil, errors.New("which month? give it as ?period=yyyy-mm")
	}
	asOf, err := asOfParam(r)
	if err != nil {
		return nil, err
	}
	var out *billing.GSTR1Result
	var buildErr error
	s.store.Read(func(reg *billing.Register) {
		costed, failures := reg.CostAll(asOf)
		out, buildErr = billing.BuildGSTR1(costed, reg.Supplier, period)
		if buildErr != nil || len(failures) == 0 {
			return
		}
		// Invoices that will not cost at all cannot be in the export, and that
		// has to be loud rather than a quiet absence.
		var numbers []string
		for number := range failures {
			numbers = append(numbers, number)
		}
		out.Findings = append(out.Findings, billing.Finding{
			Level: billing.Fix,
			Text: fmt.Sprintf("%d invoice(s) on this register could not be costed at all and are NOT in this export: %s. Fix them before you file.",
				len(numbers), strings.Join(numbers, ", ")),
		})
	})
	return out, buildErr
}

// ---------- writes ----------

type settingsRequest struct {
	Supplier *billing.Party  `json:"supplier"`
	Params   *billing.Params `json:"params"`
}

func (s *Server) handlePutSettings(w http.ResponseWriter, r *http.Request) {
	var in settingsRequest
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := s.store.Write(func(reg *billing.Register) error {
		if in.Supplier != nil {
			normalised := in.Supplier.Normalise()
			if err := normalised.Validate("supplier"); err != nil {
				return err
			}
			reg.Supplier = normalised
		}
		if in.Params != nil {
			if err := in.Params.Validate(); err != nil {
				return err
			}
			reg.Params = *in.Params
		}
		return nil
	}); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	s.handleState(w, r)
}

func (s *Server) handlePutService(w http.ResponseWriter, r *http.Request) {
	var in billing.Service
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	var saved billing.Service
	if err := s.store.Write(func(reg *billing.Register) error {
		var err error
		saved, err = reg.Catalogue.Put(in)
		return err
	}); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

func (s *Server) handleDeleteService(w http.ResponseWriter, r *http.Request) {
	key := strings.TrimSpace(r.URL.Query().Get("key"))
	if err := s.store.Write(func(reg *billing.Register) error {
		if !reg.Catalogue.Remove(key) {
			return fmt.Errorf("there is no service called %q in the catalogue", key)
		}
		return nil
	}); err != nil {
		writeError(w, http.StatusNotFound, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"removed": key})
}

func (s *Server) handlePutStateRow(w http.ResponseWriter, r *http.Request) {
	var in billing.State
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	var saved billing.State
	if err := s.store.Write(func(reg *billing.Register) error {
		var err error
		saved, err = reg.PutState(in)
		return err
	}); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

func (s *Server) handlePutInvoice(w http.ResponseWriter, r *http.Request) {
	var in billing.Invoice
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	var number string
	if err := s.store.Write(func(reg *billing.Register) error {
		saved, err := reg.Put(in, s.now())
		if err != nil {
			return err
		}
		number = saved.Number
		return nil
	}); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	r.URL.RawQuery = "number=" + number
	s.handleGetInvoice(w, r)
}

func (s *Server) handleDeleteInvoice(w http.ResponseWriter, r *http.Request) {
	number := strings.TrimSpace(r.URL.Query().Get("number"))
	if err := s.store.Write(func(reg *billing.Register) error { return reg.Remove(number) }); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"removed": strings.ToUpper(number)})
}

type prepareResponse struct {
	Number  string         `json:"number"`
	Status  billing.Status `json:"status"`
	Label   string         `json:"statusLabel"`
	Payload string         `json:"payload"`
	Notice  string         `json:"notice"`
}

// handlePrepare writes the payload and records that it was written. It sends
// nothing anywhere: the operator downloads the file and uploads it themselves.
func (s *Server) handlePrepare(w http.ResponseWriter, r *http.Request) {
	number := strings.TrimSpace(r.URL.Query().Get("number"))
	asOf, err := asOfParam(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	out := prepareResponse{Notice: billing.PayloadNotice}
	if err := s.store.Write(func(reg *billing.Register) error {
		raw, err := payloadFor(reg, number, asOf)
		if err != nil {
			return err
		}
		inv, _ := reg.Find(number)
		if err := billing.MarkPrepared(inv, s.now()); err != nil {
			return err
		}
		out.Number, out.Status, out.Label, out.Payload = inv.Number, inv.Status, inv.Status.Label(), string(raw)
		return nil
	}); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

type uploadedRequest struct {
	Number     string      `json:"number"`
	UploadedOn billing.Day `json:"uploadedOn"`
	Channel    string      `json:"channel"`
}

func (s *Server) handleMarkUploaded(w http.ResponseWriter, r *http.Request) {
	var in uploadedRequest
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := s.store.Write(func(reg *billing.Register) error {
		inv, found := reg.Find(in.Number)
		if !found {
			return fmt.Errorf("there is no invoice %s on this register", strings.ToUpper(strings.TrimSpace(in.Number)))
		}
		return billing.MarkUploaded(inv, in.UploadedOn, in.Channel, s.now())
	}); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	r.URL.RawQuery = "number=" + strings.TrimSpace(in.Number)
	s.handleGetInvoice(w, r)
}

type portalReplyRequest struct {
	Number string               `json:"number"`
	Reply  billing.PortalRecord `json:"reply"`
}

// handlePortalReply records what the portal returned. The IRN and the signed QR
// come from the request body — from the operator — and from nowhere else.
func (s *Server) handlePortalReply(w http.ResponseWriter, r *http.Request) {
	var in portalReplyRequest
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	asOf, err := asOfParam(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := s.store.Write(func(reg *billing.Register) error {
		inv, found := reg.Find(in.Number)
		if !found {
			return fmt.Errorf("there is no invoice %s on this register", strings.ToUpper(strings.TrimSpace(in.Number)))
		}
		costed, err := billing.Cost(inv, reg.Supplier, &reg.Catalogue, reg.Params, reg.States(), asOf)
		if err != nil {
			return err
		}
		return billing.RecordPortalReply(costed, in.Reply, s.now())
	}); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	r.URL.RawQuery = "number=" + strings.TrimSpace(in.Number)
	s.handleGetInvoice(w, r)
}

type supersedeRequest struct {
	Original string `json:"original"`
	By       string `json:"by"`
}

func (s *Server) handleSupersede(w http.ResponseWriter, r *http.Request) {
	var in supersedeRequest
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := s.store.Write(func(reg *billing.Register) error {
		return reg.Supersede(in.Original, in.By)
	}); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{
		"original":     strings.ToUpper(strings.TrimSpace(in.Original)),
		"supersededBy": strings.ToUpper(strings.TrimSpace(in.By)),
	})
}

// ---------- plumbing ----------

// asOfParam reads the day being asked about. The interface normally leaves it
// off and gets today.
func asOfParam(r *http.Request) (billing.Day, error) {
	raw := r.URL.Query().Get("asOf")
	if strings.TrimSpace(raw) == "" {
		return billing.Today(), nil
	}
	parsed, err := billing.ParseDay(raw)
	if err != nil {
		return billing.Day{}, err
	}
	if parsed.Zero() {
		return billing.Today(), nil
	}
	return parsed, nil
}

// safeFileName keeps a download name to characters a file system is happy with.
// An invoice number can carry a slash, which would otherwise make a directory.
func safeFileName(raw string) string {
	var out strings.Builder
	for _, r := range strings.TrimSpace(raw) {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-':
			out.WriteRune(r)
		default:
			out.WriteRune('-')
		}
	}
	if out.Len() == 0 {
		return "export"
	}
	return out.String()
}

func decodeBody(r *http.Request, target any) error {
	decoder := json.NewDecoder(io.LimitReader(r.Body, maxBodyBytes))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return fmt.Errorf("could not read the request: %w", err)
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	encoder := json.NewEncoder(w)
	encoder.SetEscapeHTML(true)
	_ = encoder.Encode(payload)
}

func writeError(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": err.Error()})
}
