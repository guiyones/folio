# folio, parte 3, emissão de NF-e: design

Data: 2026-12-03 · Repo: github.com/guiyones/folio · Base: a spec da consulta (`2026-10-23-folio-consulta-design.md`), cujas decisões continuam valendo. Quem escreve o código: subagentes, com o dono do produto testando cada etapa.

## Intenção

O folio passa a emitir NF-e modelo 55 pela mesma API em que já consulta. Ele fala direto com a SEFAZ, sem provedor no meio.

### Para quem e por quê

O primeiro uso é a loja de comida do dono do produto, um MEI do Paraná (com IE). Hoje a loja paga um programa que só serve para emitir nota. O ciclo de cada nota é:

1. fazer o pedido;
2. emitir a nota;
3. baixar o PDF (DANFE);
4. mandar o PDF ao cliente pelo WhatsApp.

São uns 4 clientes, todos empresas com IE no PR, e um deles recebe uma nota no fim do mês juntando os pedidos. A nota sai sem fatura e sem duplicatas. Cancelar já aconteceu uma vez. Carta de correção, nunca.

**Sucesso:** a loja deixa de usar o programa e emite tudo pelo beep, que chama o folio. Para isso, o folio precisa cobrir tudo o que a loja faz hoje no programa: emitir, entregar o PDF e cancelar.

Depois vem o Cadim, com a central do Leandro vendendo às lojas. Ele aproveita o mesmo motor, mas pode precisar de mais impostos (veja Não objetivos).

### O que não é desta parte

O beep chamando o folio (pedido, consolidação do mês, botão "emitir", tela da nota) é um projeto separado, que vem logo depois, como a Parte 2 foi para o Cadim. Esta parte termina com o folio emitindo pelo terminal e pela API, primeiro em homologação, depois em produção.

## Objetivos

- **Emitente:** cada conta guarda os dados de emitente (razão social, nome fantasia, IE, CRT, endereço com código IBGE do município, telefone), a série e o próximo número.
- **Prova de conexão:** consultar o status do serviço e o cadastro de um contribuinte na SEFAZ-PR com o certificado da conta.
- **Emissão:** receber pela API uma nota pronta em JSON, validar, numerar, montar o XML do layout 4.00, assinar, enviar à SEFAZ-PR e guardar o XML autorizado (`nfeProc`).
- **Assíncrona:** a API responde 202 na hora. Um worker manda a nota à SEFAZ pela fila no Postgres.
- **Nunca duplicar:** um envio repetido pelo cliente (rede caiu, botão clicado duas vezes) não gera duas notas, e um timeout depois do envio nunca gera um reenvio às cegas.
- **PDF:** gerar o DANFE retrato da nota autorizada e servir pela API.
- **Cancelamento:** cancelar uma nota autorizada pelo evento 110111, com justificativa.
- **Entrega:** o cliente consulta a situação de uma nota e lista as notas emitidas que mudaram desde um cursor, no mesmo jeito da consulta.
- **Arquivo:** o XML autorizado e os eventos ficam guardados por pelo menos 5 anos.

## Não objetivos (agora)

Cada um vai para `docs/pendencias.md`.

- Carta de correção (CC-e).
- Inutilização de numeração. A numeração sem buracos (veja Numeração) torna isso raro.
- Contingência (SVC, EPEC, FS-DA).
- NFC-e (modelo 65). A franqueadora já emite os cupons do Cadim.
- Enviar a nota por e-mail ao destinatário.
- Tributação do regime normal: ICMS destacado (CST 00, 10, 20…), ST, IPI, PIS/COFINS com alíquota, DIFAL, IBS/CBS. Esta parte cobre o Simples Nacional e o MEI sem destaque de ICMS. O Cadim vai precisar de mais, conforme o regime do Leandro.
- Logo da empresa no DANFE.
- Cadastro de clientes e produtos no folio (veja Como funciona).
- Emissão fora do PR. Outras UFs entram trocando os endereços, mas não são testadas agora.
- Venda para consumidor final (`indFinal` 1, destinatário sem IE ou com CPF), que pede o valor aproximado dos tributos da Lei 12.741.
- Venda interestadual (destinatário fora da UF do emitente).
- Fatura e duplicatas (grupo `cobr`).
- Nota de entrada, devolução e nota complementar (finNFe diferente de 1). O formato aceita só a nota normal de saída.

