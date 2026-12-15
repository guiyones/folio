package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/guiyones/folio/dfe"
	"github.com/guiyones/folio/internal/account"
	"github.com/guiyones/folio/internal/emit"
	"github.com/guiyones/folio/internal/httpapi"
	"github.com/guiyones/folio/internal/httpapi/gen"
)

const notaPath = "../../docs/exemplos/nota.json"

// nfeView is the part of the NFe response the tests look at.
type nfeView struct {
	ID         string  `json:"id"`
	Status     string  `json:"status"`
	Reference  string  `json:"reference"`
	Numero     *int64  `json:"numero"`
	Key        *string `json:"key"`
	TotalCents int64   `json:"total_cents"`
	Stuck      bool    `json:"stuck"`
	Seq        int64   `json:"seq"`

	CancelStuck *bool `json:"cancel_stuck"`
}

type nfeList struct {
	Items     []nfeView `json:"items"`
	NextAfter int64     `json:"next_after"`
}

// withEmitter gives acc the emitter of docs/exemplos/emitente.json, série 1,
// next number 1, and a certificate row in date: emitter and certificate go
// together.
func (a *api) withEmitter(acc account.Account) {
	a.t.Helper()
	a.withCert(acc, t0.AddDate(1, 0, 0))
	raw, err := os.ReadFile("../../docs/exemplos/emitente.json")
	if err != nil {
		a.t.Fatalf("Seeding error: %s", err)
	}
	var d dfe.Emitter
	if err := json.Unmarshal(raw, &d); err != nil {
		a.t.Fatalf("Seeding error: %s", err)
	}
	if err := a.emit.PutEmitter(context.Background(), acc, d, 1, 1, t0); err != nil {
		a.t.Fatalf("Seeding error: %s", err)
	}
}

// withCert stores a certificate row for acc that expires at notAfter. The
// API only looks at whether it is there and in date.
func (a *api) withCert(acc account.Account, notAfter time.Time) {
	a.t.Helper()
	err := a.accounts.PutCertificate(context.Background(), acc.ID, account.StoredCert{
		Holder: "Franquia Ltda", CNPJ: acc.CNPJ, NotAfter: notAfter, UploadedAt: t0,
		KeyID: "k1", PFX: []byte{1}, Password: []byte{1},
	})
	if err != nil {
		a.t.Fatalf("Seeding error: %s", err)
	}
}

