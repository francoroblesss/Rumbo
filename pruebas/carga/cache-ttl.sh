#!/usr/bin/env bash
# Hit rate de la caché de Integración con consultas espaciadas, antes y después de ADR-038.
# Corre consulta-espaciada.js (20 traslados, cada uno consultado cada 2 a 5 min, 25 min) una vez
# por cada TTL de TTLS (por defecto, 60s = ADR-007 y 10m = ADR-038). Para cada TTL:
#   1. recrea integracion-1 e integracion-2 con CACHE_TTL_SOLICITUDES=<ttl> y reinicia Memcached
#      (las dos corridas arrancan con la caché vacía);
#   2. lee rumbo_cache_operaciones_total por resultado en Prometheus (a través de Grafana);
#   3. corre k6;
#   4. espera 75 s (los servicios exportan las métricas por OTLP cada 60 s) y vuelve a leer.
# La diferencia entre las dos lecturas, serie por serie, son los hits y los misses de esa corrida. Las lecturas que
# k6 hace en setup() son reservas (POST): no pasan por la caché.
# Al final deja Integración con el TTL por defecto (el de compose.yaml).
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
SECRETO_INTERNO=$(grep -E '^SECRETO_INTERNO=' .env | head -1 | cut -d= -f2-)

anotar() { echo "$(date -u +%Y-%m-%dT%H:%M:%SZ) $*" | tee -a "$SALIDA"; }

# series <archivo>: guarda cada serie de rumbo_cache_operaciones_total{cache="solicitudes"} (una por
# réplica y resultado) como JSON {etiquetas: valor}.
series() {
  curl -s -u admin:admin -G --data-urlencode 'query=rumbo_cache_operaciones_total{cache="solicitudes"}'     "$GRAFANA/api/datasources/proxy/uid/prometheus/api/v1/query" |
    node -e 'let t = ""; process.stdin.on("data", (d) => (t += d)).on("end", () => {
      const r = (JSON.parse(t || "{}").data || {}).result || [];
      const o = {};
      for (const s of r) o[JSON.stringify(s.metric)] = Number(s.value[1]);
      process.stdout.write(JSON.stringify(o));
    });' > "$1"
}

# diferencia <antes> <después> <ttl>: hits, misses y errores de la corrida, serie por serie. Una
# serie que no estaba antes (réplica recién creada) cuenta entera; una que ya no está (el proceso
# anterior, todavía visible en Prometheus) no cuenta.
diferencia() {
  node -e 'const fs = require("fs");
    const a = JSON.parse(fs.readFileSync(process.argv[1])), d = JSON.parse(fs.readFileSync(process.argv[2]));
    const total = { hit: 0, miss: 0, error: 0 };
    for (const [k, v] of Object.entries(d)) total[JSON.parse(k).resultado] += v - (a[k] || 0);
    const n = total.hit + total.miss + total.error;
    console.log(`TTL ${process.argv[3]} → hits ${total.hit}, misses ${total.miss}, errores ${total.error}, ` +
      `hit rate ${n ? ((100 * total.hit) / n).toFixed(1) : 0} %`);' "$1" "$2" "$3"
}

# esperar_integracion: hasta que las dos réplicas estén sanas.
esperar_integracion() {
  for _ in $(seq 1 60); do
    local sanas=0
    for c in integracion-1 integracion-2; do
      [[ "$(docker inspect -f '{{.State.Health.Status}}' "$(docker compose ps -q "$c")" 2>/dev/null)" == healthy ]] && sanas=$((sanas + 1))
    done
    (( sanas == 2 )) && return 0
    sleep 2
  done
  anotar "las réplicas de Integración no quedaron sanas"; exit 1
}

for ttl in $TTLS; do
  anotar "=== TTL $ttl: recreo Integración con CACHE_TTL_SOLICITUDES=$ttl y reinicio Memcached"
  CACHE_TTL_SOLICITUDES="$ttl" docker compose up -d --no-deps --force-recreate integracion-1 integracion-2 > /dev/null 2>&1
  docker compose restart memcached > /dev/null 2>&1
  esperar_integracion
  # Una exportación completa con la réplica nueva antes de la primera lectura.
  sleep 75
  series "$EV/series-antes-$ttl.json"
  anotar "antes: $(cat "$EV/series-antes-$ttl.json")"

  anotar "k6: 20 traslados, cada uno cada 2 a 5 min, durante $DURACION"
  docker run --rm --network "$RED" -v "$DIR_HOST:/scripts" "$IMAGEN_K6" run -e SECRETO_INTERNO="$SECRETO_INTERNO" \
    -e DURACION="$DURACION" -e INTERVALO_MIN="${INTERVALO_MIN:-120}" -e INTERVALO_MAX="${INTERVALO_MAX:-300}"     /scripts/consulta-espaciada.js > "$EV/k6-ttl-$ttl.txt" 2>&1
  anotar "fin de k6 (salida en k6-ttl-$ttl.txt)"

  sleep 75
  series "$EV/series-despues-$ttl.json"
  anotar "después: $(cat "$EV/series-despues-$ttl.json")"
  diferencia "$EV/series-antes-$ttl.json" "$EV/series-despues-$ttl.json" "$ttl" | tee -a "$SALIDA"
done

anotar "vuelvo Integración al TTL por defecto"
docker compose up -d --no-deps --force-recreate integracion-1 integracion-2 > /dev/null 2>&1
