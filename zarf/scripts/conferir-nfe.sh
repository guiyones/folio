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

# Wrap the certificate as PEM for xmlsec1.
{
	echo "-----BEGIN CERTIFICATE-----"
	printf '%s' "$cert" | fold -w 64
	echo
	echo "-----END CERTIFICATE-----"
} >"$tmp/cert.pem"

if ! out=$(xmlsec1 --verify --id-attr:Id http://www.portalfiscal.inf.br/nfe:infNFe \
	--trusted-pem "$tmp/cert.pem" "$xml" 2>&1); then
	echo "$out"
	exit 1
fi
echo "assinatura OK"
