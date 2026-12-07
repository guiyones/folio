# Emissão de NF-e em produção: passo a passo

Para o dono. Siga na ordem, um passo por vez. Os comandos rodam na pasta do folio.
O que está entre `<` e `>` você troca pelo seu valor.

## 0. Antes de começar

Só comece quando os três itens abaixo estiverem resolvidos.

1. **Autorização do responsável técnico (pendência 59).** O CNPJ que está em `FOLIO_RESPTEC_CNPJ` precisa estar autorizado para o emitente na Receita/PR. Sem isso, a SEFAZ-PR recusa a nota com o código 974.
2. **Teste de homologação aprovado (pendência 60).** Uma nota de teste precisa sair `autorizada` na conta de homologação antes de qualquer nota real.
3. **Saiba o que fazer com o CSRT.** O Paraná pode exigir em produção um código chamado CSRT (`idCSRT` e `hashCSRT`). O folio ainda não gera esse código. Se a primeira nota real voltar `rejeitada` com um motivo que fala em CSRT, pare. Volte a emitir pelo programa antigo e me avise. Nota rejeitada não gasta número, então a numeração continua certa.

O certificado usado em todos os passos é o do **emitente** (a empresa que emite a nota). Não é o do responsável técnico.

## 1. Confira se a SEFAZ de produção responde

```sh
go run ./cmd/folio sefaz status --pfx <certificado do emitente .pfx> --uf 41 --amb 1
```

Esperado: `cStat 107` (serviço em operação). Este comando não emite nada.

## 2. Crie a conta, envie o certificado e grave o emitente

O folio precisa estar rodando em outro terminal: `make dev-up` e depois `go run ./cmd/folio serve`.

```sh
go run ./cmd/folio admin account-create --client <cliente> --name "Produção" --cnpj <CNPJ do emitente> --uf 41 --env 1 --consulta=false
go run ./cmd/folio admin cert-upload --account <conta> --pfx <certificado do emitente .pfx>
go run ./cmd/folio admin emitente --account <conta> --emitente emitente.json --serie <série> --proximo <último número + 1>
```

- O `<cliente>` é o mesmo da conta de homologação. O primeiro comando mostra o ID da conta nova: é a `<conta>` dos outros.
- No segundo, digite a senha quando o terminal pedir. Ela nunca vai escrita no comando. A resposta diz `válido até <data>`: se faltar menos de um mês, renove o certificado antes de seguir.
- A série é a mesma do programa antigo. O próximo número é o último que o programa antigo emitiu, mais 1. Veja esse número no próprio programa ou no último PDF.

Esperado no fim: `emitente gravado: série <série>, próximo número <último número + 1>`.

## 3. Pare de emitir pelo programa antigo

A partir daqui, só o folio emite. Se os dois emitirem, vão usar o mesmo número.
A única exceção é a rejeição por CSRT do passo 0.

## 4. Emita a primeira nota real

Escolha uma venda de valor baixo, para um cliente conhecido. Copie `docs/exemplos/nota.json` para `out/primeira-nota.json` e preencha com os dados reais. A pasta `out/` não vai para o git.

```sh
zarf/scripts/nfe.sh emitir <conta> out/primeira-nota.json <chave do pedido>
```

A `<chave do pedido>` é um texto seu, único para cada nota, como `producao-1`.
Esperado: `autorizada`, com a série e o número do passo 2. O comando mostra também o ID da nota (`nota <nfe>`).

Para ver a nota e baixar o PDF:

```sh
zarf/scripts/nfe.sh ver <conta> <nfe>
zarf/scripts/nfe.sh pdf <conta> <nfe>
```

O PDF fica gravado como `<nfe>.pdf`, sem a marca `SEM VALOR FISCAL`. Envie ao cliente como você faz hoje.

## 5. Se algo der errado

- **`rejeitada`:** leia o motivo que aparece. Se falar em CSRT, siga o passo 0. Se for dado errado na nota, corrija o arquivo e emita de novo com outra chave do pedido.
- **"número já usado com outra chave":** o próximo número está errado. Rode de novo o `admin emitente` do passo 2 com o `--proximo` certo. A emissão volta sozinha.
- **`PARADA`:** a nota parou depois de muitas tentativas. Devolva para a fila com `go run ./cmd/folio admin nfe-retry --nfe <nfe>`.
- **Dúvida sobre a situação:** `zarf/scripts/nfe.sh ver <conta> <nfe>`. Não emita a mesma venda de novo antes de olhar.

## 6. Backup do banco

A lei manda guardar os XMLs das notas por 5 anos. Eles ficam no banco do folio. Enquanto o servidor definitivo não for decidido (pendência 69), o folio roda na sua máquina e o backup é feito à mão.

Depois de cada dia com nota emitida, rode:

```sh
pg_dump "$FOLIO_DB_URL" --format=custom --file folio-$(date +%F).dump
```

Copie o arquivo para fora da máquina (HD externo ou nuvem). Guarde também o valor de `FOLIO_CERT_KEY` em lugar seguro: sem ele, o certificado guardado no banco não abre.

Para restaurar num banco vazio (máquina nova, por exemplo), com o mesmo `FOLIO_CERT_KEY` de antes:

```sh
pg_restore --dbname "$FOLIO_DB_URL" --no-owner folio-<data>.dump
```
