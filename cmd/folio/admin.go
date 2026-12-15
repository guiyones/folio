package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
	"uuid"

	"github.com/guiyones/folio/dfe"
	"github.com/guiyones/folio/internal/account"
	"github.com/guiyones/folio/internal/apiclient"
	"github.com/guiyones/folio/internal/emit"
	"github.com/guiyones/folio/internal/platform/crypt"
	"github.com/guiyones/folio/internal/platform/db"
)

const adminUsage = `uso: folio admin <comando> [opções]

comandos:
  migrate                                    atualiza o banco
  client-create  --name                      cria um cliente da API
  key-create     --client                    cria uma chave de API (mostrada uma vez só)
  key-revoke     --prefix                    revoga uma chave pelo começo dela
  account-create --client --name --cnpj --uf --env [--nsu] [--consulta=false]
                                             cria uma conta ligada ao cliente
  emitente       --account --emitente --serie --proximo [--consulta=false]
                                             grava os dados do emitente e a numeração
  account-link   --account --client          dá acesso à conta a outro cliente
  account-pause  --account                   pausa a varredura da conta
  account-resume --account                   retoma a varredura da conta
  cert-upload    --account --pfx             guarda o certificado (senha em FOLIO_PFX_PASSWORD ou no terminal)
  cert-delete    --account                   apaga o certificado da conta
  nfe-retry      --nfe                       devolve à fila uma NF-e parada (stuck), ou o cancelamento parado dela, com as tentativas zeradas

Todos leem FOLIO_DB_URL; cert-upload também lê FOLIO_CERT_KEY.
`

// admin runs one administration command. Clients, keys and accounts are only
// created here, never through the API. Writes to out are messages for the
// operator; when the terminal is gone there is no one left to tell, so their
// errors are not checked.
func admin(ctx context.Context, args []string, out io.Writer) error {
	if len(args) == 0 {
		fmt.Fprint(out, adminUsage)
		return errors.New("falta o comando")
	}
	cmd, args := args[0], args[1:]
	if cmd == "-h" || cmd == "--help" || cmd == "help" {
		fmt.Fprint(out, adminUsage)
		return nil
	}

	fs := flag.NewFlagSet("admin "+cmd, flag.ContinueOnError)
	fs.SetOutput(out)
	var (
		name      = fs.String("name", "", "nome")
		clientID  = fs.String("client", "", "ID do cliente da API")
		accountID = fs.String("account", "", "ID da conta")
		nfeID     = fs.String("nfe", "", "ID da NF-e emitida")
		prefix    = fs.String("prefix", "", "começo da chave, como mostrado ao criar")
		cnpj      = fs.String("cnpj", "", "CNPJ, só dígitos")
		uf        = fs.Int("uf", 41, "código IBGE da UF (41 = PR)")
		env       = fs.Int("env", 2, "ambiente: 1 produção, 2 homologação")
		nsu       = fs.Int64("nsu", 0, "NSU de partida")
		pfxPath   = fs.String("pfx", "", "arquivo .pfx")
		emitPath  = fs.String("emitente", "", "arquivo JSON com os dados do emitente")
		serie     = fs.Int("serie", 1, "série da NF-e")
		proximo   = fs.Int64("proximo", 0, "número da próxima NF-e")
		consulta  = fs.Bool("consulta", true, "a varredura de notas recebidas fica ligada")
	)
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil // Parse already printed the options
		}
		return err
	}

	url := os.Getenv("FOLIO_DB_URL")
	if url == "" {
		return errors.New("FOLIO_DB_URL não definida")
	}
	conn, err := db.Open(ctx, url)
	if err != nil {
		return err
	}
	defer conn.Close() // closing a pool at exit only fails on connections already gone

	now := time.Now().UTC()
	accounts := account.NewStore(conn)
	emitters := emit.NewStore(conn)
	clients := apiclient.NewStore(conn)

	switch cmd {
	case "migrate":
		if err := db.Migrate(ctx, conn); err != nil {
			return err
		}
		fmt.Fprintln(out, "banco atualizado")

	case "client-create":
		c, err := clients.Create(ctx, *name, now)
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "cliente %s criado: %s\n", c.Name, c.ID)

	case "key-create":
		id, err := parseID("--client", *clientID)
		if err != nil {
			return err
		}
		key, err := clients.CreateKey(ctx, id, now)
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "%s\n\nGuarde esta chave agora: ela não aparece de novo. Para revogar: --prefix %s\n", key, apiclient.Prefix(key))

	case "key-revoke":
		if err := clients.RevokeKey(ctx, strings.TrimSpace(*prefix), now); err != nil {
			return err
		}
		fmt.Fprintln(out, "chave revogada")

	case "account-create":
		id, err := parseID("--client", *clientID)
		if err != nil {
			return err
		}
		a, err := accounts.Create(ctx, account.NewAccount{
			Name:     *name,
			CNPJ:     *cnpj,
			UF:       *uf,
			Env:      dfe.Env(*env),
			StartNSU: *nsu,
			NoScan:   !*consulta,
			ClientID: id,
		}, now)
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "conta %s criada: %s\n", a.Name, a.ID)

	case "emitente":
		consultaSet := false
		fs.Visit(func(f *flag.Flag) { consultaSet = consultaSet || f.Name == "consulta" })
		return emitente(ctx, accounts, emitters, emitenteArgs{
			account: *accountID, path: *emitPath, serie: *serie, next: *proximo,
			scan: *consulta, scanSet: consultaSet,
		}, now, out)

	case "account-link":
		aid, err := parseID("--account", *accountID)
		if err != nil {
			return err
		}
		cid, err := parseID("--client", *clientID)
		if err != nil {
			return err
		}
		if err := accounts.LinkClient(ctx, aid, cid); err != nil {
			return err
		}
		fmt.Fprintln(out, "cliente ligado à conta")

	case "account-pause", "account-resume":
		id, err := parseID("--account", *accountID)
		if err != nil {
			return err
		}
		paused := cmd == "account-pause"
		if err := accounts.SetPaused(ctx, id, paused); err != nil {
			return err
		}
		if paused {
			fmt.Fprintln(out, "conta pausada")
		} else {
			fmt.Fprintln(out, "conta retomada")
		}

	case "cert-upload":
		return certUpload(ctx, accounts, *accountID, *pfxPath, now, out)

	case "cert-delete":
		id, err := parseID("--account", *accountID)
		if err != nil {
			return err
		}
		if err := accounts.DeleteCertificate(ctx, id); err != nil {
			return err
		}
		fmt.Fprintln(out, "certificado apagado; até um novo envio, a varredura da conta para, a API recusa NF-e nova e as da fila esperam")

	case "nfe-retry":
		id, err := parseID("--nfe", *nfeID)
		if err != nil {
			return err
		}
		switch err := emitters.Retry(ctx, id, now); {
		case errors.Is(err, emit.ErrNotStuck):
			return emit.ErrNotStuck // the operator reads only the message
		case err != nil:
			return err
		}
		fmt.Fprintln(out, "a nota, ou o cancelamento dela, volta para a fila; a próxima tentativa sai em até 5 segundos")

	default:
		fmt.Fprint(out, adminUsage)
		return fmt.Errorf("comando %q desconhecido", cmd)
	}

	return nil
}

