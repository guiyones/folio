package emit_test

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/guiyones/folio/dfe"
	"github.com/guiyones/folio/internal/account"
	"github.com/guiyones/folio/internal/emit"
	"github.com/guiyones/folio/internal/platform/db/dbtest"
	"github.com/jmoiron/sqlx"
)

var now = time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)

func newAccount(t *testing.T, db *sqlx.DB) account.Account {
	t.Helper()
	a, _ := newClientAccount(t, db, "11222333000181")
	return a
}

// newClientAccount creates an API client and an account of it with cnpj,
// with a certificate row good for a year.
func newClientAccount(t *testing.T, db *sqlx.DB, cnpj string) (account.Account, uuid.UUID) {
	t.Helper()
	client := uuid.NewV7()
	if _, err := db.Exec(`INSERT INTO clients (id, name, created_at) VALUES ($1, $2, $3)`, client.String(), "cadim", now); err != nil {
		t.Fatalf("inserting client: %v", err)
	}
	a, err := account.NewStore(db).Create(context.Background(), account.NewAccount{
		Name: "Franquia", CNPJ: cnpj, UF: 41, Env: dfe.Homologation, ClientID: client,
	}, now)
	if err != nil {
		t.Fatalf("creating account: %v", err)
	}
	putCert(t, db, a, now.AddDate(1, 0, 0))
	return a, client
}

// putCert stores a certificate row for a that expires at notAfter. Queue and
// Claim only look at whether it is there and in date; setupWorker uploads a
// real one.
func putCert(t *testing.T, conn *sqlx.DB, a account.Account, notAfter time.Time) {
	t.Helper()
	err := account.NewStore(conn).PutCertificate(context.Background(), a.ID, account.StoredCert{
		Holder: "Franquia Ltda", CNPJ: a.CNPJ, NotAfter: notAfter, UploadedAt: now,
		KeyID: "k1", PFX: []byte{1}, Password: []byte{1},
	})
	if err != nil {
		t.Fatalf("Seeding error: %s", err)
	}
}

func emitter() dfe.Emitter {
	return dfe.Emitter{
		Name: "Franquia Ltda", Fantasy: "Franquia", IE: "1234567890", CRT: 1,
		Address: dfe.Address{Street: "Rua A", Number: "10", District: "Centro", CityCode: 4106902, CityName: "Curitiba", UF: "PR", CEP: "80000000"},
	}
}

func TestPutEmitterRoundTrip(t *testing.T) {
	t.Parallel()
	db := dbtest.New(t)
	st := emit.NewStore(db)
	ctx := context.Background()
	a := newAccount(t, db)

	if err := st.PutEmitter(ctx, a, emitter(), 1, 57, now); err != nil {
		t.Fatalf("put: %v", err)
	}
	got, err := st.Emitter(ctx, a.ID)
	if err != nil {
		t.Fatalf("emitter: %v", err)
	}

	want := emit.Emitter{AccountID: a.ID, Data: emitter(), Serie: 1, NextNumber: 57, UpdatedAt: got.UpdatedAt}
	want.Data.CNPJ = a.CNPJ
	if !got.UpdatedAt.Equal(now) {
		t.Errorf("UpdatedAt = %v, want %v", got.UpdatedAt, now)
	}
	if !reflect.DeepEqual(want, got) {
		t.Errorf("emitter = %+v, want %+v", got, want)
	}
}

func TestPutEmitterClearsBlock(t *testing.T) {
	t.Parallel()
	db := dbtest.New(t)
	st := emit.NewStore(db)
	ctx := context.Background()
	a := newAccount(t, db)

	if err := st.PutEmitter(ctx, a, emitter(), 1, 1, now); err != nil {
		t.Fatalf("put: %v", err)
	}
	if _, err := db.Exec(`UPDATE emitters SET blocked_reason = 'numeração incerta' WHERE account_id = $1`, a.ID.String()); err != nil {
		t.Fatalf("blocking: %v", err)
	}
	if err := st.PutEmitter(ctx, a, emitter(), 1, 2, now.Add(time.Hour)); err != nil {
		t.Fatalf("put again: %v", err)
	}

	got, err := st.Emitter(ctx, a.ID)
	if err != nil {
		t.Fatalf("emitter: %v", err)
	}
	if got.BlockedReason != "" || got.NextNumber != 2 {
		t.Errorf("emitter = %+v, want block cleared and next number 2", got)
	}
}

func TestPutEmitterWrongUF(t *testing.T) {
	t.Parallel()
	db := dbtest.New(t)
	st := emit.NewStore(db)
	a := newAccount(t, db)

	d := emitter()
	d.Address.UF = "SC"
	if err := st.PutEmitter(context.Background(), a, d, 1, 1, now); !errors.Is(err, emit.ErrInvalid) {
		t.Errorf("err = %v, want ErrInvalid", err)
	}
}

