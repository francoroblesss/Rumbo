# Remedición de las reservas sobre la misma franja (30/11/2026)

Salidas de `node pruebas/carga/resumir-misma-franja.mjs` después de cada corrida de `bash pruebas/carga/ejecutar-misma-franja.sh`, en la misma notebook del [informe de la Presentación](../informe-presentacion.md) (Apple M2, 8 núcleos, 8 GB; Docker Desktop con 6,2 GB), con `FRANJA_CUPO_TRASLADOS=100000` y `FRANJA_CUPO_KG=100000000` y volúmenes limpios en cada corrida. El análisis está en el informe, sección "Remedición del 30/11/2026".

| Archivo | Código | Qué se levantó |
| --- | --- | --- |
| [`presentacion.txt`](presentacion.txt) | tag `presentacion` (f5c3278): con el indexador de Solr, sin el reintento de ADR-035 (timeout de 2 s) | `docker compose up -d --wait gateway memcached solr` |
| [`main.txt`](main.txt) | `main` (499c8fc): con el reintento de ADR-035 (1 s por intento, 3 intentos) | `docker compose up -d --wait gateway memcached solr` |
| [`main-sistema-completo.txt`](main-sistema-completo.txt) | `main` (499c8fc) | `docker compose up -d --wait` (los 17 contenedores, con el perfil `observabilidad`) |
| [`main-sin-solr.txt`](main-sin-solr.txt) | `main` (499c8fc) | `docker compose up -d --wait gateway memcached` (el procedimiento del informe original). **No representativa:** sin Solr, el indexador falla con cada evento (46 080 `WARN "mensaje no procesado"`) y le saca CPU a Operaciones. Se conserva porque muestra que el procedimiento original ya no alcanza desde que existe la búsqueda |

- En `presentacion.txt` la tabla de CPU sale vacía: `docker stats` no encontró los contenedores con el nombre de proyecto de esa carpeta (`rumbo-presentacion`). Las latencias, los errores y la verificación de la franja no dependen de eso.
- Al final de cada archivo, la verificación de la franja (`traslados_reservados` contra la cantidad de `201`) y, en las corridas de `main`, los logs de reintento y breaker de Integración.
- El mismo día, una corrida anterior con el sistema completo (después del recorrido manual de la consigna, con datos de prueba) dio 81,8 % de errores a 100 reservas/s sobre la misma franja, con 163 reintentos y 161 pedidos `499`; no se guardó su salida.
