#!/bin/sh
# Confere uma NF-e assinada: schema 4.00 (xmllint) e assinatura (xmlsec1).
# A assinatura é conferida com a chave do X509Certificate que está dentro
# do próprio XML. Isso prova que o XML não foi alterado depois de assinado,
# mas NÃO confere a cadeia ICP-Brasil nem se o certificado é de confiança:
# por isso o --insecure do xmlsec1, que só pula a cadeia do certificado
# (as ACs intermediárias, como a AC SAFEWEB RFB, não vêm no XML). Quem
# confere a cadeia de verdade é a SEFAZ, ao autorizar a nota.
# Uso: conferir-nfe.sh arquivo.xml
set -u

xml=${1:?uso: conferir-nfe.sh arquivo.xml}
schema=dfe/testdata/schemas/nfe_v4.00.xsd

# Pull the base64 certificate out of the signature first: an XML without
# it was never signed, and saying so is clearer than the schema error.
if ! cert=$(xmllint --xpath 'string(//*[local-name()="X509Certificate"])' "$xml" 2>&1); then
	echo "$cert"
	exit 1
fi
cert=$(printf '%s' "$cert" | tr -d ' \t\n\r')
if [ -z "$cert" ]; then
	echo "XML sem X509Certificate (não assinado?)"
	exit 1
fi

if ! out=$(xmllint --noout --schema "$schema" "$xml" 2>&1); then
	echo "$out"
	exit 1
fi
echo "XML válido no schema"

if ! out=$(xmlsec1 --verify --id-attr:Id http://www.portalfiscal.inf.br/nfe:infNFe \
	--insecure "$xml" 2>&1); then
	echo "$out"
	exit 1
fi
echo "assinatura OK"
