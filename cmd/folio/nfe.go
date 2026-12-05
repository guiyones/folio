package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/guiyones/folio/dfe"
	"github.com/guiyones/folio/internal/danfe"
)

// Replaced by the tests so the wait between lot lookups does not sleep.
var waitFn = func(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

const (
	nfeUsage = "uso: folio nfe <montar|emitir> --pfx arquivo.pfx --emitente emitente.json --nota nota.json --serie 1 --numero N [--amb 2] [--out out]\n" +
		"     folio nfe emitir --pfx arquivo.pfx --xml out/<chave>-assinada.xml\n" +
		"     folio nfe consultar --pfx arquivo.pfx --xml out/<chave>-assinada.xml\n" +
		"     folio nfe pdf --proc out/<chave>-proc.xml [--out out/<chave>.pdf] [--cancelada]\n" +
		"montar assina a nota sem enviar; emitir assina e autoriza na SEFAZ (com --xml, reenvia a nota já assinada, com a mesma chave);\n" +
		"consultar pergunta à SEFAZ pela nota já assinada; pdf desenha o DANFE da nota autorizada (com --cancelada, com a marca CANCELADA)"

	// pendingTries is how many times emitir asks for the lot result.
	pendingTries = 5
	// pendingWait is the wait before each ask. SEFAZ's tMed is not read.
	pendingWait = time.Second
)

// nfe builds, signs and, for emitir, authorizes a note, asks SEFAZ about
// one already signed (consultar) or draws the DANFE of an authorized one
// (pdf).
func nfe(ctx context.Context, args []string, out io.Writer) error {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" {
		fmt.Fprintln(out, nfeUsage)
		if len(args) == 0 {
			return errors.New("informe o subcomando: montar, emitir, consultar ou pdf")
		}
		return nil
	}
	switch args[0] {
	case "montar", "emitir":
		return issue(ctx, args[0], args[1:], out)
	case "consultar":
		return consultar(ctx, args[1:], out)
	case "pdf":
		return danfePDF(args[1:], out)
	}
	return fmt.Errorf("subcomando %q desconhecido (use montar, emitir, consultar ou pdf)", args[0])
}

