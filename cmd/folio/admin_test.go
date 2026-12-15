package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/guiyones/folio/dfe"
	"github.com/guiyones/folio/dfe/dfetest"
	"github.com/guiyones/folio/internal/account"
	"github.com/guiyones/folio/internal/emit"
	"github.com/guiyones/folio/internal/platform/db/dbtest"
	"github.com/jmoiron/sqlx"
)

var idRE = regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)

func run(t *testing.T, args ...string) string {
	t.Helper()
	var out bytes.Buffer
	if err := admin(context.Background(), args, &out); err != nil {
		t.Fatalf("admin %v: %v\n%s", args, err, out.String())
	}
	return out.String()
}

// putCert stores a certificate row good for a year for the account acc:
// Claim takes no note of an account without one.
func putCert(t *testing.T, conn *sqlx.DB, acc string) {
	t.Helper()
	now := time.Now().UTC()
	err := account.NewStore(conn).PutCertificate(context.Background(), uuid.MustParse(acc), account.StoredCert{
		Holder: "Franquia Ltda", CNPJ: "11222333000181", NotAfter: now.AddDate(1, 0, 0), UploadedAt: now,
		KeyID: "k1", PFX: []byte{1}, Password: []byte{1},
	})
	if err != nil {
		t.Fatalf("Seeding error: %s", err)
	}
}

func TestAdminFlow(t *testing.T) {
	_, url := dbtest.NewWithURL(t)
	t.Setenv("FOLIO_DB_URL", url)
	t.Setenv("FOLIO_CERT_KEY", "BQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQU=")

	client := idRE.FindString(run(t, "client-create", "--name", "cadim"))
	if client == "" {
		t.Fatal("client-create printed no ID")
	}

	keyOut := run(t, "key-create", "--client", client)
	if !strings.HasPrefix(keyOut, "fk_") {
		t.Errorf("key-create = %q", keyOut)
	}

	acc := idRE.FindString(run(t, "account-create", "--client", client, "--name", "Franquia", "--cnpj", "11222333000181", "--uf", "41", "--env", "2"))
	if acc == "" {
		t.Fatal("account-create printed no ID")
	}

	pfx, pass := dfetest.NewCert(t, "11222333000181", time.Now().AddDate(1, 0, 0))
	path := t.TempDir() + "/cert.pfx"
	if err := os.WriteFile(path, pfx, 0o600); err != nil {
		t.Fatalf("writing pfx: %v", err)
	}
	t.Setenv("FOLIO_PFX_PASSWORD", pass)
	if out := run(t, "cert-upload", "--account", acc, "--pfx", path); !strings.Contains(out, "guardado") {
		t.Errorf("cert-upload = %q", out)
	}

	run(t, "account-pause", "--account", acc)
	run(t, "account-resume", "--account", acc)
	run(t, "cert-delete", "--account", acc)
	run(t, "key-revoke", "--prefix", keyOut[:12])
}

