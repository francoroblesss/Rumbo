# Hit rate de la caché con consultas espaciadas (ADR-038)

Verifica [ADR-038](../../adr/ADR-038-ttl-de-la-cache-de-integracion.md): con el ritmo real de consulta (quien reservó mira su traslado cada algunos minutos), el TTL de 60 s de ADR-007 hace que casi todo sea miss, y con el de 10 min casi todo es hit.

## Cómo se midió
- `pruebas/carga/cache-ttl.sh` con `pruebas/carga/consulta-espaciada.js` (ver [`pruebas/carga/README.md`](../../../pruebas/carga/README.md)).
- 20 traslados reservados en `setup()`; cada uno lo consulta un VU propio con `GET /traslados/{id}` cada 2 a 5 min al azar, durante 25 min. Es el ritmo de "cada cierto tiempo", no una ráfaga.
- Una corrida con `CACHE_TTL_SOLICITUDES=60s` (ADR-007) y otra con `10m` (ADR-038). Cada una arranca con las réplicas de Integración recreadas y Memcached reiniciado (caché vacía).
- Hit rate = diferencia de `rumbo_cache_operaciones_total{cache="solicitudes"}` por resultado, antes y después de cada corrida, serie por serie.

## Resultado
Pendiente: se completa al correr la medición.