// nota returns docs/exemplos/nota.json with reference added, or changed by
// edit when it is not nil.
func nota(t *testing.T, reference string, edit func(map[string]any)) []byte {
	t.Helper()
	raw, err := os.ReadFile(notaPath)
	if err != nil {
		t.Fatalf("Seeding error: %s", err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("Seeding error: %s", err)
	}
	if reference != "" {
		m["reference"] = reference
	}
	if edit != nil {
		edit(m)
	}
	body, err := json.Marshal(m)
	if err != nil {
		t.Fatalf("Seeding error: %s", err)
	}
	return body
}

func (a *api) postNFe(acc account.Account, apiKey, idem string, body []byte) response {
	a.t.Helper()
	req, err := http.NewRequest(http.MethodPost, a.srv.URL+"/v1/accounts/"+acc.ID.String()+"/nfe", bytes.NewReader(body))
	if err != nil {
		a.t.Fatalf("request: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+apiKey)
	req.Header.Set("Content-Type", "application/json")
	if idem != "" {
		req.Header.Set("Idempotency-Key", idem)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		a.t.Fatalf("do: %v", err)
	}
	defer resp.Body.Close() // the body is read in full below; a close error in a test adds nothing
	var b bytes.Buffer
	if _, err := b.ReadFrom(resp.Body); err != nil {
		a.t.Fatalf("reading body: %v", err)
	}
	return response{status: resp.StatusCode, header: resp.Header, body: b.Bytes()}
}

// queued posts the example note and returns it.
func (a *api) queued(tn tenant, idem string) nfeView {
	a.t.Helper()
	r := a.postNFe(tn.account, tn.key, idem, nota(a.t, "pedido "+idem, nil))
	if r.status != http.StatusAccepted {
		a.t.Fatalf("Seeding error: create = %d %s", r.status, r.body)
	}
	var n nfeView
	r.json(a.t, &n)
	return n
}

func nfePath(acc account.Account, rest string) string {
	return "/v1/accounts/" + acc.ID.String() + "/nfe" + rest
}

// =============================================================================

func TestCreateNFe202(t *testing.T) {
	t.Parallel()
	a := setup(t)
	tn := a.tenant("cadim", cnpj)
	a.withEmitter(tn.account)

	r := a.postNFe(tn.account, tn.key, "pedido-1", nota(t, "PED-0001", nil))
	if r.status != http.StatusAccepted {
		t.Fatalf("status = %d %s", r.status, r.body)
	}
	var got nfeView
	r.json(t, &got)
	if got.Status != "na_fila" || got.Reference != "PED-0001" || got.TotalCents != 4825 || got.Numero != nil || got.Key != nil {
		t.Errorf("created = %+v", got)
	}

	var view nfeView
	a.get(nfePath(tn.account, "/"+got.ID), tn.key).json(t, &view)
	if view.ID != got.ID || view.Status != "na_fila" {
		t.Errorf("get = %+v, want %+v", view, got)
	}
}

func TestCreateNFeSameKeySameBody(t *testing.T) {
	t.Parallel()
	a := setup(t)
	tn := a.tenant("cadim", cnpj)
	a.withEmitter(tn.account)

	first := a.queued(tn, "pedido-1")
	second := a.queued(tn, "pedido-1")
	if second.ID != first.ID {
		t.Errorf("second id = %s, want %s", second.ID, first.ID)
	}

	var count int
	if err := a.db.Get(&count, `SELECT COUNT(*) FROM emit_nfes WHERE account_id = $1`, tn.account.ID.String()); err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 1 {
		t.Errorf("rows = %d, want 1", count)
	}
}

func TestCreateNFeSameKeyOtherBody409(t *testing.T) {
	t.Parallel()
	a := setup(t)
	tn := a.tenant("cadim", cnpj)
	a.withEmitter(tn.account)
	first := a.queued(tn, "pedido-1")

	r := a.postNFe(tn.account, tn.key, "pedido-1", nota(t, "outra referência", nil))
	if r.status != http.StatusConflict || r.errorMessage(t) != "esta Idempotency-Key já foi usada com outro conteúdo" {
		t.Errorf("status = %d %s", r.status, r.body)
	}

	// The refused request left the first note as it was, and no other.
	var got nfeView
	a.get(nfePath(tn.account, "/"+first.ID), tn.key).json(t, &got)
	if !reflect.DeepEqual(got, first) {
		t.Errorf("first note = %+v, want %+v", got, first)
	}
	var list nfeList
	a.get(nfePath(tn.account, ""), tn.key).json(t, &list)
	if len(list.Items) != 1 || list.Items[0].ID != first.ID {
		t.Errorf("notes of the account = %+v, want only %s", list.Items, first.ID)
	}
}

func TestCreateNFeMissingIdemKey400(t *testing.T) {
	t.Parallel()
	a := setup(t)
	tn := a.tenant("cadim", cnpj)
	a.withEmitter(tn.account)

	if r := a.postNFe(tn.account, tn.key, "", nota(t, "", nil)); r.status != http.StatusBadRequest {
		t.Errorf("without the key: status = %d %s", r.status, r.body)
	}
	long := string(bytes.Repeat([]byte("a"), 101))
	if r := a.postNFe(tn.account, tn.key, long, nota(t, "", nil)); r.status != http.StatusBadRequest {
		t.Errorf("key of 101 characters: status = %d %s", r.status, r.body)
	}
}

func TestCreateNFeProblems422(t *testing.T) {
	t.Parallel()
	a := setup(t)
	tn := a.tenant("cadim", cnpj)
	a.withEmitter(tn.account)

	body := nota(t, "", func(m map[string]any) {
		m["items"].([]any)[0].(map[string]any)["csosn"] = "101"
	})
	r := a.postNFe(tn.account, tn.key, "pedido-1", body)
	if r.status != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d %s", r.status, r.body)
	}
	var p struct {
		Error    string   `json:"error"`
		Problems []string `json:"problems"`
	}
	r.json(t, &p)
	if p.Error == "" || !slices.Contains(p.Problems, "item 1: CSOSN 101 ainda não suportado") {
		t.Errorf("problems = %+v", p)
	}

	var count int
	if err := a.db.Get(&count, `SELECT COUNT(*) FROM emit_nfes`); err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 0 {
		t.Errorf("an invalid note was queued: rows = %d", count)
	}
}

func TestCreateNFeBadDecimal422(t *testing.T) {
	t.Parallel()
	a := setup(t)
	tn := a.tenant("cadim", cnpj)
	a.withEmitter(tn.account)

	body := nota(t, "", func(m map[string]any) {
		m["items"].([]any)[1].(map[string]any)["qty"] = "1,5"
	})
	r := a.postNFe(tn.account, tn.key, "pedido-1", body)
	var p struct {
		Problems []string `json:"problems"`
	}
	r.json(t, &p)
	if r.status != http.StatusUnprocessableEntity || len(p.Problems) != 1 {
		t.Errorf("status = %d %s", r.status, r.body)
	}
}

func TestCreateNFeNoEmitter409(t *testing.T) {
	t.Parallel()
	a := setup(t)
	tn := a.tenant("cadim", cnpj)

	r := a.postNFe(tn.account, tn.key, "pedido-1", nota(t, "", nil))
	if r.status != http.StatusConflict || r.errorMessage(t) != "a conta não tem dados de emitente" {
		t.Errorf("status = %d %s", r.status, r.body)
	}
}

func TestCreateNFeNoValidCertificate409(t *testing.T) {
	t.Parallel()
	a := setup(t)
	tn := a.tenant("cadim", cnpj)
	a.withEmitter(tn.account)
	const want = "a conta não tem certificado válido (ausente ou vencido); a emissão volta quando um novo certificado for enviado"

	a.withCert(tn.account, a.now)
	r := a.postNFe(tn.account, tn.key, "pedido-1", nota(t, "", nil))
	if r.status != http.StatusConflict || r.errorMessage(t) != want {
		t.Errorf("expired: status = %d %s", r.status, r.body)
	}

	if err := a.accounts.DeleteCertificate(context.Background(), tn.account.ID); err != nil {
		t.Fatalf("Seeding error: %s", err)
	}
	r = a.postNFe(tn.account, tn.key, "pedido-1", nota(t, "", nil))
	if r.status != http.StatusConflict || r.errorMessage(t) != want {
		t.Errorf("no certificate: status = %d %s", r.status, r.body)
	}
}

func TestCreateNFeBlocked409(t *testing.T) {
	t.Parallel()
	a := setup(t)
	tn := a.tenant("cadim", cnpj)
	a.withEmitter(tn.account)
	queued := a.queued(tn, "pedido-1")

	const reason = "numeração esgotada; troque a série com folio admin emitente"
	if _, err := a.db.Exec(`UPDATE emitters SET blocked_reason = $2 WHERE account_id = $1`, tn.account.ID.String(), reason); err != nil {
		t.Fatalf("Seeding error: %s", err)
	}
	r := a.postNFe(tn.account, tn.key, "pedido-2", nota(t, "pedido pedido-2", nil))
	if r.status != http.StatusConflict || r.errorMessage(t) != "emissão parada: "+reason {
		t.Errorf("new: status = %d %s", r.status, r.body)
	}

	r = a.postNFe(tn.account, tn.key, "pedido-1", nota(t, "pedido pedido-1", nil))
	var again nfeView
	if r.status != http.StatusAccepted {
		t.Fatalf("again: status = %d %s", r.status, r.body)
	}
	r.json(t, &again)
	if again.ID != queued.ID {
		t.Errorf("again = %s, want %s", again.ID, queued.ID)
	}
}

func TestNFeOtherClient404(t *testing.T) {
	t.Parallel()
	a := setup(t)
	cadim := a.tenant("cadim", cnpj)
	beep := a.tenant("beep", "99888777000166")
	a.withEmitter(cadim.account)
	n := a.queued(cadim, "pedido-1")

	for _, path := range []string{
		nfePath(cadim.account, "/"+n.ID),
		nfePath(cadim.account, "/"+n.ID+"/xml"),
		nfePath(cadim.account, "/"+n.ID+"/pdf"),
		nfePath(cadim.account, ""),
		nfePath(beep.account, "/"+n.ID),
	} {
		if r := a.get(path, beep.key); r.status != http.StatusNotFound {
			t.Errorf("%s: status = %d %s", path, r.status, r.body)
		}
	}
	if r := a.postNFe(cadim.account, beep.key, "pedido-2", nota(t, "", nil)); r.status != http.StatusNotFound {
		t.Errorf("create: status = %d %s", r.status, r.body)
	}
}

func TestNFeXMLBeforeAuthorized409(t *testing.T) {
	t.Parallel()
	a := setup(t)
	tn := a.tenant("cadim", cnpj)
	a.withEmitter(tn.account)
	n := a.queued(tn, "pedido-1")
	xmlPath := nfePath(tn.account, "/"+n.ID+"/xml")

	if r := a.get(xmlPath, tn.key); r.status != http.StatusConflict {
		t.Errorf("queued: status = %d %s", r.status, r.body)
	}

	ctx := context.Background()
	c, ok, err := a.emit.Claim(ctx, a.now.Add(time.Minute), emit.Lease)
	if err != nil || !ok {
		t.Fatalf("Seeding error: claim ok %v, %v", ok, err)
	}
	res := emit.Result{Status: emit.StatusAuthorized, CStat: "100", Message: "Autorizado o uso da NF-e", Protocol: "141260000000001",
		ProcXML: []byte("<nfeProc/>"), Numbering: emit.AdvanceNumber, ClaimSeq: c.NFe.ClaimSeq}
	if _, err := a.emit.Record(ctx, c.NFe.ID, res, a.now.Add(time.Minute)); err != nil {
		t.Fatalf("Seeding error: %s", err)
	}

	r := a.get(xmlPath, tn.key)
	if r.status != http.StatusOK || string(r.body) != "<nfeProc/>" || r.header.Get("Content-Type") != "application/xml" {
		t.Errorf("authorized: status = %d %q %s", r.status, r.header.Get("Content-Type"), r.body)
	}
}

func TestNFeListCursor(t *testing.T) {
	t.Parallel()
	a := setup(t)
	tn := a.tenant("cadim", cnpj)
	a.withEmitter(tn.account)
	n := a.queued(tn, "pedido-1")
	base := nfePath(tn.account, "")

	var first nfeList
	a.get(base, tn.key).json(t, &first)
	if len(first.Items) != 1 || first.Items[0].ID != n.ID || first.NextAfter != first.Items[0].Seq {
		t.Fatalf("first page = %+v", first)
	}

	var empty nfeList
	a.get(base+"?after="+itoa(first.NextAfter), tn.key).json(t, &empty)
	if len(empty.Items) != 0 || empty.NextAfter != first.NextAfter {
		t.Fatalf("after the end = %+v", empty)
	}

	if _, ok, err := a.emit.Claim(context.Background(), a.now.Add(time.Minute), emit.Lease); err != nil || !ok {
		t.Fatalf("Seeding error: claim ok %v, %v", ok, err)
	}

	var again nfeList
	a.get(base+"?limit=10&after="+itoa(first.NextAfter), tn.key).json(t, &again)
	if len(again.Items) != 1 || again.Items[0].ID != n.ID || again.Items[0].Status != "enviando" ||
		again.Items[0].Numero == nil || *again.Items[0].Numero != 1 || again.Items[0].Key == nil {
		t.Errorf("after the claim = %+v", again)
	}

	for _, q := range []string{"?limit=0", "?limit=501", "?after=-1"} {
		if r := a.get(base+q, tn.key); r.status != http.StatusBadRequest {
			t.Errorf("%s: status = %d %s", q, r.status, r.body)
		}
	}
}

// TestExampleJSONSameAsDfe: the terminal (nfe montar, nfe emitir) reads the
// note as dfe.NoteInput and the API as gen.NFeRequest; both must read
// docs/exemplos/nota.json the same way.
func TestExampleJSONSameAsDfe(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile(notaPath)
	if err != nil {
		t.Fatalf("reading: %v", err)
	}

	var want dfe.NoteInput
	if err := json.Unmarshal(raw, &want); err != nil {
		t.Fatalf("as dfe: %v", err)
	}
	var req gen.NFeRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		t.Fatalf("as gen: %v", err)
	}

	got, problems := httpapi.ToNote(req)
	if problems != nil {
		t.Fatalf("toNote: %v", problems)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("toNote =\n%+v\nwant\n%+v", got, want)
	}
}

// authorize takes the next queued note through the worker's steps, as
// authorized with the given proc.
func (a *api) authorize(proc []byte) {
	a.t.Helper()
	ctx := context.Background()
	c, ok, err := a.emit.Claim(ctx, a.now.Add(time.Minute), emit.Lease)
	if err != nil || !ok {
		a.t.Fatalf("Seeding error: claim ok %v, %v", ok, err)
	}
	res := emit.Result{Status: emit.StatusAuthorized, CStat: "100", Message: "Autorizado o uso da NF-e", Protocol: "141260000000123",
		ProcXML: proc, Numbering: emit.AdvanceNumber, ClaimSeq: c.NFe.ClaimSeq}
	if _, err := a.emit.Record(ctx, c.NFe.ID, res, a.now.Add(time.Minute)); err != nil {
		a.t.Fatalf("Seeding error: %s", err)
	}
}

func TestGetNFePDF(t *testing.T) {
	t.Parallel()
	a := setup(t)
	tn := a.tenant("cadim", cnpj)
	a.withEmitter(tn.account)
	n := a.queued(tn, "pedido-1")
	pdfPath := nfePath(tn.account, "/"+n.ID+"/pdf")

	r := a.get(pdfPath, tn.key)
	if r.status != http.StatusConflict {
		t.Errorf("queued: status = %d %s", r.status, r.body)
	}
	var e struct {
		Error string `json:"error"`
	}
	r.json(t, &e)
	if want := "a nota não tem DANFE (situação na_fila)"; e.Error != want {
		t.Errorf("queued: error = %q, want %q", e.Error, want)
	}

	// The proc the danfe tests keep: a note of homologação with a protocol
	// SEFAZ never gave.
	proc, err := os.ReadFile("../danfe/testdata/proc-homolog.xml")
	if err != nil {
		t.Fatalf("Seeding error: %s", err)
	}
	a.authorize(proc)

	r = a.get(pdfPath, tn.key)
	if r.status != http.StatusOK || r.header.Get("Content-Type") != "application/pdf" {
		t.Fatalf("authorized: status = %d %q %s", r.status, r.header.Get("Content-Type"), r.body)
	}
	if !bytes.HasPrefix(r.body, []byte("%PDF-1.4")) || !bytes.HasSuffix(r.body, []byte("%%EOF\n")) {
		t.Errorf("authorized: the body is not a PDF: %.20q", r.body)
	}
	if got := r.header.Get("Content-Length"); got != strconv.Itoa(len(r.body)) {
		t.Errorf("authorized: Content-Length = %q, body has %d bytes", got, len(r.body))
	}
	// The key the worker reserved names the file the browser saves.
	var view struct {
		Key string `json:"key"`
	}
	a.get(nfePath(tn.account, "/"+n.ID), tn.key).json(t, &view)
	if len(view.Key) != 44 {
		t.Fatalf("authorized: key = %q", view.Key)
	}
	if got, want := r.header.Get("Content-Disposition"), `inline; filename="`+view.Key+`.pdf"`; got != want {
		t.Errorf("authorized: Content-Disposition = %q, want %q", got, want)
	}

	authorized := r.body

	// A cancelled note keeps its DANFE, stamped (TestPDFCancelledMark goes
	// through the cancellation); a denied one has a proc but no DANFE.
	setStatus := func(st emit.Status) {
		t.Helper()
		if _, err := a.db.Exec(`UPDATE emit_nfes SET status = $1 WHERE id = $2`, string(st), n.ID); err != nil {
			t.Fatalf("Seeding error: %s", err)
		}
	}

	setStatus(emit.StatusCancelled)
	r = a.get(pdfPath, tn.key)
	if r.status != http.StatusOK || !bytes.HasPrefix(r.body, []byte("%PDF-1.4")) {
		t.Errorf("cancelled: status = %d %.20q", r.status, r.body)
	}
	if bytes.Equal(r.body, authorized) {
		t.Error("cancelled: the DANFE is the same as the authorized one, without the mark")
	}

	setStatus(emit.StatusDenied)
	if r := a.get(pdfPath, tn.key); r.status != http.StatusConflict {
		t.Errorf("denied: status = %d %s", r.status, r.body)
	}
}

// =============================================================================

const justification = "Pedido emitido em duplicidade por engano"

// eventView is the part of an NFeEvent the tests look at.
type eventView struct {
	ID            string `json:"id"`
	Type          string `json:"type"`
	Status        string `json:"status"`
	Justification string `json:"justification"`
	Cstat         string `json:"cstat"`
	Message       string `json:"message"`
	Protocol      string `json:"protocol"`
	Attempts      int    `json:"attempts"`
	Stuck         bool   `json:"stuck"`
}

// cancel posts the cancellation of the note with the justification.
func (a *api) cancel(tn tenant, apiKey, nfeID, text string) response {
	a.t.Helper()
	body, err := json.Marshal(map[string]string{"justification": text})
	if err != nil {
		a.t.Fatalf("Seeding error: %s", err)
	}
	return a.do(http.MethodPost, nfePath(tn.account, "/"+nfeID+"/cancelamento"), apiKey, bytes.NewReader(body), "application/json")
}

func (a *api) events(tn tenant, nfeID string) []eventView {
	a.t.Helper()
	r := a.get(nfePath(tn.account, "/"+nfeID+"/eventos"), tn.key)
	if r.status != http.StatusOK {
		a.t.Fatalf("events: status = %d %s", r.status, r.body)
	}
	var list struct {
		Items []eventView `json:"items"`
	}
	r.json(a.t, &list)
	return list.Items
}

// authorizedNote gives the tenant an authorized note with the proc of the
// danfe tests.
func (a *api) authorizedNote(tn tenant) nfeView {
	a.t.Helper()
	a.withEmitter(tn.account)
	n := a.queued(tn, "pedido-1")
	proc, err := os.ReadFile("../danfe/testdata/proc-homolog.xml")
	if err != nil {
		a.t.Fatalf("Seeding error: %s", err)
	}
	a.authorize(proc)
	return n
}

// finishCancel takes the event in the queue through the worker's steps.
func (a *api) finishCancel(u emit.EventUpdate) {
	a.t.Helper()
	ctx := context.Background()
	at := a.now.Add(2 * time.Minute)
	c, ok, err := a.emit.Claim(ctx, at, emit.Lease)
	if err != nil || !ok || c.Event == nil {
		a.t.Fatalf("Seeding error: claim ok %v event %v, %v", ok, c.Event != nil, err)
	}
	u.ClaimSeq = c.Event.ClaimSeq
	if err := a.emit.RecordEvent(ctx, c.Event.ID, u, at); err != nil {
		a.t.Fatalf("Seeding error: %s", err)
	}
}

func TestCancelNFeAPI202(t *testing.T) {
	t.Parallel()
	a := setup(t)
	tn := a.tenant("cadim", cnpj)
	n := a.authorizedNote(tn)

	if evs := a.events(tn, n.ID); len(evs) != 0 {
		t.Fatalf("events before = %+v, want none", evs)
	}

	// People type spaces at the ends; the text is kept without them.
	r := a.cancel(tn, tn.key, n.ID, "  "+justification+"  ")
	if r.status != http.StatusAccepted {
		t.Fatalf("status = %d %s", r.status, r.body)
	}
	var got nfeView
	r.json(t, &got)
	if got.ID != n.ID || got.Status != "cancelando" {
		t.Errorf("note = %+v, want cancelando", got)
	}

	evs := a.events(tn, n.ID)
	if len(evs) != 1 || evs[0].Type != "110111" || evs[0].Status != "na_fila" || evs[0].Justification != justification || evs[0].ID == "" {
		t.Fatalf("events = %+v, want one cancellation in the queue", evs)
	}

	// Asked again while the first is in the queue (a retry of the client,
	// a double click): the same answer, and no second cancellation.
	r = a.cancel(tn, tn.key, n.ID, "Outro motivo, digitado na segunda vez")
	if r.status != http.StatusAccepted {
		t.Fatalf("second cancel: status = %d %s", r.status, r.body)
	}
	var again nfeView
	r.json(t, &again)
	if again.ID != n.ID || again.Status != "cancelando" || again.Seq != got.Seq {
		t.Errorf("second cancel = %+v, want the note as it was (seq %d)", again, got.Seq)
	}
	if same := a.events(tn, n.ID); len(same) != 1 || same[0].ID != evs[0].ID || same[0].Justification != justification {
		t.Errorf("events after the second cancel = %+v, want the first one only", same)
	}

	// Refused by SEFAZ: the reason is on the event, and the note is
	// authorized again.
	a.finishCancel(emit.EventUpdate{Status: emit.EventRefused, CStat: "501", Message: "Rejeição: Prazo de cancelamento superior ao previsto na legislação"})
	evs = a.events(tn, n.ID)
	if len(evs) != 1 || evs[0].Status != "recusado" || evs[0].Cstat != "501" ||
		evs[0].Message != "Rejeição: Prazo de cancelamento superior ao previsto na legislação" {
		t.Errorf("events = %+v, want recusado 501 with the reason", evs)
	}
	a.get(nfePath(tn.account, "/"+n.ID), tn.key).json(t, &got)
	if got.Status != "autorizada" {
		t.Errorf("note = %s after the refusal, want autorizada", got.Status)
	}
}

// TestNFeEventsStuck: the API shows how many times folio tried the event
// and that it stopped trying.
func TestNFeEventsStuck(t *testing.T) {
	t.Parallel()
	a := setup(t)
	tn := a.tenant("cadim", cnpj)
	n := a.authorizedNote(tn)
	if r := a.cancel(tn, tn.key, n.ID, justification); r.status != http.StatusAccepted {
		t.Fatalf("cancel: status = %d %s", r.status, r.body)
	}
	if evs := a.events(tn, n.ID); evs[0].Attempts != 0 || evs[0].Stuck {
		t.Errorf("event before = %+v, want no attempts, not stuck", evs[0])
	}

	var before nfeView
	a.get(nfePath(tn.account, "/"+n.ID), tn.key).json(t, &before)
	if before.CancelStuck == nil || *before.CancelStuck {
		t.Fatalf("note before = %s, want cancel_stuck false", a.get(nfePath(tn.account, "/"+n.ID), tn.key).body)
	}

	a.finishCancel(emit.EventUpdate{Status: emit.EventQueued, Message: "falha de comunicação com a SEFAZ", Stuck: true})
	evs := a.events(tn, n.ID)
	if evs[0].Status != "na_fila" || evs[0].Attempts != 1 || !evs[0].Stuck || evs[0].Message != "falha de comunicação com a SEFAZ" {
		t.Errorf("event = %+v, want na_fila, 1 attempt, stuck", evs[0])
	}

	// Who follows the cursor of the notes sees that the cancellation
	// stopped, and sees it go back to the queue after the nfe-retry.
	var page nfeList
	a.get(nfePath(tn.account, "")+"?after="+itoa(before.Seq), tn.key).json(t, &page)
	if len(page.Items) != 1 || page.Items[0].ID != n.ID || page.Items[0].Status != "cancelando" ||
		page.Items[0].CancelStuck == nil || !*page.Items[0].CancelStuck || page.Items[0].Stuck {
		t.Fatalf("cursor after the event stopped = %+v, want the note with cancel_stuck", page)
	}

	id, err := uuid.Parse(n.ID)
	if err != nil {
		t.Fatalf("Seeding error: %s", err)
	}
	if err := a.emit.Retry(context.Background(), id, a.now.Add(time.Hour)); err != nil {
		t.Fatalf("retry: %v", err)
	}
	var again nfeList
	a.get(nfePath(tn.account, "")+"?after="+itoa(page.NextAfter), tn.key).json(t, &again)
	if len(again.Items) != 1 || again.Items[0].CancelStuck == nil || *again.Items[0].CancelStuck {
		t.Errorf("cursor after the retry = %+v, want the note with cancel_stuck false", again)
	}
}

func TestCancelNFeShort422(t *testing.T) {
	t.Parallel()
	a := setup(t)
	tn := a.tenant("cadim", cnpj)
	n := a.authorizedNote(tn)

	const length = "a justificativa precisa ter de 15 a 255 caracteres"
	const chars = "a justificativa tem caractere que a SEFAZ não aceita; use só letras, números e pontuação comuns, sem quebra de linha"
	tests := []struct {
		name string
		text string
		want string
	}{
		{"Short", "erro", length},
		{"Empty", "", length},
		{"ShortOnceTrimmed", "     Pedido errado     ", length},
		{"Long", strings.Repeat("a", 256), length},
		{"LineBreak", "Pedido emitido\nem duplicidade", chars},
		{"OutsideLatin1", "Pedido emitido em duplicidade ✔", chars},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := a.cancel(tn, tn.key, n.ID, tt.text)
			if r.status != http.StatusUnprocessableEntity || r.errorMessage(t) != tt.want {
				t.Errorf("status = %d %s, want 422 %q", r.status, r.body, tt.want)
			}
		})
	}

	var got nfeView
	a.get(nfePath(tn.account, "/"+n.ID), tn.key).json(t, &got)
	if got.Status != "autorizada" {
		t.Errorf("note = %s after refused requests, want autorizada", got.Status)
	}
	if evs := a.events(tn, n.ID); len(evs) != 0 {
		t.Errorf("events = %+v, want none", evs)
	}

	// Without the field the justification is empty; without a body the
	// request is outside the contract.
	path := nfePath(tn.account, "/"+n.ID+"/cancelamento")
	if r := a.do(http.MethodPost, path, tn.key, strings.NewReader(`{}`), "application/json"); r.status != http.StatusUnprocessableEntity || r.errorMessage(t) != length {
		t.Errorf("no justification: status = %d %s", r.status, r.body)
	}
	if r := a.do(http.MethodPost, path, tn.key, strings.NewReader(``), "application/json"); r.status != http.StatusBadRequest {
		t.Errorf("no body: status = %d %s", r.status, r.body)
	}
}

