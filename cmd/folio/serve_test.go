package main

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/guiyones/folio/internal/platform/db/dbtest"
)

// A busy port must end serve with an error, not leave the scan running
// with no API until a signal arrives.
func TestServeReturnsWhenPortBusy(t *testing.T) {
	_, url := dbtest.NewWithURL(t)
	t.Setenv("FOLIO_DB_URL", url)
	t.Setenv("FOLIO_CERT_KEY", "BQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQU=")
	setRespTec(t)

	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("occupying a port: %v", err)
	}
	defer busy.Close() // test listener; nothing to do if closing fails
	t.Setenv("FOLIO_ADDR", busy.Addr().String())

	done := make(chan error, 1)
	go func() { done <- serve(context.Background(), nil) }()

	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "address already in use") {
			t.Fatalf("serve = %v, want address already in use", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("serve did not return with the port busy")
	}
}

// Without the technical contact the worker could not build any note, so
// serve refuses to start, unless the emission is off.
func TestServeNeedsRespTec(t *testing.T) {
	_, url := dbtest.NewWithURL(t)
	t.Setenv("FOLIO_DB_URL", url)
	t.Setenv("FOLIO_CERT_KEY", "BQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQU=")
	for _, name := range []string{"FOLIO_RESPTEC_CNPJ", "FOLIO_RESPTEC_CONTATO", "FOLIO_RESPTEC_EMAIL", "FOLIO_RESPTEC_FONE"} {
		t.Setenv(name, "")
	}

	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("occupying a port: %v", err)
	}
	defer busy.Close() // test listener; nothing to do if closing fails
	t.Setenv("FOLIO_ADDR", busy.Addr().String())

	err = serve(context.Background(), nil)
	if err == nil || !strings.Contains(err.Error(), "FOLIO_RESPTEC_CNPJ") || !strings.Contains(err.Error(), "--no-emit") {
		t.Errorf("serve without FOLIO_RESPTEC_* = %v", err)
	}

	// With --no-emit it gets past the check and reaches the port.
	err = serve(context.Background(), []string{"--no-emit", "--no-scan"})
	if err == nil || !strings.Contains(err.Error(), "address already in use") {
		t.Errorf("serve --no-emit = %v, want address already in use", err)
	}
}
