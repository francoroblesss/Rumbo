# ADR-040 — El relay publica un evento por transacción (D4) (reemplaza parcialmente a ADR-039)

- **Fecha:** 08/12/2026
- **Estado:** aceptada
- **Reemplaza parcialmente a:** [ADR-039](ADR-039-traslado-pendiente.md), en **cómo bloquea el relay** (§4, pasos del relay) y en la consecuencia "el relay retiene el bloqueo de esas solicitudes mientras espera la confirmación del broker (... como máximo 5 s)". El estado `PENDIENTE`, la transición junto con `publicado_en`, el descarte al cancelar, el orden **solicitud → outbox** y el contrato 5.0.0 siguen como en ADR-039.

## Contexto
- Con ADR-039, el relay procesaba cada vuelta (hasta 100 eventos, `LoteRelay`) en **una sola transacción**. Al principio bloqueaba con `FOR UPDATE` las solicitudes de todos los `aceptada` de la vuelta, y las soltaba recién en el commit, después de publicar todos los eventos.
- Cada `Publicar` espera la confirmación del broker hasta 5 s (`TiempoConfirmacion` de `comun`). Por eso el "como máximo 5 s" de ADR-039 era **por mensaje**: con el broker **lento pero vivo**, una solicitud quedaba tomada mientras se confirmaban todos los mensajes de la vuelta, no solo el suyo.
- En ese lapso, una **cancelación** de un traslado `PENDIENTE` de esa vuelta espera el bloqueo de su solicitud. Integración corta cada intento a Operaciones a 1 s en local y a 3 s en la nube ([ADR-037](ADR-037-timeout-por-entorno.md)): la cancelación responde `503` aunque no tenga nada que ver con el mensaje que se está confirmando. No hay deadlock, y con el broker caído no pasa (`Publicar` falla en el acto), pero el bloqueo dura más que el trabajo que protege.
- Apareció al revisar un E2E que falló una vez en el CI del #49. Ese fallo fue lentitud del runner, no esto (la reserva no bloquea solicitudes existentes), pero la revisión mostró que ADR-039 subestimaba el tiempo de retención.
- Teórico 7: cada intento tiene su timeout y el plazo total manda. Una espera de bloqueo que depende de cuántos mensajes hay en la vuelta no se puede acotar con esos timeouts.

## Decisión
- **El relay procesa cada evento en su propia transacción** `READ COMMITTED`, en orden de id:
  1. lee sin bloquear hasta `LoteRelay` eventos pendientes (no publicados ni descartados);
  2. por cada uno, abre una transacción y, si es un `aceptada`, **bloquea su solicitud** (`FOR UPDATE`);
  3. relee esa fila del outbox con `FOR UPDATE SKIP LOCKED`. Si una cancelación la descartó mientras esperaba, o la tomó otra réplica (ADR-013), la saltea;
  4. publica con confirmación, marca `publicado_en`, llama al confirmador (`PENDIENTE → PROGRAMADO`) y **hace commit**.
- Así **una solicitud queda retenida como máximo lo que tarda la confirmación de su mensaje** (normalmente unos pocos ms, nunca más de 5 s). Lo que el bloqueo protege, que la transición vaya junto con `publicado_en` y que la cancelación y el relay no se crucen, es justo ese mensaje.
- **Se mantiene:**
  - el **orden de bloqueos** solicitud → outbox, el mismo que la cancelación (ADR-022, "siempre en el mismo orden");
  - el **orden de publicación**: ante el primer error de `Publicar` se corta la vuelta, lo publicado ya está confirmado y el resto sigue pendiente;
  - el ciclo del outbox del teórico 4 ("relay reintenta publicar → marca publicado") y la entrega at-least-once (teórico 2).
- Código: `servicios/operaciones/adaptadores/mysql/relay.go` (`PublicarPendientes` y `publicarUno`).

## Alternativas consideradas
- **Dejar la transacción por vuelta y documentarlo.** Descartada: una cancelación que no tiene nada que ver con el mensaje lento termina en `503`, y el tiempo de retención depende del tamaño de la vuelta, que nadie controla.
- **Achicar `LoteRelay` solo para los `aceptada`.** Descartada: baja la espera pero no la acota a un mensaje, y agrega un caso especial.
- **Publicar antes de bloquear la solicitud** y marcar después. Descartada: rompe ADR-039. Una cancelación podría descartar entre la publicación y la marca, y saldría "Reserva nueva" de un traslado ya cancelado, que es lo que R-48 prohíbe.
- **Bloquear la solicitud con `NOWAIT` o `SKIP LOCKED` en el relay.** Descartada: arregla que el relay espere a la cancelación, no que la cancelación espere al relay, que es el problema.
- **Subir el timeout por intento de Integración.** Descartada: corre el problema de lugar y alarga la espera del consumidor en todos los casos (ADR-037).

## Consecuencias
- **Ganamos:**
  - la retención de una solicitud queda acotada a su propio mensaje: una cancelación solo espera si el relay está publicando justo la reserva de ese traslado;
  - si el relay se cae después de publicar y antes del commit, se republica solo ese evento, no toda la vuelta: hay menos duplicados (los consumidores ya eran idempotentes).
- **Pagamos:**
  - un commit por evento en lugar de uno por vuelta: más escrituras del log de MySQL cuando hay muchos eventos juntos (las pruebas de carga llegaron a 100 reservas/s, con dos o tres eventos cada una). No se midió aparte: el relay ya publicaba de a uno, esperando la confirmación de cada mensaje, y un commit en MySQL local cuesta del mismo orden que esa confirmación;
  - una consulta más por evento (la relectura con bloqueo), que antes era una por vuelta.

## Cómo se verifica
- **MySQL real con testcontainers** (`adaptadores/mysql/pendiente_test.go`, `TestTrasladoPendiente`), subtest **"un evento por transacción: la cancelación de otra solicitud de la misma vuelta no espera"**:
  - dos reservas `PENDIENTE` (a y b) entran en la misma vuelta;
  - el `Publicar` falso se frena en la de a: el relay tiene tomada la solicitud de a y está esperando la confirmación;
  - la cancelación de b tiene que terminar enseguida (si tarda más de 3 s, falla). Con el relay de ADR-039 el test falla ("la cancelación de b esperó al relay"); con el de este ADR pasa;
  - al soltar el broker, a pasa a `PROGRAMADO` y de b solo sale su `estado_cambiado`.
- Siguen pasando los tests de ADR-039: la carrera en los dos órdenes sobre la **misma** solicitud (la cancelación sí espera al relay que publica su reserva, y al revés) y `TestPendienteSinDeadlocks` (60 reservas y 40 cancelaciones concurrentes con el relay, sin errores y con el invariante cumplido).