func TestCancelNFeNotAuthorized409(t *testing.T) {
	t.Parallel()
	a := setup(t)
	tn := a.tenant("cadim", cnpj)
	a.withEmitter(tn.account)
	n := a.queued(tn, "pedido-1")

	r := a.cancel(tn, tn.key, n.ID, justification)
	if r.status != http.StatusConflict || r.errorMessage(t) != "só nota autorizada pode ser cancelada" {
		t.Errorf("status = %d %s", r.status, r.body)
	}
}

// TestNFeEventXML: the procEventoNFe of a registered cancellation is the
// proof the client keeps; it comes by the event, and only once it exists.
func TestNFeEventXML(t *testing.T) {
	t.Parallel()
	a := setup(t)
	tn := a.tenant("cadim", cnpj)
	other := a.tenant("beep", "99888777000166")
	n := a.authorizedNote(tn)
	if r := a.cancel(tn, tn.key, n.ID, justification); r.status != http.StatusAccepted {
		t.Fatalf("cancel: status = %d %s", r.status, r.body)
	}
	ev := a.events(tn, n.ID)[0]
	xmlPath := nfePath(tn.account, "/"+n.ID+"/eventos/"+ev.ID+"/xml")

	r := a.get(xmlPath, tn.key)
	if r.status != http.StatusConflict || r.errorMessage(t) != "o evento ainda não tem XML (situação na_fila)" {
		t.Errorf("in the queue: status = %d %s", r.status, r.body)
	}

	a.finishCancel(emit.EventUpdate{
		Status: emit.EventRegistered, CStat: "135", Message: "Evento registrado e vinculado a NF-e",
		Protocol: "141260000054321", XML: []byte("<procEventoNFe/>"),
	})
	r = a.get(xmlPath, tn.key)
	if r.status != http.StatusOK || string(r.body) != "<procEventoNFe/>" || r.header.Get("Content-Type") != "application/xml" {
		t.Errorf("registered: status = %d %q %s", r.status, r.header.Get("Content-Type"), r.body)
	}

	// Not of this note, not of this account, not of this client: 404.
	for name, path := range map[string]string{
		"unknown event":    nfePath(tn.account, "/"+n.ID+"/eventos/"+uuid.NewV7().String()+"/xml"),
		"unknown note":     nfePath(tn.account, "/"+uuid.NewV7().String()+"/eventos/"+ev.ID+"/xml"),
		"another account":  nfePath(other.account, "/"+n.ID+"/eventos/"+ev.ID+"/xml"),
		"note id as event": nfePath(tn.account, "/"+n.ID+"/eventos/"+n.ID+"/xml"),
	} {
		if r := a.get(path, tn.key); r.status != http.StatusNotFound {
			t.Errorf("%s: status = %d %s", name, r.status, r.body)
		}
	}
	if r := a.get(xmlPath, other.key); r.status != http.StatusNotFound {
		t.Errorf("another client: status = %d %s", r.status, r.body)
	}
	if r := a.get(nfePath(tn.account, "/"+n.ID+"/eventos/123/xml"), tn.key); r.status != http.StatusBadRequest {
		t.Errorf("bad event id: status = %d %s", r.status, r.body)
	}
}

