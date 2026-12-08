// Consulta espaciada por id (ADR-038): quien reservó consulta su traslado "cada cierto tiempo, no
// a cada rato" (observación del profesor en el final). Mide si la caché de Integración sirve con
// ese ritmo: con un TTL de 60 s (ADR-007) casi todo es miss; con el de ADR-038, casi todo es hit.
//
// En setup() se reservan TRASLADOS traslados. Después cada VU sigue a uno solo (VU n → traslado n)
// y lo consulta con GET /traslados/{id} cada 2 a 5 min al azar (INTERVALO_MIN y INTERVALO_MAX, en
// segundos), durante DURACION. No es una ráfaga: son ~0,1 consultas por segundo en total.
// El primer GET de cada VU se hace después de una espera al azar dentro del primer intervalo, para
// que los 20 no consulten a la vez.
//
// Lo corre cache-ttl.sh, una vez por TTL; el hit rate sale de rumbo_cache_operaciones_total. Como
// consulta-por-id.js, se ataca al balanceador de Integración dentro de la red de Docker, con los
// headers que pondría el gateway y el secreto interno (ADR-026).
//
// Uso:
//   docker run --rm --network rumbo_default -v "$PWD/pruebas/carga:/scripts" \
//     grafana/k6:1.3.0 run -e SECRETO_INTERNO=... /scripts/consulta-espaciada.js
import http from 'k6/http';
import { check, sleep } from 'k6';

const DESTINO = __ENV.DESTINO || 'http://balanceador-integracion';
const TRASLADOS = Number(__ENV.TRASLADOS || 20);
const INTERVALO_MIN = Number(__ENV.INTERVALO_MIN || 120);
const INTERVALO_MAX = Number(__ENV.INTERVALO_MAX || 300);
const DURACION = __ENV.DURACION || '25m';

const HEADERS = {
  'Content-Type': 'application/json',
  'X-Rumbo-Organizacion': 'org-almacenamiento',
  'X-Rumbo-Roles': 'sistema_externo',
  'X-Rumbo-Interno': __ENV.SECRETO_INTERNO,
};

export const options = {
  scenarios: {
    consultas: {
      executor: 'constant-vus',
      vus: TRASLADOS,
      duration: DURACION,
      gracefulStop: '0s',
    },
  },
  summaryTrendStats: ['avg', 'med', 'p(95)', 'p(99)', 'max'],
  setupTimeout: '60s',
};

// franjaAlAzar devuelve el inicio de una franja (8, 10, …, 18 h de Córdoba) entre mañana y dentro
// de 29 días, en RFC 3339 con -03:00.
function franjaAlAzar() {
  const dias = 1 + Math.floor(Math.random() * 29);
  const fecha = new Date(Date.now() - 3 * 3600 * 1000 + dias * 24 * 3600 * 1000).toISOString().slice(0, 10);
  const hora = String(8 + 2 * Math.floor(Math.random() * 6)).padStart(2, '0');
  return `${fecha}T${hora}:00:00-03:00`;
}

function nuevoTraslado(i) {
  return JSON.stringify({
    referencia_externa: `k6-espaciada-${Date.now()}-${i}`,
    cosa: { descripcion: 'cajas de mercadería seca', cantidad: 4, peso_kg: 80 },
    origen: { nombre: 'Depósito central', direccion: 'Av. Colón 1000, Córdoba' },
    destino: { nombre: 'Sucursal Nueva Córdoba', direccion: 'Obispo Trejo 300, Córdoba' },
    franja_inicio: franjaAlAzar(),
  });
}

function intervalo() {
  return INTERVALO_MIN + Math.random() * (INTERVALO_MAX - INTERVALO_MIN);
}

// setup reserva un traslado por VU.
export function setup() {
  const ids = [];
  for (let i = 0; i < TRASLADOS; i++) {
    const headers = Object.assign({ 'Idempotency-Key': crypto.randomUUID() }, HEADERS);
    const res = http.post(`${DESTINO}/traslados`, nuevoTraslado(i), { headers, tags: { fase: 'setup' } });
    if (res.status === 201) {
      ids.push(res.json('id'));
    }
  }
  if (ids.length < TRASLADOS) {
    throw new Error(`setup reservó ${ids.length} de ${TRASLADOS} traslados: ¿está levantado el sistema (con cupo alto)?`);
  }
  return { ids };
}

let primera = true;

export default function (datos) {
  if (primera) {
    primera = false;
    sleep(Math.random() * intervalo());
  }
  const id = datos.ids[(__VU - 1) % datos.ids.length];
  const res = http.get(`${DESTINO}/traslados/${id}`, { headers: HEADERS, tags: { operacion: 'consultar' } });
  check(res, { 'consulta 200': (r) => r.status === 200 });
  sleep(intervalo());
}
