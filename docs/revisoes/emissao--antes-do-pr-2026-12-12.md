# Revisão guiada: achados da revisão completa da emissão (main...feat/emissao-nfe)
atualizado: 2026-12-12

Retomada e concluída em 2026-12-15. Primeira passada: 23 correções (81308e9..7427e4b). Segunda passada: 11 correções (7427e4b..c09a22b). Portão verde.

1. [feito] Erro ao montar a nota trava a conta (série 890-999 e afins) (faixa fechada: emissão)
2. [feito] Conta sem certificado válido aceita nota (faixa fechada: emissão)
3. [feito] Conta bloqueada não aparece para o cliente (faixa fechada: emissão)
4. [feito] admin emitente ignora campo com nome errado
5. [feito] CEP, telefone e GTIN sem conferir tamanho (faixa fechada: emissão)
6. [feito] Leitor de centavos da consulta com regra própria (faixa fechada: dinheiro)
7. [feito] Reenvio decidido por códigos escritos à mão no worker (faixa fechada: emissão)
8. [feito] nfe-retry durante um cancelamento em andamento (faixa fechada: emissão)

## Segunda passada (sobre as correções 81308e9..HEAD), 2026-12-15
Correções da primeira passada feitas (23 commits, portão verde). Achados verificados em .superpowers/sdd/2026-12-03-folio-emissao/p2-verificados.md.

1. [ok: série 0 continua aceita, decisão do usuário] Série 0 aceita (precisa de você)
2. [feito] Certificado vencido: notas param sem log nem mensagem (faixa fechada: emissão)
3. [feito] Nota que não monta vira rejeitada mesmo quando o defeito é do emitente ou interno (faixa fechada: emissão)
4. [feito] sign devolve dois erros (faixa fechada: emissão)
5. [feito] Log do bloqueio repete a regra do Record (faixa fechada: emissão)
6. [feito] Regra do certificado em dia em três lugares (faixa fechada: emissão)
7. [feito] Predicado "evento em lease" escrito duas vezes (faixa fechada: emissão)
8. [feito] nfe-retry promete "em até 5 segundos"