// issue is montar and emitir: both build and sign the note and keep the
// signed XML; emitir then sends it. emitir --xml sends again a note already
// signed, with the same key, instead of building another.
func issue(ctx context.Context, sub string, args []string, out io.Writer) error {
	flags := flag.NewFlagSet("nfe "+sub, flag.ContinueOnError)
	flags.SetOutput(out)
	pfxPath := flags.String("pfx", "", "arquivo .pfx do certificado A1 (obrigatório)")
	emitPath := flags.String("emitente", "emitente.json", "arquivo .json do emitente")
	notePath := flags.String("nota", "", "arquivo .json da nota (obrigatório)")
	serie := flags.Int("serie", 1, "série da nota")
	numero := flags.Int("numero", 0, "número da nota (obrigatório)")
	amb := flags.Int("amb", 2, "ambiente: 1 produção, 2 homologação")
	outDir := flags.String("out", "out", "pasta onde gravar os XMLs")
	xmlPath := new(string)
	if sub == "emitir" {
		xmlPath = flags.String("xml", "", "reenvia este XML assinado, out/<chave>-assinada.xml, sem montar outro")
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil // Parse already printed the options
		}
		return fmt.Errorf("nfe %s: %w", sub, err)
	}
	if *xmlPath != "" {
		var build []string
		flags.Visit(func(f *flag.Flag) {
			if f.Name != "pfx" && f.Name != "xml" {
				build = append(build, "--"+f.Name)
			}
		})
		if len(build) > 0 {
			return fmt.Errorf("--xml reenvia a nota já assinada; não use junto com %s", strings.Join(build, ", "))
		}
		if *pfxPath == "" {
			flags.Usage()
			return errors.New("--pfx é obrigatório")
		}
		return resend(ctx, *pfxPath, *xmlPath, out)
	}
	if *pfxPath == "" || *notePath == "" || *numero <= 0 {
		flags.Usage()
		return errors.New("--pfx, --nota e --numero são obrigatórios")
	}

	var emitter dfe.Emitter
	if err := readJSON(*emitPath, &emitter); err != nil {
		return err
	}
	var note dfe.NoteInput
	if err := readJSON(*notePath, &note); err != nil {
		return err
	}
	respTec, err := respTecFromEnv()
	if err != nil {
		return err
	}

	cert, err := loadCert(*pfxPath)
	if err != nil {
		return err
	}
	if err := checkExpiry(cert); err != nil {
		return err
	}
	if emitter.CNPJ != cert.CNPJ {
		return fmt.Errorf("o %s é de %s, mas o certificado é de %s", filepath.Base(*emitPath), emitter.CNPJ, cert.CNPJ)
	}

	cnf, err := dfe.RandomCNF(*numero)
	if err != nil {
		return err
	}
	built, err := dfe.Build(dfe.Issue{
		Env: dfe.Env(*amb), Emitter: emitter, Serie: *serie, Numero: *numero,
		CNF: cnf, At: time.Now(), Note: note, RespTec: respTec,
	})
	var problems dfe.Problems
	if errors.As(err, &problems) {
		for _, p := range problems {
			fmt.Fprintln(out, p)
		}
		return fmt.Errorf("a nota tem %d problema(s); nada foi gravado", len(problems))
	}
	if err != nil {
		return fmt.Errorf("montando a nota: %w", err)
	}
	signed, err := dfe.SignNFe(built, cert)
	if err != nil {
		return err
	}

	// The signed note is kept before anything is sent, so "consultar" can
	// settle a send that got no answer.
	name := filepath.Join(*outDir, built.Key+"-assinada.xml")
	if err := writePrivate(name, signed); err != nil {
		return err
	}
	fmt.Fprintf(out, "chave %s\n%s\n", built.Key, name)
	if sub == "montar" {
		return nil
	}

	client, err := keyClient(cert, *amb, built.Key)
	if err != nil {
		return err
	}
	return send(ctx, client, signed, built.Key, *pfxPath, name, out)
}

// resend sends again the note signed in signedName, kept by montar or
// emitir, without building another: same key, same cNF. The environment is
// the note's tpAmb and the authorizer the one of the UF in its key.
func resend(ctx context.Context, pfxPath, signedName string, out io.Writer) error {
	signed, err := os.ReadFile(signedName)
	if err != nil {
		return fmt.Errorf("lendo %s: %w", filepath.Base(signedName), err)
	}
	key, err := dfe.NoteKey(signed)
	if err != nil {
		return err
	}
	env, err := dfe.NoteEnv(signed)
	if err != nil {
		return err
	}
	cert, err := loadCert(pfxPath)
	if err != nil {
		return err
	}
	if err := checkExpiry(cert); err != nil {
		return err
	}
	if cnpj := key[6:20]; cnpj != cert.CNPJ {
		return fmt.Errorf("a nota é de %s, mas o certificado é de %s", cnpj, cert.CNPJ)
	}

	client, err := keyClient(cert, int(env), key)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "chave %s\n", key)
	return send(ctx, client, signed, key, pfxPath, signedName, out)
}

// checkExpiry refuses a certificate past its validity: SEFAZ would refuse
// the signature.
func checkExpiry(cert *dfe.Certificate) error {
	if time.Now().After(cert.NotAfter) {
		return fmt.Errorf("certificado vencido em %s", cert.NotAfter.Local().Format("02/01/2006"))
	}
	return nil
}

