# Registro de decisiones arquitectónicas (ADR)

Cada decisión se conserva en un archivo independiente `ADR-NNN-titulo-corto.md`. Mientras un ADR no fue commiteado, se puede corregir en el mismo archivo dejando una línea "Revisión <fecha>: motivo"; una vez commiteado, cualquier cambio de decisión se registra con un ADR nuevo. **Si una decisión cambia, no se borra su historia**: el ADR anterior se marca como reemplazado y el nuevo indica qué decisión reemplaza y por qué fue necesario revisarla (consigna §5).

## Decisiones obligatorias
| # | Decisión | Entrega | ADR |
| --- | --- | --- | --- |
| D1 | Límites de los servicios | E1 (validación en E2) | [ADR-001](ADR-001-limites-de-los-servicios.md), validado en [ADR-013](ADR-013-validacion-d1-d3.md) |
| D2 | Arquitectura interna de los servicios | E2 | [ADR-010](ADR-010-estilos-internos.md) |
| D3 | Persistencia | E1 inicial (validación en E2) | [ADR-003](ADR-003-persistencia.md), motor reemplazado por [ADR-005](ADR-005-mysql-como-motor-relacional.md), validado en [ADR-013](ADR-013-validacion-d1-d3.md) |
| D4 | Consistencia y concurrencia | Presentación | [ADR-022](ADR-022-consistencia-y-concurrencia.md), orden de bloqueos con el outbox y traslado `PENDIENTE` en [ADR-039](ADR-039-traslado-pendiente.md), relay con un evento por transacción en [ADR-040](ADR-040-relay-un-evento-por-transaccion.md) |
| D5 | Comunicación entre servicios | E1 inicial (validación en E2) | [ADR-004](ADR-004-comunicacion-entre-servicios.md), validado en [ADR-016](ADR-016-validacion-d5.md), reserva síncrona en [ADR-021](ADR-021-capacidad-de-autoservicio.md) |
| D6 | Búsqueda | E2 | [ADR-011](ADR-011-busqueda.md), todas las palabras del texto (`mm=100%`) en [ADR-033](ADR-033-busqueda-todas-las-palabras.md) |
| D7 | Caché | E2 | [ADR-007](ADR-007-cache.md), sin guardar después de una lectura fallida en [ADR-036](ADR-036-ajustes-de-observabilidad-para-el-final.md), TTL de 10 min según el ritmo real de consulta en [ADR-038](ADR-038-ttl-de-la-cache-de-integracion.md) |
| D8 | Contrato propio | E1 (actualizar en E2 si cambió) | [ADR-002](ADR-002-contrato-propio.md), contrato reemplazado por [ADR-006](ADR-006-contrato-generico-v2.md) (v2), rutas sin versión en [ADR-019](ADR-019-contrato-sin-version-en-la-ruta.md) (3.0.0), autoservicio con reserva de franja en [ADR-021](ADR-021-capacidad-de-autoservicio.md) (4.0.0), ciclo reducido del traslado y contrato 4.0.1 en [ADR-024](ADR-024-alcance-de-la-presentacion.md), estado `PENDIENTE` y contrato 5.0.0 en [ADR-039](ADR-039-traslado-pendiente.md) |
| D9 | Consumo del proveedor | E2 | [ADR-012](ADR-012-consumo-clima.md), contrato del proveedor 2.0.1 en [ADR-020](ADR-020-contrato-clima-2.md) (copia 2.1.0 en [ADR-032](ADR-032-contrato-clima-2-1.md)), consulta en las reservas en [ADR-025](ADR-025-clima-en-las-reservas.md), condiciones visibles en la web en [ADR-034](ADR-034-clima-visible-en-la-web.md) |
| D10 | Resiliencia | E2 | [ADR-008](ADR-008-resiliencia.md), reconexión reemplazada por [ADR-017](ADR-017-reconexion-broker-y-balanceador.md), secreto interno y arranque en frío en la nube en [ADR-026](ADR-026-despliegue-en-render.md), monitor externo que la mantiene despierta en [ADR-030](ADR-030-monitor-externo-en-render.md), reintento de Integración a Operaciones en [ADR-035](ADR-035-reintento-integracion-operaciones.md), timeout por intento según el entorno en [ADR-037](ADR-037-timeout-por-entorno.md) |
| D11 | Observabilidad | E2 primera versión | [ADR-014](ADR-014-observabilidad.md), logs en MySQL en [ADR-023](ADR-023-logs-en-mysql.md), ajustes para el final (pedido abandonado como `499`, series en 0, healthcheck por TCP) en [ADR-036](ADR-036-ajustes-de-observabilidad-para-el-final.md) |
| D12 | Balanceo de carga | E2 | [ADR-009](ADR-009-balanceo.md), reintento y detección de réplicas caídas en [ADR-031](ADR-031-balanceador-solo-fallas-de-replica.md) |
| D13 | Capacidad y costos | E2 | [ADR-015](ADR-015-capacidad-y-costos.md) |