type emitenteArgs struct {
	account, path string
	serie         int
	next          int64
	scan, scanSet bool
}

func emitente(ctx context.Context, accounts *account.Store, emitters *emit.Store, args emitenteArgs, now time.Time, out io.Writer) error {
	id, err := parseID("--account", args.account)
	if err != nil {
		return err
	}
	if args.path == "" {
		return errors.New("--emitente é obrigatório")
	}
	if err := dfe.CheckSerie(args.serie); err != nil {
		return fmt.Errorf("--serie: %w", err)
	}
	if args.next < 1 {
		return errors.New("--proximo é obrigatório e começa em 1")
	}
	if args.next > emit.MaxNumber {
		return fmt.Errorf("--proximo vai de 1 a %d", emit.MaxNumber)
	}

	raw, err := os.ReadFile(args.path)
	if err != nil {
		return fmt.Errorf("lendo o emitente: %w", err)
	}
	var d dfe.Emitter
	if err := json.Unmarshal(raw, &d); err != nil {
		return fmt.Errorf("emitente %s não é um JSON válido: %w", args.path, err)
	}

	a, err := accounts.ByID(ctx, id)
	if err != nil {
		return err
	}
	put := func() error { return emitters.PutEmitter(ctx, a, d, args.serie, args.next, now) }
	if args.scanSet {
		put = func() error { return emitters.PutEmitterAndScan(ctx, a, d, args.serie, args.next, args.scan, now) }
	}
	if err := put(); err != nil {
		// A refused numbering is the operator's to fix: only the reason.
		var inFlight *emit.NoteInFlightError
		var used *emit.NumberUsedError
		switch {
		case errors.As(err, &inFlight):
			return inFlight
		case errors.As(err, &used):
			return used
		}
		return err
	}
	fmt.Fprintf(out, "emitente gravado: série %d, próximo número %d\n", args.serie, args.next)
	return nil
}

func certUpload(ctx context.Context, accounts *account.Store, accountID, pfxPath string, now time.Time, out io.Writer) error {
	id, err := parseID("--account", accountID)
	if err != nil {
		return err
	}
	if pfxPath == "" {
		return errors.New("--pfx é obrigatório")
	}

	box, err := crypt.FromEnv()
	if err != nil {
		return err
	}
	a, err := accounts.ByID(ctx, id)
	if err != nil {
		return err
	}
	data, pass, err := readPFX(pfxPath)
	if err != nil {
		return err
	}

	sc, err := account.UploadCertificate(ctx, accounts, box, a, data, pass, now)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "certificado de %s (%s) guardado, válido até %s\n", sc.Holder, sc.CNPJ, sc.NotAfter.Format("02/01/2006"))
	return nil
}

func parseID(flagName, s string) (uuid.UUID, error) {
	if s == "" {
		return uuid.Nil(), fmt.Errorf("%s é obrigatório", flagName)
	}
	id, err := uuid.Parse(s)
	if err != nil {
		return uuid.Nil(), fmt.Errorf("%s %q não é um ID válido", flagName, s)
	}
	return id, nil
}