// What dfe.Build would refuse for every note never reaches the emitter: a
// série of 890 to 999 or an emitter the rules refuse.
func TestPutEmitterRefusesWhatBuildRefuses(t *testing.T) {
	t.Parallel()
	db := dbtest.New(t)
	st := emit.NewStore(db)
	a := newAccount(t, db)
	ctx := context.Background()

	crt3 := emitter()
	crt3.CRT = 3
	for _, c := range []struct {
		name  string
		d     dfe.Emitter
		serie int
		want  string
	}{
		{"Serie890", emitter(), 890, "890 a 999 é reservada"},
		{"Serie999", emitter(), 999, "890 a 999 é reservada"},
		{"CRT3", crt3, 1, "regime normal (CRT 3) ainda não suportado"},
	} {
		err := st.PutEmitter(ctx, a, c.d, c.serie, 1, now)
		if !errors.Is(err, emit.ErrInvalid) || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v, want ErrInvalid with %q", c.name, err, c.want)
		}
		err = st.PutEmitterAndScan(ctx, a, c.d, c.serie, 1, false, now)
		if !errors.Is(err, emit.ErrInvalid) {
			t.Errorf("%s: and scan: err = %v, want ErrInvalid", c.name, err)
		}
	}
	if _, err := st.Emitter(ctx, a.ID); !errors.Is(err, emit.ErrNoEmitter) {
		t.Errorf("emitter after the refusals: err = %v, want ErrNoEmitter", err)
	}

	for _, serie := range []int{0, 889} {
		if err := st.PutEmitter(ctx, a, emitter(), serie, 1, now); err != nil {
			t.Errorf("série %d: %v", serie, err)
		}
	}
}

func TestEmitterMissing(t *testing.T) {
	t.Parallel()
	db := dbtest.New(t)
	st := emit.NewStore(db)
	a := newAccount(t, db)

	if _, err := st.Emitter(context.Background(), a.ID); !errors.Is(err, emit.ErrNoEmitter) {
		t.Errorf("err = %v, want ErrNoEmitter", err)
	}
}

// TestPutEmitterNoteInFlight: a note in enviando or verificando holds its
// number, so the série and the next number do not change under it. The
// emitter data alone may.
func TestPutEmitterNoteInFlight(t *testing.T) {
	t.Parallel()
	const msg = "a nota 7 da série 1 ainda está em andamento; espere ela terminar para trocar série ou número"

	for _, status := range []emit.Status{emit.StatusSending, emit.StatusChecking} {
		t.Run(string(status), func(t *testing.T) {
			t.Parallel()
			f := setup(t)
			ctx := context.Background()
			c := f.claim(t, f.create(t, "pedido-1", now).CreatedAt)
			r := emit.Result{Status: status, NextTryAt: now, ClaimSeq: c.NFe.ClaimSeq}
			if _, err := f.st.Record(ctx, c.NFe.ID, r, now); err != nil {
				t.Fatalf("Seeding error: %s", err)
			}

			for _, to := range []struct {
				serie int
				next  int64
			}{{1, 8}, {1, 6}, {2, 1}, {2, 7}} {
				err := f.st.PutEmitter(ctx, f.acc, emitter(), to.serie, to.next, now)
				var inFlight *emit.NoteInFlightError
				if !errors.As(err, &inFlight) || inFlight.Error() != msg {
					t.Errorf("put série %d next %d: err = %v, want %q", to.serie, to.next, err, msg)
				}
			}
			if e := f.emitter(t); e.Serie != 1 || e.NextNumber != 7 {
				t.Errorf("emitter = série %d next %d, want 1 and 7", e.Serie, e.NextNumber)
			}

			d := emitter()
			d.Fantasy = "Outro Nome"
			if err := f.st.PutEmitter(ctx, f.acc, d, 1, 7, now); err != nil {
				t.Fatalf("put with only the data changed: %v", err)
			}
			if e := f.emitter(t); e.Data.Fantasy != "Outro Nome" || e.Serie != 1 || e.NextNumber != 7 {
				t.Errorf("emitter = %q série %d next %d, want the new data on 1 and 7", e.Data.Fantasy, e.Serie, e.NextNumber)
			}
		})
	}
}

// TestPutEmitterNumberUsed: the next number never goes back to one folio
// already used in that série; it would only meet a 539 and block the account.
func TestPutEmitterNumberUsed(t *testing.T) {
	t.Parallel()
	f := setup(t)
	ctx := context.Background()
	c := f.claim(t, f.create(t, "pedido-1", now).CreatedAt)
	r := emit.Result{Status: emit.StatusAuthorized, CStat: "100", NextTryAt: now, Numbering: emit.AdvanceNumber, ClaimSeq: c.NFe.ClaimSeq}
	if _, err := f.st.Record(ctx, c.NFe.ID, r, now); err != nil {
		t.Fatalf("Seeding error: %s", err)
	}
	put := func(serie int, next int64) error {
		return f.st.PutEmitter(ctx, f.acc, emitter(), serie, next, now)
	}

	const msg = "o número 7 da série 1 já foi usado pelo folio; o próximo precisa ser 8 ou mais"
	refused := func(next int64) {
		t.Helper()
		err := put(1, next)
		var used *emit.NumberUsedError
		if !errors.As(err, &used) || used.Error() != msg {
			t.Errorf("put série 1 next %d: err = %v, want %q", next, err, msg)
		}
	}
	refused(7)
	refused(3)
	if e := f.emitter(t); e.Serie != 1 || e.NextNumber != 8 {
		t.Errorf("emitter = série %d next %d, want 1 and 8", e.Serie, e.NextNumber)
	}

	if err := put(1, 30); err != nil {
		t.Errorf("put ahead of the used numbers: %v", err)
	}
	if err := put(2, 1); err != nil {
		t.Errorf("put on a série without notes: %v", err)
	}
	refused(7)
	if err := put(1, 8); err != nil {
		t.Errorf("put back on série 1 after the used numbers: %v", err)
	}
}

