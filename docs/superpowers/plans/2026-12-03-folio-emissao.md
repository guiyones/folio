# folio, parte 3, emissão de NF-e: plano de implementação

> **Para agentes:** SUB-SKILL OBRIGATÓRIA: use superpowers:subagent-driven-development (recomendado) ou superpowers:executing-plans para implementar este plano tarefa por tarefa. Os passos usam checkbox (`- [ ]`) para acompanhamento.
>
> **Como o dono trabalha:** a execução é por subagentes. O plano tem 7 etapas, e cada uma termina num roteiro de teste que o dono roda. Ao fim de cada etapa: `revisar-antes-do-pr etapa <commit do começo da etapa>`, cartões de estudo e espera pelo teste dele. A etapa seguinte só começa quando ele disser que a atual está como quer. Tudo o que ficar para depois vai para `docs/pendencias.md`.

**Objetivo:** o folio emite NF-e modelo 55 na SEFAZ-PR (MEI e Simples sem destaque de ICMS, para empresa com IE no PR), entrega o XML e o DANFE em PDF pela API e cancela.

**Arquitetura:**
- **`dfe/`** continua sendo a biblioteca pura (sem banco e sem folio). Ganha:
  - os endereços do autorizador do PR e as raízes ICP-Brasil;
  - status do serviço, consulta de cadastro, autorização, retorno e consulta de protocolo;
  - a montagem da nota: entrada, validação, conta e XML;
  - a chave de acesso;
  - o evento de cancelamento.
- **`internal/emit`** é o novo assunto, a nota emitida:
  - o emitente da conta (dados, série, próximo número, bloqueio);
  - a tabela das notas, com idempotência e cursor;
  - o worker, com reserva de número, tentativas, verificação e cancelamento.
- **`internal/platform/pdf`** é um gerador de PDF mínimo e próprio: retângulos, linhas, texto em Helvetica e Helvetica-Bold.
- **`internal/danfe`** lê o `nfeProc` e desenha o DANFE retrato sobre o `pdf`, com o código de barras CODE-128C.
- **`cmd/folio`** ganha:
  - o modo `sefaz` (`status`, `cadastro`);
  - o modo `nfe` (`montar`, `emitir`, `consultar`), que funcionam sem banco;
  - no `admin`, os comandos `emitente` e `nfe-retry`.
- **`zarf/scripts/nfe.sh`:** atalhos de terminal para o dono testar a API sem montar `curl` à mão.

```
folio/
├── cmd/folio/        + sefaz.go, nfe.go (admin.go e serve.go mudam)
├── dfe/              + authorizer.go, roots.go, status.go, cadastro.go,
│                       key.go, decimal.go, nfe_input.go, nfe_validate.go,
│                       nfe_calc.go, nfe_xml.go, autorizacao.go, protocolo.go,
│                       cancel.go; testdata/schemas/ (XSD oficiais)
├── docs/exemplos/    emitente.json, nota.json, nota-longa.json, nota-ncm-invalido.json
├── internal/
│   ├── emit/         emit.go, emitter.go, store.go, worker.go
│   ├── danfe/        parse.go, code128.go, danfe.go
│   └── platform/pdf/ pdf.go, fonts.go, winansi.go
└── zarf/scripts/     nfe.sh
```

**Tecnologias:** as da Parte 1, sem dependência nova. O PDF e o código de barras são próprios. `compress/zlib` (stdlib) comprime o conteúdo do PDF. No desenvolvimento, os testes usam xmllint, xmlsec1, qpdf e pdftotext, que já estão instalados na máquina do dono. Cada teste pula com `t.Skip` se a ferramenta faltar, como o `c14n_test.go` já faz.

**Spec:** `docs/superpowers/specs/2026-12-03-folio-emissao-design.md`. A spec da Parte 1 continua valendo.

## Restrições globais

- Todas as da Parte 1 continuam:
  - erro sempre embrulhado (`%w`), e nenhum `_ =` sem comentário;
  - segredo nunca em log, resposta, argumento ou commit;
  - nada de `InsecureSkipVerify`;
  - `CAST` em vez de `::`;
  - UUID por `uuid.NewV7()`;
  - API pelo `openapi.yaml` primeiro, depois `make generate`, depois o handler;
  - conta de outro cliente responde 404.
- `CGO_ENABLED=0`, imagem `scratch`. Nenhuma ferramenta externa em produção.
- Escopo de tributação: CRT 1 ou 4; CSOSN 102, 103, 300, 400 ou 500; PIS e COFINS com CST 04, 05, 06, 07, 08, 09, 49 ou 99, sempre com valores zerados. Qualquer outro código volta 422 com "ainda não suportado".
- Destinatário sempre com CNPJ, IE (`indIEDest` 1), na mesma UF do emitente (`idDest` 1), e `indFinal` 0. `finNFe` 1, `tpNF` 1, `tpEmis` 1, `mod` 55.
- Em homologação (tpAmb 2), o `xNome` do destinatário vira `NF-E EMITIDA EM AMBIENTE DE HOMOLOGACAO - SEM VALOR FISCAL`.
- Dinheiro em centavos (`int64`). Quantidade com 4 casas e valor unitário com até 4 casas, os dois como `dfe.Decimal`. Arredondamento meio para cima.
- O número da nota só é reservado pelo worker na hora do envio. Só avança com autorização (100, 150) ou denegação (110, 301, 302, 303).
- Nenhuma transação fica aberta enquanto o folio fala com a SEFAZ (a mesma regra da varredura).
- O `infRespTec` vem das variáveis `FOLIO_RESPTEC_CNPJ`, `FOLIO_RESPTEC_CONTATO`, `FOLIO_RESPTEC_EMAIL` e `FOLIO_RESPTEC_FONE`, que ficam no `mise.local.toml`, fora do git. Sem elas, `serve`, `nfe montar` e `nfe emitir` recusam com uma mensagem clara.
- A senha do certificado é lida só por `pfxPassword()` (variável `FOLIO_PFX_PASSWORD` ou terminal). O dono digita no próprio terminal: nenhum passo do plano pede a senha ao Claude.

## Pontos de atenção na revisão

1. **Timeout depois do envio vira nota em dobro.** Qualquer erro de transporte na autorização leva à consulta do protocolo pela mesma chave antes de reenviar. Isso é mais conservador que a spec, que reenviava direto quando o erro vinha antes do envio: em Go não dá para saber com segurança se a requisição chegou. Testes na Tarefa 12: o timeout é seguido de 100 na consulta (grava sem reenviar) e o timeout é seguido de 217 (reenvia com a mesma chave).
2. **Desconto rateado maior que o item.** Um desconto no total, rateado, pode passar do `vProd` de um item pequeno, e a SEFAZ rejeita. O `Validate` recusa com a mensagem "desconto maior que o valor do item N". Teste na Tarefa 5.
3. **Duas instâncias do worker na mesma conta.** As duas não podem pegar números iguais nem mandar duas notas da conta ao mesmo tempo. Teste na Tarefa 11: dois `Claim` concorrentes, e só um recebe nota.
4. **Mesma `Idempotency-Key` com corpo diferente.** A resposta é 409, e a nota original não muda. Com o mesmo corpo, volta a mesma nota. Testes na Tarefa 13.
5. **Nota longa no PDF.** A nota mensal pode passar de uma página. O DANFE quebra em folhas ("FOLHA 1/2") e repete o cabeçalho, e nenhum item some. Teste na Tarefa 15: 60 itens dão 2 ou mais páginas, e o pdftotext acha os 60 códigos.

---

## Etapa 1: falar com a SEFAZ-PR

### Tarefa 1: endereços do PR, raízes ICP-Brasil, status e cadastro em `dfe`

**Arquivos:**
- Criar: `dfe/authorizer.go`, `dfe/roots.go`, `dfe/icpbrasil/raiz-v10.pem`, `dfe/status.go`, `dfe/cadastro.go`
- Modificar: `dfe/client.go` (opção `WithAuthorizer`, campo `auth` no `Client`)
- Testar: `dfe/authorizer_test.go`, `dfe/roots_test.go`, `dfe/status_test.go`, `dfe/cadastro_test.go`

**Interfaces:**
- Produz:
  ```go
  type Authorizer struct {
      UF                                                    int
      Autorizacao, RetAutorizacao, ConsultaProtocolo        string
      StatusServico, RecepcaoEvento, ConsultaCadastro       string
  }
  var ErrUFNotSupported = errors.New("UF ainda não suportada na emissão")
  func AuthorizerFor(uf int, env Env) (Authorizer, error)
  func WithAuthorizer(a Authorizer) Option
  func ICPBrasilRoots() (*x509.CertPool, error) // raízes do sistema + ICP-Brasil v10 embutida
  type StatusResult struct { CStat, Motivo string; At time.Time; AvgSeconds int }
  func (c *Client) StatusServico(ctx context.Context) (StatusResult, error)
  type Cadastro struct {
      CNPJ, IE, Name, Fantasy, Situation string // Situation: "1" habilitado, "0" não habilitado
      Street, Number, Complement, District, CityName, CEP string
      CityCode int
  }
  type CadastroResult struct { CStat, Motivo string; Found []Cadastro }
  func (c *Client) ConsultaCadastro(ctx context.Context, cnpj string) (CadastroResult, error)
  var ErrNoAuthorizer = errors.New("cliente sem endereços do autorizador (use WithAuthorizer)")
  ```
  A UF do `Authorizer` vai no `cUF` das mensagens. Os métodos do autorizador devolvem `ErrNoAuthorizer` quando o `Client` foi criado sem `WithAuthorizer`.