// sefazClient is the client for the authorizer of the IBGE code uf in the
// environment amb, and that authorizer.
func sefazClient(cert *dfe.Certificate, amb, uf int) (*dfe.Client, dfe.Authorizer, error) {
	a, err := authorizerFor(uf, dfe.Env(amb))
	if err != nil {
		return nil, dfe.Authorizer{}, fmt.Errorf("autorizador: uf[%d]: %w", uf, err)
	}
	roots, err := sefazRootsFn()
	if err != nil {
		return nil, dfe.Authorizer{}, fmt.Errorf("raízes da SEFAZ: %w", err)
	}
	client, err := dfe.NewClient(cert, dfe.Env(amb), dfe.WithRootCAs(roots), dfe.WithAuthorizer(a))
	if err != nil {
		return nil, dfe.Authorizer{}, fmt.Errorf("cliente da SEFAZ: %w", err)
	}
	return client, a, nil
}

// keyClient is sefazClient for the authorizer of the emitter's UF, the cUF
// of key.
func keyClient(cert *dfe.Certificate, amb int, key string) (*dfe.Client, error) {
	uf, err := dfe.KeyUF(key)
	if err != nil {
		return nil, err
	}
	client, _, err := sefazClient(cert, amb, uf)
	return client, err
}

// send authorizes the signed note and, while the lot is pending, asks for
// its result up to pendingTries times. pfxPath and signedName go in the
// commands the messages suggest.
func send(ctx context.Context, client *dfe.Client, signed []byte, key, pfxPath, signedName string, out io.Writer) error {
	r, err := client.Autorizar(ctx, signed)
	for i := 0; err == nil && r.Outcome == dfe.OutcomePending && i < pendingTries; i++ {
		if err = waitFn(ctx, pendingWait); err != nil {
			break
		}
		r, err = client.RetAutorizacao(ctx, signed, r.Recibo)
	}
	if err != nil {
		fmt.Fprintln(out, noAnswer(pfxPath, signedName))
		return fmt.Errorf("nota não autorizada: %w", err)
	}
	return report(r, key, pfxPath, signedName, false, out)
}

// consultarCmd is the full command that asks SEFAZ about the note in
// signedName, ready to copy.
func consultarCmd(pfxPath, signedName string) string {
	return fmt.Sprintf("folio nfe consultar --pfx %s --xml %s", pfxPath, signedName)
}

// noAnswer is the message for a send whose result is not known.
func noAnswer(pfxPath, signedName string) string {
	return "sem resposta da SEFAZ; antes de tentar de novo, consulte:\n  " + consultarCmd(pfxPath, signedName)
}

// report prints what the answer means and writes the -proc.xml of an
// authorized or denied note next to signedName. A cancelled note, which
// only a lookup finds, gets no -proc.xml. Everything but an authorized note, and
// the 217 of a lookup (information, not a failure), is an error. pfxPath and
// signedName go in the commands the messages suggest.
func report(r dfe.AuthResult, key, pfxPath, signedName string, lookup bool, out io.Writer) error {
	switch r.Outcome {
	case dfe.OutcomeAuthorized:
		fmt.Fprintf(out, "autorizada, protocolo %s\n", r.Protocol)
		return writeProc(r, key, pfxPath, signedName, "autorizada", out)
	case dfe.OutcomeNotFound:
		if !lookup {
			// Only a lookup can answer 217; from a send it is unexpected.
			fmt.Fprintf(out, "resposta inesperada da SEFAZ (%s): %s\n%s\n", r.CStat, r.Motivo, noAnswer(pfxPath, signedName))
			return errors.New("resposta inesperada da SEFAZ")
		}
		fmt.Fprintf(out, "a SEFAZ não conhece esta nota (%s): reenvie a mesma nota com\n  folio nfe emitir --pfx %s --xml %s\n", r.CStat, pfxPath, signedName)
		return nil
	case dfe.OutcomeDenied:
		// A denied note spends its number, and its -proc.xml is kept like an
		// authorized one's.
		serie, numero := keyNumber(key)
		fmt.Fprintf(out, "denegada (%s): %s\no número %s da série %s foi gasto e não pode ser usado de novo\n", r.CStat, r.Motivo, numero, serie)
		if err := writeProc(r, key, pfxPath, signedName, "denegada", out); err != nil {
			return err
		}
		return errors.New("nota denegada")
	case dfe.OutcomeCancelled:
		// The -proc.xml is not written: on disk it would pass for the one
		// of a note still valid.
		fmt.Fprintf(out, "cancelada (%s): %s\n", r.CStat, r.Motivo)
		return errors.New("nota cancelada")
	case dfe.OutcomeNumberUsed:
		return numberUsed(key, pfxPath, signedName, out)
	case dfe.OutcomeDuplicate:
		fmt.Fprintf(out, "nota já autorizada com esta chave (%s); para buscar o protocolo, consulte:\n  %s\n", r.CStat, consultarCmd(pfxPath, signedName))
		return errors.New("nota já autorizada com esta chave")
	case dfe.OutcomeUnavailable:
		fmt.Fprintf(out, "SEFAZ indisponível (%s): %s\n%s\n", r.CStat, r.Motivo, noAnswer(pfxPath, signedName))
		return errors.New("SEFAZ indisponível")
	case dfe.OutcomePending:
		fmt.Fprintln(out, noAnswer(pfxPath, signedName))
		return errors.New("lote ainda em processamento")
	}
	fmt.Fprintf(out, "rejeitada (%s): %s\n", r.CStat, r.Motivo)
	return errors.New("nota rejeitada")
}

