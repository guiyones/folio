#!/usr/bin/env bash
# Atalhos de terminal para a API de emissão do folio.
#
# Lê FOLIO_URL (como http://localhost:8080) e FOLIO_API_KEY (fk_...) do
# ambiente; guarde as duas no mise.local.toml, que nunca vai para o git. A
# chave nunca é impressa nem passada como argumento do curl (iria para a
# lista de processos): o cabeçalho sai de um descritor de arquivo.
#
# uso:
#   nfe.sh emitir   <conta> <nota.json> <chave-do-pedido>
#   nfe.sh ver      <conta> <nfe>
#   nfe.sh listar   <conta>
#   nfe.sh xml      <conta> <nfe>        (imprime o nfeProc)
#   nfe.sh pdf      <conta> <nfe>        (grava <nfe>.pdf)
#   nfe.sh cancelar <conta> <nfe> "<justificativa>"
#   nfe.sh eventos  <conta> <nfe>        (os cancelamentos pedidos, com o id de cada um)
#   nfe.sh evento-xml <conta> <nfe> <evento>   (imprime o procEventoNFe do cancelamento homologado)
set -euo pipefail

usage() {
	sed -n '/^# uso:/,/^set /p' "$0" | sed '$d; s/^# \{0,1\}//' >&2
	exit 2
}

[ $# -ge 1 ] || usage
: "${FOLIO_URL:?defina FOLIO_URL, por exemplo no mise.local.toml}"
: "${FOLIO_API_KEY:?defina FOLIO_API_KEY, por exemplo no mise.local.toml}"
command -v jq >/dev/null || { echo "precisa do jq" >&2; exit 1; }

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
body=$tmp/body

# call METHOD PATH [opções do curl]: grava a resposta em $body e imprime o
# status HTTP.
call() {
	local method=$1 path=$2
	shift 2
	curl -sS -X "$method" -o "$body" -w '%{http_code}' \
		-H @<(printf 'Authorization: Bearer %s\n' "$FOLIO_API_KEY") \
		"$@" "${FOLIO_URL%/}$path"
}

# expect WANT GOT: sai com a mensagem de erro da API quando o status não é
# o esperado.
expect() {
	if [ "$2" != "$1" ]; then
		echo "HTTP $2" >&2
		jq -r '.error, (.problems // [] | .[] | "  - " + .)' "$body" >&2 2>/dev/null || cat "$body" >&2
		exit 1
	fi
}

# line: uma linha com a situação da nota em $body.
line() {
	jq -r '[.status,
		(if .numero then "série \(.serie) número \(.numero)" else empty end),
		(if .last_cstat != "" then "\(.last_cstat) \(.last_message)" elif .last_message != "" then .last_message else empty end),
		(if .stuck then "PARADA: precisa de folio admin nfe-retry" else empty end)
	] | join("  ")' "$body"
}

need() { [ "$1" -ge "$2" ] || usage; }

cmd=$1
shift
case $cmd in
emitir)
	need $# 3
	conta=$1 nota=$2 pedido=$3
	[ -f "$nota" ] || { echo "$nota não existe" >&2; exit 1; }

	status=$(call POST "/v1/accounts/$conta/nfe" -H 'Content-Type: application/json' \
		-H "Idempotency-Key: $pedido" --data-binary @"$nota")
	expect 202 "$status"
	id=$(jq -r .id "$body")
	echo "nota $id"

	last=""
	for _ in $(seq 0 30); do
		now=$(line)
		if [ "$now" != "$last" ]; then
			echo "$(date +%T)  $now"
			last=$now
		fi
		case $(jq -r '.status' "$body") in
		autorizada | rejeitada | denegada | cancelada) break ;;
		esac
		[ "$(jq -r .stuck "$body")" = true ] && break

		sleep 2
		status=$(call GET "/v1/accounts/$conta/nfe/$id")
		expect 200 "$status"
	done
	jq -r 'if .key then "chave \(.key)" else empty end' "$body"

	# Sem estado final, diz por que parou de acompanhar e como continuar.
	situacao=$(jq -r .status "$body")
	if [ "$(jq -r .stuck "$body")" = true ]; then
		msg=$(jq -r '.last_message // ""' "$body")
		echo "nota parada${msg:+: $msg}; veja com: nfe.sh ver $conta $id"
	else
		case $situacao in
		autorizada | rejeitada | denegada | cancelada) ;;
		*) echo "ainda $situacao depois de 60 s; acompanhe com: nfe.sh ver $conta $id" ;;
		esac
	fi
	;;