// TestNFeEventXMLRegisteredWithout: a cancellation confirmed by the
// consulta is registered without the procEventoNFe (SEFAZ gave it to a
// round that lost the answer).
func TestNFeEventXMLRegisteredWithout(t *testing.T) {
	t.Parallel()
	a := setup(t)
	tn := a.tenant("cadim", cnpj)
	n := a.authorizedNote(tn)
	if r := a.cancel(tn, tn.key, n.ID, justification); r.status != http.StatusAccepted {
		t.Fatalf("cancel: status = %d %s", r.status, r.body)
	}
	ev := a.events(tn, n.ID)[0]
	a.finishCancel(emit.EventUpdate{Status: emit.EventRegistered, CStat: "101", Message: "Cancelamento de NF-e homologado"})

	r := a.get(nfePath(tn.account, "/"+n.ID+"/eventos/"+ev.ID+"/xml"), tn.key)
	if r.status != http.StatusConflict || r.errorMessage(t) != "a SEFAZ confirmou o cancelamento pela consulta e não devolveu o XML do evento" {
		t.Errorf("status = %d %s", r.status, r.body)
	}
}

// TestNFeXMLSituation: the nfeProc of a cancelled note is the same one of
// the authorization, so the answer says where the note is now.
func TestNFeXMLSituation(t *testing.T) {
	t.Parallel()
	a := setup(t)
	tn := a.tenant("cadim", cnpj)
	n := a.authorizedNote(tn)
	xmlPath := nfePath(tn.account, "/"+n.ID+"/xml")

	want := func(status string) {
		t.Helper()
		r := a.get(xmlPath, tn.key)
		if r.status != http.StatusOK || !bytes.Contains(r.body, []byte("<nfeProc")) || r.header.Get("X-Folio-Situacao") != status {
			t.Errorf("status = %d, X-Folio-Situacao = %q, want 200 with the nfeProc and %s", r.status, r.header.Get("X-Folio-Situacao"), status)
		}
	}
	want("autorizada")

	if r := a.cancel(tn, tn.key, n.ID, justification); r.status != http.StatusAccepted {
		t.Fatalf("cancel: status = %d %s", r.status, r.body)
	}
	want("cancelando")

	a.finishCancel(emit.EventUpdate{Status: emit.EventRegistered, CStat: "135", Message: "Evento registrado e vinculado a NF-e"})
	want("cancelada")
}

