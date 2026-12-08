#!/usr/bin/env bash
# Traslado PENDIENTE con RabbitMQ caído (R-48, ADR-039). Dos escenarios, por el gateway y con el
# token del sistema externo, como un consumidor real:
#   (a) detener RabbitMQ, reservar: el 201 dice PENDIENTE y sigue PENDIENTE mientras el broker no
#       está; levantar RabbitMQ: pasa solo a PROGRAMADO y el operador recibe "Reserva nueva".
#   (b) detener RabbitMQ, reservar y cancelar: CANCELADO en el momento y la franja recupera el
#       lugar; levantar RabbitMQ: la reserva descartada no sale, no llega ningún aviso de ese
#       traslado, y la copia de Integración (API pública) y la búsqueda (Solr) lo muestran CANCELADO.
# En cada paso se muestran las filas del outbox de esa solicitud (publicado, descartado o pendiente)
# y los avisos que tiene en MongoDB (Notificaciones).
#
# Requisitos: el sistema levantado (docker compose up --build -d --wait), .env con
# EXTERNO_CLIENT_ID y EXTERNO_CLIENT_SECRET, y Node.js 22. Se corre en local, nunca contra la nube.
# Desde la raíz: bash pruebas/fallas/pendiente-sin-broker.sh
# Deja todo en docs/evidencias/pendiente-sin-broker/salida.txt (otra carpeta con EVIDENCIAS=...).
set -uo pipefail
export MSYS_NO_PATHCONV=1

EV="${EVIDENCIAS:-docs/evidencias/pendiente-sin-broker}"
mkdir -p "$EV"
SALIDA="$EV/salida.txt"
: > "$SALIDA"
GATEWAY="${GATEWAY:-http://localhost:8080}"
env_() { grep -E "^$1=" .env | head -1 | cut -d= -f2-; }
CLIENT_ID=$(env_ EXTERNO_CLIENT_ID)
CLIENT_SECRET=$(env_ EXTERNO_CLIENT_SECRET)
PASS_OPERACIONES=$(env_ OPERACIONES_DB_PASSWORD)
PASS_MONGO=$(env_ MONGO_ADMIN_PASSWORD)

anotar() { echo "$(date -u +%Y-%m-%dT%H:%M:%SZ) $*" | tee -a "$SALIDA"; }
json() { node -e "let t='';process.stdin.on('data',d=>t+=d).on('end',()=>{try{const v=JSON.parse(t);console.log($1)}catch(e){console.log('(sin JSON) '+t.slice(0,200))}})"; }

TOKEN=$(curl -s -X POST "$GATEWAY/auth/token" -H 'Content-Type: application/json' \
  -d "{\"client_id\":\"$CLIENT_ID\",\"client_secret\":\"$CLIENT_SECRET\"}" | json 'v.access_token')
[[ -n "$TOKEN" && "$TOKEN" != undefined ]] || { echo "no se pudo obtener el token del sistema externo"; exit 1; }
AUTH=(-H "Authorization: Bearer $TOKEN")

# franja_libre: el inicio de la primera franja con lugar de dentro de N días.
franja_libre() {
  local fecha
  fecha=$(node -e "console.log(new Date(Date.now() - 3*3600e3 + $1*86400e3).toISOString().slice(0,10))")
  curl -s "${AUTH[@]}" "$GATEWAY/disponibilidad?fecha=$fecha" | json 'v.franjas.find(f=>f.disponible).inicio'
}

reservar() {
  curl -s -X POST "$GATEWAY/traslados" "${AUTH[@]}" -H 'Content-Type: application/json' \
    -H "Idempotency-Key: falla-pendiente-$(date +%s%N)" \
    -d "{\"cosa\":{\"descripcion\":\"$2\",\"cantidad\":1},\"origen\":{\"nombre\":\"Depósito\",\"direccion\":\"Av. Colón 1000\"},\"destino\":{\"nombre\":\"Sucursal\",\"direccion\":\"Obispo Trejo 300\"},\"franja_inicio\":\"$1\"}"
}

estado_publico() { curl -s "${AUTH[@]}" "$GATEWAY/traslados/$1" | json 'v.estado'; }

outbox() {
  docker compose exec -T mysql mysql -uoperaciones -p"$PASS_OPERACIONES" operaciones -N -e \
    "SELECT CONCAT('    ', id, ' ', routing_key, ' → ', CASE WHEN publicado_en IS NOT NULL THEN 'publicado' WHEN descartado_en IS NOT NULL THEN 'DESCARTADO' ELSE 'pendiente' END)
     FROM outbox WHERE agregado_id = '$1' ORDER BY id" 2>/dev/null | tee -a "$SALIDA"
}

