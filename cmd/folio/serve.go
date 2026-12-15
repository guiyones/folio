package main

import (
	"context"
	"crypto/x509"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/guiyones/folio/dfe"
	"github.com/guiyones/folio/internal/account"
	"github.com/guiyones/folio/internal/apiclient"
	"github.com/guiyones/folio/internal/emit"
	"github.com/guiyones/folio/internal/httpapi"
	"github.com/guiyones/folio/internal/note"
	"github.com/guiyones/folio/internal/platform/crypt"
	"github.com/guiyones/folio/internal/platform/db"
	"github.com/guiyones/folio/internal/scan"
)

// serve runs the API, the scan and the emission worker until ctx is done.
func serve(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	noScan := fs.Bool("no-scan", false, "sobe sem a varredura de notas recebidas")
	noEmit := fs.Bool("no-emit", false, "sobe sem o envio das NF-e à SEFAZ (os pedidos ficam na fila)")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil // Parse already printed the options
		}
		return err
	}

	// Every NF-e carries the technical contact; without it the worker could
	// not build any note, so serve refuses to start instead of queueing
	// notes that would all fail.
	var respTec dfe.RespTec
	if !*noEmit {
		var err error
		if respTec, err = respTecFromEnv(); err != nil {
			return fmt.Errorf("%w (ou suba com --no-emit, sem emissão)", err)
		}
	}

	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))

	url := os.Getenv("FOLIO_DB_URL")
	if url == "" {
		return errors.New("FOLIO_DB_URL não definida")
	}
	addr := os.Getenv("FOLIO_ADDR")
	if addr == "" {
		addr = ":8080"
	}

	box, err := crypt.FromEnv()
	if err != nil {
		return err
	}
	roots, err := sefazRoots()
	if err != nil {
		return err
	}

	conn, err := db.Open(ctx, url)
	if err != nil {
		return err
	}
	defer conn.Close() // closing a pool at exit only fails on connections already gone
	if err := db.Migrate(ctx, conn); err != nil {
		return err
	}

	accounts := account.NewStore(conn)
	notes := note.NewStore(conn)
	emits := emit.NewStore(conn)

	// The scan and the worker stop with ctx; serve waits for them before
	// closing the database, so a run in progress can record what it got.
	// Defers run in reverse, so cancel stops them before Wait: serve
	// returning for any reason, such as a busy port, ends them too.
	ctx, stopLoops := context.WithCancel(ctx)
	var loops sync.WaitGroup
	defer loops.Wait()
	defer stopLoops()

	if !*noScan {
		scanner := &scan.Scanner{
			Accounts: accounts,
			Notes:    notes,
			Box:      box,
			Dial: func(cert *dfe.Certificate, env dfe.Env) (scan.SEFAZ, error) {
				return dfe.NewClient(cert, env, dfe.WithRootCAs(roots))
			},
			Now: func() time.Time { return time.Now().UTC() },
			Log: log.With("part", "scan"),
		}
		loops.Go(func() { scanner.Loop(ctx, scan.Tick) })
	}

	if !*noEmit {
		worker := &emit.Worker{
			Store:    emits,
			Accounts: accounts,
			Box:      box,
			Dial:     emitDial(roots),
			RespTec:  respTec,
			Now:      func() time.Time { return time.Now().UTC() },
			Log:      log.With("part", "emit"),
		}
		loops.Go(func() { worker.Loop(ctx, emit.Tick) })
	}

	srv := &http.Server{
		Addr: addr,
		Handler: httpapi.New(httpapi.Deps{
			Accounts: accounts,
			Notes:    notes,
			Clients:  apiclient.NewStore(conn),
			Emit:     emits,
			Box:      box,
			Now:      func() time.Time { return time.Now().UTC() },
			Log:      log.With("part", "api"),
		}),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	errs := make(chan error, 1)
	go func() {
		log.Info("listening", "addr", addr)
		errs <- srv.ListenAndServe()
	}()

	select {
	case err := <-errs:
		return fmt.Errorf("api: %w", err)
	case <-ctx.Done():
	}

	shutdown, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdown); err != nil {
		return fmt.Errorf("stopping the api: %w", err)
	}
	return nil
}

// emitDial is the worker's Dial: the client for the authorizer of the UF,
// trusting roots, read once when serve starts.
func emitDial(roots *x509.CertPool) emit.Dialer {
	sf := sefazDeps{
		roots:      func() (*x509.CertPool, error) { return roots, nil },
		authorizer: dfe.AuthorizerFor,
	}
	return func(cert *dfe.Certificate, env dfe.Env, uf int) (emit.SEFAZ, error) {
		// dfe.DefaultTimeout (30 s) bounds each call, and the worker makes
		// at most two per claim (a cancellation answered as duplicate is
		// followed by a consulta): inside emit.Lease.
		c, _, err := sf.client(cert, int(env), uf)
		if err != nil {
			return nil, err
		}
		return c, nil
	}
}