## Anti-objetivos (seria falha mesmo funcionando)

- **Nota em duplicidade.** Duas notas autorizadas para o mesmo pedido, seja por reenvio do cliente ou por reenvio do worker depois de um timeout.
- **Número pulado ou repetido** por concorrência ou por rejeição. A SEFAZ recusa o número repetido, e o buraco obriga a inutilizar.
- **Conta errada em centavo.** A SEFAZ confere os totais. Um arredondamento diferente vira rejeição.
- **Nota presa sem ninguém saber.** Uma nota que não sai precisa aparecer com a situação e o motivo na API e no log.
- **Vazar certificado ou senha.** Valem as regras da Parte 1: senha nunca em argumento, `.pfx`, `.env` e `mise.local.toml` fora do git, nada de `InsecureSkipVerify`.
- **Descartar erro.** Todo erro é embrulhado com contexto, mapeado para uma resposta clara ou registrado.
- **Ficar preso a um cliente.** Nada de beep ou de Cadim dentro do folio.

## Restrições

- **Linguagem e deploy:** Go, Postgres, binário único sem cgo (`CGO_ENABLED=0`) numa imagem `scratch`. Nada pode exigir um programa externo em produção.
- **Contrato:** OpenAPI com oapi-codegen (strict, std-http), como a API atual.
- **Assinatura:** a C14N e o `dfe.SignEnveloped` da Parte 1, agora com referência ao `infNFe`. A conferência continua contra xmllint/xmlsec1 nos testes.
- **Organização:** `internal/` por assunto, e a parte SEFAZ em `dfe/`, sem banco e sem saber do folio.
- **Autorizador:** a NF-e do PR é autorizada pela SEFAZ-PR, e não pelo Ambiente Nacional. Os serviços usados são:
  - NFeAutorizacao4;
  - NFeRetAutorizacao4;
  - NFeConsultaProtocolo4;
  - NFeStatusServico4;
  - NFeRecepcaoEvento4;
  - CadConsultaCadastro4.

  Os endereços esperados ficam em `https://homologacao.nfe.sefa.pr.gov.br/nfe/<Serviço>` e `https://nfe.sefa.pr.gov.br/nfe/<Serviço>`, e precisam ser conferidos no portal da SEFAZ-PR (veja Fatos a confirmar).
- **Cadeia TLS do PR:** o servidor da SEFAZ-PR pode usar uma cadeia ICP-Brasil que não está nas raízes do sistema. Se estiver fora, a solução é embutir as raízes ICP-Brasil no binário e passá-las pelo `dfe.WithRootCAs`. Desligar a verificação está fora de questão.
- **Homologação:** em tpAmb 2, o `xNome` do destinatário tem que ser "NF-E EMITIDA EM AMBIENTE DE HOMOLOGACAO - SEM VALOR FISCAL". O folio troca sozinho, e o cliente manda o nome real.
- **Volume:** algumas notas por semana. Basta o envio síncrono de uma nota por lote (`indSinc=1`).

## Como funciona

### Conta e emitente

- A conta da Parte 1 (um CNPJ em um ambiente) é também o emitente. Os dados de emitente, a série e o próximo número ficam nela, gravados pelo `folio admin`. Quem emite precisa do certificado da conta, então emitente e certificado andam juntos.
- **Uma conta sem dados de emitente não emite.** A API responde 409 com uma mensagem clara.
- **A emissão não depende da varredura.** Pausar a conta para a consulta e a Ciência, mas não a emissão. *Escolha do Claude:* uma conta criada só para emitir ganha uma opção "consulta desligada", para não começar a varrer a DistDFe nem mandar Ciência em produção sem ninguém ter pedido. O padrão para contas novas continua sendo a consulta ligada.
- **Série e próximo número** são definidos no `folio admin`. Na troca do programa antigo, a conta começa no número seguinte ao último que ele emitiu, na mesma série.

### O que o cliente manda

O folio não guarda cadastro de clientes nem de produtos. A cada nota, o cliente manda tudo o que precisa ir no XML, e o folio guarda a nota emitida. *Escolha do Claude:* o beep já é o dono desses cadastros, e guardar no folio criaria duas fontes de verdade.