- [ ] **Passo 1: escrever os testes que falham**
  - `TestAuthorizerForPR`: `AuthorizerFor(41, Homologation)` devolve `Autorizacao == "https://homologacao.nfe.sefa.pr.gov.br/nfe/NFeAutorizacao4"`, e `AuthorizerFor(41, Production).Autorizacao == "https://nfe.sefa.pr.gov.br/nfe/NFeAutorizacao4"`. Os outros 5 serviços seguem o mesmo molde: `/nfe/NFeRetAutorizacao4`, `/nfe/NFeConsultaProtocolo4`, `/nfe/NFeStatusServico4`, `/nfe/NFeRecepcaoEvento4` e `/nfe/CadConsultaCadastro4`.
  - `TestAuthorizerForOtherUF`: `AuthorizerFor(35, Homologation)` dá `errors.Is(err, ErrUFNotSupported)`.
  - `TestICPBrasilRootsHasV10`: como não dá para gerar uma cadeia de teste assinada pela v10, o teste lê o PEM embutido, confere que o `Subject.CommonName == "Autoridade Certificadora Raiz Brasileira v10"` e que o SHA-256 do DER é igual à constante `icpV10SHA256`, copiada do site do ITI no passo 3.
  - `TestStatusServico` (com `dfetest.NewServer`): a SEFAZ falsa devolve `retConsStatServ` com `cStat` 107, `xMotivo` "Servico em Operacao", `dhRecbto` e `tMed` 1. O resultado tem `CStat == "107"` e `AvgSeconds == 1`. A requisição enviada tem a action `http://www.portalfiscal.inf.br/nfe/wsdl/NFeStatusServico4/nfeStatusServicoNF` e um `consStatServ` com `tpAmb` 2, `cUF` 41 e `xServ` STATUS.
  - `TestConsultaCadastro`: devolve um `retConsCad` com `cStat` 111, um `infCad` com IE `1234567890`, `cSit` 1, `xNome` e um `ender` completo (com `cMun` 4106902). O resultado tem um `Cadastro` com esses campos. A requisição tem a action `http://www.portalfiscal.inf.br/nfe/wsdl/CadConsultaCadastro4/consultaCadastro` e um `ConsCad` versão `2.00` com `xServ` CONS-CAD, `UF` PR e `CNPJ`.
  - `TestConsultaCadastroNotFound`: `cStat` 259 vira `CadastroResult{CStat: "259"}` sem erro e com `Found` vazio.
  - `TestAuthorizerMissing`: um `Client` sem `WithAuthorizer` chamando `StatusServico` dá `ErrNoAuthorizer`.

- [ ] **Passo 2: rodar e ver falhar.** `go test ./dfe/ -run 'Authorizer|ICPBrasil|StatusServico|ConsultaCadastro'`. Esperado: FALHA de compilação (símbolos não definidos).

- [ ] **Passo 3: baixar a raiz ICP-Brasil v10.** Baixe de `https://acraiz.icpbrasil.gov.br/credenciadas/RAIZ/ICP-Brasilv10.crt` e converta para PEM em `dfe/icpbrasil/raiz-v10.pem`. Compare o SHA-256 com o publicado pelo ITI e grave o valor em `icpV10SHA256` (em `roots.go`). Se não bater, pare e avise o dono. O motivo: os servidores `homologacao.nfe.sefa.pr.gov.br` e `nfe.sefa.pr.gov.br` usam a cadeia `AC SOLUTI SSL EV G4 → Raiz Brasileira v10`, que não está nas raízes do sistema (conferido com `openssl s_client` em 2026-12-03).

- [ ] **Passo 4: implementar.**
  - `ICPBrasilRoots` faz `x509.SystemCertPool()` mais o PEM embutido por `//go:embed`. Na imagem `scratch`, o sistema tem só o `ca-certificates.crt` copiado, o que basta.
  - As mensagens seguem o molde do `Ciencia`: `nfeDadosMsg` com o namespace do WSDL de cada serviço, e `c.call`.
  - Confira as actions e os namespaces nos WSDLs da SEFAZ-PR (`<endereço>?wsdl`). Se divergirem do plano, vale o WSDL: anote a diferença no registro de execução.

- [ ] **Passo 5: rodar e ver passar.** `go test ./dfe/`. Esperado: PASS, com os testes antigos também verdes.

- [ ] **Passo 6: commit.** `git commit -m "dfe: autorizador do PR, raízes ICP-Brasil, status e cadastro"`

### Tarefa 2: modo `folio sefaz`

**Arquivos:**
- Criar: `cmd/folio/sefaz.go`, `cmd/folio/sefaz_test.go`
- Modificar: `cmd/folio/main.go` (modo `sefaz` no `usage` e no `switch`), `cmd/folio/secrets.go` (`sefazRoots` passa a partir de `dfe.ICPBrasilRoots()` e acrescenta `FOLIO_SEFAZ_CA` se houver)

**Interfaces:**
- Consome: Tarefa 1.
- Produz: `func sefaz(ctx context.Context, args []string, out io.Writer) error`, com os subcomandos:
  - `status --pfx --uf 41 --amb 2`;
  - `cadastro --pfx --uf 41 --amb 2 --cnpj <padrão: o do certificado> [--emitente arquivo.json]`.

  O `--emitente` grava um `emitente.json` no formato `dfe.Emitter` da Tarefa 4, com o que a SEFAZ devolveu. CRT, nome fantasia e telefone ficam vazios para o dono preencher. Esta tarefa grava o arquivo com uma struct local de mesmo JSON, e a Tarefa 4 troca pela `dfe.Emitter`.

- [ ] **Passo 1: testes que falham** (com `dfetest.NewServer` e o certificado de `dfetest.NewCert`; os endereços entram por uma variável de pacote de teste, do mesmo jeito que o `consulta_test.go` já faz).
  - `TestSefazStatusPrints`: a saída contém `cStat 107: Servico em Operacao`.
  - `TestSefazCadastroPrintsIE`: a saída contém `IE 1234567890` e `situação: habilitado`.
  - `TestSefazCadastroWritesEmitente`: o arquivo gravado tem `"ie": "1234567890"`, `"city_code": 4106902` e permissão `0600`.
  - `TestSefazNoPfx`: sem `--pfx`, erro `--pfx é obrigatório`.
- [ ] **Passo 2: rodar e ver falhar.** `go test ./cmd/folio/ -run Sefaz`. Esperado: FALHA.
- [ ] **Passo 3: implementar** no molde do `consulta.go`: abrir o PFX, ler a senha com `pfxPassword()`, `dfe.NewClient(cert, env, dfe.WithRootCAs(roots), dfe.WithAuthorizer(a))`.
- [ ] **Passo 4: rodar e ver passar.** `go test ./cmd/folio/`. Esperado: PASS.
- [ ] **Passo 5: commit.** `git commit -m "folio sefaz: status do serviço e consulta de cadastro"`

**Roteiro de teste da Etapa 1** (o dono roda na pasta `~/Projects/folio`, digitando a senha quando pedida):
1. Rode `go run ./cmd/folio sefaz status --pfx <seu .pfx> --amb 2`.
   Esperado: aparece `cStat 107: Servico em Operacao`.
2. Rode `go run ./cmd/folio sefaz cadastro --pfx <seu .pfx> --amb 1 --emitente emitente.json`. A consulta de cadastro em produção não gera nada fiscal.
   Esperado: aparecem a sua razão social, a sua IE e `situação: habilitado`, e o arquivo `emitente.json` é criado com o seu endereço.
3. Rode o passo 1 de novo, digitando a senha errada.
   Esperado: uma mensagem dizendo que a senha não abre o certificado, sem mostrar a senha.
4. Controle: rode `go run ./cmd/folio consulta --pfx <seu .pfx> --amb 2`.
   Esperado: continua respondendo como antes (137, nenhum documento).

---

## Etapa 2: montar e assinar uma nota, sem enviar

### Tarefa 3: chave de acesso e números decimais

**Arquivos:**
- Criar: `dfe/key.go`, `dfe/decimal.go`
- Testar: `dfe/key_test.go`, `dfe/decimal_test.go`

**Interfaces:**
- Produz:
  ```go
  type KeyParts struct { UF int; At time.Time; CNPJ string; Serie, Numero, CNF int }
  func AccessKey(p KeyParts) (string, error) // 44 dígitos, com o DV no fim
  func RandomCNF(numero int) (int, error)     // 8 dígitos, de crypto/rand, nunca igual ao número
  type Decimal struct { units int64; scale uint8 } // valor = units / 10^scale
  func ParseDecimal(s string, maxScale uint8) (Decimal, error) // "2.5" e "2,5" recusado; até maxScale casas
  func (d Decimal) String(scale uint8) string                  // "2.5000" com scale 4
  func MulCents(q, unit Decimal) (int64, error)                // q × unit em centavos, meio para cima, com math/big
  func FormatCents(c int64) string                             // 1234 → "12.34"
  ```
  A chave tem `cUF(2) AAMM(4) CNPJ(14) mod(2)=55 serie(3) nNF(9) tpEmis(1)=1 cNF(8) cDV(1)`. O DV é módulo 11 com pesos de 2 a 9, da direita para a esquerda. Resto 0 ou 1 dá DV 0.

- [ ] **Passo 1: testes que falham.**
  - `TestAccessKeyKnown`: a chave de `dfe/testdata/procNFe.xml` (sintética, da Parte 1) é recalculada pelas partes lidas do próprio XML e bate com o atributo `Id`, sem o prefixo `NFe`.
  - `TestAccessKeyDV`: uma tabela com 3 chaves de 43 dígitos e o DV esperado, incluindo um caso de resto 0 ou 1 que dá DV 0.
  - `TestAccessKeyRejects`: CNPJ com 13 dígitos, série acima de 999 e número acima de 999999999 dão erro.
  - `TestRandomCNF`: 1000 chamadas, todas com 8 dígitos e nenhuma igual ao número passado.
  - `TestMulCents`: `2.5000 × 10.0000` dá 2500; `3 × 0.3333` dá 100 (0,9999 arredonda para 1,00); `0.0050 × 1` dá 1 (meio para cima); `999999.9999 × 999999.9999` não estoura.
  - `TestParseDecimal`: `"1.23456"` com `maxScale` 4 dá erro "mais de 4 casas"; `"-1"` dá erro; `"1,5"` dá erro.
- [ ] **Passo 2: rodar e ver falhar.** `go test ./dfe/ -run 'AccessKey|RandomCNF|Decimal|MulCents'`.
- [ ] **Passo 3: implementar.**
- [ ] **Passo 4: rodar e ver passar.**
- [ ] **Passo 5: commit.** `git commit -m "dfe: chave de acesso e decimais"`

### Tarefa 4: entrada da nota e validação

**Arquivos:**
- Criar: `dfe/nfe_input.go`, `dfe/nfe_validate.go`, `docs/exemplos/emitente.json`, `docs/exemplos/nota.json`
- Testar: `dfe/nfe_validate_test.go`

