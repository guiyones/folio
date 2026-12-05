package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"reflect"
	"slices"
	"strconv"
	"testing"
	"time"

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
}

type nfeList struct {
	Items     []nfeView `json:"items"`
	NextAfter int64     `json:"next_after"`
}

// withEmitter gives acc the emitter of docs/exemplos/emitente.json, série 1,
// next number 1.
func (a *api) withEmitter(acc account.Account) {
	a.t.Helper()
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
	if err := a.emit.Record(ctx, c.NFe.ID, res, a.now.Add(time.Minute)); err != nil {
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

// authorize takes the queued note of tn through the worker's steps, as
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
	if err := a.emit.Record(ctx, c.NFe.ID, res, a.now.Add(time.Minute)); err != nil {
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

	// A cancelled note keeps its DANFE, stamped; a denied one has a proc but
	// no DANFE. No route leaves a note in these situations yet.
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
