// Command gst-e-invoice-irn-service-billing bills business-to-business field
// service — electrical, plumbing, HVAC and annual maintenance contracts — under
// GST, and does the part of e-invoicing that can honestly be done on a laptop.
//
// It works out whether a supply carries CGST and SGST or IGST from the place of
// supply, which for work done to a client's premises is where the premises are
// and not where the client is registered. It keeps the invoice register. It
// says whether an invoice needs an IRN at all, against the threshold the
// operator entered. It PREPARES the e-invoice payload for the operator to
// upload through their own portal access, GSP or ERP, and RECORDS the IRN and
// the signed QR code the portal returns when they bring them back.
//
// It does NOT create an IRN and it does NOT sign a QR code. Both are issued by
// the government Invoice Registration Portal and cannot be produced anywhere
// else. A locally generated one would be a fake, and a business-to-business
// invoice carrying a fake IRN costs the recipient the input tax credit the
// whole mechanism exists to give them.
//
// It is one binary with no dependencies outside the Go standard library. It
// serves a small web interface on the loopback address and stores everything in
// a plain JSON file on the same machine. It makes no outbound network
// connection of any kind: no telemetry, no update check, no portal, no GSP.
//
// The service catalogue ships empty and the turnover threshold ships unset.
// That is deliberate: a wrong SAC is the problem this tool helps with, and the
// e-invoicing threshold has been lowered more than once, so a figure built into
// the binary would be a figure that is wrong.
package main

import (
	"embed"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"time"
)

//go:embed web
var webFiles embed.FS

func main() {
	addr := flag.String("addr", "127.0.0.1:8080", "address to listen on; loopback only unless you deliberately change it")
	data := flag.String("data", "./gst-e-invoice-irn-service-billing-data.json", "path to the local data file")
	flag.Parse()

	if err := run(*addr, *data); err != nil {
		log.Fatalf("gst-e-invoice-irn-service-billing: %v", err)
	}
}

func run(addr, data string) error {
	store, err := OpenStore(data)
	if err != nil {
		return err
	}

	ui, err := fs.Sub(webFiles, "web")
	if err != nil {
		return fmt.Errorf("could not open the embedded interface: %w", err)
	}

	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("could not listen on %s: %w", addr, err)
	}

	server := &http.Server{
		Handler:           NewServer(store, ui),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}

	out := log.New(os.Stdout, "", 0)
	out.Printf("GST e-invoice service billing for B2B field service")
	out.Printf("  open      http://%s", listener.Addr().String())
	out.Printf("  data file %s", store.Path())
	out.Printf("  offline   nothing is sent anywhere; no IRN is created here; stop with Ctrl-C")

	if err := server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