// TestCancelledWithoutProc409: a note the consulta found cancelled, in an
// answer without the protNFe, has no nfeProc to deliver or to draw. The
// 409 of the XML and of the PDF says why.
func TestCancelledWithoutProc409(t *testing.T) {
	t.Parallel()
	a := setup(t)
	tn := a.tenant("cadim", cnpj)
	a.withEmitter(tn.account)
	n := a.queued(tn, "pedido-1")

	ctx := context.Background()
	c, ok, err := a.emit.Claim(ctx, a.now.Add(time.Minute), emit.Lease)
	if err != nil || !ok {
		t.Fatalf("Seeding error: claim ok %v, %v", ok, err)
	}
	res := emit.Result{Status: emit.StatusCancelled, CStat: "101", Message: "Cancelamento de NF-e homologado",
		Numbering: emit.AdvanceNumber, ClaimSeq: c.NFe.ClaimSeq}
	if _, err := a.emit.Record(ctx, c.NFe.ID, res, a.now.Add(time.Minute)); err != nil {
		t.Fatalf("Seeding error: %s", err)
	}

	const want = "a SEFAZ não devolveu o XML da autorização desta nota cancelada"
	for _, doc := range []string{"xml", "pdf"} {
		r := a.get(nfePath(tn.account, "/"+n.ID+"/"+doc), tn.key)
		if r.status != http.StatusConflict || r.errorMessage(t) != want {
			t.Errorf("%s: status = %d %s, want 409 %q", doc, r.status, r.body, want)
		}
	}
}