// TestRecordAdvanceOtherSerie: the number of a note of another série says
// nothing about the next number of the emitter's série.
func TestRecordAdvanceOtherSerie(t *testing.T) {
	t.Parallel()
	f := setup(t)
	ctx := context.Background()
	c := f.claim(t, f.create(t, "pedido-1", now).CreatedAt)
	if _, err := f.db.Exec(`UPDATE emitters SET serie = 2, next_number = 1 WHERE account_id = $1`, f.acc.ID.String()); err != nil {
		t.Fatalf("Seeding error: %s", err)
	}

	r := emit.Result{Status: emit.StatusAuthorized, CStat: "100", NextTryAt: now, Numbering: emit.AdvanceNumber, ClaimSeq: c.NFe.ClaimSeq}
	if _, err := f.st.Record(ctx, c.NFe.ID, r, now); err != nil {
		t.Fatalf("record: %v", err)
	}
	if got := f.get(t, c.NFe.ID); got.Status != emit.StatusAuthorized || *got.Serie != 1 || *got.Numero != 7 {
		t.Errorf("note = %s série %d numero %d, want autorizada 1/7", got.Status, *got.Serie, *got.Numero)
	}
	if e := f.emitter(t); e.Serie != 2 || e.NextNumber != 1 {
		t.Errorf("emitter = série %d next %d, want 2 and 1", e.Serie, e.NextNumber)
	}
}

// TestPutEmitterSerieUsedUp: a série whose last number folio used has no
// next number to offer; the operator is told to change the série.
func TestPutEmitterSerieUsedUp(t *testing.T) {
	t.Parallel()
	f := setup(t)
	ctx := context.Background()
	if err := f.st.PutEmitter(ctx, f.acc, emitter(), 1, emit.MaxNumber, now); err != nil {
		t.Fatalf("Seeding error: %s", err)
	}
	c := f.claim(t, f.create(t, "pedido-1", now).CreatedAt)
	r := emit.Result{Status: emit.StatusAuthorized, CStat: "100", NextTryAt: now, Numbering: emit.AdvanceNumber, ClaimSeq: c.NFe.ClaimSeq}
	if _, err := f.st.Record(ctx, c.NFe.ID, r, now); err != nil {
		t.Fatalf("Seeding error: %s", err)
	}
	if err := f.st.PutEmitter(ctx, f.acc, emitter(), 2, 1, now); err != nil {
		t.Fatalf("put on série 2: %v", err)
	}

	const msg = "a série 1 chegou ao último número; troque a série"
	err := f.st.PutEmitter(ctx, f.acc, emitter(), 1, emit.MaxNumber, now)
	var used *emit.NumberUsedError
	if !errors.As(err, &used) || used.Error() != msg {
		t.Errorf("put back on the série used up: err = %v, want %q", err, msg)
	}
}

// TestPutEmitterAndScan: the scan flag is written with the emitter, and a
// refused emitter leaves the flag as it was.
func TestPutEmitterAndScan(t *testing.T) {
	t.Parallel()
	f := setup(t)
	ctx := context.Background()
	accounts := account.NewStore(f.db)
	scan := func() bool {
		t.Helper()
		a, err := accounts.ByID(ctx, f.acc.ID)
		if err != nil {
			t.Fatalf("by id: %v", err)
		}
		return a.ScanEnabled
	}

	if err := f.st.PutEmitterAndScan(ctx, f.acc, emitter(), 1, 9, false, now); err != nil {
		t.Fatalf("put: %v", err)
	}
	if e := f.emitter(t); e.NextNumber != 9 || scan() {
		t.Errorf("next %d scan %v, want 9 and false", e.NextNumber, scan())
	}

	c := f.claim(t, f.create(t, "pedido-1", now).CreatedAt)
	err := f.st.PutEmitterAndScan(ctx, f.acc, emitter(), 2, 1, true, now)
	var inFlight *emit.NoteInFlightError
	if !errors.As(err, &inFlight) {
		t.Fatalf("put with note %s in flight: err = %v, want NoteInFlightError", c.NFe.ID, err)
	}
	if scan() {
		t.Error("the refused emitter turned the scan on")
	}

	if err := f.st.PutEmitter(ctx, f.acc, emitter(), 1, 9, now); err != nil {
		t.Fatalf("put without the flag: %v", err)
	}
	if scan() {
		t.Error("PutEmitter changed the scan flag")
	}
}
