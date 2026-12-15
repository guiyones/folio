# folio

Motor fiscal próprio, em Go, que fala direto com a SEFAZ e é servido como API.

Nesta primeira parte, o folio busca na SEFAZ (NFeDistribuicaoDFe) as notas emitidas contra o CNPJ de cada conta, faz a Ciência da Operação, guarda os XMLs e entrega as notas por uma API com cursor. Pela mesma API, emite NF-e (modelo 55) em fila, com a numeração reservada pelo folio. A NFC-e vem depois.

- Design: `docs/superpowers/specs/2026-10-23-folio-consulta-design.md`
- Plano: `docs/superpowers/plans/2026-10-23-folio-consulta.md`
- API: `internal/httpapi/openapi.yaml` (o contrato; o código em `internal/httpapi/gen` é gerado dele)

## Organização

| Pasta | O que tem |
| --- | --- |
| `dfe/` | a biblioteca do motor: certificado A1, mTLS, SOAP, NFeDistribuicaoDFe, leitura dos documentos, assinatura XML-DSig e o evento de Ciência. Não conhece banco nem HTTP de entrada. |
| `dfe/dfetest/` | certificado de teste e SEFAZ falsa com mTLS |
| `internal/account/` | contas, certificado cifrado e a trava da varredura |
| `internal/apiclient/` | clientes da API e as chaves |
| `internal/note/` | documentos recebidos, notas, eventos e o cursor de mudanças |
| `internal/scan/` | o laço de varredura e a Ciência automática |
| `internal/emit/` | emissão de NF-e: dados do emitente, numeração, a fila e o worker que envia à SEFAZ |
| `internal/httpapi/` | o contrato OpenAPI e os handlers |
| `internal/platform/` | banco (`db`) e cifra (`crypt`) |
| `cmd/folio/` | o binário: `serve`, `admin`, `consulta` e `sefaz` (status do serviço e consulta de cadastro) |

## Variáveis de ambiente

| Variável | Para quê |
| --- | --- |
| `FOLIO_DB_URL` | Postgres, por exemplo `postgres://postgres:postgres@localhost:5452/folio?sslmode=disable` |
| `FOLIO_CERT_KEY` | chave de 32 bytes em base64 que cifra os certificados. Gere com `openssl rand -base64 32` e guarde fora do banco. Perder a chave = perder os certificados guardados. |
| `FOLIO_CERT_KEY_ID` | nome da chave (padrão `k1`), para trocar de chave no futuro |
| `FOLIO_ADDR` | endereço da API (padrão `:8080`) |
| `FOLIO_SEFAZ_CA` | PEM com outras CAs para a SEFAZ. A raiz ICP-Brasil v10 já vem embutida no binário; a variável só acrescenta CAs a ela. Nunca desligue a verificação TLS. |
| `FOLIO_RESPTEC_CNPJ`, `FOLIO_RESPTEC_CONTATO`, `FOLIO_RESPTEC_EMAIL`, `FOLIO_RESPTEC_FONE` | responsável técnico que vai em toda NF-e (`infRespTec`): CNPJ, nome de contato, e-mail e telefone de quem mantém o sistema. Obrigatórias para `nfe montar` e para `serve` (sem elas, o `serve` só sobe com `--no-emit`). |
| `FOLIO_PFX_PASSWORD` | senha do certificado para `admin cert-upload`, `consulta` `sefaz` e `nfe`; sem ela, a senha é pedida no terminal. Nunca vai por argumento. |

## Uso

```sh
make dev-up                                   # Postgres em localhost:5452
export FOLIO_DB_URL=postgres://postgres:postgres@localhost:5452/folio?sslmode=disable
export FOLIO_CERT_KEY=$(openssl rand -base64 32)   # guarde este valor

go run ./cmd/folio admin migrate
go run ./cmd/folio admin client-create --name cadim             # imprime o ID do cliente
go run ./cmd/folio admin key-create --client <cliente>          # a chave aparece uma vez só
go run ./cmd/folio admin account-create --client <cliente> --name Franquia --cnpj 11222333000181 --uf 41 --env 2
go run ./cmd/folio admin cert-upload --account <conta> --pfx certificado.pfx

go run ./cmd/folio serve
curl -H "Authorization: Bearer fk_..." localhost:8080/v1/accounts/<conta>/notes
```

Para acompanhar as notas, guarde o `next_after` de cada página e passe como `after` na próxima. Uma nota volta a aparecer sempre que muda: quando o XML completo chega, quando é cancelada, quando a Ciência é feita.

### Prova de conceito sem banco

```sh
go run ./cmd/folio consulta --pfx certificado.pfx --uf 41 --amb 2
```