**Interfaces:**
- Produz os tipos de entrada, com tags JSON em snake_case (o mesmo nome que a API vai usar na Tarefa 13):
  ```go
  type Address struct { Street, Number, Complement, District string; CityCode int; CityName, UF, CEP, Phone string }
  type Emitter struct { CNPJ, Name, Fantasy, IE string; CRT int; Address Address }
  type Recipient struct { CNPJ, Name, IE, Email string; Address Address }
  type Item struct {
      Code, Description, GTIN, NCM, CEST, CFOP, Unit string
      Qty, UnitPrice Decimal                  // JSON como string: "2.0000"
      DiscountCents, FreightCents, InsuranceCents, OtherCents int64
      Origin int; CSOSN, PISCST, COFINSCST string
  }
  type Transport struct { Mode int /* modFrete */; CarrierCNPJ, CarrierName string; Volumes int }
  type Payment struct { Kind string /* tPag */; Description string; AmountCents int64; Term int /* indPag 0 ou 1 */ }
  type Note struct {   // o que o cliente manda
      NatOp string; Presence int /* indPres */
      Recipient Recipient; Items []Item
      DiscountCents, FreightCents, InsuranceCents, OtherCents int64 // no total, rateados
      Transport Transport; Payments []Payment; Extra string /* infCpl */
  }
  type RespTec struct { CNPJ, Contact, Email, Phone string }
  type Issue struct {  // a nota completa para montar
      Env Env; Emitter Emitter; Serie, Numero, CNF int; At time.Time
      Note Note; RespTec RespTec
  }
  type Problems []string                 // mensagens em português
  func (p Problems) Error() string
  func Validate(n Note, e Emitter) Problems // nil quando está tudo certo
  func RespTecFromEnv() (RespTec, error)
  ```
  O `Decimal` ganha `MarshalJSON` e `UnmarshalJSON` como string.

- [ ] **Passo 1: testes que falham.** Um teste por regra, cada um conferindo que a mensagem certa aparece nos `Problems`. A nota de partida é `docs/exemplos/nota.json`, que tem de passar sem nenhum problema (`TestValidateExampleOK`).

  | Teste | Entrada | Mensagem contém |
  |---|---|---|
  | `TestValidateRecipientCNPJ` | CNPJ com DV errado | `CNPJ do destinatário inválido` |
  | `TestValidateRecipientNoIE` | IE vazia | `destinatário sem IE: venda a não contribuinte ainda não suportada` |
  | `TestValidateOtherUF` | UF do destinatário "SC" com emitente "PR" | `venda para outra UF ainda não suportada` |
  | `TestValidateCSOSN` | CSOSN "101" | `CSOSN 101 ainda não suportado` |
  | `TestValidatePISCST` | PIS CST "01" | `CST de PIS 01 ainda não suportado` |
  | `TestValidateCRT` | emitente CRT 3 | `regime normal (CRT 3) ainda não suportado` |
  | `TestValidateNCM` | NCM "1234" | `item 1: NCM precisa ter 8 dígitos` |
  | `TestValidateCityCode` | `CityCode` 123 | `código IBGE do município do destinatário precisa ter 7 dígitos` |
  | `TestValidateNoItems` | sem itens | `a nota precisa de pelo menos um item` |
  | `TestValidateTooManyItems` | 991 itens | `no máximo 990 itens` |
  | `TestValidatePaymentShort` | pagamentos menores que o total | `pagamentos (R$ 10.00) menores que o total da nota (R$ 12.50)` |
  | `TestValidateNoPaymentKind` | `tPag` 90 junto com outro | `"90" (sem pagamento) não pode vir com outra forma` |
  | `TestValidateXPag` | `tPag` 99 sem descrição | `forma de pagamento 99 precisa de descrição` |
  | `TestValidateCFOP` | CFOP "6102" | `item 1: CFOP 6102 é interestadual` |
  | `TestValidateAllAtOnce` | 3 erros juntos | os 3 aparecem, na ordem dos campos |

  A conta do total usada na mensagem do pagamento vem da Tarefa 5. Até lá, `TestValidatePaymentShort` fica marcado com `t.Skip("depende da Tarefa 5")`, e a Tarefa 5 tira o `Skip`.
- [ ] **Passo 2: rodar e ver falhar.**
- [ ] **Passo 3: implementar `Validate`** e os dois arquivos de exemplo. Os exemplos são sintéticos: emitente com o CNPJ de teste `11222333000181`, destinatário `45723174000110`, e 3 itens com CSOSN 102 e PIS/COFINS 99.
- [ ] **Passo 4: rodar e ver passar.**
- [ ] **Passo 5: commit.** `git commit -m "dfe: entrada da nota e validação"`

### Tarefa 5: a conta (rateio e totais)

**Arquivos:**
- Criar: `dfe/nfe_calc.go`
- Testar: `dfe/nfe_calc_test.go`

**Interfaces:**
- Produz:
  ```go
  type ItemValues struct { ProdCents, DiscountCents, FreightCents, InsuranceCents, OtherCents int64 }
  type Totals struct { ProdCents, DiscountCents, FreightCents, InsuranceCents, OtherCents, NFCents, ChangeCents int64 }
  func Compute(n Note) ([]ItemValues, Totals, error)
  ```
  Algoritmo (não sai só da assinatura):
  - `ProdCents` do item = `MulCents(Qty, UnitPrice)`.
  - Para cada valor informado no total (desconto, frete, seguro, outras), item i, exceto o último: `floor(total × ProdCents_i / ΣProdCents)`. O último recebe `total − soma dos outros`. Depois, soma o valor por item que o cliente já tenha mandado.
  - `NFCents = ΣProd − ΣDesc + ΣFrete + ΣSeg + ΣOutro`.
  - `ChangeCents = ΣPagamentos − NFCents` quando positivo. Com `tPag` 90, não há troco nem conferência.
  - O `Validate` passa a chamar o `Compute` e transforma em `Problems`: o desconto de um item maior que o `ProdCents` dele (`desconto maior que o valor do item N`) e os pagamentos menores que o total.

- [ ] **Passo 1: testes que falham.**
  - `TestComputeSimple`: 2 itens (`2 × 10.00` e `1 × 5.50`) dão `ProdCents` 2550 e `NFCents` 2550.
  - `TestComputeRateioRemainder`: desconto de 100 centavos em 3 itens de 1000 cada dá 33, 33 e 34, e a soma é 100.
  - `TestComputeRateioProportional`: frete de 1000 em itens de 3000 e 1000 dá 750 e 250.
  - `TestComputeDiscountOverItem`: desconto de 1000 em itens de 9900 e 50 deixa o último com um desconto maior que o item, e o `Validate` dá `desconto maior que o valor do item 2`.
  - `TestComputeChange`: pagamento de 3000 com total de 2550 dá `ChangeCents` 450.
  - Tirar o `Skip` de `TestValidatePaymentShort`.
- [ ] **Passo 2: rodar e ver falhar.**
- [ ] **Passo 3: implementar.**
- [ ] **Passo 4: rodar e ver passar.** `go test ./dfe/`.
- [ ] **Passo 5: commit.** `git commit -m "dfe: rateio e totais da nota"`

### Tarefa 6: XML do layout 4.00, assinatura e XSD

**Arquivos:**
- Criar: `dfe/nfe_xml.go`, `dfe/testdata/schemas/` (pacote oficial de schemas da NF-e 4.00: `nfe_v4.00.xsd`, `leiauteNFe_v4.00.xsd`, `tiposBasico_v4.00.xsd`, `xmldsig-core-schema_v1.01.xsd` e os que eles importam)
- Testar: `dfe/nfe_xml_test.go`

**Interfaces:**
- Consome: Tarefas 3, 4 e 5.
- Produz:
  ```go
  type Built struct { Key string; XML []byte /* <NFe> sem assinatura */; Totals Totals }
  func Build(is Issue) (Built, error) // chama Validate e Compute; Problems vira erro
  func SignNFe(b Built, cert *Certificate) ([]byte, error) // SignEnveloped com refID "NFe"+Key
  const VerProc = "folio 0.3"
  ```
  Montagem com structs à mão (só os campos usados), na ordem do XSD:
  - **`ide`:** `indPres` vem do cliente. `indIntermed` 0 quando `indPres` é 2, 3, 4 ou 9. `procEmi` 0, `verProc` `VerProc`. `dhEmi` com o fuso `-03:00` (a variável `brazil` do `evento.go`). `cMunFG` é o município do emitente.
  - **`emit` e `dest`:** `cPais` 1058, `xPais` BRASIL. `CEP` e `fone` só com dígitos.
  - **`det`:** o `prod` tem `cEAN` e `cEANTrib` iguais ao GTIN ou `SEM GTIN`. `uTrib`, `qTrib` e `vUnTrib` são iguais aos comerciais, e `indTot` é 1.
  - **`imposto`:** CSOSN 102, 103, 300 e 400 vão em `ICMSSN102` (`orig`, `CSOSN`). O 500 vai em `ICMSSN500`, só com `orig` e `CSOSN`. PIS e COFINS com CST 04 a 09 vão em `PISNT`/`COFINSNT`. CST 49 e 99 vão em `PISOutr`/`COFINSOutr`, com `vBC` 0.00, `pPIS` 0.0000 e `vPIS` 0.00.
  - **`total/ICMSTot`:** todos os campos do XSD; os de imposto em `0.00`.
  - **`transp`, `pag` (`vTroco` quando há troco) e `infAdic/infCpl`:** como entram.
  - **`infRespTec`:** do `Issue.RespTec`.
  - **Homologação:** em tpAmb 2, troca o `xNome` do destinatário (veja Restrições globais).