avisos() {
  docker compose exec -T mongo mongosh --quiet -u rumbo_admin -p "$PASS_MONGO" --authenticationDatabase admin notificaciones \
    --eval "const a = db.avisos.find({'entidad.id': '$1'}).toArray(); print(a.length + ' aviso(s)' + a.map(x => ' · ' + x.titulo + ' → ' + x.destinatario.tipo + ' ' + x.destinatario.valor).join(''))" 2>/dev/null
}

busqueda() {
  curl -s "http://localhost:8983/solr/traslados/select?q=id:%22$1%22&fl=estado_traslado" | json '(v.response.docs[0]||{}).estado_traslado || "(no está en el índice)"'
}

broker_abajo() { anotar "RABBITMQ DETENIDO: docker compose stop rabbitmq"; docker compose stop rabbitmq > /dev/null 2>&1; }
broker_arriba() {
  anotar "RABBITMQ LEVANTADO: docker compose start rabbitmq"
  docker compose start rabbitmq > /dev/null 2>&1
  for _ in $(seq 1 60); do
    [[ "$(docker inspect -f '{{.State.Health.Status}}' "$(docker compose ps -q rabbitmq)")" == healthy ]] && break
    sleep 2
  done
  anotar "RabbitMQ sano"
}

# esperar_estado <id> <estado> <segundos>: sondea la API pública cada 3 s (debajo del límite de 60/min).
esperar_estado() {
  local inicio=$SECONDS e=""
  while (( SECONDS - inicio < $3 )); do
    e=$(estado_publico "$1")
    [[ "$e" == "$2" ]] && { anotar "API pública: $e (a los $(( SECONDS - inicio )) s)"; return 0; }
    sleep 3
  done
  anotar "API pública: $e después de $3 s (se esperaba $2)"; return 1
}

anotar "=== (a) Reserva con RabbitMQ caído: PENDIENTE → PROGRAMADO al volver el broker"
broker_abajo
F=$(franja_libre 3)
R=$(reservar "$F" "Prueba de falla (a): PENDIENTE sin broker")
A=$(echo "$R" | json 'v.id')
anotar "POST /traslados (franja $F) → $(echo "$R" | json 'v.id + " " + v.estado')"
sleep 10
anotar "10 s después, con el broker caído: API pública $(estado_publico "$A")"
anotar "outbox de $A:"; outbox "$A"
anotar "avisos de $A: $(avisos "$A")"
broker_arriba
esperar_estado "$A" PROGRAMADO 120
sleep 5
anotar "outbox de $A:"; outbox "$A"
anotar "avisos de $A: $(avisos "$A")"
anotar "búsqueda (Solr) de $A: $(busqueda "$A")"

echo | tee -a "$SALIDA"
anotar "=== (b) Reserva y cancelación con RabbitMQ caído: ningún aviso"
broker_abajo
F=$(franja_libre 4)
R=$(reservar "$F" "Prueba de falla (b): cancelado siendo PENDIENTE")
B=$(echo "$R" | json 'v.id')
anotar "POST /traslados (franja $F) → $(echo "$R" | json 'v.id + " " + v.estado')"
C=$(curl -s -X POST "$GATEWAY/traslados/$B/cancelacion" "${AUTH[@]}" -H 'Content-Type: application/json' \
  -H "Idempotency-Key: falla-cancelacion-$(date +%s%N)" -d '{"motivo":"Prueba de falla: cancelado siendo PENDIENTE"}')
anotar "POST /traslados/$B/cancelacion → $(echo "$C" | json 'v.estado + " (tardía: " + (v.cancelacion||{}).tardia + ")"')"
anotar "outbox de $B (la reserva tiene que estar DESCARTADA):"; outbox "$B"
broker_arriba
esperar_estado "$B" CANCELADO 60
# Se espera a que los consumidores se reconecten y procesen todo lo que quedó (lo de (a) ya llegó).
sleep 30
anotar "outbox de $B:"; outbox "$B"
anotar "avisos de $B (se espera 0): $(avisos "$B")"
anotar "búsqueda (Solr) de $B: $(busqueda "$B")"
anotar "API pública de $B: $(estado_publico "$B")"
anotar "fin"
