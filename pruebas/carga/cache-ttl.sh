#!/usr/bin/env bash
# Hit rate de la caché de Integración con consultas espaciadas, antes y después de ADR-038.
# Corre consulta-espaciada.js (20 traslados, cada uno consultado cada 2 a 5 min, 25 min) una vez
# por cada TTL de TTLS (por defecto, 60s = ADR-007 y 10m = ADR-038). Para cada TTL:
#   1. recrea las réplicas de REPLICAS (por defecto integracion-1 e integracion-2) con
#      CACHE_TTL_SOLICITUDES=<ttl> y reinicia Memcached (las corridas arrancan con la caché vacía);
#   2. lee rumbo_cache_operaciones_total por resultado en Prometheus (a través de Grafana);
#   3. corre k6;
#   4. espera 75 s (los servicios exportan las métricas por OTLP cada 60 s) y vuelve a leer.
# La diferencia entre las dos lecturas, serie por serie, son los hits y los misses de esa corrida. Las lecturas que
# k6 hace en setup() son reservas (POST): no pasan por la caché.
# Al final deja Integración con el TTL por defecto (el de compose.yaml).
#
# Versión corta (para una máquina con poca memoria): REPLICAS=integracion-1 DURACION=15m. Con una
# sola réplica k6 le pega directo (http://integracion-1:8085), sin el balanceador, que espera a las dos.
#
# Todo queda en docs/evidencias/cache-ttl/ (resultado.txt, las series leídas y la salida de k6).
#
# Requisitos: el sistema levantado con el perfil de observabilidad y cupo alto
# (FRANJA_CUPO_TRASLADOS=100000), y Node.js 22.
# Se ejecuta desde la raíz del repositorio: bash pruebas/carga/cache-ttl.sh
set -uo pipefail

export MSYS_NO_PATHCONV=1
DIR_HOST="$(pwd -W 2>/dev/null || pwd)/pruebas/carga"
EV="${EVIDENCIAS:-docs/evidencias/cache-ttl}"
mkdir -p "$EV"
SALIDA="$EV/resultado.txt"
: > "$SALIDA"
PROYECTO="${COMPOSE_PROJECT_NAME:-$(basename "$PWD" | tr '[:upper:]' '[:lower:]')}"
RED="${RED:-${PROYECTO}_default}"
IMAGEN_K6="${IMAGEN_K6:-grafana/k6:1.3.0}"
GRAFANA="${GRAFANA:-http://localhost:3000}"
TTLS="${TTLS:-60s 10m}"
DURACION="${DURACION:-25m}"
REPLICAS="${REPLICAS:-integracion-1 integracion-2}"
read -r -a LISTA_REPLICAS <<< "$REPLICAS"
if (( ${#LISTA_REPLICAS[@]} == 1 )); then
  DESTINO="${DESTINO:-http://${LISTA_REPLICAS[0]}:8085}"
else
  DESTINO="${DESTINO:-http://balanceador-integracion}"
fi
SECRETO_INTERNO=$(grep -E '^SECRETO_INTERNO=' .env | head -1 | cut -d= -f2-)

anotar() { echo "$(date -u +%Y-%m-%dT%H:%M:%SZ) $*" | tee -a "$SALIDA"; }

# series <archivo>: guarda cada serie de rumbo_cache_operaciones_total{cache="solicitudes"} (una por
# réplica y resultado) como JSON {etiquetas: valor}. Solo las que tienen una muestra en los últimos
# 70 s: las réplicas exportan cada 60 s, y la serie del proceso anterior a la recreación (con las
# mismas etiquetas, que Prometheus sigue mostrando unos minutos) queda afuera, porque cada lectura
# se hace más de 75 s después de recrear o de terminar k6.
series() {
  curl -s -u admin:admin -G --data-urlencode 'query=last_over_time(rumbo_cache_operaciones_total{cache="solicitudes"}[70s])'     "$GRAFANA/api/datasources/proxy/uid/prometheus/api/v1/query" |
    node -e 'let t = ""; process.stdin.on("data", (d) => (t += d)).on("end", () => {
      const r = (JSON.parse(t || "{}").data || {}).result || [];
      const o = {};
      for (const s of r) o[JSON.stringify(s.metric)] = Number(s.value[1]);
      process.stdout.write(JSON.stringify(o));
    });' > "$1"
}

# diferencia <antes> <después> <ttl>: hits, misses y errores de la corrida, serie por serie. Una
# serie que no estaba antes (réplica recién creada) cuenta entera.
diferencia() {
  node -e 'const fs = require("fs");
    const a = JSON.parse(fs.readFileSync(process.argv[1])), d = JSON.parse(fs.readFileSync(process.argv[2]));
    const total = { hit: 0, miss: 0, error: 0 };
    for (const [k, v] of Object.entries(d)) total[JSON.parse(k).resultado] += v - (a[k] || 0);
    const n = total.hit + total.miss + total.error;
    console.log(`TTL ${process.argv[3]} → hits ${total.hit}, misses ${total.miss}, errores ${total.error}, ` +
      `hit rate ${n ? ((100 * total.hit) / n).toFixed(1) : 0} %`);' "$1" "$2" "$3"
}

# esperar_integracion: hasta que todas las réplicas de REPLICAS estén sanas.
esperar_integracion() {
  for _ in $(seq 1 60); do
    local sanas=0
    for c in "${LISTA_REPLICAS[@]}"; do
      [[ "$(docker inspect -f '{{.State.Health.Status}}' "$(docker compose ps -q "$c")" 2>/dev/null)" == healthy ]] && sanas=$((sanas + 1))
    done
    (( sanas == ${#LISTA_REPLICAS[@]} )) && return 0
    sleep 2
  done
  anotar "las réplicas de Integración no quedaron sanas"; exit 1
}

for ttl in $TTLS; do
  anotar "=== TTL $ttl: recreo Integración con CACHE_TTL_SOLICITUDES=$ttl y reinicio Memcached"
  CACHE_TTL_SOLICITUDES="$ttl" docker compose up -d --no-deps --force-recreate "${LISTA_REPLICAS[@]}" > /dev/null 2>&1
  docker compose restart memcached > /dev/null 2>&1
  esperar_integracion
  # Una exportación completa con la réplica nueva antes de la primera lectura.
  sleep 75
  series "$EV/series-antes-$ttl.json"
  anotar "antes: $(cat "$EV/series-antes-$ttl.json")"

  anotar "k6 contra $DESTINO ($REPLICAS): 20 traslados, cada uno cada 2 a 5 min, durante $DURACION"
  docker run --rm --network "$RED" -v "$DIR_HOST:/scripts" "$IMAGEN_K6" run -e SECRETO_INTERNO="$SECRETO_INTERNO" -e DESTINO="$DESTINO" \
    -e DURACION="$DURACION" -e INTERVALO_MIN="${INTERVALO_MIN:-120}" -e INTERVALO_MAX="${INTERVALO_MAX:-300}"     /scripts/consulta-espaciada.js > "$EV/k6-ttl-$ttl.txt" 2>&1
  anotar "fin de k6 (salida en k6-ttl-$ttl.txt)"

  sleep 75
  series "$EV/series-despues-$ttl.json"
  anotar "después: $(cat "$EV/series-despues-$ttl.json")"
  diferencia "$EV/series-antes-$ttl.json" "$EV/series-despues-$ttl.json" "$ttl" | tee -a "$SALIDA"
done

anotar "vuelvo Integración al TTL por defecto"
docker compose up -d --no-deps --force-recreate "${LISTA_REPLICAS[@]}" > /dev/null 2>&1