- [ ] **Passo 1: baixar os schemas.** Baixe o pacote de schemas mais recente da NF-e 4.00 (PL_009) no Portal da NF-e (Documentos → Esquemas XML) para `dfe/testdata/schemas/`. Anote no topo de `nfe_xml_test.go` o nome do pacote e a data. Os schemas são públicos e podem ir para o repositório.
- [ ] **Passo 2: testes que falham.**
  - `TestBuildPassesXSD`: monta o `nota.json` assinado com o certificado de `dfetest.NewCert`, embrulha em `<NFe>` e roda `xmllint --noout --schema dfe/testdata/schemas/nfe_v4.00.xsd -`. Esperado: sai com 0 (pula sem xmllint).
  - `TestBuildSignatureXmlsec`: `xmlsec1 --verify --id-attr:Id infNFe` com o certificado de teste, no molde do `sign_test.go`.
  - `TestBuildHomologacaoName`: em `Homologation`, `<xNome>` do `dest` é a frase fixa. Em `Production`, é o nome real.
  - `TestBuildTotals`: o `vNF` no XML é igual ao `FormatCents(Totals.NFCents)`, e os `vDesc` dos itens somam o `vDesc` total.
  - `TestBuildCSOSN500AndPISNT`: um item com CSOSN 500 e PIS 07 passa no XSD.
  - `TestBuildKeyMatchesId`: `Id` é `NFe` + `Built.Key`, e o `cDV` do `ide` é o último dígito da chave.
  - `TestBuildRejectsInvalid`: uma nota com CSOSN 101 devolve `Problems`.
- [ ] **Passo 3: rodar e ver falhar.**
- [ ] **Passo 4: implementar.**
- [ ] **Passo 5: rodar e ver passar.** `go test ./dfe/`.
- [ ] **Passo 6: commit.** `git commit -m "dfe: XML da NF-e 4.00 assinado e conferido no XSD"`

### Tarefa 7: `folio nfe montar` e a conferência

**Arquivos:**
- Criar: `cmd/folio/nfe.go`, `cmd/folio/nfe_test.go`
- Modificar: `cmd/folio/main.go`, `cmd/folio/sefaz.go` (o `--emitente` passa a gravar `dfe.Emitter`), `makefile` (alvo `conferir-nfe`)

**Interfaces:**
- Consome: Tarefas 1 a 6.
- Produz: `func nfe(ctx context.Context, args []string, out io.Writer) error`, com o subcomando `montar --pfx --emitente emitente.json --nota nota.json --serie 1 --numero N --amb 2 --out out`. Ele grava `out/<chave>-assinada.xml` (permissão 0600) e imprime `chave <44 dígitos>` e o caminho do arquivo. Se a nota tiver problemas, imprime um por linha e termina com erro, sem gravar nada.
- `make conferir-nfe XML=<arquivo>` roda o xmllint com o schema e o xmlsec1. Imprime `XML válido no schema` e `assinatura OK`, ou o erro da ferramenta.

- [ ] **Passo 1: testes que falham.**
  - `TestNfeMontarWrites`: com o certificado de teste e os exemplos, o arquivo existe, começa com `<NFe` e a saída tem `chave `.
  - `TestNfeMontarProblems`: com uma nota sem itens, a saída tem `a nota precisa de pelo menos um item` e nenhum arquivo é gravado.
  - `TestNfeMontarNoRespTec`: sem as variáveis `FOLIO_RESPTEC_*`, o erro diz quais faltam.
- [ ] **Passo 2: rodar e ver falhar.**
- [ ] **Passo 3: implementar.**
- [ ] **Passo 4: rodar e ver passar.**
- [ ] **Passo 5: commit.** `git commit -m "folio nfe montar e conferência do XML"`

**Roteiro de teste da Etapa 2:**
1. Abra o `emitente.json` que a Etapa 1 criou, preencha `"crt": 4` e o seu telefone, e rode `go run ./cmd/folio nfe montar --pfx <seu .pfx> --emitente emitente.json --nota docs/exemplos/nota.json --serie 1 --numero 1 --amb 2`.
   Esperado: aparecem a chave de 44 dígitos e o caminho do arquivo em `out/`.
2. Rode `make conferir-nfe XML=out/<chave>-assinada.xml`.
   Esperado: `XML válido no schema` e `assinatura OK`.
3. Copie o `nota.json`, diminua o valor do pagamento e rode o passo 1 com a cópia.
   Esperado: a mensagem diz que os pagamentos são menores que o total, com os dois valores, e nenhum arquivo novo é gravado.
4. Controle: rode `go run ./cmd/folio sefaz status --pfx <seu .pfx> --amb 2`.
   Esperado: continua `cStat 107`.

---

## Etapa 3: emitir em homologação pelo terminal

### Tarefa 8: autorização, retorno e consulta de protocolo em `dfe`

**Arquivos:**
- Criar: `dfe/autorizacao.go`, `dfe/protocolo.go`
- Modificar: `dfe/dfetest/responses.go` (respostas de autorização e consulta para os testes)
- Testar: `dfe/autorizacao_test.go`, `dfe/protocolo_test.go`

**Interfaces:**
- Produz:
  ```go
  type Outcome int
  const (
      Authorized Outcome = iota + 1 // 100, 150
      Denied                        // 110, 301, 302, 303
      Rejected                      // qualquer outra recusa da nota ou do lote
      Pending                       // 103: lote recebido, buscar pelo recibo
      Duplicate                     // 204: já existe nota com esta chave
      NumberUsed                    // 539: número já usado com outra chave
      Unavailable                   // 108, 109: SEFAZ fora do ar
      NotFound                      // 217: a consulta não achou a chave
  )
  type AuthResult struct {
      Outcome Outcome; CStat, Motivo, Protocol, Recibo string
      At time.Time; ProcXML []byte // nfeProc, só quando Authorized ou Denied
  }
  func (c *Client) Autorizar(ctx context.Context, signed []byte) (AuthResult, error)
  func (c *Client) RetAutorizacao(ctx context.Context, signed []byte, recibo string) (AuthResult, error)
  func (c *Client) ConsultaProtocolo(ctx context.Context, signed []byte, key string) (AuthResult, error)
  ```
  - **`Autorizar`** manda o `enviNFe` (versão 4.00, `idLote` no molde do `Ciencia`, `indSinc` 1, uma NF-e). Se o lote voltar 104, o resultado é o do `protNFe`. Se voltar 103, é `Pending` com o recibo. Se o lote for recusado com outro cStat, é `Rejected`, exceto 108 e 109, que são `Unavailable`.
  - **`RetAutorizacao`** e **`ConsultaProtocolo`** recebem a nota assinada, porque montam o `nfeProc` juntando a nota e o `protNFe`:
    ```xml
    <nfeProc xmlns="http://www.portalfiscal.inf.br/nfe" versao="4.00">{NFe assinada}{protNFe}</nfeProc>
    ```
    O `protNFe` é copiado byte a byte da resposta (`rawElement`), porque ele é assinado pela SEFAZ.
  - **Erro de transporte, SOAP Fault ou resposta ilegível** voltam como `error` (sem `AuthResult`). Quem chama decide o que fazer.

- [ ] **Passo 1: testes que falham** (SEFAZ falsa).
  - `TestAutorizarAuthorized`: `retEnviNFe` 104 com `protNFe` 100 dá `Authorized`, `Protocol` igual ao `nProt`, e um `ProcXML` que contém a nota assinada inteira e o `protNFe` igual ao da resposta.
  - `TestAutorizarRejected`: o `protNFe` com 778 ("NCM inexistente") dá `Rejected`, `Motivo` preenchido e `ProcXML` nil.
  - `TestAutorizarLoteRejected`: `retEnviNFe` 225 dá `Rejected`.
  - `TestAutorizarPending`: 103 com `nRec` dá `Pending` e `Recibo`. Um `RetAutorizacao` seguinte, com resposta 104/100, dá `Authorized`.
  - `TestAutorizarCodes`: uma tabela com 150 (`Authorized`), 110 e 302 (`Denied`), 204 (`Duplicate`), 539 (`NumberUsed`) e 108 (`Unavailable`).
  - `TestAutorizarRequest`: a action é `http://www.portalfiscal.inf.br/nfe/wsdl/NFeAutorizacao4/nfeAutorizacaoLote`, e o corpo tem `<indSinc>1</indSinc>` e a nota assinada sem alteração (os bytes da assinatura intactos).
  - `TestConsultaProtocolo`: `retConsSitNFe` 100 com `protNFe` dá `Authorized` e `ProcXML`; 217 dá `NotFound`. A requisição é `consSitNFe` versão 4.00, com `xServ` CONSULTAR e `chNFe`.
  - `TestAutorizarTimeout`: um servidor que demora mais que o `WithTimeout(50ms)` devolve erro, sem `AuthResult`.
- [ ] **Passo 2: rodar e ver falhar.**
- [ ] **Passo 3: implementar.** Confira as actions no WSDL da SEFAZ-PR, como na Tarefa 1.
- [ ] **Passo 4: rodar e ver passar.**
- [ ] **Passo 5: commit.** `git commit -m "dfe: autorização, retorno e consulta de protocolo"`

### Tarefa 9: `folio nfe emitir` e `folio nfe consultar`

**Arquivos:**
- Modificar: `cmd/folio/nfe.go`, `cmd/folio/nfe_test.go`

**Interfaces:**
- Consome: Tarefas 7 e 8.
- Produz os subcomandos:
  - **`emitir`**, com as mesmas opções do `montar`: monta, assina e autoriza. Se vier `Pending`, espera o tempo médio e chama o `RetAutorizacao` até 5 vezes. Grava `out/<chave>-assinada.xml` e, se autorizada, `out/<chave>-proc.xml`. Imprime `autorizada, protocolo <n>`, `rejeitada (<cStat>): <motivo>`, `denegada (<cStat>): <motivo>`, `número já usado com outra chave: escolha outro --numero`, ou `sem resposta da SEFAZ: rode "folio nfe consultar --xml out/<chave>-assinada.xml" antes de tentar de novo`.
  - **`consultar --pfx --amb --xml out/<chave>-assinada.xml`**: chama o `ConsultaProtocolo` e, se a nota estiver autorizada, grava o `-proc.xml`.

- [ ] **Passo 1: testes que falham.**
  - `TestNfeEmitirAuthorized`: a saída tem `autorizada, protocolo`, e os dois arquivos existem.
  - `TestNfeEmitirRejected`: a saída tem `rejeitada (778)`, e o `-proc.xml` não existe.
  - `TestNfeEmitirTimeoutSuggestsConsultar`: a saída tem `folio nfe consultar`.
  - `TestNfeConsultarWritesProc`: com a resposta 100, o `-proc.xml` é gravado.