ver)
	need $# 2
	status=$(call GET "/v1/accounts/$1/nfe/$2")
	expect 200 "$status"
	jq . "$body"
	;;

listar)
	need $# 1
	after=0
	printf 'ID\tSITUAÇÃO\tNÚMERO\tREFERÊNCIA\n'
	while :; do
		status=$(call GET "/v1/accounts/$1/nfe?limit=500&after=$after")
		expect 200 "$status"
		jq -r '.items[] | [.id, .status, (.numero // "-"), .reference] | @tsv' "$body"
		[ "$(jq '.items | length' "$body")" -eq 500 ] || break
		after=$(jq .next_after "$body")
	done
	;;

xml)
	need $# 2
	status=$(call GET "/v1/accounts/$1/nfe/$2/xml")
	expect 200 "$status"
	cat "$body"
	;;

pdf)
	need $# 2
	status=$(call GET "/v1/accounts/$1/nfe/$2/pdf")
	expect 200 "$status"
	cp "$body" "$2.pdf"
	echo "gravado $2.pdf"
	;;

cancelar)
	need $# 3
	conta=$1 id=$2
	# A justificativa não é segredo, mas vai por arquivo como o resto do
	# corpo: o jq monta o JSON e cuida das aspas.
	jq -n --arg j "$3" '{justification: $j}' >"$tmp/pedido"
	status=$(call POST "/v1/accounts/$conta/nfe/$id/cancelamento" -H 'Content-Type: application/json' \
		--data-binary @"$tmp/pedido")
	expect 202 "$status"

	last=""
	for _ in $(seq 0 30); do
		now=$(line)
		if [ "$now" != "$last" ]; then
			echo "$(date +%T)  $now"
			last=$now
		fi
		# A SEFAZ homologou (cancelada) ou recusou (a nota volta a autorizada).
		case $(jq -r '.status' "$body") in
		cancelada | autorizada) break ;;
		esac

		sleep 2
		status=$(call GET "/v1/accounts/$conta/nfe/$id")
		expect 200 "$status"
	done

	situacao=$(jq -r .status "$body")
	case $situacao in
	cancelada) ;;
	autorizada)
		status=$(call GET "/v1/accounts/$conta/nfe/$id/eventos")
		expect 200 "$status"
		# Sem cStat a recusa não veio da SEFAZ: o folio não chegou a enviar.
		motivo=$(jq -r '.items | last | if . == null then "" elif .cstat == "" then .message else "a SEFAZ recusou: \(.cstat) \(.message)" end' "$body")
		echo "cancelamento recusado${motivo:+: $motivo}; a nota continua autorizada"
		exit 1
		;;
	*) echo "ainda $situacao depois de 60 s; acompanhe com: nfe.sh eventos $conta $id" ;;
	esac
	;;

eventos)
	need $# 2
	status=$(call GET "/v1/accounts/$1/nfe/$2/eventos")
	expect 200 "$status"
	printf 'ID\tCRIADO\tTIPO\tSITUAÇÃO\tCSTAT\tMOTIVO\tJUSTIFICATIVA\n'
	jq -r '.items[] | [.id, .created_at, .type, (.status + if .stuck then " (PARADO: folio admin nfe-retry)" else "" end), (if .cstat == "" then "-" else .cstat end),
		(if .message == "" then "-" else .message end), .justification] | @tsv' "$body"
	;;

evento-xml)
	need $# 3
	status=$(call GET "/v1/accounts/$1/nfe/$2/eventos/$3/xml")
	expect 200 "$status"
	cat "$body"
	;;

*)
	usage
	;;
esac