// TestCancelNFeCancelled409: a cancelled note is over; asking again is not
// a repeat of a request in the queue.
func TestCancelNFeCancelled409(t *testing.T) {
	t.Parallel()
	a := setup(t)
	tn := a.tenant("cadim", cnpj)
	n := a.authorizedNote(tn)
	if r := a.cancel(tn, tn.key, n.ID, justification); r.status != http.StatusAccepted {
		t.Fatalf("cancel: status = %d %s", r.status, r.body)
	}
	a.finishCancel(emit.EventUpdate{Status: emit.EventRegistered, CStat: "135", Message: "Evento registrado e vinculado a NF-e"})

	r := a.cancel(tn, tn.key, n.ID, justification)
	if r.status != http.StatusConflict || r.errorMessage(t) != "só nota autorizada pode ser cancelada" {
		t.Errorf("status = %d %s", r.status, r.body)
	}
}

func TestCancelNFeOtherClient404(t *testing.T) {
	t.Parallel()
	a := setup(t)
	cadim := a.tenant("cadim", cnpj)
	beep := a.tenant("beep", "99888777000166")
	n := a.authorizedNote(cadim)

	if r := a.cancel(cadim, beep.key, n.ID, justification); r.status != http.StatusNotFound {
		t.Errorf("cancel: status = %d %s", r.status, r.body)
	}
	if r := a.cancel(beep, beep.key, n.ID, justification); r.status != http.StatusNotFound {
		t.Errorf("cancel under their own account: status = %d %s", r.status, r.body)
	}
	if r := a.get(nfePath(cadim.account, "/"+n.ID+"/eventos"), beep.key); r.status != http.StatusNotFound {
		t.Errorf("events: status = %d %s", r.status, r.body)
	}
	var got nfeView
	a.get(nfePath(cadim.account, "/"+n.ID), cadim.key).json(t, &got)
	if got.Status != "autorizada" {
		t.Errorf("note = %s, want autorizada", got.Status)
	}
}