func TestAdminEmitente(t *testing.T) {
	conn, url := dbtest.NewWithURL(t)
	t.Setenv("FOLIO_DB_URL", url)

	client := idRE.FindString(run(t, "client-create", "--name", "cadim"))
	acc := idRE.FindString(run(t, "account-create", "--client", client, "--name", "Franquia", "--cnpj", "11222333000181", "--uf", "41", "--env", "2", "--consulta=false"))

	scan := func() bool {
		t.Helper()
		var on bool
		if err := conn.Get(&on, `SELECT scan_enabled FROM accounts WHERE id = $1`, acc); err != nil {
			t.Fatalf("scan_enabled: %v", err)
		}
		return on
	}
	if scan() {
		t.Error("account-create --consulta=false left the scan on")
	}

	path := t.TempDir() + "/emitente.json"
	const data = `{"name":"Franquia Ltda","fantasy":"Franquia","ie":"1234567890","crt":1,
		"address":{"street":"Rua A","number":"10","district":"Centro","city_code":4106902,"city_name":"Curitiba","uf":"PR","cep":"80000000"}}`
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatalf("writing emitente: %v", err)
	}

	got := run(t, "emitente", "--account", acc, "--emitente", path, "--serie", "1", "--proximo", "57")
	if want := "emitente gravado: série 1, próximo número 57\n"; got != want {
		t.Errorf("emitente = %q, want %q", got, want)
	}

	if scan() {
		t.Error("emitente without --consulta turned the scan on")
	}
	run(t, "emitente", "--account", acc, "--emitente", path, "--serie", "1", "--proximo", "57", "--consulta")
	if !scan() {
		t.Error("emitente --consulta left the scan off")
	}
	run(t, "emitente", "--account", acc, "--emitente", path, "--serie", "1", "--proximo", "57", "--consulta=false")
	if scan() {
		t.Error("emitente --consulta=false left the scan on")
	}

	var out bytes.Buffer
	if err := admin(context.Background(), []string{"emitente", "--account", acc, "--emitente", path, "--serie", "1"}, &out); err == nil {
		t.Error("emitente without --proximo succeeded")
	}

	// Série and number outside what the NF-e allows are refused before the
	// database, with what is allowed.
	for _, c := range []struct{ serie, proximo, want string }{
		{"1000", "57", "--serie: série 1000 inválida: use de 0 a 889 (890 a 999 é reservada)"},
		{"-1", "57", "--serie: série -1 inválida: use de 0 a 889 (890 a 999 é reservada)"},
		{"890", "57", "--serie: série 890 inválida: use de 0 a 889 (890 a 999 é reservada)"},
		{"999", "57", "--serie: série 999 inválida: use de 0 a 889 (890 a 999 é reservada)"},
		{"1", "1000000000", "--proximo vai de 1 a 999999999"},
	} {
		err := admin(context.Background(), []string{"emitente", "--account", acc, "--emitente", path, "--serie", c.serie, "--proximo", c.proximo}, &out)
		if err == nil || err.Error() != c.want {
			t.Errorf("emitente --serie %s --proximo %s: err = %v, want %q", c.serie, c.proximo, err, c.want)
		}
	}
	run(t, "emitente", "--account", acc, "--emitente", path, "--serie", "889", "--proximo", "999999999")
	run(t, "emitente", "--account", acc, "--emitente", path, "--serie", "0", "--proximo", "1")

	// A misspelled field or anything after the object is refused, not
	// silently dropped.
	for name, c := range map[string]struct{ data, want string }{
		"campo desconhecido": {`{"name":"Franquia Ltda","fantasia":"Franquia"}`, `unknown field "fantasia"`},
		"depois do objeto":   {data + `{}`, "dados depois do objeto JSON"},
	} {
		bad := t.TempDir() + "/emitente.json"
		if err := os.WriteFile(bad, []byte(c.data), 0o600); err != nil {
			t.Fatalf("writing emitente: %v", err)
		}
		err := admin(context.Background(), []string{"emitente", "--account", acc, "--emitente", bad, "--serie", "1", "--proximo", "1"}, &out)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v, want it to contain %q", name, err, c.want)
		}
	}
}

func TestAdminErrors(t *testing.T) {
	_, url := dbtest.NewWithURL(t)
	t.Setenv("FOLIO_DB_URL", url)

	cases := [][]string{
		{},
		{"nao-existe"},
		{"key-create"},
		{"key-create", "--client", "nao-e-uuid"},
		{"account-create", "--client", "0192b3c4-0000-7000-8000-000000000000", "--name", "x", "--cnpj", "11222333000181"},
	}
	for _, args := range cases {
		var out bytes.Buffer
		if err := admin(context.Background(), args, &out); err == nil {
			t.Errorf("admin %v succeeded", args)
		}
	}
}

