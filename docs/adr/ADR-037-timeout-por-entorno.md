# ADR-037 — El timeout por intento de Integración a Operaciones depende del entorno (D5, D10) (reemplaza parcialmente a ADR-035)

- **Fecha:** 03/12/2026
- **Estado:** aceptada
- **Reemplaza parcialmente a:** [ADR-035](ADR-035-reintento-integracion-operaciones.md), en el "1 s por intento" (pasa a ser el valor por defecto) y en el tope de 4 s (pasa a ser el plazo de toda la llamada, no solo el límite para empezar otro intento). Los 3 intentos, el backoff con jitter, la clasificación de fallas, el breaker y la misma `Idempotency-Key` siguen como en ADR-035.

## Contexto
- La nube volvió el 03/12, después de la suspensión por la cuota de Render (ADR-030). Al probar la capacidad publicada con Postman, **toda reserva respondía `503`**: el token y la disponibilidad andaban, la reserva no.
- **Medido en la nube** (logs de Render y `curl`, 03/12/2026 ~20:00 UTC):
  - cada intento de reserva se cortaba entre **914 y 984 ms**, en pasos distintos de la transacción ("leer franja", "guardar franja", "guardar traslado"): Operaciones registraba `499` y `WARN` (ADR-036) y la transacción no se confirmaba;
  - la reserva respondía `503` en **3,1–3,8 s** (tres intentos de 1 s más las esperas); la siguiente, en 0,5 s, con el breaker ya abierto;
  - `GET /internas/disponibilidad`, una sola lectura, tardaba **310–823 ms** en Operaciones.
- **Causa:** en la nube, Operaciones (Render) habla con MySQL en Aiven por internet, con TLS: cada consulta cuesta del orden de 100 ms, y la reserva hace unas ocho dentro de la transacción (ADR-022). El "1 s por intento" de ADR-035 se eligió con la latencia **local** (p99 ≤ 139 ms) y se desplegó solo con `autoDeploy` el 23/11, con la nube ya suspendida: nunca se probó en Render. Con el timeout anterior (2 s, sin reintento) la reserva andaba en la nube (`docs/evidencias/presentacion/render.txt`, 08/11).
- Es el riesgo que ADR-035 dejó anotado ("un timeout de 1 s deja menos margen si Operaciones se vuelve lenta") y que la remedición del 30/11 vio en local con el sistema completo ([informe](../capacidad/informe-presentacion.md#remedición-del-30112026-examen-final)).
- El teórico 7 lista como anti-patrones **"mismo timeout para todo"** y **"copiar umbrales"**: el timeout sale de la latencia medida del entorno, y la de Render con Aiven no es la de Docker en una notebook. También pide **propagar el deadline restante**: el tope de 4 s de ADR-035 solo impedía empezar otro intento (`WithMaxElapsedTime` de `cenkalti/backoff`), no cortaba el que estaba en curso. Con intentos de 1 s el peor caso era ~3,9 s; con intentos más largos, un segundo intento podía pasarse de los 5 s del gateway.

## Decisión
- **El timeout por intento se configura por entorno** con `OPERACIONES_TIMEOUT_INTENTO` (una duración de Go, como `1s` o `3s`):
  - **por defecto, 1 s** (local y CI): el comportamiento de ADR-035 no cambia;
  - **en Render, 3 s** (`render.yaml`): cubre la reserva en la nube con margen.
- **El tope de 4 s es el plazo de toda la llamada:** `context.WithTimeout(ctx, 4 s)` alrededor de los intentos, y cada intento usa lo que queda. En Render, el primer intento tiene 3 s y, si falla, el segundo solo los ~0,8 s que quedan; la respuesta nunca pasa de los 5 s del gateway.
- Lo demás sigue igual: 3 intentos como máximo, backoff exponencial con jitter, solo ante fallas transitorias, breaker por intento y la misma `Idempotency-Key`.

## Alternativas consideradas
- **Volver a 2 s para todos los entornos.** Descartada: en local, 1 s detecta antes una Operaciones colgada (la reserva tarda p99 ≤ 139 ms), y 2 s seguiría siendo un umbral elegido sin medir la nube.
- **Subir el timeout sin acotar el plazo total.** Descartada: con 3 s por intento, un segundo intento terminaba a los ~6,2 s (lo muestra el test `TestElTopeCortaElIntentoEnCurso` sin el plazo) y el gateway ya habría respondido `504`.
- **Bajar la latencia de la reserva en la nube** (MySQL en la misma región que Render, o un plan pago con red privada). Descartada por ahora: es un cambio de infraestructura y de costos (ADR-015, ADR-026) que no entra antes del examen; queda como la mejora de fondo.
- **Sacar el reintento en la nube.** Descartada: el problema no es reintentar, es que ningún intento llega a terminar; con 3 s el primer intento alcanza y el reintento sigue cubriendo los cortes breves.

## Consecuencias
- **Ganamos:** la reserva vuelve a andar en la nube, el timeout de cada entorno sale de su latencia medida y el plazo total queda garantizado por el contexto, no por la aritmética de los intentos.
- **Pagamos:**
  - en la nube, con Operaciones colgada, el primer intento espera hasta 3 s antes de reintentar; el breaker se abre igual con las fallas y desde ahí el `503` es inmediato;
  - en la nube hay en la práctica un intento largo y uno corto: un corte breve de Operaciones se absorbe solo si dura menos que lo que queda del plazo;
  - una variable de entorno más, que tiene que coincidir con la latencia de cada entorno: si la nube cambia de región o de proveedor de base, hay que volver a medirla.

## Cómo se verifica
- Tests de `clients` (con `httptest`): `TestUnaReservaLentaEntraConUnTimeoutMayor` (una reserva de 1,5 s entra en un intento con 2 s) y `TestElTopeCortaElIntentoEnCurso` (con intentos de 3 s y un Operaciones colgado, la llamada termina a los 4 s con 2 intentos; sin el plazo total tardaba 6,2 s). Los tests de ADR-035 siguen pasando con 1 s. `go test ./...` de Integración en verde (03/12/2026).
- En la nube, después del despliegue: la colección de Postman (`POST /traslados` dos veces con la misma clave) tiene que dar `201` con el mismo `id`, y en los logs de Render, `request atendida` de `/internas/reservas` con `estado_http` 201. El resultado queda en [`docs/evidencias/final.md`](../evidencias/final.md).
