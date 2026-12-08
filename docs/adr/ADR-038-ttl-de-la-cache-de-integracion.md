# ADR-038 — TTL de la caché de Integración según el ritmo real de consulta (D7) (reemplaza parcialmente a ADR-007)

- **Fecha:** 07/12/2026
- **Estado:** aceptada
- **Reemplaza parcialmente a:** [ADR-007](ADR-007-cache.md), en el **TTL** (60 s + jitter de 0 a 10 s) y en las respuestas a las **preguntas 3 y 6** del teórico 3. La caché, Memcached, el patrón cache-aside, la clave, la invalidación con `Delete` y la degradación siguen como en ADR-007, con el ajuste de [ADR-036](ADR-036-ajustes-de-observabilidad-para-el-final.md): no se hace el `Set` después de un `Get` fallido.

## Contexto
- En el examen final, el profesor observó sobre la caché de la consulta por id (`GET /traslados/{id}`): **"los que reservan no van a estar dándole al F5 todo el tiempo sino cada cierto tiempo"**.
- ADR-007 eligió 60 s pensando en un consumidor que hace polling seguido ("hasta una consulta por minuto"). Pero quien reservó vuelve a mirar su traslado cada algunos minutos. Con 60 s (70 s como máximo con el jitter), esa consulta encuentra la clave **siempre vencida**: todo es miss, cada lectura va a MongoDB y la caché no baja la latencia entre Integración y su base, que es para lo que está (teórico 3).
- **La caché no se saca.** El teórico 3 la justifica para bajar la latencia entre capas y servicios, y la consigna (§2.7) exige al menos una. Lo que está mal elegido es el TTL.
- ADR-007 ya combina las dos herramientas que recomienda el teórico 3: **"invalidación al escribir + TTL como red de seguridad"**. Cada evento de Operaciones y cada escritura propia (la cancelación) borran la clave después de actualizar MongoDB. La frescura ya la da la invalidación. El TTL solo importa si una invalidación se pierde.

## Las 7 preguntas del teórico 3 (cambian la 3 y la 6)
1, 2, 4, 5 y 7: como en ADR-007. Cambia el ritmo de la pregunta 2: quien reservó consulta **cada algunos minutos**, no cada segundos.

3. **¿Cuánto puede estar desactualizada?** En el caso normal, nada más que lo que tarda el evento: el `Delete` borra la clave cuando cambia el estado. **Solo si se pierde una invalidación**, la copia vieja puede durar hasta el TTL más el jitter: **hasta 11 min 40 s**. Esto pasa si el `Delete` falla por el timeout de 100 ms, o en la carrera clásica de cache-aside (un miss lee el estado viejo de MongoDB, llega el evento y borra, y recién después ese miss hace el `Set` con lo viejo). El daño es bajo: la caché solo sirve una lectura informativa, y la cancelación (la única operación del consumidor que cambia algo) siempre va a Operaciones, que es la fuente de verdad. Es la regla del teórico 3: **"la operación crítica valida contra la fuente"**. Un traslado mostrado como `PROGRAMADO` que en realidad ya está `EN_CURSO` se rechaza igual al cancelarlo (`409`).
6. **¿Qué pasa ante miss, expiración, evicción y caída?** Igual que en ADR-007: se lee de MongoDB y la caída de la caché nunca produce un error. Lo que cambia es **cuándo hay expiración**: con un TTL de 10 min, la consulta que vuelve dentro de los 10 min es un hit. Con 60 s, era un miss.

## Decisión
- **TTL de 10 min**, configurable con **`CACHE_TTL_SOLICITUDES`** (una duración de Go, como `10m`; por defecto `10m`), como `OPERACIONES_TIMEOUT_INTENTO` en [ADR-037](ADR-037-timeout-por-entorno.md). Sirve para medir el antes y el después sin tocar el código, y para ajustarlo si el ritmo de consulta resulta otro.
- **Jitter de 0 a TTL/6**: la misma proporción que 10 s sobre 60 s en ADR-007. Con 10 min, de 0 a 100 s. No tiene una variable propia: sale del TTL, así las claves siguen sin vencer todas juntas (cache stampede) con cualquier TTL.
- Se eligió 10 min porque cubre el ritmo de "cada cierto tiempo" (consultas cada 2 a 5 min) con margen, y deja la ventana de una invalidación perdida en el orden de minutos, no de horas.
- En la nube no cambia nada: no hay Memcached (ADR-026).

## Alternativas consideradas
- **Mantener 60 s.** Descartada: con el ritmo real de consulta, la caché casi nunca acierta (ver la medición) y no cumple su objetivo.
- **Sacar la caché.** Descartada: la consigna la exige y el teórico 3 la justifica para bajar la latencia entre servicios. El problema era el TTL, no la caché.
- **Sin TTL (solo invalidación).** Descartada: el teórico 3 lista "sin TTL ni capacidad" como anti-patrón. Una invalidación perdida dejaría la copia vieja para siempre.
- **TTL de horas.** Descartada: no gana hits con consultas cada pocos minutos y estira la ventana de una invalidación perdida.
- **Write-through o refresh-ahead para no depender del TTL.** Descartada por lo mismo que en ADR-007: borrar es más seguro que actualizar dos lugares, y refrescar por adelantado es trabajo inútil para claves que quizás nadie vuelve a pedir (teórico 3).

## Consecuencias
- **Ganamos:** la caché acierta con el ritmo real de consulta, así que Integración va a MongoDB solo en la primera consulta de cada traslado y después de cada cambio de estado.
- **Pagamos:**
  - si una invalidación se pierde, el consumidor puede ver un estado anterior durante hasta 11 min 40 s, en vez de 70 s. La operación crítica no depende de la caché;
  - más claves vivas al mismo tiempo en Memcached: una por traslado consultado en los últimos 10 min. Son documentos JSON chicos, del orden de 1 KB, y Memcached expulsa por LRU si le falta memoria (teórico 3: expulsión).

## Cómo se verifica
- **Tests** (`servicios/integracion/repositories/solicitudes_cache_test.go`): `TestCacheMissGuardaYHitNoConsultaMongo` comprueba el TTL por defecto (10 min + 0–100 s), y `TestCacheUsaElTTLConfigurado` comprueba que el TTL configurado llega a cada `Set` con un jitter de 0 a TTL/6 (60 s → 0–10 s; 10 min → 0–100 s; 30 min → 0–5 min).
- **Medición** (`pruebas/carga/consulta-espaciada.js` y `cache-ttl.sh`): 20 traslados, cada uno consultado cada 2 a 5 min al azar durante 25 min, una corrida con `CACHE_TTL_SOLICITUDES=60s` y otra con `10m`, leyendo `rumbo_cache_operaciones_total` por resultado. Esperado: con 60 s casi todo miss; con 10 min, todo hit salvo la primera consulta de cada traslado. Resultado en [`docs/evidencias/cache-ttl/`](../evidencias/cache-ttl/README.md).