// -h prints the options and exits 0, like any help.
func TestHelpIsNotAnError(t *testing.T) {
	for name, call := range map[string]func() error{
		"admin":         func() error { return admin(context.Background(), []string{"-h"}, &bytes.Buffer{}) },
		"admin migrate": func() error { return admin(context.Background(), []string{"migrate", "-h"}, &bytes.Buffer{}) },
		"consulta":      func() error { return consulta(context.Background(), []string{"-h"}, &bytes.Buffer{}) },
		"serve":         func() error { return serve(context.Background(), []string{"-h"}) },
	} {
		if err := call(); err != nil {
			t.Errorf("%s -h = %v, want nil", name, err)
		}
	}
}

// TestAdminNfeRetryEvent: nfe-retry of a note whose cancellation is stuck
// gives the event a fresh start.
func TestAdminNfeRetryEvent(t *testing.T) {
	conn, url := dbtest.NewWithURL(t)
	t.Setenv("FOLIO_DB_URL", url)
	ctx := context.Background()

	client := idRE.FindString(run(t, "client-create", "--name", "cadim"))
	acc := idRE.FindString(run(t, "account-create", "--client", client, "--name", "Franquia", "--cnpj", "11222333000181", "--uf", "41", "--env", "2", "--consulta=false"))
	run(t, "emitente", "--account", acc, "--emitente", "../../docs/exemplos/emitente.json", "--serie", "1", "--proximo", "1")

	raw, err := os.ReadFile("../../docs/exemplos/nota.json")
	if err != nil {
		t.Fatalf("Seeding error: %s", err)
	}
	var n dfe.NoteInput
	if err := json.Unmarshal(raw, &n); err != nil {
		t.Fatalf("Seeding error: %s", err)
	}

	st := emit.NewStore(conn)
	putCert(t, conn, acc)
	now := time.Now().UTC().Add(-time.Hour)
	if _, err := st.Queue(ctx, uuid.MustParse(acc), "pedido-1", "", n, now); err != nil {
		t.Fatalf("Seeding error: %s", err)
	}
	c, ok, err := st.Claim(ctx, now, emit.Lease)
	if err != nil || !ok {
		t.Fatalf("Seeding error: claim ok %v, %v", ok, err)
	}
	r := emit.Result{Status: emit.StatusAuthorized, CStat: "100", Protocol: "141260000000001", ProcXML: []byte("<nfeProc/>"),
		Numbering: emit.AdvanceNumber, ClaimSeq: c.NFe.ClaimSeq}
	if _, err := st.Record(ctx, c.NFe.ID, r, now); err != nil {
		t.Fatalf("Seeding error: %s", err)
	}
	if _, err := st.RequestCancel(ctx, c.NFe.ID, "Pedido emitido em duplicidade por engano", now); err != nil {
		t.Fatalf("Seeding error: %s", err)
	}
	ev, ok, err := st.Claim(ctx, now, emit.Lease)
	if err != nil || !ok || ev.Event == nil {
		t.Fatalf("Seeding error: claim ok %v event %v, %v", ok, ev.Event != nil, err)
	}
	u := emit.EventUpdate{Status: emit.EventQueued, Message: "falha de comunicação com a SEFAZ", NextTryAt: now, Stuck: true, ClaimSeq: ev.Event.ClaimSeq}
	if err := st.RecordEvent(ctx, ev.Event.ID, u, now); err != nil {
		t.Fatalf("Seeding error: %s", err)
	}

	if out := run(t, "nfe-retry", "--nfe", c.NFe.ID.String()); !strings.Contains(out, "volta para a fila") {
		t.Errorf("nfe-retry = %q", out)
	}
	evs, err := st.Events(ctx, c.NFe.ID)
	if err != nil || len(evs) != 1 || evs[0].Stuck || evs[0].Attempts != 0 {
		t.Fatalf("after nfe-retry: events %+v, %v; want one, not stuck, no attempts", evs, err)
	}
	again, ok, err := st.Claim(ctx, time.Now().UTC().Add(time.Minute), emit.Lease)
	if err != nil || !ok || again.Event == nil || again.Event.ID != ev.Event.ID {
		t.Errorf("claim after nfe-retry: ok %v event %+v, %v", ok, again.Event, err)
	}

	var out bytes.Buffer
	if err := admin(ctx, []string{"nfe-retry", "--nfe", c.NFe.ID.String()}, &out); err == nil || err.Error() != "a nota não está parada" {
		t.Errorf("second nfe-retry: err = %v", err)
	}
}

