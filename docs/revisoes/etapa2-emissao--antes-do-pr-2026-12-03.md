# Revisão guiada: achados de comportamento da etapa 2 da emissão (2f4450d..4180dfb)
atualizado: 2026-12-03

1. [aprovado: transport.mode obrigatório] Transporte ausente vira "frete por conta do emitente"
2. [aprovado: recusar preço zero (bonificação usa nota própria ou desconto)] Preço unitário zero
3. [aprovado: trocar equivalentes óbvios (travessão, aspas curvas, quebra de linha, tab); recusar o resto e tamanho com mensagem do campo] Texto com caractere fora do padrão ou longo demais
4. [mudado na spec: CEST obrigatório com CSOSN 500; atualizar spec] CSOSN 500 sem CEST
5. [mudado na spec: maior resto (corrigido do "maior item", que também estoura); empate pela ordem dos itens; atualizar spec] Sobra do rateio no último item
6. [mudado na spec: spec corrigida para 4 casas no valor unitário] Valor unitário com 4 ou 10 casas