- [ ] **Passo 2: rodar e ver falhar.**
- [ ] **Passo 3: implementar.**
- [ ] **Passo 4: rodar e ver passar.**
- [ ] **Passo 5: commit.** `git commit -m "folio nfe emitir e consultar"`

**Roteiro de teste da Etapa 3:**
1. Rode `go run ./cmd/folio nfe emitir --pfx <seu .pfx> --emitente emitente.json --nota docs/exemplos/nota.json --serie 1 --numero 1 --amb 2`.
   Esperado: `autorizada, protocolo …`, e dois arquivos em `out/`, o `-assinada.xml` e o `-proc.xml`.
2. Rode `go run ./cmd/folio nfe consultar --pfx <seu .pfx> --amb 2 --xml out/<chave>-assinada.xml`.
   Esperado: a SEFAZ confirma que a nota está autorizada, com o mesmo protocolo.
3. Rode o passo 1 de novo, com o mesmo `--numero 1`.
   Esperado: a mensagem diz que o número já foi usado e pede para escolher outro. Nenhuma segunda nota é autorizada.
4. Rode o passo 1 com `--nota docs/exemplos/nota-ncm-invalido.json --numero 2`.
   Esperado: `rejeitada (778)`, com o motivo da SEFAZ.
5. Controle: rode `go run ./cmd/folio sefaz status --pfx <seu .pfx> --amb 2`.
   Esperado: continua `cStat 107`.

(O arquivo `docs/exemplos/nota-ncm-invalido.json` é criado nesta tarefa, com o NCM `99999999` num item. Esse NCM passa na validação do folio, que só confere os 8 dígitos, e a SEFAZ recusa.)

---

## Etapa 4: emissão pela API, com fila e numeração

### Tarefa 10: banco, emitente da conta e `admin emitente`

**Arquivos:**
- Modificar: `internal/platform/db/sql/migrate.sql` (versão 1.03), `internal/account/account.go`, `internal/account/store.go`, `internal/account/lock.go` (`Claim` e `CanScan` respeitam `scan_enabled`), `cmd/folio/admin.go`
- Criar: `internal/emit/emit.go` (comentário do pacote e erros), `internal/emit/emitter.go`
- Testar: `internal/account/store_test.go`, `internal/emit/emitter_test.go`, `cmd/folio/admin_test.go`

**Interfaces:**
- Migration 1.03:
  ```sql
  ALTER TABLE accounts ADD COLUMN scan_enabled BOOLEAN NOT NULL DEFAULT true;
  CREATE TABLE emitters (
      account_id     UUID        NOT NULL REFERENCES accounts (id),
      data           JSONB       NOT NULL,          -- dfe.Emitter sem o CNPJ (o CNPJ é o da conta)
      serie          INT         NOT NULL CHECK (serie BETWEEN 0 AND 999),
      next_number    BIGINT      NOT NULL CHECK (next_number BETWEEN 1 AND 999999999),
      blocked_reason TEXT        NOT NULL DEFAULT '',
      updated_at     TIMESTAMPTZ NOT NULL,
      PRIMARY KEY (account_id)
  );
  ```
  A linha de `emitters` é também a trava da emissão da conta. Ela fica separada da linha de `accounts`, para não brigar com o `Claim` e o `WithLock` da varredura.
- Produz:
  ```go
  // account
  func (s *Store) SetScanEnabled(ctx context.Context, id uuid.UUID, on bool) error
  // emit
  type Emitter struct { AccountID uuid.UUID; Data dfe.Emitter; Serie int; NextNumber int64; BlockedReason string; UpdatedAt time.Time }
  var ErrNoEmitter = errors.New("a conta não tem dados de emitente")
  type Store struct{ db *sqlx.DB }
  func NewStore(db *sqlx.DB) *Store
  func (s *Store) PutEmitter(ctx context.Context, a account.Account, d dfe.Emitter, serie int, next int64, now time.Time) error // limpa blocked_reason
  func (s *Store) Emitter(ctx context.Context, accountID uuid.UUID) (Emitter, error)
  ```
  O `PutEmitter` grava `d.CNPJ = a.CNPJ` e recusa com `ErrInvalid` uma `UF` diferente da conta (`a.UF` é o código IBGE, e `d.Address.UF` é a sigla; o mapa 41↔PR fica em `dfe`).
- `admin emitente --account <id> --emitente emitente.json --serie 1 --proximo N [--consulta=false]` imprime `emitente gravado: série 1, próximo número N`.
- `admin account-create` ganha `--consulta=true|false` (padrão `true`).

- [ ] **Passo 1: testes que falham.**
  - `TestClaimSkipsScanDisabled`: uma conta com `scan_enabled` false não é pega pelo `Claim`, e o `CanScan` dá o erro novo `ErrScanDisabled`.
  - `TestPutEmitterRoundTrip`: grava e lê de volta os mesmos dados, a série e o próximo número.
  - `TestPutEmitterClearsBlock`: com `blocked_reason` preenchido, um novo `PutEmitter` limpa o bloqueio.
  - `TestPutEmitterWrongUF`: um emitente com UF SC numa conta 41 é recusado.
  - `TestEmitterMissing`: uma conta sem emitente dá `ErrNoEmitter`.
  - `TestAdminEmitente`: grava e imprime a linha esperada.
- [ ] **Passo 2: rodar e ver falhar.** `make dev-up && go test ./internal/... ./cmd/folio/`.
- [ ] **Passo 3: implementar.**
- [ ] **Passo 4: rodar e ver passar.**
- [ ] **Passo 5: commit.** `git commit -m "emit: emitente da conta e consulta desligável"`

### Tarefa 11: a tabela das notas emitidas

**Arquivos:**
- Modificar: `internal/platform/db/sql/migrate.sql` (na mesma 1.03, se a Tarefa 10 ainda não foi para nenhum banco compartilhado; se foi, numa 1.04)
- Criar: `internal/emit/store.go`
- Testar: `internal/emit/store_test.go`

**Interfaces:**
- Migration:
  ```sql
  CREATE SEQUENCE emit_seq;
  CREATE TABLE emit_nfes (
      id           UUID        NOT NULL,
      account_id   UUID        NOT NULL REFERENCES accounts (id),
      idem_key     TEXT        NOT NULL,
      body_hash    BYTEA       NOT NULL,
      reference    TEXT        NOT NULL DEFAULT '',
      request      JSONB       NOT NULL,         -- dfe.Note
      status       TEXT        NOT NULL CHECK (status IN ('na_fila','enviando','verificando','autorizada','rejeitada','denegada','cancelando','cancelada')),
      serie        INT, numero BIGINT, cnf INT, key CHAR(44), issued_at TIMESTAMPTZ,
      signed_xml   BYTEA, proc_xml BYTEA, recibo TEXT NOT NULL DEFAULT '', protocol TEXT NOT NULL DEFAULT '',
      last_cstat   TEXT NOT NULL DEFAULT '', last_message TEXT NOT NULL DEFAULT '',
      total_cents  BIGINT      NOT NULL,
      attempts     INT         NOT NULL DEFAULT 0,
      next_try_at  TIMESTAMPTZ NOT NULL,
      stuck        BOOLEAN     NOT NULL DEFAULT false,
      seq          BIGINT      NOT NULL,
      created_at   TIMESTAMPTZ NOT NULL, updated_at TIMESTAMPTZ NOT NULL,
      PRIMARY KEY (id),
      CONSTRAINT emit_nfes_idem_key UNIQUE (account_id, idem_key),
      CONSTRAINT emit_nfes_key_key UNIQUE (key)
  );
  CREATE UNIQUE INDEX emit_nfes_number_used ON emit_nfes (account_id, serie, numero)
      WHERE status IN ('autorizada','denegada','cancelando','cancelada');
  CREATE INDEX emit_nfes_account_seq ON emit_nfes (account_id, seq);
  ```
  Uma rejeitada guarda o número e a chave como histórico, e o índice parcial deixa a nota seguinte reusar o número. A chave nunca se repete, porque o cNF muda.
- Produz:
  ```go
  type Status string // as 8 situações, como constantes
  type NFe struct { /* espelha a tabela; Request dfe.Note */ }
  var (
      ErrIdemConflict = errors.New("esta Idempotency-Key já foi usada com outro conteúdo")
      ErrNotFound     = errors.New("nota não encontrada")
  )
  func (s *Store) Create(ctx context.Context, accountID uuid.UUID, idemKey, reference string, n dfe.Note, totalCents int64, now time.Time) (NFe, bool /* criada agora */, error)
  type Claimed struct { NFe NFe; Emitter Emitter; Account account.Account }
  func (s *Store) Claim(ctx context.Context, now time.Time, lease time.Duration) (Claimed, bool, error)
  func (s *Store) Record(ctx context.Context, id uuid.UUID, r Result, now time.Time) error
  func (s *Store) After(ctx context.Context, accountID uuid.UUID, after int64, limit int) ([]NFe, error)
  func (s *Store) ForClient(ctx context.Context, clientID, id uuid.UUID) (NFe, error)
  func (s *Store) Retry(ctx context.Context, id uuid.UUID, now time.Time) error // limpa stuck e attempts
  ```
  - **`Create`:** o `body_hash` é o SHA-256 do `json.Marshal(n)` mais a referência. A mesma chave com o mesmo hash devolve a nota existente e `false`. Com hash diferente, `ErrIdemConflict`.
  - **`Claim`:** numa transação, escolhe uma conta com emitente não bloqueado cuja linha de `emitters` consiga travar (`FOR UPDATE SKIP LOCKED`). Dentro dela:
    - se houver nota em `enviando` ou `verificando` que não esteja `stuck`, pega essa, e só se `next_try_at <= now`;
    - se não, pega a `na_fila` mais antiga com `next_try_at <= now`, e reserva `serie`, `numero = next_number`, `cnf = RandomCNF`, `key`, `issued_at = now`, com status `enviando`.

    Em qualquer caso, `attempts++`, `next_try_at = now + lease`, novo `seq`, e commit antes de devolver.
  - **`Result`** carrega a situação nova, o cStat, o motivo, o protocolo, o recibo, os XMLs, o `next_try_at` e o efeito na numeração (`AdvanceNumber`, `Block` com o motivo, ou `ReleaseNumber`, que limpa número, chave, cNF e XML assinado e volta para `na_fila`). O `Record` grava tudo na mesma transação, com a linha de `emitters` travada, e dá um `seq` novo a cada mudança.