// TestAdminNfeRetry: a stuck note goes back to the queue after nfe-retry,
// with its attempts zeroed, and the next Claim takes it.
func TestAdminNfeRetry(t *testing.T) {
	conn, url := dbtest.NewWithURL(t)
	t.Setenv("FOLIO_DB_URL", url)
	ctx := context.Background()

	client := idRE.FindString(run(t, "client-create", "--name", "cadim"))
	acc := idRE.FindString(run(t, "account-create", "--client", client, "--name", "Franquia", "--cnpj", "11222333000181", "--uf", "41", "--env", "2", "--consulta=false"))
	run(t, "emitente", "--account", acc, "--emitente", "../../docs/exemplos/emitente.json", "--serie", "1", "--proximo", "1")

	raw, err := os.ReadFile("../../docs/exemplos/nota.json")
	if err != nil {
		t.Fatalf("Seeding error: %s", err)
	}
	var n dfe.NoteInput
	if err := json.Unmarshal(raw, &n); err != nil {
		t.Fatalf("Seeding error: %s", err)
	}
	accID, clientID := uuid.MustParse(acc), uuid.MustParse(client)

	st := emit.NewStore(conn)
	putCert(t, conn, acc)
	now := time.Now().UTC()
	if _, err := st.Queue(ctx, accID, "pedido-1", "", n, now); err != nil {
		t.Fatalf("Seeding error: %s", err)
	}
	c, ok, err := st.Claim(ctx, now, emit.Lease)
	if err != nil || !ok {
		t.Fatalf("Seeding error: claim ok %v, %v", ok, err)
	}
	r := emit.Result{Status: emit.StatusSending, Message: "SEFAZ fora do ar", NextTryAt: now, Stuck: true, ClaimSeq: c.NFe.ClaimSeq}
	if _, err := st.Record(ctx, c.NFe.ID, r, now); err != nil {
		t.Fatalf("Seeding error: %s", err)
	}
	if _, ok, err := st.Claim(ctx, now.Add(time.Minute), emit.Lease); err != nil || ok {
		t.Fatalf("stuck note claimed: ok %v, %v", ok, err)
	}

	// It names the worker's tick, and what of the account may come first.
	want := fmt.Sprintf("a nota, ou o cancelamento dela, volta para a fila e sai na próxima rodada do worker "+
		"(a cada %d segundos), se nada da conta estiver na frente: cancelamento em andamento ou certificado vencido\n",
		int(emit.Tick/time.Second))
	if out := run(t, "nfe-retry", "--nfe", c.NFe.ID.String()); out != want {
		t.Errorf("nfe-retry = %q, want %q", out, want)
	}

	got, err := st.ForClient(ctx, clientID, c.NFe.ID)
	if err != nil {
		t.Fatalf("for client: %v", err)
	}
	if got.Stuck || got.Attempts != 0 {
		t.Errorf("after nfe-retry: stuck %v, attempts %d", got.Stuck, got.Attempts)
	}
	again, ok, err := st.Claim(ctx, time.Now().UTC().Add(time.Minute), emit.Lease)
	if err != nil || !ok || again.NFe.ID != c.NFe.ID || again.NFe.Attempts != 1 {
		t.Errorf("claim after nfe-retry: ok %v, %v, id %s, attempts %d", ok, err, again.NFe.ID, again.NFe.Attempts)
	}

	// The note is no longer stuck: a second retry is refused and leaves the
	// new claim alone.
	var out bytes.Buffer
	err = admin(ctx, []string{"nfe-retry", "--nfe", c.NFe.ID.String()}, &out)
	if err == nil || err.Error() != "a nota não está parada" {
		t.Errorf("nfe-retry of a note that is not stuck: err = %v", err)
	}
	if got, err := st.ForClient(ctx, clientID, c.NFe.ID); err != nil || got.Attempts != 1 {
		t.Errorf("after the refused nfe-retry: attempts %d, %v; want 1", got.Attempts, err)
	}

	for _, args := range [][]string{{"nfe-retry"}, {"nfe-retry", "--nfe", uuid.NewV7().String()}} {
		if err := admin(ctx, args, &out); err == nil {
			t.Errorf("admin %v succeeded", args)
		}
	}
}