Consulta a SEFAZ uma vez, mostra os documentos e grava os XMLs em `out/`. No fim, diz o `--nsu` da próxima chamada e a partir de que horas ela pode rodar: depois de um 137, de um 656 ou do último documento, a SEFAZ pede 1 hora de espera. Em produção (`--amb 1`), rode com qualquer outra ferramenta que consulte o mesmo CNPJ pausada: duas consultas na mesma hora podem levar a SEFAZ a bloquear o CNPJ por consumo indevido (cStat 656).

### Status e cadastro na SEFAZ

```sh
go run ./cmd/folio sefaz status --pfx certificado.pfx --uf 41 --amb 2
go run ./cmd/folio sefaz cadastro --pfx certificado.pfx --emitente emitente.json
```

`status` pergunta ao autorizador da UF se o serviço está em operação (cStat 107). `cadastro` mostra as inscrições estaduais do CNPJ do certificado (ou de outro, com `--cnpj`). Com `--emitente`, grava os dados do emitente quando há exatamente uma IE habilitada; o arquivo nunca é sobrescrito. Nenhum dos dois emite nada fiscal.

### Montar uma NF-e sem enviar

```sh
go run ./cmd/folio nfe montar --pfx cert.pfx --emitente emitente.json --nota docs/exemplos/nota.json --serie 1 --numero 1 --amb 2
make conferir-nfe XML=out/<chave>-assinada.xml   # schema oficial + assinatura
```

Monta, assina e grava `out/<chave>-assinada.xml`; não envia à SEFAZ. Problemas da nota saem um por linha, sem gravar arquivo.

### Emitir, reenviar e consultar uma NF-e

```sh
go run ./cmd/folio nfe emitir --pfx cert.pfx --emitente emitente.json --nota docs/exemplos/nota.json --serie 1 --numero 1 --amb 2
go run ./cmd/folio nfe emitir --pfx cert.pfx --xml out/<chave>-assinada.xml      # reenvia a mesma nota
go run ./cmd/folio nfe consultar --pfx cert.pfx --xml out/<chave>-assinada.xml
```

`emitir` monta, assina, grava `out/<chave>-assinada.xml` antes de enviar e, se a nota for autorizada ou denegada, grava `out/<chave>-proc.xml` ao lado. A denegada gasta o número.

`emitir --xml` reenvia um XML já assinado, sem montar outro: a chave e o cNF são os mesmos, então a SEFAZ nunca vê duas notas diferentes com o mesmo número. O ambiente vem do `tpAmb` da nota e a UF, da chave; o certificado precisa ser do CNPJ da chave. Não aceita junto as opções de montar (`--nota`, `--emitente`, `--numero`, `--serie`, `--amb`, `--out`). Use quando `consultar` responder que a SEFAZ não conhece a nota (217).

`consultar` pergunta à SEFAZ pela nota assinada, no ambiente do `tpAmb` dela, e grava o `-proc.xml` se ela estiver autorizada ou denegada. Rode-o sempre que um envio ficar sem resposta, antes de tentar de novo.

### Gerar o DANFE de uma NF-e autorizada

```sh
go run ./cmd/folio nfe pdf --proc out/<chave>-proc.xml                # grava out/<chave>.pdf
go run ./cmd/folio nfe pdf --proc out/<chave>-proc.xml --cancelada    # com a marca CANCELADA
```

`pdf` desenha o DANFE a partir do `-proc.xml` que `emitir` ou `consultar` gravou; não usa o certificado nem fala com a SEFAZ. Sem `--out`, o PDF fica ao lado do proc, com o nome `<chave>.pdf`. Nota de homologação sai com a marca SEM VALOR FISCAL. O comando não sabe se a nota foi cancelada depois: para o DANFE de uma nota cancelada, passe `--cancelada`. Nota denegada não tem DANFE.

### Emitir pela API (homologação)

Preparação, uma vez só. `FOLIO_DB_URL`, `FOLIO_CERT_KEY` e os quatro `FOLIO_RESPTEC_*` precisam estar no `mise.local.toml`.

1. Suba o banco: `make dev-up`.
2. Em outro terminal, suba o folio: `go run ./cmd/folio serve`. Ele recusa subir sem os `FOLIO_RESPTEC_*`; `--no-emit` sobe sem enviar nada à SEFAZ (os pedidos ficam na fila).
3. Crie o cliente e a conta de homologação com a varredura desligada:
   ```sh
   go run ./cmd/folio admin client-create --name cadim
   go run ./cmd/folio admin account-create --client <cliente> --name "Homologação" --cnpj <CNPJ do certificado> --uf 41 --env 2 --consulta=false
   ```
4. Envie o certificado. Deixe `FOLIO_PFX_PASSWORD` vazia e digite a senha quando o terminal pedir; ela nunca vai por argumento:
   ```sh
   go run ./cmd/folio admin cert-upload --account <conta> --pfx <seu .pfx>
   ```