O pedido de emissão leva:

- **Natureza da operação** (`natOp`, por exemplo "Venda de mercadoria") e o indicador de presença.
- **Destinatário:** CNPJ, nome, IE, endereço com código IBGE do município, e-mail opcional. Nesta parte, o destinatário é sempre uma empresa contribuinte (`indIEDest` 1) da mesma UF do emitente, e a operação não é para consumidor final (`indFinal` 0). Outro caso volta 422 dizendo que ainda não é suportado.
- **Itens:** código, descrição, NCM, CFOP, unidade, quantidade, valor unitário (maior que zero; bonificação usa nota própria ou desconto), EAN opcional (padrão "SEM GTIN"), CEST (obrigatório com CSOSN 500, opcional nos demais), desconto, frete e outras despesas por item ou no total. Para cada item, a tributação: a origem, o CSOSN e os CST de PIS e COFINS.
- **Totais de desconto, frete, seguro e outras despesas** que o folio rateia entre os itens, se vierem no total.
- **Transporte:** modalidade do frete (`modFrete`, obrigatória: 0, 1, 2, 3, 4 ou 9) e, se houver, transportador e volumes.
- **Pagamento:** uma ou mais formas (`tPag`, valor, descrição quando `tPag` 99) e indicador à vista ou a prazo.
- **Informações complementares** (`infCpl`), texto livre.
- **Referência do cliente** (por exemplo, o id do pedido no beep), devolvida em toda resposta.

### A conta que o folio faz

O cliente decide a tributação de cada item, e o folio faz a conta. Nesta parte:

- `vProd` de cada item = quantidade × valor unitário, arredondado em 2 casas, meio para cima.
- Desconto, frete, seguro e outras despesas informados no total são rateados pelos itens na proporção do `vProd`. Cada item recebe a parte proporcional arredondada para baixo, e os centavos que sobram vão, um por item, para os itens com maior resto (empate pela ordem dos itens). Assim a soma bate exatamente e nenhum item recebe mais que a sua parte exata arredondada para cima.
- Totais (`ICMSTot`): soma dos itens. Com CSOSN sem destaque, as bases e os valores de ICMS, ST, IPI, PIS e COFINS ficam zerados.
- `vNF` = `vProd` − `vDesc` + `vST` + `vFrete` + `vSeg` + `vOutro` + `vII` + `vIPI` + `vIPIDevol`. Nesta parte, isso dá `vProd` − `vDesc` + `vFrete` + `vSeg` + `vOutro`.
- O total dos pagamentos tem que fechar com o `vNF`. Se passar, o troco vai em `vTroco`. Se faltar, a nota é recusada na validação.
- Valores em centavos (inteiros) por dentro, quantidade e valor unitário com até 4 casas (o layout aceita 10 no valor unitário, mas 4 bastam e evitam diferença de arredondamento).

**CSOSN aceitos:** 102, 103, 300, 400 e 500. O 101 (com crédito de ICMS) fica de fora, porque exige alíquota e valor de crédito e o MEI não usa. Os outros, e qualquer CST do regime normal, voltam 422 dizendo que ainda não são suportados. **PIS e COFINS:** os CST sem valor (04 a 09, 49 e 99), com valores zerados. **CRT:** 1 (Simples) e 4 (MEI).

### Validação antes da fila

Ao receber o pedido, o folio confere na hora, e um erro volta 422 com a lista do que está errado, em português:

- os campos obrigatórios e os formatos (o próprio OpenAPI cobre boa parte);
- os dígitos do CNPJ e do CPF, e o tamanho do código IBGE e do NCM;
- os códigos de tributação aceitos;
- o fechamento dos pagamentos com o total;
- o destinatário com IE e na mesma UF do emitente.

O XML gerado é conferido contra o XSD oficial do layout 4.00 **nos testes**, com xmllint, para cada tipo de nota que a suíte monta. Em produção não há validação de XSD, porque ela exigiria cgo, e a SEFAZ confere de qualquer jeito.

### Idempotência

O pedido de emissão leva o cabeçalho `Idempotency-Key`, obrigatório, escolhido pelo cliente (o beep usa o id do pedido, por exemplo). Uma segunda chamada com a mesma chave na mesma conta devolve a mesma nota, sem criar outra. Se o corpo for diferente do primeiro (comparado por hash), a resposta é 409.

