# Traslado PENDIENTE con RabbitMQ caído (ADR-039)

Verifica [ADR-039](../../adr/ADR-039-traslado-pendiente.md) y R-48 con el sistema levantado en local, por el gateway y con el token del sistema externo, como un consumidor real. Script: [`pruebas/fallas/pendiente-sin-broker.sh`](../../../pruebas/fallas/pendiente-sin-broker.sh). Salida completa: [`salida.txt`](salida.txt).

## Escenarios
- **(a)** `docker compose stop rabbitmq` y reservar: el `201` dice `PENDIENTE` y el traslado sigue `PENDIENTE` mientras el broker no está. `docker compose start rabbitmq`: pasa solo a `PROGRAMADO` y el operador recibe "Reserva nueva".
- **(b)** Con el broker detenido, reservar y cancelar: `CANCELADO` en el momento y la franja recupera el lugar. Al volver el broker, el `aceptada` descartado no sale, no llega **ningún aviso** de ese traslado, y la API pública (copia de Integración) y la búsqueda (Solr) lo muestran `CANCELADO`.

## Resultado
**Pasa (08/12/2026, local, sin el perfil de observabilidad).** Los dos escenarios dieron lo esperado:

| | Con RabbitMQ detenido | Al volver el broker |
| --- | --- | --- |
| **(a)** reservar | `201 PENDIENTE`; a los 10 s la API pública sigue `PENDIENTE`; outbox: `aceptada` pendiente; 0 avisos | `PROGRAMADO` a los 3 s de que RabbitMQ quedó sano; outbox: `aceptada` y `estado_cambiado` publicados; **1 aviso "Reserva nueva" al operador**; Solr `PROGRAMADO` |
| **(b)** reservar y cancelar | `201 PENDIENTE` y cancelación `CANCELADO` (no tardía) en el momento; outbox: `aceptada` **DESCARTADO**, `estado_cambiado` pendiente | el `aceptada` sigue `DESCARTADO` (no salió), `estado_cambiado` publicado; **0 avisos** de ese traslado después de 30 s; API pública y Solr `CANCELADO` |

En (b) la API pública ya muestra `CANCELADO` antes de que vuelva el broker porque Integración actualiza su copia con la respuesta síncrona de la cancelación; Solr lo refleja cuando llega el `estado_cambiado`.

Cómo se corrió: por falta de memoria en la máquina se construyeron solo las imágenes que cambian en este PR (Operaciones e Integración) y se reusaron las de los servicios sin cambios; se levantó todo menos la web, LGTM y `mysql-logs`, que la prueba no usa.

También pasan, con MySQL real (testcontainers), la carrera relay–cancelación en los dos órdenes y 60 reservas + 40 cancelaciones concurrentes con el relay sin deadlocks (repetido 4 veces).