// writeProc writes the -proc.xml of the note, authorized or denied as
// state says, next to signedName and prints its path. The outcome was
// already printed: when the write fails, the note keeps it, and a lookup
// writes the file again.
func writeProc(r dfe.AuthResult, key, pfxPath, signedName, state string, out io.Writer) error {
	proc := filepath.Join(filepath.Dir(signedName), key+"-proc.xml")
	if err := writePrivate(proc, r.ProcXML); err != nil {
		fmt.Fprintf(out, "a nota está %s, mas o -proc.xml não foi gravado; para recuperá-lo, consulte:\n  %s\n", state, consultarCmd(pfxPath, signedName))
		return err
	}
	fmt.Fprintln(out, proc)
	return nil
}

// numberUsed explains a 539: the series and number of key went with another
// key. Before a new number is chosen, the notes signed with the same series
// and number in the folder of signedName should be looked up, since one of
// them may be authorized.
func numberUsed(key, pfxPath, signedName string, out io.Writer) error {
	serie, numero := keyNumber(key)
	fmt.Fprintf(out, "número %s da série %s já usado com outra chave (539).\n", numero, serie)

	dir := filepath.Dir(signedName)
	files, err := filepath.Glob(filepath.Join(dir, "*-assinada.xml"))
	if err != nil {
		return fmt.Errorf("procurando a nota anterior em %s: %w", dir, err)
	}
	var found int
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			return fmt.Errorf("lendo %s: %w", filepath.Base(f), err)
		}
		other, err := dfe.NoteKey(data)
		if err != nil || other == key || other[22:34] != key[22:34] {
			continue // a file that is not a signed note is not the earlier note
		}
		found++
		fmt.Fprintf(out, "antes de trocar de número, consulte:\n  %s\n", consultarCmd(pfxPath, f))
	}
	if found == 0 {
		fmt.Fprintf(out, "não achei nota anterior com este número em %s; antes de trocar de número, confira se esta venda já não foi emitida por outro sistema\n", dir)
	}
	return errors.New("número já usado")
}

// keyNumber returns the series and the number in the access key, without
// the leading zeros.
func keyNumber(key string) (serie, numero string) {
	serie, numero = strings.TrimLeft(key[22:25], "0"), strings.TrimLeft(key[25:34], "0")
	if serie == "" {
		serie = "0" // series 0 is valid; the number starts at 1
	}
	return serie, numero
}