- [ ] **Passo 1: testes que falham** (banco próprio por teste, `t.Parallel()`, como na Parte 1).
  - `TestCreateIdempotent`: a mesma chave e o mesmo corpo dão a mesma `ID` e `false`.
  - `TestCreateIdemConflict`: a mesma chave com corpo diferente dá `ErrIdemConflict`.
  - `TestClaimReservesNumber`: com `next_number` 7, a nota sai com `numero` 7, uma chave de 44 dígitos e status `enviando`.
  - `TestClaimOneAtATime`: duas notas na fila. Depois do primeiro `Claim`, um segundo (com `now` depois do lease da primeira) devolve a **primeira** de novo, e não a segunda.
  - `TestClaimConcurrent`: dois `Claim` em paralelo, com uma nota só, dão uma nota para um deles e `false` para o outro.
  - `TestRecordAuthorizedAdvances`: `Authorized` com `AdvanceNumber` deixa `next_number` 8 e status `autorizada`.
  - `TestRecordRejectedKeepsNumber`: depois de `Rejected`, a próxima nota reservada recebe o número 7 de novo, com outra chave.
  - `TestRecordBlock`: `Block` deixa `blocked_reason` preenchido, a nota volta para `na_fila` sem número, e o `Claim` não pega nada daquela conta.
  - `TestAfterCursor`: cada mudança aparece de novo no cursor, como em `TestNotesAfter`.
  - `TestForClientOther`: a nota de outra conta dá `ErrNotFound`.
  - `TestClaimIgnoresPaused`: uma conta pausada para a varredura continua emitindo (a pausa não para a emissão).
- [ ] **Passo 2: rodar e ver falhar.**
- [ ] **Passo 3: implementar.**
- [ ] **Passo 4: rodar e ver passar.**
- [ ] **Passo 5: commit.** `git commit -m "emit: notas emitidas, idempotência e reserva de número"`

### Tarefa 12: o worker

**Arquivos:**
- Criar: `internal/emit/worker.go`
- Testar: `internal/emit/worker_test.go`

**Interfaces:**
- Consome: Tarefas 8, 10 e 11.
- Produz:
  ```go
  type SEFAZ interface {
      Autorizar(ctx context.Context, signed []byte) (dfe.AuthResult, error)
      RetAutorizacao(ctx context.Context, signed []byte, recibo string) (dfe.AuthResult, error)
      ConsultaProtocolo(ctx context.Context, signed []byte, key string) (dfe.AuthResult, error)
  }
  type Dialer func(cert *dfe.Certificate, env dfe.Env, uf int) (SEFAZ, error)
  type Worker struct {
      Store *Store; Accounts *account.Store; Box *crypt.Box; Dial Dialer
      RespTec dfe.RespTec; Now func() time.Time; Log *slog.Logger
  }
  func (w *Worker) Loop(ctx context.Context, tick time.Duration)
  func (w *Worker) RunOnce(ctx context.Context) (ran bool, err error)
  const (Tick = 5 * time.Second; Lease = 2 * time.Minute; MaxAttempts = 10)
  var Backoff = []time.Duration{1, 2, 4, 8, 15, 15, 15, 15, 15, 15} // minutos, uns 2 h no total
  ```
  O que o `RunOnce` faz com cada nota pega:

  | Situação da nota | Ação | Resposta | Gravado |
  |---|---|---|---|
  | `enviando`, sem XML assinado | `dfe.Build` (com emitente, série, número, cNF e `issued_at` reservados) e `SignNFe`; grava o XML assinado **antes** de enviar | | |
  | `enviando` | `Autorizar` | `Authorized` | `autorizada`, `AdvanceNumber`, proc e protocolo |
  | | | `Denied` | `denegada`, `AdvanceNumber` |
  | | | `Rejected` | `rejeitada`, sem avançar (o número fica livre) |
  | | | `Pending` | guarda o recibo e continua `enviando`; a próxima vez chama `RetAutorizacao` |
  | | | `Duplicate`, ou erro de transporte | `verificando` |
  | | | `NumberUsed` | `Block`: `número N já usado com outra chave; ajuste com folio admin emitente`; a nota volta para a fila |
  | | | `Unavailable` | continua `enviando`, com espera |
  | `verificando` | `ConsultaProtocolo` | `Authorized` ou `Denied` | como acima |
  | | | `NotFound` | volta para `enviando` (o próximo passo reenvia com a mesma chave) |
  | | | outro, ou erro | continua `verificando`, com espera |
  | erro ao abrir o certificado ou montar | | | continua na situação, com espera, e `last_message` fixa (`certificado indisponível`, `erro ao montar a nota`); o erro completo só no log, como no #3 das pendências |

  A espera é `Backoff[attempts-1]`. Quando `attempts` chega a `MaxAttempts`, `stuck` vira true, com `log.Error` (`nota parada`, id, conta, última mensagem).

- [ ] **Passo 1: testes que falham** (SEFAZ falsa pela interface; banco real).
  - `TestWorkerAuthorizes`: a nota na fila fica `autorizada`, com `proc_xml` e `next_number` +1.
  - `TestWorkerSignedBeforeSend`: a SEFAZ falsa confere que o `signed_xml` já está no banco quando o `Autorizar` é chamado.
  - `TestWorkerTimeoutThenConsultaAuthorized`: o `Autorizar` dá erro e a consulta dá `Authorized`. A nota fica `autorizada`, e o `Autorizar` foi chamado **uma** vez só.
  - `TestWorkerTimeoutThenNotFoundResends`: erro, depois `NotFound`, depois `Autorizar` com `Authorized`. A chave é a mesma nas duas chamadas de `Autorizar`.
  - `TestWorkerRejectedFreesNumber`: `Rejected` deixa a nota `rejeitada`. A próxima nota sai com o mesmo número e outra chave.
  - `TestWorkerNumberUsedBlocks`: com `NumberUsed`, a conta fica bloqueada e a nota volta para `na_fila`. Um `PutEmitter` com `--proximo` novo libera, e a nota sai com o número novo.
  - `TestWorkerUnavailableBacksOff`: `next_try_at` é igual a `now + 1min`, e a situação continua `enviando`.
  - `TestWorkerStuckAfterMax`: depois de 10 falhas, `stuck` vira true e o `RunOnce` seguinte não pega a nota.
  - `TestWorkerPending`: `Pending` e depois `RetAutorizacao` com `Authorized` deixam a nota `autorizada`.
  - `TestWorkerCertMessageHidesDetail`: com a chave de cifra trocada, `last_message == "certificado indisponível"`.
- [ ] **Passo 2: rodar e ver falhar.**
- [ ] **Passo 3: implementar.**
- [ ] **Passo 4: rodar e ver passar.**
- [ ] **Passo 5: commit.** `git commit -m "emit: worker com tentativas, verificação e bloqueio"`

### Tarefa 13: API da emissão, `serve` e atalhos de terminal

**Arquivos:**
- Modificar: `internal/httpapi/openapi.yaml`, `internal/httpapi/httpapi.go` (`Deps` ganha `Emit *emit.Store`), `cmd/folio/serve.go` (sobe o worker, com `--no-emit`, e exige `FOLIO_RESPTEC_*`), `cmd/folio/admin.go` (`nfe-retry --nfe <id>`)
- Criar: `internal/httpapi/nfe.go`, `zarf/scripts/nfe.sh`
- Testar: `internal/httpapi/nfe_test.go`

**Interfaces:**
- Contrato (em `openapi.yaml`), todo sob `/v1/accounts/{id}`:
  - **`POST /nfe`**, `operationId: createNFe`:
    - cabeçalho `Idempotency-Key` obrigatório, de 1 a 100 caracteres;
    - corpo `NFeRequest`, que é o `dfe.Note` com os mesmos nomes snake_case, mais `reference` opcional;
    - respostas: 202 `NFe`; 409 `Error` (chave reusada com outro conteúdo, ou conta sem emitente); 422 `Problems` (`{error, problems: [string]}`); 400, 401, 404 como hoje.
  - **`GET /nfe/{nfeId}`** (`getNFe`): 200 `NFe`.
  - **`GET /nfe?after=&limit=`** (`listNFe`): 200 `{items: [NFe], next_after}`, no molde de `listNotes`.
  - **`GET /nfe/{nfeId}/xml`** (`getNFeXML`): 200 `application/xml` com o `proc_xml`. 409 antes da autorização.
  - **`NFe`:** `id`, `status` (enum com as 8 situações), `reference`, `serie`, `numero`, `key`, `protocol`, `last_cstat`, `last_message`, `total_cents`, `issued_at`, `stuck`, `seq`, `created_at`.
- O handler converte `gen.NFeRequest` para `dfe.Note` numa função só (`toNote`). Depois chama `dfe.Validate` com o emitente da conta e `dfe.Compute` para o total, e só então o `emit.Store.Create`.
- `zarf/scripts/nfe.sh` (bash, `curl` e `jq`; lê `FOLIO_URL` e `FOLIO_API_KEY`, que ficam no `mise.local.toml`):
  - `emitir <conta> <nota.json> <chave-do-pedido>` faz o POST e depois consulta a cada 2 s, até 60 s, imprimindo a situação a cada mudança;
  - `ver <conta> <nfe>`;
  - `listar <conta>`;
  - `xml <conta> <nfe>`;
  - `pdf <conta> <nfe>` (a rota chega na Tarefa 15);
  - `cancelar <conta> <nfe> "<justificativa>"` (a rota chega na Tarefa 17).

