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
	"time"

	"github.com/guiyones/folio/dfe"
)

// nfe builds and signs a note from the emitter and note files. It does not
// send anything to SEFAZ.
func nfe(_ context.Context, args []string, out io.Writer) error {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" {
		fmt.Fprintln(out, "uso: folio nfe montar --pfx arquivo.pfx --emitente emitente.json --nota nota.json --serie 1 --numero N [--amb 2] [--out out]")
		if len(args) == 0 {
			return errors.New("informe o subcomando: montar")
		}
		return nil
	}
	if args[0] != "montar" {
		return fmt.Errorf("subcomando %q desconhecido (use montar)", args[0])
	}

	flags := flag.NewFlagSet("nfe montar", flag.ContinueOnError)
	flags.SetOutput(out)
	pfxPath := flags.String("pfx", "", "arquivo .pfx do certificado A1 (obrigatório)")
	emitPath := flags.String("emitente", "emitente.json", "arquivo .json do emitente")
	notePath := flags.String("nota", "", "arquivo .json da nota (obrigatório)")
	serie := flags.Int("serie", 1, "série da nota")
	numero := flags.Int("numero", 0, "número da nota (obrigatório)")
	amb := flags.Int("amb", 2, "ambiente: 1 produção, 2 homologação")
	outDir := flags.String("out", "out", "pasta onde gravar o XML assinado")
	if err := flags.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil // Parse already printed the options
		}
		return fmt.Errorf("nfe montar: %w", err)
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
	respTec, err := dfe.RespTecFromEnv()
	if err != nil {
		return err
	}

	data, err := os.ReadFile(*pfxPath)
	if err != nil {
		return fmt.Errorf("lendo o certificado: %w", err)
	}
	pass, err := pfxPassword()
	if err != nil {
		return fmt.Errorf("senha do certificado: %w", err)
	}
	cert, err := dfe.LoadPFX(data, pass)
	if err != nil {
		return fmt.Errorf("abrindo %s: %w", *pfxPath, err)
	}
	if time.Now().After(cert.NotAfter) {
		return fmt.Errorf("certificado vencido em %s", cert.NotAfter.Local().Format("02/01/2006"))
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

	if err := os.MkdirAll(*outDir, 0o700); err != nil {
		return fmt.Errorf("criando %s: %w", *outDir, err)
	}
	name := filepath.Join(*outDir, built.Key+"-assinada.xml")
	if err := os.WriteFile(name, signed, 0o600); err != nil {
		return fmt.Errorf("gravando %s: %w", name, err)
	}
	fmt.Fprintf(out, "chave %s\n%s\n", built.Key, name)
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
