# Resumen de k6 de la caída provocada

Generado por `pruebas/fallas/resumir.mjs` a partir de `k6.json`. Minuto 0 = primer pedido (2026-12-01T00:07:10.185Z). Horas en UTC. Incluye las reservas de `setup()` (minuto 0).

## Totales
| operación | 200 | 201 | total |
| --- | --- | --- | --- |
| reservar | 0 | 103 | 103 |
| consultar | 97 | 0 | 97 |
| disponibilidad | 24 | 0 | 24 |

## Hitos de las reservas
| hito | hora (UTC) | duración |
| --- | --- | --- |

## Por minuto
| minuto | desde (UTC) | operación | 200 | 201 |
| --- | --- | --- | --- | --- |
| 0 | 00:07:10 | reservar | 0 | 27 |
| 0 | 00:07:10 | consultar | 21 | 0 |
| 0 | 00:07:10 | disponibilidad | 6 | 0 |
| 1 | 00:08:10 | reservar | 0 | 24 |
| 1 | 00:08:10 | consultar | 24 | 0 |
| 1 | 00:08:10 | disponibilidad | 6 | 0 |
| 2 | 00:09:10 | reservar | 0 | 24 |
| 2 | 00:09:10 | consultar | 24 | 0 |
| 2 | 00:09:10 | disponibilidad | 6 | 0 |
| 3 | 00:10:10 | reservar | 0 | 24 |
| 3 | 00:10:10 | consultar | 24 | 0 |
| 3 | 00:10:10 | disponibilidad | 6 | 0 |
| 4 | 00:11:10 | reservar | 0 | 4 |
| 4 | 00:11:10 | consultar | 4 | 0 |
| 4 | 00:11:10 | disponibilidad | 0 | 0 |

## Duración de las reservas por minuto y estado (ms, medida por k6)
| minuto | estado | pedidos | p50 | p95 | máximo |
| --- | --- | --- | --- | --- | --- |
| 0 | 201 | 27 | 18 | 36 | 39 |
| 1 | 201 | 24 | 19 | 37 | 40 |
| 2 | 201 | 24 | 23 | 49 | 68 |
| 3 | 201 | 24 | 24 | 37 | 54 |
| 4 | 201 | 4 | 19 | 33 | 33 |