- [ ] **Passo 1: testes que falham** (no molde de `httpapi_test.go`, com o worker parado; os testes mudam a situação pelo `Store`).
  - `TestCreateNFe202`: devolve `status: na_fila` e a `reference` igual à enviada.
  - `TestCreateNFeSameKeySameBody`: devolve a mesma `id`, e existe uma linha só.
  - `TestCreateNFeSameKeyOtherBody409`: a mensagem é `esta Idempotency-Key já foi usada com outro conteúdo`.
  - `TestCreateNFeMissingIdemKey400`.
  - `TestCreateNFeProblems422`: `problems` contém `CSOSN 101 ainda não suportado`.
  - `TestCreateNFeNoEmitter409`: a mensagem é `a conta não tem dados de emitente`.
  - `TestNFeOtherClient404`: o GET de uma nota de outro cliente dá 404.
  - `TestNFeXMLBeforeAuthorized409`.
  - `TestNFeListCursor`: a nota volta no cursor depois de mudar de situação.
  - `TestAdminNfeRetry`: uma nota `stuck` volta a ser pega pelo `Claim` depois do `admin nfe-retry`, com `attempts` zerado.
  - `TestExampleJSONSameAsDfe`: `docs/exemplos/nota.json` decodificado como `gen.NFeRequest` e passado por `toNote` é igual (`reflect.DeepEqual`) ao decodificado direto como `dfe.Note`. Isso garante que o terminal e a API usam o mesmo formato.
- [ ] **Passo 2: rodar e ver falhar.** `make test`.
- [ ] **Passo 3: implementar.** A ordem é contrato, `make generate`, handlers, `serve` e `admin`.
- [ ] **Passo 4: rodar e ver passar.**
- [ ] **Passo 5: commit.** `git commit -m "API da emissão, worker no serve e atalhos de terminal"`

**Roteiro de teste da Etapa 4** (antes de começar, eu deixo um passo a passo de preparação no fim da tarefa: subir o banco, criar a conta de homologação com a consulta desligada, enviar o certificado, gravar o emitente e criar a chave):
1. Rode `zarf/scripts/nfe.sh emitir <conta> docs/exemplos/nota.json pedido-1`.
   Esperado: aparece `na_fila`, depois `enviando`, depois `autorizada`, com um número.
2. Rode o mesmo comando de novo, com `pedido-1`.
   Esperado: volta a mesma nota, com o mesmo número, e nenhuma nota nova aparece em `nfe.sh listar <conta>`.
3. Rode `nfe.sh emitir <conta> docs/exemplos/nota-ncm-invalido.json pedido-2`, e depois `nfe.sh emitir <conta> docs/exemplos/nota.json pedido-3`.
   Esperado: o pedido 2 fica `rejeitada`, com o motivo da SEFAZ, e o pedido 3 sai `autorizada` com o número que o pedido 2 teria usado (o número seguinte ao do pedido 1).
4. Pare o folio no meio de um `emitir` (Ctrl+C logo depois do `enviando`) e suba de novo.
   Esperado: a nota termina `autorizada` sozinha, sem aparecer em dobro na lista.
5. Controle: rode `go run ./cmd/folio sefaz status --pfx <seu .pfx> --amb 2`, e liste as contas pela API como na Parte 2.
   Esperado: tudo responde como antes, e a conta nova aparece sem varredura.

---

## Etapa 5: PDF

### Tarefa 14: gerador de PDF próprio

**Arquivos:**
- Criar: `internal/platform/pdf/pdf.go`, `internal/platform/pdf/fonts.go`, `internal/platform/pdf/winansi.go`
- Testar: `internal/platform/pdf/pdf_test.go`