5. Grave o emitente e a numeração. O `emitente.json` sai de `go run ./cmd/folio sefaz cadastro --pfx <seu .pfx> --emitente emitente.json` (veja "Status e cadastro na SEFAZ") com `"crt": 0`, porque a SEFAZ não informa o regime; antes do `admin emitente`, troque por `1` (Simples Nacional) ou `4` (MEI), senão ele recusa o arquivo. O `sefaz cadastro` também avisa isso ao gravar. `--proximo` é o número da próxima NF-e da série; em homologação, use um número depois do último que você já emitiu com `nfe emitir`:
   ```sh
   go run ./cmd/folio admin emitente --account <conta> --emitente emitente.json --serie 1 --proximo <N>
   ```
6. Crie a chave da API (ela aparece uma vez só): `go run ./cmd/folio admin key-create --client <cliente>`.
7. Ponha no `mise.local.toml`, em `[env]`, `FOLIO_URL = "http://localhost:8080"` e `FOLIO_API_KEY = "<a chave>"`.
8. Emita:
   ```sh
   zarf/scripts/nfe.sh emitir <conta> docs/exemplos/nota.json pedido-1
   ```

`emitir` envia a nota e mostra cada mudança de situação por até 60 segundos. Os outros atalhos: `nfe.sh ver <conta> <nfe>`, `nfe.sh listar <conta>`, `nfe.sh xml <conta> <nfe>` e `nfe.sh pdf <conta> <nfe>`. Uma nota que parou depois de muitas tentativas (`stuck`) volta para a fila com `go run ./cmd/folio admin nfe-retry --nfe <nfe>`.

### Cancelar uma nota

Só nota `autorizada` pode ser cancelada, e o prazo quem confere é a SEFAZ. Pela API, `POST /v1/accounts/<conta>/nfe/<nfe>/cancelamento` com `{"justification": "..."}` (de 15 a 255 caracteres, sem quebra de linha) responde 202 e a nota passa a `cancelando`. O folio envia o evento de cancelamento em seguida:

- homologado pela SEFAZ, a nota fica `cancelada` e o PDF passa a sair com a marca CANCELADA (enquanto está em `cancelando`, o PDF sai sem a marca, porque a nota ainda vale). O comprovante é o XML do evento (procEventoNFe), em `GET /v1/accounts/<conta>/nfe/<nfe>/eventos/<evento>/xml`. O `/xml` da nota continua entregando o mesmo nfeProc da autorização, e o cabeçalho `X-Folio-Situacao` da resposta diz a situação atual da nota;
- recusado (fora do prazo, por exemplo), a nota volta a `autorizada` e o motivo fica no evento, em `GET /v1/accounts/<conta>/nfe/<nfe>/eventos`;
- sem resposta da SEFAZ, o folio tenta de novo sozinho, com espera crescente, e a nota continua em `cancelando`. Depois de 10 tentativas o evento para (`stuck` em `/eventos`) e volta para a fila com `go run ./cmd/folio admin nfe-retry --nfe <nfe>`.

Enquanto um cancelamento da conta espera a SEFAZ, as notas novas dessa conta ficam na fila: o folio fala com a SEFAZ uma coisa de cada vez por conta.

- Pedir o cancelamento de novo enquanto o primeiro está na fila responde 202 com a nota, sem criar outro pedido; vale a justificativa do primeiro. Nota já `cancelada` responde 409.
- Quando o cancelamento para depois das 10 tentativas, a nota passa a mostrar `cancel_stuck: true` (em `GET /nfe/<nfe>` e no cursor de `GET /nfe`), e volta a `false` depois do `nfe-retry`.
- Se a conta tem outra nota sendo enviada, o cancelamento espera a vez e o evento mostra em `message` "aguardando a nota N da série S terminar". Uma nota parada (`stuck`) não segura o cancelamento.

Pelo terminal:

```sh
zarf/scripts/nfe.sh cancelar <conta> <nfe> "Pedido emitido em duplicidade por engano"
zarf/scripts/nfe.sh eventos  <conta> <nfe>
zarf/scripts/nfe.sh evento-xml <conta> <nfe> <evento>
```

`cancelar` acompanha a nota por até 60 segundos, até ela ficar `cancelada` ou voltar a `autorizada` com o motivo da recusa. `eventos` lista os cancelamentos pedidos e o que a SEFAZ respondeu a cada um.

## Desenvolvimento

```sh
make dev-up     # Postgres em localhost:5452 (COMPOSE="podman compose" para usar o podman)
make generate   # regenera internal/httpapi/gen a partir do openapi.yaml
make test       # os testes de banco usam FOLIO_TEST_DB_URL, que o makefile define
make lint
```

Os testes de assinatura conferem o resultado com o `xmllint` e o `xmlsec1` quando eles estão instalados.
