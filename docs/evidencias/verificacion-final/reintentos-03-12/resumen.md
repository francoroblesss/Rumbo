# Resumen de k6 de la caída provocada

Generado por `pruebas/fallas/resumir.mjs` a partir de `k6.json`. Minuto 0 = primer pedido (2026-12-03T19:18:24.820Z). Horas en UTC. Incluye las reservas de `setup()` (minuto 0).

## Totales
| operación | 200 | 201 | total |
| --- | --- | --- | --- |
| reservar | 0 | 103 | 103 |
| consultar | 97 | 0 | 97 |
| disponibilidad | 25 | 0 | 25 |

## Hitos de las reservas
| hito | hora (UTC) | duración |
| --- | --- | --- |

## Por minuto
| minuto | desde (UTC) | operación | 200 | 201 |
| --- | --- | --- | --- | --- |
| 0 | 19:18:24 | reservar | 0 | 27 |
| 0 | 19:18:24 | consultar | 21 | 0 |
| 0 | 19:18:24 | disponibilidad | 6 | 0 |
| 1 | 19:19:24 | reservar | 0 | 24 |
| 1 | 19:19:24 | consultar | 24 | 0 |
| 1 | 19:19:24 | disponibilidad | 6 | 0 |
| 2 | 19:20:24 | reservar | 0 | 24 |
| 2 | 19:20:24 | consultar | 24 | 0 |
| 2 | 19:20:24 | disponibilidad | 6 | 0 |
| 3 | 19:21:24 | reservar | 0 | 24 |
| 3 | 19:21:24 | consultar | 24 | 0 |
| 3 | 19:21:24 | disponibilidad | 6 | 0 |
| 4 | 19:22:24 | reservar | 0 | 4 |
| 4 | 19:22:24 | consultar | 4 | 0 |
| 4 | 19:22:24 | disponibilidad | 1 | 0 |

## Duración de las reservas por minuto y estado (ms, medida por k6)
| minuto | estado | pedidos | p50 | p95 | máximo |
| --- | --- | --- | --- | --- | --- |
| 0 | 201 | 27 | 36 | 611 | 1004 |
| 1 | 201 | 24 | 34 | 66 | 1267 |
| 2 | 201 | 24 | 39 | 134 | 985 |
| 3 | 201 | 24 | 33 | 46 | 68 |
| 4 | 201 | 4 | 32 | 37 | 37 |
