# Traslado PENDIENTE con RabbitMQ caído (ADR-039)

Verifica [ADR-039](../../adr/ADR-039-traslado-pendiente.md) y R-48 con el sistema levantado en local, por el gateway y con el token del sistema externo, como un consumidor real. Script: [`pruebas/fallas/pendiente-sin-broker.sh`](../../../pruebas/fallas/pendiente-sin-broker.sh). Salida completa: `salida.txt` (se agrega al correrla).

## Escenarios
- **(a)** `docker compose stop rabbitmq` y reservar: el `201` dice `PENDIENTE` y el traslado sigue `PENDIENTE` mientras el broker no está. `docker compose start rabbitmq`: pasa solo a `PROGRAMADO` y el operador recibe "Reserva nueva".
- **(b)** Con el broker detenido, reservar y cancelar: `CANCELADO` en el momento y la franja recupera el lugar. Al volver el broker, el `aceptada` descartado no sale, no llega **ningún aviso** de ese traslado, y la API pública (copia de Integración) y la búsqueda (Solr) lo muestran `CANCELADO`.

## Resultado
**Pendiente (08/12/2026).** No se pudo correr todavía: al levantar el sistema completo en local (`docker compose up --build`, aun sin el perfil de observabilidad) la máquina se quedó sin memoria durante el build de las imágenes y Docker Desktop dejó de responder. Se va a correr construyendo las imágenes de a una y levantando solo los servicios que la prueba necesita; el resultado y `salida.txt` se agregan a este mismo PR.

Lo que ya está verificado sin el sistema levantado: los tests de Operaciones con MySQL real (testcontainers) de los dos escenarios a nivel adaptador (broker caído → `PENDIENTE`; cancelar un `PENDIENTE` → reserva `DESCARTADA` y `estado_cambiado` `CANCELADO`), la carrera relay–cancelación en los dos órdenes y 60 reservas + 40 cancelaciones concurrentes con el relay sin deadlocks (repetido 4 veces), y `go test ./...` de los 7 módulos con MySQL, MongoDB, Solr y RabbitMQ reales.