### Situações da nota

```
na_fila → enviando → autorizada → cancelando → cancelada
                   ↘ rejeitada
                   ↘ denegada
                   ↘ verificando  (resposta perdida: consulta antes de qualquer reenvio)
```

- **na_fila:** aceita pela API, aguardando o worker. Ainda sem número.
- **enviando:** o worker já reservou o número e a chave de acesso e está falando com a SEFAZ.
- **autorizada:** protocolo e `nfeProc` gravados. O PDF fica disponível.
- **rejeitada:** a SEFAZ recusou (cStat e motivo gravados). É final: o cliente corrige e manda um novo pedido, com outra `Idempotency-Key`. O número não foi usado e volta para a próxima nota.
- **denegada:** a SEFAZ registrou o número, mas negou a nota. É final, e o número fica consumido.
- **verificando:** o envio pode ter chegado, mas a resposta não voltou (timeout, conexão caída depois de mandar, duplicidade). O worker consulta a chave na NFeConsultaProtocolo4 antes de qualquer reenvio. Se ela já estiver autorizada, só grava o protocolo.
- **cancelando / cancelada:** o pedido de cancelamento foi aceito pela API e o evento 110111 está na fila ou já foi homologado. Se a SEFAZ recusar o cancelamento (fora do prazo, por exemplo), a nota volta a autorizada, com o motivo gravado no evento.

Toda mudança de situação dá à nota um número novo da sequência de mudanças, como a nota consultada na Parte 1. Esse número é o cursor do cliente.

### Numeração

O número só é reservado quando o worker vai enviar, e não quando a API aceita o pedido.

- **Uma nota por conta de cada vez:** o worker trava a conta para emissão (`FOR UPDATE SKIP LOCKED`) enquanto envia. Assim, duas instâncias nunca pegam o mesmo número. *Escolha do Claude:* essa trava é só da emissão (uma linha própria, e não a linha de `accounts`), para não brigar com o `Claim` e o `WithLock` da varredura.
- **Nota parada em `enviando` ou `verificando`** segura o número e, com ele, as notas seguintes da conta. Isso é de propósito: ela aparece com aviso na API até ser resolvida.
- **Autorizada ou denegada:** o próximo número da conta avança na mesma transação que grava o resultado.
- **Rejeitada:** o número não avança, e a próxima nota usa o mesmo número com uma chave nova.
- **Verificando:** enquanto uma nota da conta está em verificação, nenhuma outra nota daquela conta sai. Se a nota em dúvida tiver sido autorizada, o número dela já foi usado.
- **Chave de acesso:** cUF, AAMM, CNPJ, modelo 55, série, número, tpEmis 1, cNF aleatório de 8 dígitos e DV módulo 11. Uma vez enviada, a chave da nota nunca muda.

### Worker e tentativas

- O worker roda no processo `serve`, como a varredura.
- **Erro antes do envio** (DNS, conexão recusada, TLS): tenta de novo com espera crescente. A nota continua em `enviando`, com o mesmo número e a mesma chave.
- **Erro depois do envio, ou resposta que não dá para ler:** a nota vai para `verificando`, e o worker consulta o protocolo pela chave.
- **cStat 204 (duplicidade):** também vai para a consulta, e o protocolo é recuperado de lá.
- **Consulta não acha a nota (217):** a SEFAZ nunca recebeu, então o worker reenvia com a mesma chave.
- **cStat 539 (número já usado com outra chave):** o número foi gasto fora do folio (programa antigo ou número inicial errado). Isso não é uma rejeição comum: a nota volta para `na_fila`, a emissão da conta para, e a API e o log avisam. O `folio admin emitente` ajusta o próximo número e libera a conta. Sem essa regra, cada nota seguinte pegaria o mesmo número e tomaria 539 sem fim.
- **SEFAZ fora do ar** (108, 109): espera e tenta de novo, sem marcar a nota como rejeitada.
- **Recibo assíncrono:** se a SEFAZ responder com 103 em vez do resultado, o worker busca na NFeRetAutorizacao4.
- **Limite:** depois de um número de tentativas (sugestão: 10, ao longo de umas 2 horas), a nota fica parada na situação em que estava, com um aviso na API e um erro no log. Uma ação no `admin` manda tentar de novo.

