# Pendências

Última revisão de código: 628111f

| # | Origem | Tipo | Tamanho | Descrição | Estado |
|---|--------|------|---------|-----------|--------|
| 1 | revisão | bug | P | `cmd/folio/serve.go:66` Se a API não sobe (porta ocupada), o processo fica vivo sem API e com a varredura rodando até chegar um sinal: `defer scanning.Wait()` espera um `Loop` que só para com o ctx do sinal. Corrigir com `context.WithCancel` e `defer cancel()` depois do Wait, e teste com a porta ocupada. | feito |
| 2 | revisão | melhoria | P | `internal/scan/scan.go:112` Erro de `connect` volta sem o id da conta, e o log não diz qual conta falhou. Embrulhar com `connecting account[%s]: %w`. | feito |
| 3 | revisão | bug | M | `internal/scan/scan.go:150` `err.Error()` de OpenCertificate, Dial e DistNSU vai para `last_message`, que a API devolve ao cliente (vaza key ID, detalhes de TLS e de URL). Gravar uma mensagem fixa e deixar o erro completo só no log; atualizar TestScanErrorKeepsEarlierPages e TestScanErrorOnFirstPage. | feito |
| 4 | revisão | melhoria | M | `internal/scan/scan_test.go` Nenhum teste cobre `connect` falhando por motivo que não é vencimento (chave rotacionada, Dial com erro). | feito |
| 5 | revisão | melhoria | G | `internal/httpapi/notes.go:94` A regra de quem pode pedir a Ciência, a transação e o lock ficam no handler; `RequestScan` (accounts.go:105) repete a condição de `Claim`. Criar uma operação de negócio com sentinelas, e o handler só traduz o erro. | feito |
| 6 | revisão | melhoria | M | `internal/scan/scan.go:226` A regra "escrita em notas sob o lock da conta" é garantida só por quem chama (4 lugares). Centralizar num `WithLock` ou numa transação travada. | feito |
| 7 | revisão | melhoria | P | `dfe/sign.go:100` Linha reescreve `findDSig(root, "Signature")` à mão; o find por Id aparece duplicado (42-45 e 132-135). | feito |
| 8 | revisão | melhoria | P | `dfe/sign.go:207` `decodeChild` com `local==""` muda de modo; a mensagem sai sem o nome. Separar em `decodeText`. | feito |
| 9 | revisão | melhoria | P | `dfe/ber.go:429` `utf16.Encode` sobra depois de recusar `r > 0xffff`; tirar o import. | feito |
| 10 | revisão | melhoria | P | `dfe/ber.go:124` O `for` com `break` esconde a regra de tentar a senha vazia como nil; deixar as duas tentativas explícitas. | feito |
| 11 | revisão | melhoria | P | `dfe/evento.go:122` O `switch` liga Duplicate e um `if` logo abaixo retorna; `TrimSpace` é calculado 2x. | feito |
| 12 | revisão | melhoria | P | `dfe/c14n.go:176` O helper `has` tem 1 uso e o mapa é consultado 2x. | feito |
| 13 | revisão | melhoria | P | `cmd/folio/admin.go:221` `accountAndClient` tem 1 chamador; chamar `parseID` direto. | feito |
| 14 | revisão | melhoria | P | `cmd/folio/admin_test.go:82` `writeFile` tem 1 uso e só repassa `os.WriteFile`. | feito |
| 15 | revisão | melhoria | P | `dfe/distdfe.go:111` O `if DhResp != ""` sobra; `time.Parse` já falha com vazio. | feito |
| 16 | revisão | melhoria | P | `internal/platform/db/db.go:143` `db.Rollback` não tem chamador; apagar. | feito |
| 17 | revisão | melhoria | P | `internal/apiclient/store.go:49` `apiclient.Store.ByID` não tem chamador; apagar. | feito |
| 18 | revisão | melhoria | M | `internal/account/store.go:327` O padrão "RowsAffected, n==0 → erro" aparece 4x (account, note 2x, apiclient); criar `db.MustAffect(res, none)`. | feito |
| 19 | revisão | melhoria | P | `internal/note/store.go:349` `parseID(s, isNew)` só repassa `isNew`; virar `parseDocID(s)`. | feito |
| 20 | revisão | melhoria | P | `internal/account/lock.go:44` A variável `errConv` é um desvio só para ligar `found`. | feito |
| 21 | revisão | melhoria | P | `internal/httpapi/accounts.go:208` `readCertificateForm` devolve 4 valores com `tooBig bool`; usar o sentinela `errTooBig`. | feito |
| 22 | revisão | melhoria | P | `internal/note/store.go:263` Struct anônima igual a `Event` copiada campo a campo; usar `Event(r)`. | feito |
| 23 | revisão | melhoria | P | `internal/scan/scan.go:304` `id := docID` só para tirar o endereço; usar `&docID`. | feito |
| 24 | revisão | melhoria | P | `internal/apiclient/store.go:74` `plain[:prefixLen]` repete `Prefix()`. | feito |
| 25 | revisão | melhoria | P | `internal/platform/crypt/box.go:58` Valor padrão com `if`; usar `cmp.Or`. | feito |
| 26 | revisão | melhoria | P | `internal/note/note.go:7` O comentário cita `LockDue`, que não existe (o certo é `Claim`/`Lock`). | feito |
| 27 | revisão | melhoria | P | `cmd/folio/consulta.go:78` Erro de `KindOf` descartado sem comentário; o schema real some. | feito |
| 28 | revisão | melhoria | P | `cmd/folio/admin.go:63` (e consulta, serve) `-h` sai como "erro: flag: help requested", com exit 1. | feito |
| 29 | revisão | melhoria | P | `dfe/dfetest/dfetest_test.go:69` `resp.Body.Close()` sem checar e sem comentário. | feito |
| 30 | revisão | melhoria | P | `zarf/compose/docker_compose.yaml:7` Postgres de dev escuta em todas as interfaces com postgres/postgres; publicar só em 127.0.0.1. | feito |
| 31 | revisão | melhoria | P | `internal/scan/scan.go:351` `errors.Join` em vez de `%w`; a mensagem sai em 2 linhas. | feito |
| 32 | revisão | melhoria | P | `internal/note/store.go:249` Erro de `KindOf` volta cru, sem operação nem noteID. | feito |
| 33 | revisão | melhoria | P | `internal/httpapi/accounts.go:234` Senha com mais de 1024 bytes é truncada e vira 422 enganoso; `MaxBytesError` na parte da senha cai em 400. | feito |
| 34 | revisão | melhoria | P | `internal/platform/db/dbtest/dbtest.go:56` `t.Fatalf` antes do `t.Cleanup` deixa a conexão admin aberta e o banco sem DROP. | feito |
| 35 | revisão | melhoria | P | Testes de account/note/scan/httpapi sem `t.Parallel()`, embora cada um crie o próprio banco. | feito |
| 36 | revisão | melhoria | P | `internal/httpapi/httpapi.go:31` O limite de "vence em breve" está duplicado com `scan.CertWarn`; mover para `account`. | feito |
| 37 | revisão | melhoria | G | `internal` O layout não segue app/business/foundation. Decisão 2026-11-05: não migrar por enquanto; reavaliar quando o folio crescer (ex.: emissão de nota). Os passos úteis (#5, #38) já foram feitos. | ignorado |
| 38 | revisão | melhoria | P | `internal/httpapi/accounts.go:105` Sobra do #5: `RequestScan` ainda repete no handler a condição do `Claim` (pausada, certificado, `next_scan_at`). | feito |
| 39 | revisão | bug | M | `internal/httpapi` Upload com corpo acima de 2 MB (ex.: pfx grande) responde 401 "security requirements failed: reading failed: http: request body too large", porque o validador OpenAPI lê o corpo antes do handler. Deveria ser 413. | feito |
| 40 | revisão | melhoria | P | `internal/httpapi/httpapi_test.go:143` `defer resp.Body.Close()` sem comentário do porquê. | feito |
| 41 | construção | ajuste | P | `cmd/folio/admin.go:111` A saída do key-create mostra a chave e o prefixo quase juntos; no primeiro uso real a chave foi copiada errada duas vezes (com texto a mais, depois só o prefixo). Rotular a linha ("chave: fk_...") ou deixar o prefixo bem separado | aberto |
| 42 | spec | melhoria | M | Carta de correção (CC-e) na emissão. Ficou fora da Parte 3: na loja nunca foi usada. | aberto |
| 43 | spec | melhoria | M | Inutilização de numeração. Ficou fora da Parte 3: a numeração sem buracos torna isso raro. | aberto |
| 44 | spec | melhoria | M | Contingência da emissão (SVC, EPEC, FS-DA). | aberto |
| 45 | spec | melhoria | M | NFC-e (modelo 65). | aberto |
| 46 | spec | melhoria | M | Enviar a NF-e por e-mail ao destinatário. | aberto |
| 47 | spec | melhoria | M | Tributação do regime normal na emissão (ICMS destacado, ST, IPI, PIS/COFINS com alíquota, DIFAL, IBS/CBS), que o Cadim vai precisar conforme o regime do Leandro. Também o CSOSN 101. | aberto |
| 48 | spec | melhoria | M | Venda para consumidor final (indFinal 1) com o valor aproximado dos tributos da Lei 12.741, e venda interestadual. | aberto |
| 49 | spec | melhoria | M | Fatura e duplicatas (grupo cobr) na NF-e e no DANFE. | aberto |
| 50 | spec | melhoria | M | Logo da empresa no DANFE. | aberto |
| 51 | spec | melhoria | M | Webhook avisando o cliente quando a nota emitida muda de situação. | aberto |
| 52 | revisão | melhoria | M | `dfe/cert.go:32`, `internal/account/store.go:18`, `dfe/cadastro.go` (e a validação de destinatário da emissão) só aceitam CNPJ de 14 dígitos. O DANFE também: `internal/danfe/parse.go:176` só aceita chave de acesso com 44 dígitos, e o código de barras em `internal/platform/barcode/code128.go` é CODE-128C, que só codifica pares de dígitos; chave com CNPJ alfanumérico pede outro conjunto do CODE-128. Desde jul/2026 a Receita emite CNPJ alfanumérico (12 posições [0-9A-Z] + 2 DV numéricos, DV com ASCII−48). Fazer numa vez só, antes de entrar cliente novo com CNPJ novo. | aberto |
| 53 | construção | melhoria | P | `dfe/nfe_validate.go` não confere nome, endereço, `xProd` e `uCom` em branco; hoje isso só falha no XSD ou na SEFAZ. Acrescentar ao `Validate` com mensagem clara. | aberto |
| 54 | construção | melhoria | P | `folio nfe montar` pede a senha do certificado antes de validar a nota; com nota inválida, a senha é digitada à toa. Validar a nota (sem o certificado) antes de abrir o .pfx. | aberto |
| 55 | construção | melhoria | P | `folio nfe emitir` espera 1s fixo entre as consultas do recibo; usar o `tMed` do `infRec` (o `dfe.AuthResult` ainda não o expõe). | aberto |
| 56 | revisão | bug | M | `folio nfe consultar` mostra como autorizada uma nota já cancelada (cStat 101/135 no retorno da consulta). Tratar na Etapa 4 (T12), junto com a máquina de situações. | feito (Etapa 6) |
| 57 | revisão | melhoria | P | `folio nfe emitir --xml` reenvia com o dhEmi original (a chave não muda). Se passar muito tempo, a SEFAZ rejeita por data de emissão atrasada (228) e a mensagem só diz "rejeitada"; explicar que a nota precisa ser montada de novo com outro número. | aberto |
| 58 | revisão | melhoria | P | `cmd/folio/nfe.go` Os comandos sugeridos não põem aspas nos caminhos; caminho com espaço quebra o copiar e colar. | aberto |
| 59 | construção | bug | G | SEFAZ-PR recusou a 1ª nota de homologação com 974 (CNPJ do responsável técnico diverge do cadastrado): o CNPJ de `FOLIO_RESPTEC_CNPJ` precisa estar autorizado para o emitente na Receita/PR (UPD > Autorização de Uso, e o fornecedor confirma em UPD > Sistema > Reconhecimento de Usuário). Depois disso, provavelmente vem o CSRT (idCSRT + hashCSRT no infRespTec), que segundo a Oobj o PR exige desde 15/09/2025 em produção; o folio ainda não gera. "Fatos a confirmar" da spec. | aberto. Passo a passo (2026-12-07, fontes Contmatic e Oobj): (1) a empresa do dono precisa estar credenciada como fornecedora de sistema na Receita/PR (NPF 063/2012), senão aparece "fornecedor não possui sistemas credenciados"; (2) o representante legal da MEI entra em receita.pr.gov.br > UPD > Autorização de Uso > Cadastro de Autorização de Uso, informa o CNPJ do fornecedor, IE/CNPJ e marca NF-e 55; (3) o fornecedor libera do lado dele; prazo estimado de 24 a 48 h; conferir em UPD > Consultas > Usuário > Sistemas por critério. CSRT obrigatório em produção no PR desde 01/04/2026 (Boletim 005/2026, segundo a Contmatic): o folio precisa gerar antes de produção. (responsável técnico = empresa do dono, CNPJ da empresa do dono; emitente = MEI, CNPJ da MEI: a MEI autoriza a empresa do dono) |
| 60 | construção | ajuste | M | Teste real da Etapa 3 (roteiro em `docs/superpowers/plans/2026-12-03-folio-emissao.md`, Etapa 3, ajustado: `emitir --xml` no passo 2, 539 apontando a nota anterior no passo 3) parado pela pendência 59. O usuário aprovou seguir para a Etapa 4 em 2026-12-04 e voltar a este teste quando a autorização na Receita/PR sair. | aberto |
| 61 | revisão | bug | P | `internal/emit/emitter.go` `admin emitente` só com dados do emitente (mesma série e próximo) limpa o bloqueio "numeração esgotada"; a conta volta a tentar e bloqueia de novo. Manter o bloqueio enquanto a série não mudar. | aberto |
| 62 | construção | bug | M | Ciência em produção falha com `tls: failed to verify certificate: x509: certificate signed by unknown authority` ao chamar `https://www.nfe.fazenda.gov.br/NFeRecepcaoEvento4/...` (Ambiente Nacional), visto no `serve` em 2026-12-04 na conta de dev da empresa do dono (CNPJ da empresa do dono, env 1). A consulta (DistDFe) funciona; só o evento falha. Provável cadeia do AN fora da raiz ICP-Brasil v10 embutida. Sem InsecureSkipVerify: acrescentar a CA certa. Também avisa: o certificado dessa conta vence em 15/12/2026. | aberto |
| 63 | construção | melhoria | P | `GET /v1/accounts` não mostra se a consulta está desligada e mostra `next_scan_at` numa conta que nunca vai ser varrida (visto no teste da Etapa 4). Expor `scan_enabled` e omitir `next_scan_at` quando desligada. | aberto |
| 64 | revisão | melhoria | M | DANFE do programa atual (MarketUP, NF 2253) traz a linha "CÓDIGO DO REGIME TRIBUTÁRIO" (CRT) e os blocos da reforma tributária ("TIPO DE REGIME DE APURAÇÃO DO IBS E DA CBS", "TOTAL DO IBS / CBS / IS" e colunas IBS/CBS nos itens). O DANFE do folio não tem. Conferir na NT do leiaute do DANFE (reforma tributária, 2026) o que é obrigatório e quando. | aberto |
| 65 | revisão | ajuste | P | `internal/httpapi/nfe.go:105` GET do PDF responde 409 para nota em `cancelando`, que ainda vale na SEFAZ. Decidir na Etapa 6: PDF sem marca enquanto o cancelamento não for confirmado. | feito (Etapa 6) |
| 66 | construção | melhoria | M | `internal/emit/worker.go` Evento de cancelamento parado (`stuck`, depois de 10 tentativas) segura as notas novas da conta até o `folio admin nfe-retry`. Falta só uma ação no `admin` para desistir do cancelamento (evento encerrado, nota de volta a `autorizada`). | aberto |
| 67 | construção | melhoria | P | `internal/emit/worker.go` Cancelamento confirmado pela consulta (573 ou 218 seguido de cStat 101/151) fica `homologado` sem o XML e sem o protocolo do evento: a SEFAZ entregou o procEventoNFe à rodada que perdeu a resposta. A consulta de protocolo devolve os `procEventoNFe` da nota; ler de lá. | aberto |
| 68 | revisão | bug | P | `internal/scan/*_test.go:626` `TestScanErrorStopsTheLoopUntilTheTick` espera com `time.Sleep(300ms)` e às vezes falha na suíte inteira com carga ("SEFAZ got 0 calls, want 1"); sozinho passa. Trocar o sleep por espera por condição (canal ou relógio falso). Visto na revisão da Etapa 6. | aberto |
| 69 | construção | ajuste | M | Onde o folio de produção da loja vai rodar (servidor) e o backup do banco com os XMLs por 5 anos: decidir no projeto do beep. Até lá, o folio roda na máquina do dono, com backup manual (`pg_dump`, comando em `docs/producao-emissao.md`, passo 6). | aberto |