## Otras decisiones
| ADR | Decisión |
| --- | --- |
| [ADR-005](ADR-005-mysql-como-motor-relacional.md) | MySQL como motor relacional (reemplaza parcialmente a ADR-003) |
| [ADR-006](ADR-006-contrato-generico-v2.md) | Contrato genérico "Solicitar traslado" v2 (reemplaza parcialmente a ADR-002) |
| [ADR-017](ADR-017-reconexion-broker-y-balanceador.md) | Reconexión al broker sin terminar el proceso y resolución dinámica de réplicas en NGINX (reemplaza parcialmente a ADR-008) |
| [ADR-018](ADR-018-despliegue-en-la-nube.md) | Despliegue en la nube: Vercel para la web y Railway para el backend (reemplazada parcialmente por ADR-026) |
| [ADR-019](ADR-019-contrato-sin-version-en-la-ruta.md) | Rutas sin versión, públicas e internas; el contrato se versiona en su documento (reemplaza parcialmente a ADR-002 y ADR-006) |
| [ADR-020](ADR-020-contrato-clima-2.md) | Contrato de clima 2.0.1 del proveedor: ruta sin versión, timeouts sin cambios ante el servicio dormido (reemplaza parcialmente a ADR-012) |
| [ADR-021](ADR-021-capacidad-de-autoservicio.md) | Capacidad publicada de autoservicio: reservar una franja, contrato 4.0.0 (reemplaza parcialmente a ADR-002, ADR-004, ADR-006, ADR-008, ADR-009, ADR-014 y ADR-019) |
| [ADR-023](ADR-023-logs-en-mysql.md) | Logs en MySQL leídos por Grafana, escritos en lotes y en segundo plano (reemplaza parcialmente a ADR-014) |
| [ADR-024](ADR-024-alcance-de-la-presentacion.md) | Alcance implementado para la Presentación: flujo de reservas de franjas, ciclo reducido del traslado, se saca la revisión de solicitudes; Recursos en esqueleto (reemplaza parcialmente a ADR-001, ADR-011 y ADR-012) |
| [ADR-025](ADR-025-clima-en-las-reservas.md) | Clima del aeropuerto en las reservas: el aeropuerto se detecta por nombre o dirección; el clima se consulta asíncrono después de reservar y síncrono al pasar a `EN_CURSO`, con fail-open (reemplaza parcialmente a ADR-012 y ADR-020) |
| [ADR-026](ADR-026-despliegue-en-render.md) | Despliegue de la capacidad publicada en Render (plan gratuito), secreto interno entre el gateway y los servicios y arranque en frío (reemplaza parcialmente a ADR-018; el arranque en frío, reemplazado parcialmente por ADR-030) |
| [ADR-027](ADR-027-avisos-en-tiempo-real.md) | Avisos en tiempo real con Server-Sent Events (bonus): se persisten primero en MongoDB y el stream los consulta cada segundo, sin hub en memoria; avisos por rol u organización con `leido` compartido |
| [ADR-028](ADR-028-tests-de-punta-a-punta.md) | Tests de punta a punta en el CI (bonus): módulo Go `pruebas/e2e` con la librería estándar, solo por el gateway, contra el sistema levantado con Docker Compose; lo asíncrono se espera con sondeo y plazo |
| [ADR-029](ADR-029-aplicacion-web.md) | Aplicación web con React, Vite, TypeScript y Mantine: SPA servida por NGINX en local, cliente HTTP único con `Idempotency-Key` por intención, sesión en `sessionStorage` y avisos en tiempo real por SSE leído con `fetch`; no reserva franjas |
| [ADR-030](ADR-030-monitor-externo-en-render.md) | Monitor externo (UptimeRobot) que le pide `/salud` a los servicios de Render cada 5 minutos hasta la Presentación, porque un servicio dormido no despierta con el tráfico de otro servicio de Render (reemplaza parcialmente a ADR-026) |
| [ADR-031](ADR-031-balanceador-solo-fallas-de-replica.md) | El balanceador reintenta en la otra réplica y la saca de rotación solo por error de conexión o timeout; un `503` de una dependencia caída se devuelve tal cual (reemplaza parcialmente a ADR-009) |
| [ADR-032](ADR-032-contrato-clima-2-1.md) | Copia fijada del contrato de clima 2.1.0 del proveedor (suma el `500 INTERNAL_ERROR`, compatible; el adaptador no cambia) (reemplaza parcialmente a ADR-020) |
| [ADR-033](ADR-033-busqueda-todas-las-palabras.md) | La búsqueda exige todas las palabras del texto (`mm=100%`); el orden por defecto sigue siendo por fecha (reemplaza parcialmente a ADR-011) |
| [ADR-034](ADR-034-clima-visible-en-la-web.md) | Las condiciones actuales del aeropuerto se muestran en la web (`GET /clima` en Operaciones con el mismo adaptador y la misma caché; `503` honesto si el clima no responde) |
| [ADR-035](ADR-035-reintento-integracion-operaciones.md) | Integración reintenta sus llamadas a Operaciones (3 intentos de 1 s, backoff exponencial con jitter, tope de 4 s, misma `Idempotency-Key`), solo ante fallas transitorias y nunca con el breaker abierto (reemplaza parcialmente a ADR-004 y ADR-008) |
| [ADR-036](ADR-036-ajustes-de-observabilidad-para-el-final.md) | Un pedido que el que llamó ya abandonó se registra como `499` y `WARN`, no como `503` y `ERROR`; sin `Set` en Memcached después de un `Get` fallido; los contadores arrancan sus series en 0; healthcheck de MySQL por TCP (reemplaza parcialmente a ADR-007) |
| [ADR-037](ADR-037-timeout-por-entorno.md) | El timeout por intento de Integración a Operaciones se configura por entorno (1 s en local, 3 s en Render) y el tope de 4 s es el plazo de toda la llamada (reemplaza parcialmente a ADR-035) |
| [ADR-038](ADR-038-ttl-de-la-cache-de-integracion.md) | El TTL de la caché de Integración pasa de 60 s a 10 min (configurable con `CACHE_TTL_SOLICITUDES`, jitter de 0 a TTL/6): quien reservó consulta cada algunos minutos, la frescura la da la invalidación por evento y el TTL es la red de seguridad (reemplaza parcialmente a ADR-007) |
| [ADR-039](ADR-039-traslado-pendiente.md) | El traslado nace `PENDIENTE` y pasa a `PROGRAMADO` cuando el relay publica su evento, en la misma transacción que `publicado_en`; cancelado siendo `PENDIENTE`, se descartan sus eventos sin publicar y se escribe `estado_cambiado` en lugar de `cancelacion.registrada` (ningún aviso); orden de bloqueos solicitud → outbox; contrato 5.0.0 (reemplaza parcialmente a ADR-021, ADR-022 y ADR-024) |
| [ADR-040](ADR-040-relay-un-evento-por-transaccion.md) | El relay procesa cada evento del outbox en su propia transacción (bloquea su solicitud, publica con confirmación, marca `publicado_en`, pasa a `PROGRAMADO` y confirma): una solicitud queda retenida como máximo lo que tarda su mensaje, y una cancelación de otra solicitud de la misma vuelta no espera (reemplaza parcialmente a ADR-039) |

## Formato
```
# ADR-NNN — Título  (Dn si es obligatoria)
- Fecha:
- Estado: propuesta | aceptada | reemplazada por ADR-XXX (reemplaza a ADR-YYY: motivo)
- Contexto: qué problema concreto hay.
- Decisión: qué hacemos.
- Alternativas consideradas: y por qué no.
- Consecuencias / trade-offs: qué ganamos y qué pagamos.
- Cómo se verifica: prueba, métrica o demo.
```