### PDF (DANFE)

- O folio desenha o DANFE retrato com um **gerador de PDF próprio**, sem biblioteca (decisão do dono, 2026-12-03, na mesma linha da C14N própria). O DANFE só precisa de retângulos, linhas, texto e as barras do código de barras. O texto usa as fontes padrão do PDF (Helvetica e Helvetica-Bold, codificação WinAnsi, que cobre os acentos), que não precisam ir embutidas. A quebra de linha das descrições usa a tabela de larguras padrão da Helvetica (AFM). Sem imagens. Se um dia entrar o logo, reavaliar.
- O PDF gerado é conferido nos testes com uma ferramenta externa (por exemplo, `qpdf --check` ou `pdftotext`), que só roda na máquina de desenvolvimento.
- O PDF é gerado sob demanda a partir do `nfeProc` gravado, e não é guardado. Ele leva o código de barras CODE-128C da chave, os blocos do layout do Manual de Orientação ao Contribuinte (MOC) e o protocolo.
- Em homologação, o PDF leva a marca "SEM VALOR FISCAL". Numa nota cancelada, leva "CANCELADA".
- **Conferência visual:** a etapa do PDF entrega um link para um PDF de verdade, gerado de uma nota de homologação, para o dono do produto comparar com o PDF do programa atual.

### Cancelamento

- `POST` na nota com a justificativa (de 15 a 255 caracteres). Só vale para nota autorizada, e a API responde 202.
- O worker monta o evento 110111 (cOrgao 41, o protocolo da nota e a justificativa), assina com a mesma assinatura e envia à NFeRecepcaoEvento4 da SEFAZ-PR.
- O prazo de 24 horas é conferido pela SEFAZ. Se ela recusar, a mensagem dela volta para o cliente pela situação do evento. O folio não reimplementa o prazo.
- O evento gravado (o XML com o retorno) fica ligado à nota.

### API

Tudo fica sob `/v1/accounts/{id}`, com as mesmas chaves e a mesma regra de 404 para conta de outro cliente:

- `POST /nfe` (com `Idempotency-Key`): 202 com o id, a situação e a referência.
- `GET /nfe/{nfeId}`: situação, número, série, chave, protocolo, cStat e motivo da última resposta, totais, referência e cursor.
- `GET /nfe?after=<cursor>&limit=`: as notas emitidas que mudaram depois do cursor.
- `GET /nfe/{nfeId}/xml`: o `nfeProc` da nota autorizada (409 antes disso).
- `GET /nfe/{nfeId}/pdf`: o DANFE (409 antes da autorização).
- `POST /nfe/{nfeId}/cancelamento`: 202.
- `GET /nfe/{nfeId}/eventos`: os eventos da nota.

O cliente acompanha a nota consultando de novo. Webhook fica para depois, como na consulta.

### Comando de terminal

- `folio admin emitente`: grava os dados de emitente, a série e o próximo número de uma conta, e liga ou desliga a consulta.
- `folio admin nfe-retry <id>`: manda tentar de novo uma nota parada.
- `folio sefaz status` e `folio sefaz cadastro <CNPJ>`: modos de prova, como o `folio consulta`. Recebem o caminho do .pfx, a UF e o ambiente, chamam o serviço uma vez e mostram a resposta. Não usam banco. A senha vem pelo terminal ou por variável de ambiente.

### Responsável técnico

O grupo `infRespTec` (CNPJ, contato, e-mail e telefone de quem fez o sistema) vem de configuração do folio, e não do cliente. Os dados são os da empresa do dono do produto. O CSRT só entra se o PR exigir (veja Fatos a confirmar).

## Abordagens consideradas para o PDF

| | Como | A favor | Contra |
|---|---|---|---|
| **A (escolhida)** | DANFE desenhado em Go puro dentro do folio, com gerador de PDF próprio | Continua um binário, sem mudar a imagem; o mesmo PDF serve ao beep e ao Cadim | Layout desenhado em coordenadas, mais trabalho na primeira vez |
| B | HTML com CSS, convertido por Chromium (ou Gotenberg ao lado) | Layout fácil de ajustar | Uns 500 MB de navegador ou um serviço a mais para poucas notas por semana; quebra a imagem `scratch` |
| C | Cada cliente gera o seu PDF | Nada a fazer no folio | Contra o motivo do folio; o Cadim refaria em Go |