// consultar asks SEFAZ about a signed note kept by montar or emitir and, if
// it is authorized, writes its -proc.xml beside it. The environment is the
// note's tpAmb.
func consultar(ctx context.Context, args []string, out io.Writer) error {
	flags := flag.NewFlagSet("nfe consultar", flag.ContinueOnError)
	flags.SetOutput(out)
	pfxPath := flags.String("pfx", "", "arquivo .pfx do certificado A1 (obrigatório)")
	xmlPath := flags.String("xml", "", "XML assinado, out/<chave>-assinada.xml (obrigatório)")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil // Parse already printed the options
		}
		return fmt.Errorf("nfe consultar: %w", err)
	}
	if *pfxPath == "" || *xmlPath == "" {
		flags.Usage()
		return errors.New("--pfx e --xml são obrigatórios")
	}

	signed, err := os.ReadFile(*xmlPath)
	if err != nil {
		return fmt.Errorf("lendo %s: %w", filepath.Base(*xmlPath), err)
	}
	key, err := dfe.NoteKey(signed)
	if err != nil {
		return err
	}
	env, err := dfe.NoteEnv(signed)
	if err != nil {
		return err
	}
	cert, err := loadCert(*pfxPath)
	if err != nil {
		return err
	}
	client, err := keyClient(cert, int(env), key)
	if err != nil {
		return err
	}
	r, err := client.ConsultaProtocolo(ctx, signed, key)
	if err != nil {
		return fmt.Errorf("nfe consultar: %w", err)
	}
	return report(r, key, *pfxPath, *xmlPath, true, out)
}

// danfePDF draws the DANFE of the -proc.xml that emitir or consultar wrote.
// It needs neither the certificate nor SEFAZ, so it cannot know the note was
// cancelled: --cancelada says so and stamps the DANFE. Without --out the PDF goes
// beside the proc: <chave>-proc.xml gives <chave>.pdf.
func danfePDF(args []string, out io.Writer) error {
	flags := flag.NewFlagSet("nfe pdf", flag.ContinueOnError)
	flags.SetOutput(out)
	procPath := flags.String("proc", "", "XML autorizado, out/<chave>-proc.xml (obrigatório)")
	outPath := flags.String("out", "", "arquivo PDF a gravar (padrão: ao lado do --proc, <chave>.pdf)")
	cancelled := flags.Bool("cancelada", false, "desenha o DANFE com a marca CANCELADA, para a nota que foi cancelada depois de autorizada")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil // Parse already printed the options
		}
		return fmt.Errorf("nfe pdf: %w", err)
	}
	if *procPath == "" {
		flags.Usage()
		return errors.New("--proc é obrigatório")
	}

	proc, err := os.ReadFile(*procPath)
	if err != nil {
		return fmt.Errorf("lendo %s: %w", filepath.Base(*procPath), err)
	}
	mark := danfe.NoMark
	if *cancelled {
		mark = danfe.Cancelled
	}
	pdf, err := danfe.Render(proc, mark)
	if err != nil {
		return fmt.Errorf("%s não é o -proc.xml de uma nota autorizada: %w", filepath.Base(*procPath), err)
	}

	name := *outPath
	if name == "" {
		base := strings.TrimSuffix(filepath.Base(*procPath), ".xml")
		name = filepath.Join(filepath.Dir(*procPath), strings.TrimSuffix(base, "-proc")+".pdf")
	}
	if err := writePrivate(name, pdf); err != nil {
		return err
	}
	fmt.Fprintln(out, name)
	return nil
}

// writePrivate writes data to name, creating its folder if needed. Both are
// private to the user: a signed note, and the DANFE drawn from it, carry
// the client's data.
func writePrivate(name string, data []byte) error {
	dir := filepath.Dir(name)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("criando %s: %w", dir, err)
	}
	if err := os.WriteFile(name, data, 0o600); err != nil {
		return fmt.Errorf("gravando %s: %w", name, err)
	}
	return nil
}

// readJSON reads the file at path into v. A field v does not have is an
// error, so a misspelled key is not silently dropped, and so is anything
// after the JSON object.
func readJSON(path string, v any) error {
	name := filepath.Base(path)
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("lendo %s: %w", name, err)
	}
	defer f.Close() // read-only: a close error loses nothing

	dec := json.NewDecoder(f)
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("lendo %s: %w", name, err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return fmt.Errorf("lendo %s: dados depois do objeto JSON", name)
	}
	return nil
}