**Interfaces:**
- Produz:
  ```go
  type Font int
  const (Helvetica Font = iota; HelveticaBold)
  const A4W, A4H = 595.28, 841.89 // pontos
  type Doc struct { /* páginas e conteúdo */ }
  func New() *Doc
  func (d *Doc) AddPage()                                  // A4 retrato; origem no canto superior esquerdo, y para baixo
  func (d *Doc) Rect(x, y, w, h, line float64)
  func (d *Doc) FillRect(x, y, w, h float64)               // preto
  func (d *Doc) Line(x1, y1, x2, y2, line float64)
  func (d *Doc) Text(x, y float64, f Font, size float64, s string) // y é a linha de base
  func (d *Doc) Gray(level float64)                        // cor do texto e do preenchimento seguintes (0 preto, 1 branco)
  func TextWidth(f Font, size float64, s string) float64
  func Wrap(f Font, size float64, s string, width float64) []string // quebra nos espaços; palavra maior que a largura é cortada
  func (d *Doc) Bytes() ([]byte, error)
  ```
  - PDF 1.4 com as fontes Type1 padrão (`/BaseFont /Helvetica` e `/Helvetica-Bold`, `/Encoding /WinAnsiEncoding`), não embutidas.
  - Conteúdo de cada página com `/Filter /FlateDecode` (`compress/zlib`). Tabela `xref` com os deslocamentos exatos.
  - Strings com `(`, `)` e `\` escapados. O texto UTF-8 é convertido para WinAnsi por `winansi.go`: U+0020–U+007E e U+00A0–U+00FF 1:1, mais os 27 caracteres de 0x80–0x9F do CP1252 (€, ‚, ƒ, „, …, †, ‡, ˆ, ‰, Š, ‹, Œ, Ž, ', ', ", ", •, –, —, ˜, ™, š, ›, œ, ž, Ÿ). O resto vira `?`.
  - `fonts.go` traz as larguras padrão (AFM da Adobe, em milésimos de em) da Helvetica e da Helvetica-Bold para os códigos 32–255 do WinAnsi.

- [ ] **Passo 1: testes que falham.**
  - `TestPDFQpdfCheck`: um documento de 2 páginas com texto acentuado ("Ação São Paulo — 1º") passa no `qpdf --check` (pula sem qpdf).
  - `TestPDFTextExtract`: o `pdftotext -layout` do documento acha `Ação São Paulo` (pula sem pdftotext).
  - `TestTextWidth`: `TextWidth(Helvetica, 10, "A")` dá 6.67 (667/1000 × 10), e `TextWidth(HelveticaBold, 10, "W")` dá 9.44.
  - `TestWrap`: um texto de 30 palavras numa largura de 100 pontos dá linhas que nunca passam de 100, e juntas recompõem o texto.
  - `TestWinAnsi`: `"€"` vira 0x80, `"ç"` vira 0xE7, e `"😀"` vira `?`.
  - `TestEscape`: `Text` com `"a(b)c\\"` não quebra o qpdf.
- [ ] **Passo 2: rodar e ver falhar.**
- [ ] **Passo 3: implementar.**
- [ ] **Passo 4: rodar e ver passar.**
- [ ] **Passo 5: commit.** `git commit -m "pdf: gerador mínimo próprio com Helvetica"`

### Tarefa 15: DANFE

**Arquivos:**
- Criar: `internal/danfe/parse.go`, `internal/danfe/code128.go`, `internal/danfe/danfe.go`, `docs/exemplos/nota-longa.json` (60 itens)
- Modificar: `internal/httpapi/openapi.yaml` (`GET /nfe/{nfeId}/pdf`, `operationId: getNFePDF`, 200 `application/pdf`, 409 antes da autorização), `internal/httpapi/nfe.go`, `cmd/folio/nfe.go` (subcomando `pdf --proc out/<chave>-proc.xml --out out/<chave>.pdf`, sem banco)
- Testar: `internal/danfe/code128_test.go`, `internal/danfe/danfe_test.go`, `internal/httpapi/nfe_test.go`

**Interfaces:**
- Produz:
  ```go
  type Mark int
  const (NoMark Mark = iota; Cancelled)
  func Code128C(digits string) ([]bool, error) // módulos (true = barra); número par de dígitos
  func Render(proc []byte, mark Mark) ([]byte, error)
  ```
  - O `parse.go` lê do `nfeProc` o que o DANFE mostra: ide, emit, dest, itens, ICMSTot, transp, infCpl, protocolo e data. O `tpAmb` 2 liga a marca `SEM VALOR FISCAL`.
  - **Layout retrato A4,** com margens de 5 mm e os blocos na ordem do MOC (Anexo II, DANFE):
    - canhoto;
    - identificação do emitente, com o quadro DANFE ("1 - SAÍDA", nº, série, folha) e o código de barras com a chave em grupos de 4;
    - natureza da operação e protocolo de autorização;
    - IE e CNPJ;
    - destinatário;
    - cálculo do imposto;
    - transportador e volumes;
    - dados dos produtos, com as colunas `CÓDIGO`, `DESCRIÇÃO`, `NCM/SH`, `CSOSN`, `CFOP`, `UN`, `QTD`, `V.UNIT`, `V.TOTAL`, `BC ICMS`, `V.ICMS`, `V.IPI`, `%ICMS` e `%IPI`;
    - dados adicionais.

    O bloco de fatura não aparece, porque está fora do escopo.
  - **Mais de uma folha:** quando os itens não cabem, a folha seguinte repete o cabeçalho (emitente, quadro DANFE, código de barras) e continua a tabela. O canhoto e os blocos de imposto, transporte e dados adicionais ficam só na primeira folha. "FOLHA x/y" mostra o total certo.
  - **Marcas** em cinza claro, na diagonal ou no centro do bloco de produtos: `SEM VALOR FISCAL` em homologação e `CANCELADA` com `Cancelled`.
  - **Descrições longas** quebram dentro da coluna com o `Wrap`, e a linha do item cresce.

- [ ] **Passo 1: testes que falham.**
  - `TestCode128CKnown`: `"12"` dá Start C (105), 12, checksum `(105 + 1×12) mod 103 = 14` e Stop, conferido contra a tabela de padrões. Os 44 dígitos de uma chave dão 22 símbolos de dados.
  - `TestCode128COdd`: um número ímpar de dígitos dá erro.
  - `TestRenderQpdf`: o PDF de um `proc` de teste passa no `qpdf --check`.
  - `TestRenderText`: o pdftotext acha a chave formatada, o nome do emitente, o protocolo, `SEM VALOR FISCAL` (tpAmb 2) e o `vNF` como `25,50`.
  - `TestRenderLongNote`: a `nota-longa.json` montada e com `proc` falso dá 2 ou mais páginas (`qpdf --show-npages`), o pdftotext acha os 60 códigos de item, e aparece `FOLHA 2/`.
  - `TestRenderCancelled`: com `Cancelled`, o texto contém `CANCELADA`.
  - `TestGetNFePDF`: a API devolve `Content-Type: application/pdf` para uma nota autorizada, e 409 para uma `na_fila`.
- [ ] **Passo 2: rodar e ver falhar.**
- [ ] **Passo 3: implementar.**
- [ ] **Passo 4: rodar e ver passar.**
- [ ] **Passo 5: mostrar ao dono.** Gere o PDF do `-proc.xml` da Etapa 3 (`folio nfe pdf`), converta a página 1 em PNG com `pdftoppm -png -r 110` e publique num artifact, com o link do PDF de verdade. O artifact é um mockup visual, como pede o método. Se o dono mandar um PDF do programa atual, mostre os dois lado a lado no mesmo artifact.
- [ ] **Passo 6: commit.** `git commit -m "danfe: DANFE retrato com código de barras e várias folhas"`

**Roteiro de teste da Etapa 5:**
1. Rode `zarf/scripts/nfe.sh pdf <conta> <nota da Etapa 4>` e abra o PDF.
   Esperado: o DANFE com os seus dados, os do cliente e os itens, a marca `SEM VALOR FISCAL` e o código de barras.
2. Abra lado a lado o PDF do folio e um PDF do programa atual (ou o link que eu mandar com os dois).
   Esperado: os mesmos blocos e as mesmas informações, em posições parecidas.
3. Leia o código de barras com um aplicativo de celular.
   Esperado: aparecem os 44 dígitos, iguais à chave impressa embaixo do código.
4. Emita a `docs/exemplos/nota-longa.json` e baixe o PDF dela.
   Esperado: duas folhas ou mais, com "FOLHA 1/2" e "FOLHA 2/2", o cabeçalho repetido, e nenhum item faltando.
5. Controle: emita de novo a `nota.json` com uma chave nova de pedido.
   Esperado: sai `autorizada` como na Etapa 4.

---

## Etapa 6: cancelamento

### Tarefa 16: evento de cancelamento em `dfe`

**Arquivos:**
- Criar: `dfe/cancel.go`
- Modificar: `dfe/evento.go` (extrair o envio comum de evento, e o `Ciencia` passa a usá-lo, sem mudar o comportamento)
- Testar: `dfe/cancel_test.go` (os testes do `Ciencia` continuam verdes)

**Interfaces:**
- Produz:
  ```go
  const EventCancel = "110111"
  type CancelRequest struct { CNPJ, Key, Protocol, Justification string; At time.Time }
  func (c *Client) Cancelar(ctx context.Context, r CancelRequest) (EventResult, error)
  ```
  O evento leva `cOrgao` = UF do autorizador (41), `tpEvento` 110111, `nSeqEvento` 1, `verEvento` 1.00 e `detEvento` com `descEvento` `Cancelamento`, `nProt` e `xJust`. Ele vai para `Authorizer.RecepcaoEvento`, e não para o Ambiente Nacional. 135 e 155 são sucesso (155 é cancelamento fora do prazo aceito). Uma recusa vira `*RejectedError`, como hoje. A justificativa tem de 15 a 255 caracteres, sem espaços nas pontas.
- [ ] **Passo 1: testes que falham.**
  - `TestCancelarOK`: a resposta 135 dá `EventResult` com `XML` `procEventoNFe`, e a requisição vai ao endereço do autorizador, com `<cOrgao>41</cOrgao>`, `<tpEvento>110111</tpEvento>`, `<nProt>` e `<xJust>`.
  - `TestCancelarSignatureXmlsec`: a assinatura do `infEvento` passa no xmlsec1.
  - `TestCancelarOutOfTime`: a resposta 501 dá `*RejectedError{CStat: "501"}`.
  - `TestCancelarShortJustification`: 14 caracteres dão erro antes de chamar a SEFAZ.
- [ ] **Passo 2: rodar e ver falhar.**
- [ ] **Passo 3: implementar.**
- [ ] **Passo 4: rodar e ver passar.** `go test ./dfe/`, inclusive os testes de Ciência.
- [ ] **Passo 5: commit.** `git commit -m "dfe: evento de cancelamento"`

### Tarefa 17: cancelamento pela API e pelo worker

**Arquivos:**
- Modificar: `internal/platform/db/sql/migrate.sql` (versão nova), `internal/emit/store.go`, `internal/emit/worker.go`, `internal/httpapi/openapi.yaml`, `internal/httpapi/nfe.go`, `zarf/scripts/nfe.sh`
- Testar: `internal/emit/store_test.go`, `internal/emit/worker_test.go`, `internal/httpapi/nfe_test.go`

**Interfaces:**
- Migration:
  ```sql
  CREATE TABLE emit_events (
      id UUID NOT NULL, nfe_id UUID NOT NULL REFERENCES emit_nfes (id),
      type TEXT NOT NULL, justification TEXT NOT NULL DEFAULT '',
      status TEXT NOT NULL CHECK (status IN ('na_fila','homologado','recusado')),
      cstat TEXT NOT NULL DEFAULT '', message TEXT NOT NULL DEFAULT '', protocol TEXT NOT NULL DEFAULT '',
      xml BYTEA, attempts INT NOT NULL DEFAULT 0, next_try_at TIMESTAMPTZ NOT NULL,
      created_at TIMESTAMPTZ NOT NULL, updated_at TIMESTAMPTZ NOT NULL,
      PRIMARY KEY (id)
  );
  ```
- Produz:
  ```go
  var ErrNotCancellable = errors.New("só nota autorizada pode ser cancelada")
  func (s *Store) RequestCancel(ctx context.Context, id uuid.UUID, justification string, now time.Time) (NFe, error) // autorizada → cancelando, e cria o evento na_fila
  func (s *Store) Events(ctx context.Context, id uuid.UUID) ([]Event, error)
  ```
  - O `SEFAZ` do worker ganha `Cancelar(ctx, dfe.CancelRequest) (dfe.EventResult, error)`. O `Claim` também pega eventos `na_fila` (com a mesma trava da conta).
  - Homologado: evento `homologado`, nota `cancelada`. Recusado (`*RejectedError`): evento `recusado` com o motivo, nota de volta a `autorizada`. Erro de transporte: espera com o `Backoff`. Um 573 (duplicidade) vira consulta de protocolo: se a nota aparecer cancelada (cStat 101 ou 151 na consulta), conta como homologado.
  - API: `POST /nfe/{nfeId}/cancelamento` (`cancelNFe`), com o corpo `{justification}`. Responde 202 `NFe`, 409 `só nota autorizada pode ser cancelada` e 422 para a justificativa fora de 15 a 255 caracteres. `GET /nfe/{nfeId}/eventos` (`listNFeEvents`).
  - O PDF de uma nota `cancelada` sai com `danfe.Cancelled`.
- [ ] **Passo 1: testes que falham.**
  - `TestRequestCancelOnlyAuthorized`: uma nota `na_fila` dá `ErrNotCancellable`.
  - `TestWorkerCancelHomologado`: a nota fica `cancelada`, e o evento fica com o XML.
  - `TestWorkerCancelRefusedRestores`: 501 deixa a nota `autorizada` e o evento `recusado` com o motivo.
  - `TestCancelNFeAPI202` e `TestCancelNFeShort422`.
  - `TestPDFCancelledMark`: o pdftotext do PDF de uma nota cancelada contém `CANCELADA`.
- [ ] **Passo 2: rodar e ver falhar.**
- [ ] **Passo 3: implementar.**
- [ ] **Passo 4: rodar e ver passar.** `make test`.
- [ ] **Passo 5: commit.** `git commit -m "emit: cancelamento pela API"`

**Roteiro de teste da Etapa 6:**
1. Rode `zarf/scripts/nfe.sh cancelar <conta> <nota autorizada> "Pedido emitido em duplicidade por engano"`.
   Esperado: aparece `cancelando` e, em seguida, `cancelada`.
2. Baixe o PDF dessa nota com `nfe.sh pdf`.
   Esperado: a marca `CANCELADA` aparece no DANFE.
3. Tente cancelar outra nota com a justificativa `erro`.
   Esperado: a recusa diz que a justificativa precisa ter pelo menos 15 caracteres, e a nota continua autorizada.
4. Tente cancelar de novo a nota do passo 1.
   Esperado: a mensagem diz que só nota autorizada pode ser cancelada.
5. Controle: emita uma nota nova.
   Esperado: sai `autorizada`, com o número seguinte ao da última nota autorizada.

---

## Etapa 7: produção

### Tarefa 18: conferência para produção e primeira nota real

**Arquivos:**
- Criar: `docs/producao-emissao.md` (passo a passo curto, para o dono)
- Modificar: `docs/pendencias.md`, se algo ficar de fora

**Conteúdo do passo a passo:**
1. Confira os endereços de produção da SEFAZ-PR (`AuthorizerFor(41, Production)`) com `folio sefaz status --amb 1`, que deve dar 107.
2. Crie a conta de produção da loja com `--consulta=false`, envie o certificado e grave o emitente. A série é a do programa antigo, e o `--proximo` é o último número que o programa antigo emitiu, mais 1. O número vem do próprio programa ou do último PDF.
3. O programa antigo para de emitir a partir daqui. Não volte a emitir por ele, porque os dois usariam o mesmo número.
4. Emita a primeira nota real, de valor baixo, para um dos seus 4 clientes.
5. Se o folio avisar que o número já foi usado, ajuste o `--proximo` no `admin emitente`. A emissão volta sozinha.

Onde o folio de produção da loja vai rodar (servidor, backup do banco com os XMLs por 5 anos) fica decidido no projeto do beep. Até lá, esta primeira nota pode sair do folio rodando na máquina do dono, com o backup do banco feito à mão. A Tarefa 18 registra isso em `docs/pendencias.md`.

- [ ] **Passo 1:** escrever `docs/producao-emissao.md` e a pendência.
- [ ] **Passo 2:** commit. `git commit -m "Passo a passo da emissão em produção"`

**Roteiro de teste da Etapa 7:**
1. Rode `go run ./cmd/folio sefaz status --pfx <seu .pfx> --amb 1`.
   Esperado: `cStat 107` em produção.
2. Siga o `docs/producao-emissao.md` até a conta de produção e o emitente gravados, com o número seguinte ao do programa antigo.
   Esperado: `emitente gravado: série X, próximo número N`.
3. Emita a primeira nota real com o `nfe.sh emitir`.
   Esperado: `autorizada`, com o número N.
4. Baixe o PDF e mande ao cliente pelo WhatsApp, como você faz hoje.
   Esperado: o cliente recebe um DANFE sem a marca `SEM VALOR FISCAL`.
5. Controle: na conta de homologação, emita uma nota.
   Esperado: continua funcionando, separada da produção.
