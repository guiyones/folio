#!/bin/sh
# Confere uma NF-e assinada: schema 4.00 (xmllint) e assinatura (xmlsec1).
# A assinatura é conferida contra o X509Certificate que está dentro do
# próprio XML. Isso prova que o XML não foi alterado depois de assinado,
# mas NÃO confere a cadeia ICP-Brasil nem se o certificado é de confiança.
# Uso: conferir-nfe.sh arquivo.xml
set -u

xml=${1:?uso: conferir-nfe.sh arquivo.xml}
schema=dfe/testdata/schemas/nfe_v4.00.xsd
tmp=$(mktemp -d) || exit 1
trap 'rm -rf "$tmp"' EXIT

if ! out=$(xmllint --noout --schema "$schema" "$xml" 2>&1); then
	echo "$out"
	exit 1
fi
echo "XML válido no schema"

# Pull the base64 certificate out of the signature and wrap it as PEM.
{
	echo "-----BEGIN CERTIFICATE-----"
	xmllint --xpath 'string(//*[local-name()="X509Certificate"])' "$xml" | tr -d ' \n\r' | fold -w 64
	echo
	echo "-----END CERTIFICATE-----"
} >"$tmp/cert.pem"

if ! out=$(xmlsec1 --verify --id-attr:Id http://www.portalfiscal.inf.br/nfe:infNFe \
	--trusted-pem "$tmp/cert.pem" "$xml" 2>&1); then
	echo "$out"
	exit 1
fi
echo "assinatura OK"