// TestPDFCancelledMark: while the cancellation is in the queue the DANFE is
// the one of the authorized note; once registered it carries CANCELADA.
func TestPDFCancelledMark(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("pdftotext"); err != nil {
		t.Skip("pdftotext not installed")
	}
	a := setup(t)
	tn := a.tenant("cadim", cnpj)
	n := a.authorizedNote(tn)
	pdfPath := nfePath(tn.account, "/"+n.ID+"/pdf")

	text := func(when string) string {
		t.Helper()
		r := a.get(pdfPath, tn.key)
		if r.status != http.StatusOK {
			t.Fatalf("%s: status = %d %s", when, r.status, r.body)
		}
		file := filepath.Join(t.TempDir(), "danfe.pdf")
		if err := os.WriteFile(file, r.body, 0o600); err != nil {
			t.Fatalf("%s: %v", when, err)
		}
		out, err := exec.Command("pdftotext", "-layout", file, "-").Output()
		if err != nil {
			t.Fatalf("%s: pdftotext: %v", when, err)
		}
		return string(out)
	}

	if strings.Contains(text("authorized"), "CANCELADA") {
		t.Fatal("authorized: the DANFE says CANCELADA")
	}

	if r := a.cancel(tn, tn.key, n.ID, justification); r.status != http.StatusAccepted {
		t.Fatalf("cancel: status = %d %s", r.status, r.body)
	}
	if strings.Contains(text("cancelling"), "CANCELADA") {
		t.Error("cancelling: the DANFE says CANCELADA before SEFAZ registered the cancellation")
	}

	a.finishCancel(emit.EventUpdate{Status: emit.EventRegistered, CStat: "135", Message: "Evento registrado e vinculado a NF-e",
		Protocol: "141260000054321", XML: []byte("<procEventoNFe/>")})
	if !strings.Contains(text("cancelled"), "CANCELADA") {
		t.Error("cancelled: the DANFE does not say CANCELADA")
	}
}
