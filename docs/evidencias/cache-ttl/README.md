# Hit rate de la caché con consultas espaciadas (ADR-038)

Verifica [ADR-038](../../adr/ADR-038-ttl-de-la-cache-de-integracion.md): con el ritmo real de consulta (quien reservó mira su traslado cada algunos minutos), el TTL de 60 s de ADR-007 hace que todo sea miss, y con el de 10 min la mayoría de las consultas sale de la caché. **Es la versión corta de la medición** (una réplica, 15 min por corrida, en lugar de dos réplicas y 25 min) por falta de memoria en la máquina: ver abajo.

## Cómo se midió
- `pruebas/carga/cache-ttl.sh` con `pruebas/carga/consulta-espaciada.js` (ver [`pruebas/carga/README.md`](../../../pruebas/carga/README.md)).
- 20 traslados reservados en `setup()`; cada uno lo consulta un VU propio con `GET /traslados/{id}` cada 2 a 5 min al azar. Es el ritmo de "cada cierto tiempo", no una ráfaga.
- Una corrida con `CACHE_TTL_SOLICITUDES=60s` (ADR-007) y otra con `10m` (ADR-038). Cada una arranca con Integración recreada y Memcached reiniciado (caché vacía).
- Hit rate = diferencia de `rumbo_cache_operaciones_total{cache="solicitudes"}` por resultado, antes y después de cada corrida, serie por serie (solo series con una muestra en los últimos 70 s).

### Versión corta (la que se corrió)
El script está pensado para dos réplicas y 25 min por corrida (~55 min con todo el sistema y LGTM). En la máquina del grupo (7,6 GB de RAM) **no alcanzó la memoria**: la corrida completa se cortó a la mitad y Docker dejó de responder. Por eso se corrió una versión corta, el 08/12/2026:

```bash
REPLICAS=integracion-1 DURACION=15m bash pruebas/carga/cache-ttl.sh
```

- **Una réplica de Integración** (`integracion-1`), y k6 le pega directo, sin el balanceador. Para la caché da igual: las dos réplicas comparten el mismo Memcached, así que el hit rate no depende de cuántas haya.
- **15 min por corrida** en lugar de 25. Con consultas cada 2 a 5 min, cada traslado se consulta unas 4 veces en lugar de 6 o 7: alcanza para ver la diferencia entre 60 s y 10 min, pero el hit rate con 10 min queda **por debajo** del de una corrida más larga, porque la primera consulta de cada traslado siempre es miss y pesa más en una corrida corta.
- Solo los servicios que la medición usa: MySQL, MongoDB, RabbitMQ, Memcached, el mock de clima, Operaciones, Integración y LGTM con su MySQL de logs. Operaciones sin Solr (búsqueda deshabilitada, como en Render), que no interviene en la caché de Integración.

## Resultado
| TTL | Consultas (k6, todas `200`) | Hits | Misses | Hit rate | Latencia de la consulta (mediana / p95) |
| --- | --- | --- | --- | --- | --- |
| 60 s (ADR-007) | 88 | 0 | 88 | **0 %** | 3,97 ms / 51,6 ms |
| 10 min (ADR-038) | 88 | 59 | 29 | **67 %** | 2,41 ms / 45,8 ms |

- **Con 60 s no hubo ni un hit**: ninguna consulta llegó antes de que venciera la clave, porque nadie consulta su traslado más de una vez por minuto. La caché costaba una escritura en Memcached por consulta y no ahorraba nada.
- **Con 10 min, 2 de cada 3 consultas salen de la caché.** Los 29 misses son las 20 primeras consultas (una por traslado, caché vacía) más 9 de claves que vencieron durante la corrida: en cache-aside un hit no renueva el TTL, así que cada clave vence 10 min (más el jitter) después de guardarse, no después de la última consulta. Las guardadas en los primeros minutos vencen antes del minuto 15, y la consulta siguiente vuelve a ir a Operaciones. En una corrida más larga ese costo se reparte (un miss cada ~10 min por traslado) y el hit rate sube.
- **La latencia casi no cambia** (los dos casos son locales y Operaciones responde en pocos ms). Lo que se ahorra son las consultas a Operaciones, que es lo que la caché tiene que proteger (ADR-007).

Salidas: [`resultado.txt`](resultado.txt), [`k6-ttl-60s.txt`](k6-ttl-60s.txt), [`k6-ttl-10m.txt`](k6-ttl-10m.txt) (sin las líneas de progreso) y las series leídas (`series-*.json`).

**Corrección del cálculo de la corrida de 10 min.** La resta que imprimió el script (`hits 59, misses -59`) estaba mal: Integración se recrea con el mismo nombre, y la lectura "antes" tomó la serie del proceso anterior (88 misses de la corrida de 60 s), que Prometheus todavía mostraba. El contador del proceso nuevo arranca en 0, así que lo correcto es 59 hits y 29 misses. Se verificó en Prometheus: a las 13:38:03, la hora de esa lectura, `last_over_time(rumbo_cache_operaciones_total{cache="solicitudes"}[70s])` no devuelve ninguna serie. El script ahora lee así, y no vuelve a pasar.