// TestAdminEmitenteNumbering: emitente refuses to move the numbering under a
// note in flight or back to a number folio used, and the operator reads only
// the reason.
func TestAdminEmitenteNumbering(t *testing.T) {
	conn, url := dbtest.NewWithURL(t)
	t.Setenv("FOLIO_DB_URL", url)
	ctx := context.Background()

	client := idRE.FindString(run(t, "client-create", "--name", "cadim"))
	acc := idRE.FindString(run(t, "account-create", "--client", client, "--name", "Franquia", "--cnpj", "11222333000181", "--uf", "41", "--env", "2"))
	emitente := func(serie, proximo string) error {
		return admin(ctx, []string{"emitente", "--account", acc, "--emitente", "../../docs/exemplos/emitente.json",
			"--serie", serie, "--proximo", proximo}, &bytes.Buffer{})
	}
	if err := emitente("1", "57"); err != nil {
		t.Fatalf("Seeding error: %s", err)
	}

	raw, err := os.ReadFile("../../docs/exemplos/nota.json")
	if err != nil {
		t.Fatalf("Seeding error: %s", err)
	}
	var n dfe.NoteInput
	if err := json.Unmarshal(raw, &n); err != nil {
		t.Fatalf("Seeding error: %s", err)
	}
	st := emit.NewStore(conn)
	putCert(t, conn, acc)
	now := time.Now().UTC()
	if _, err := st.Queue(ctx, uuid.MustParse(acc), "pedido-1", "", n, now); err != nil {
		t.Fatalf("Seeding error: %s", err)
	}
	c, ok, err := st.Claim(ctx, now, emit.Lease)
	if err != nil || !ok {
		t.Fatalf("Seeding error: claim ok %v, %v", ok, err)
	}

	const inFlight = "a nota 57 da série 1 ainda está em andamento; espere ela terminar para trocar série ou número"
	for _, to := range [][2]string{{"1", "58"}, {"2", "1"}} {
		if err := emitente(to[0], to[1]); err == nil || err.Error() != inFlight {
			t.Errorf("emitente série %s próximo %s with a note in flight: err = %v, want %q", to[0], to[1], err, inFlight)
		}
	}
	if err := emitente("1", "57"); err != nil {
		t.Errorf("emitente with the same numbering: %v", err)
	}

	r := emit.Result{Status: emit.StatusAuthorized, CStat: "100", NextTryAt: now, Numbering: emit.AdvanceNumber, ClaimSeq: c.NFe.ClaimSeq}
	if _, err := st.Record(ctx, c.NFe.ID, r, now); err != nil {
		t.Fatalf("Seeding error: %s", err)
	}
	const used = "o número 57 da série 1 já foi usado pelo folio; o próximo precisa ser 58 ou mais"
	if err := emitente("1", "30"); err == nil || err.Error() != used {
		t.Errorf("emitente back to a used number: err = %v, want %q", err, used)
	}
	if err := emitente("1", "60"); err != nil {
		t.Errorf("emitente ahead of the used numbers: %v", err)
	}
}