O dono escolheu a A em 2026-12-03.

As outras escolhas de construção já vinham decididas da Parte 1 e do levantamento do beep: fila no Postgres, OpenAPI strict, C14N própria, structs de XML à mão só com os campos usados.

## Ordem de construção

Cada etapa termina em algo que o dono do produto testa.

1. **Falar com a SEFAZ-PR.** Endereços do PR, cadeia TLS e `folio sefaz status` e `cadastro`. Prova: o status em homologação responde 107 (serviço em operação), e o cadastro do próprio CNPJ mostra a IE.
2. **Montar e assinar a nota, sem enviar.** Structs do XML, a conta, a chave de acesso e a assinatura no `infNFe`. Prova: um comando gera o XML de uma nota de exemplo, que passa no XSD e no xmlsec1.
3. **Emitir em homologação pelo terminal.** Envio síncrono, leitura do retorno e o `nfeProc`. Os dados do emitente vêm de um arquivo, porque ainda não há banco nesta etapa. Prova: uma nota de homologação autorizada (cStat 100), consultável no portal da SEFAZ-PR.
4. **Emissão pela API, com fila e numeração.** Dados de emitente na conta, tabela de notas, idempotência, worker, tentativas e verificação. Prova: um POST pela API resulta numa nota autorizada, a repetição do POST não cria outra, e uma rejeição provocada não pula número.
5. **PDF.** Prova: o PDF de uma nota de homologação, conferido lado a lado com o PDF do programa atual.
6. **Cancelamento.** Prova: uma nota de homologação cancelada, com o PDF mostrando "CANCELADA".
7. **Produção.** O programa antigo para de vez num dia combinado, e a conta da loja em produção começa no número seguinte ao último que ele emitiu, na mesma série. Prova: uma primeira nota real, de valor baixo, que pode ser cancelada em seguida se o dono quiser. Depois dela vem o projeto do beep.

## Escolhas feitas pelo Claude (o dono pode trocar)

- A conta é também o emitente, e os dados de emitente são gravados só pelo `admin`.
- Opção "consulta desligada" para contas que só emitem.
- A emissão não para quando a conta é pausada para a consulta.
- Sem cadastro de clientes e produtos no folio.
- Número reservado só na hora do envio, e uma nota por conta de cada vez.
- Rejeição é final para aquele pedido, e o cliente manda um novo pedido corrigido.
- `Idempotency-Key` obrigatório.
- PDF gerado sob demanda, sem guardar.
- Validação de XSD só nos testes.
- Rateio de desconto e frete proporcional ao `vProd`, com a sobra de centavos pelo maior resto.
- Limite de 10 tentativas ao longo de umas 2 horas antes de parar e avisar.
- Responsável técnico vindo da configuração do folio.

## Decisões que ficam para quem constrói

- Como organizar o gerador de PDF próprio e o código de barras CODE-128C (por exemplo, um pacote `internal/platform/pdf` genérico e o DANFE em cima dele).
- Os nomes dos pacotes novos em `internal/` (por exemplo, `internal/nfe` para a nota emitida e o worker) e em `dfe/` (montagem, autorização, consulta de protocolo, evento de cancelamento, cadastro).
- O formato exato do JSON e dos erros, seguindo o que a API da consulta já faz.
- A espera entre as tentativas.
- Onde ficam os XSDs oficiais no repositório (`dfe/testdata/schemas/`, por exemplo) e como o teste chama o xmllint.

## Fatos a confirmar na documentação

- Os endereços da SEFAZ-PR em homologação e em produção para os 6 serviços, e se o PR aceita `indSinc=1`.
- Se o servidor da SEFAZ-PR usa uma cadeia ICP-Brasil fora das raízes do sistema.
- Se o PR exige o `infRespTec` e o CSRT.
- O CRT 4 (MEI) e as regras de validação que valem para ele, pela NT que o criou.
- O prazo de cancelamento (24 horas) e o código de recusa fora do prazo.
- Os campos de IBS/CBS da reforma: confirmar que o MEI e o Simples estão dispensados em 2026 e que as notas sem esses grupos passam.
- O layout atual do DANFE no MOC, e se o código de barras precisa ser CODE-128C.
