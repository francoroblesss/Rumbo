# ADR-039 — El traslado nace PENDIENTE y pasa a PROGRAMADO cuando el broker confirma su evento (D4, D5, D8) (reemplaza parcialmente a ADR-021, ADR-022 y ADR-024)

- **Fecha:** 07/12/2026
- **Estado:** aceptada — **cómo bloquea el relay** (§4: una transacción por vuelta, con las solicitudes de todos sus `aceptada` tomadas hasta el commit) y la consecuencia "como máximo 5 s" quedan **reemplazados por [ADR-040](ADR-040-relay-un-evento-por-transaccion.md)**: el relay procesa un evento por transacción, y una solicitud queda retenida como máximo lo que tarda su mensaje.
- **Reemplaza parcialmente a:**
  - [ADR-021](ADR-021-capacidad-de-autoservicio.md): la reserva responde `201` con el traslado **`PENDIENTE`**, no `PROGRAMADO`. Ya no vale "se mantuvo `PROGRAMADO` como estado inicial". El contrato pasa a la 5.0.0;
  - [ADR-024](ADR-024-alcance-de-la-presentacion.md): el ciclo reducido del traslado pasa a ser `PENDIENTE → PROGRAMADO → EN_CURSO → COMPLETADO`, o `CANCELADO`;
  - [ADR-022](ADR-022-consistencia-y-concurrencia.md):
    - el **orden de los bloqueos** suma el outbox: **solicitud → franja → outbox** al cancelar y **solicitudes → outbox** en el relay;
    - la fila "RabbitMQ caído": la reserva se confirma igual, pero queda `PENDIENTE` hasta que el broker vuelve.

## Contexto
- En el examen final, los profesores observaron que un traslado pasa por `PROGRAMADO → EN_CURSO → COMPLETADO` y que una reserva hecha con RabbitMQ caído aparece `PROGRAMADO` aunque nadie se enteró de ella. Pidieron un estado **`PENDIENTE`** antes de `PROGRAMADO`.
- **Hoy**, la reserva es síncrona (ADR-021): Operaciones bloquea la franja y guarda la reserva y su evento `operaciones.solicitud.aceptada` en el outbox, en una sola transacción (ADR-022). El relay publica cada 500 ms. Con el broker caído, la reserva queda confirmada y el evento espera.
  - Mientras tanto, ni Notificaciones (el aviso "Reserva nueva" al operador), ni el clima (ADR-025), ni la búsqueda (Solr), ni la copia de Integración saben que existe.
  - Igual se informaba `PROGRAMADO`. El teórico 4 dice que **"async no elimina la responsabilidad de informar estado"**: el estado tiene que decir la verdad.
- **Agregado del profesor:** si se reserva con el broker caído y después se cancela, al volver RabbitMQ el relay publica `aceptada` y `cancelacion.registrada`, y Notificaciones genera "Reserva nueva" y después "Traslado cancelado". **En ese caso no tiene que llegar ningún aviso**: para eso existe `PENDIENTE`.

## Decisión

### 1. Estado nuevo y regla R-48
- **`PENDIENTE`**: reservado (la franja ya está tomada y Rumbo se comprometió), pero el evento de la reserva todavía no salió del outbox. El invariante es **`PENDIENTE` ⇔ el `aceptada` de esa solicitud no está publicado ni descartado**.
- No es `PENDIENTE_HORARIO` (dominio §10), que es un estado del tramo de vuelta a confirmar. El nombre que pidieron los profesores es `PENDIENTE`; la tabla del dominio aclara la diferencia.
- Qué operaciones acepta un traslado `PENDIENTE`:

  | Operación | Con un traslado `PENDIENTE` | Por qué |
  | --- | --- | --- |
  | Cancelar (R-45) | **Sí**, en el momento, y libera la franja | La franja ya está tomada: el cliente tiene que poder devolverla |
  | Iniciar (R-47) | **No**: `409 ESTADO_NO_PERMITE_OPERACION` | Nadie se enteró del traslado, así que no puede salir |
  | Contrapropuesta | No existe desde ADR-024 | — |
  | Clima (ADR-025) | Se revisa igual que en `PROGRAMADO` | El consumidor del clima puede recibir el `aceptada` antes de que el relay confirme la transición |
  | Búsqueda y filtros | `PENDIENTE` es un valor válido de `estado` y `estado_traslado` | — |

### 2. La transición la hace el relay, en la misma transacción que `publicado_en`
- El relay ya publica con **publisher confirms**: que `Publicar` termine bien significa que RabbitMQ recibió el evento.
- Después de marcar `publicado_en` del `aceptada`, el relay llama a `ConfirmarPublicacion` de la aplicación, **en su misma transacción**. Esa llamada pasa el traslado a `PROGRAMADO` (versión 2) y agrega al outbox un `operaciones.traslado.estado_cambiado`.
- Se confirman las dos cosas juntas o ninguna, que es lo que garantiza el outbox (teórico 2). El relay no conoce las reglas: recibe la aplicación como un puerto (`ConfirmadorPublicacion`), así que el núcleo sigue sin depender del adaptador (hexagonal, teórico 8).
- **Si el relay publica dos veces** (se cae después de publicar y antes del commit): la transacción se deshace, el `aceptada` vuelve a salir y los consumidores lo ignoran por la versión. La transición se aplica una sola vez porque **solo pasa de `PENDIENTE` a `PROGRAMADO`**: es la idempotencia por **máquina de estados** del teórico 4 ("solo `pendiente → emitida`").
- **El `201` devuelve `PENDIENTE`**, que es lo que hay cuando la transacción de la reserva confirma. Un reintento con la misma `Idempotency-Key` devuelve la misma respuesta, porque idempotencia significa misma respuesta.
- **Integración se entera** por el `estado_cambiado` (versión 2), con su consumidor de siempre: `AplicarVista` compara versiones y borra la clave de la caché (ADR-007). No hay código nuevo.
- Con el broker sano, el cambio tarda menos de un segundo (dos vueltas del relay). No se chequea la salud del broker al reservar: sería una carrera, porque el broker puede caerse un instante después del chequeo.

### 3. Cancelar un traslado PENDIENTE no genera avisos
En la misma transacción de la cancelación:
- el traslado pasa a `CANCELADO` y la franja recupera el lugar, como siempre;
- los eventos de esa solicitud que siguen sin publicar (el `aceptada`) se marcan **`descartado_en`**. No se borran: queda el historial;
- **en lugar de `operaciones.cancelacion.registrada`** (que genera "Traslado cancelado" y "Cancelación tardía"), se escribe **`operaciones.traslado.estado_cambiado` con `CANCELADO`**.

Qué hace cada consumidor con eso:

| Consumidor | Qué recibe | Resultado |
| --- | --- | --- |
| Notificaciones | Solo `estado_cambiado` `CANCELADO` | Su regla solo avisa en `EN_CURSO` y `COMPLETADO`: **ningún aviso** (lo fija `TestAvisosParaEstadoSinAviso`) |
| Integración (copia y caché) | `estado_cambiado` `CANCELADO`, versión 2 | Si canceló por la API pública, ya lo tenía por su escritura propia y lo ignora por la versión. **Si canceló el cliente desde la web (CA-39), es la única forma de enterarse** |
| Búsqueda (Solr) | `estado_cambiado` `CANCELADO` | Lo indexa `CANCELADO`, igual que la reindexación desde MySQL (`POST /admin/reindexacion`) |
| Clima (Operaciones) | Nada: solo consume `aceptada`, que se descartó | No consulta el clima de un traslado cancelado |
| Recursos | Nada: no consume eventos en esta etapa | — |

**Consecuencia: un traslado cancelado siendo `PENDIENTE` no genera ningún aviso** (R-48).

### 4. Orden de bloqueos: la carrera entre el relay y la cancelación
- **Todos bloquean en el mismo orden: primero la solicitud y después el outbox.**
  - **Cancelar:** solicitud (`FOR UPDATE`), después franja y al final el outbox (`UPDATE … SET descartado_en`, por el índice `(agregado_id, publicado_en)`).
  - **Relay:**
    1. lee sin bloquear qué eventos están pendientes;
    2. bloquea, ordenadas por id, las solicitudes de los `aceptada` de ese lote;
    3. bloquea esas filas del outbox (`FOR UPDATE SKIP LOCKED`), descartando las que se marcaron mientras esperaba;
    4. publica, marca y confirma.
  - La transacción del relay va en `READ COMMITTED`: sin bloqueos de rango, no frena los `INSERT` al outbox de las reservas.
- **El bloqueo de la solicitud decide quién va primero, y pasa una de dos cosas, nunca las dos:**
  - **gana el relay:** publica y confirma con la solicitud tomada. La cancelación espera y, cuando entra, el traslado ya es `PROGRAMADO`: es una cancelación normal, con `cancelacion.registrada` y su aviso;
  - **gana la cancelación:** descarta con la solicitud tomada. El relay espera en el paso 2 y, cuando entra, el `aceptada` está descartado y no lo publica.
- **Deadlocks:** ninguna transacción toma el outbox y después la solicitud o la franja, así que no se forma un ciclo (ADR-022: "siempre en el mismo orden").

### 5. Migración `0003_outbox_descartados`
- `outbox` suma `agregado_id` (con el índice `(agregado_id, publicado_en)`) y `descartado_en`. Las filas existentes toman `agregado_id` del sobre JSON.
- Sin `agregado_id` indexado, la cancelación tendría que recorrer el outbox buscando dentro del JSON y bloquearía todas sus filas.
- El relay y `rumbo_outbox_pendientes` cuentan `publicado_en IS NULL AND descartado_en IS NULL`.

### 6. Contrato 5.0.0, no compatible
- La política de [ADR-019](ADR-019-contrato-sin-version-en-la-ruta.md) dice textualmente que **agregar estados** es incompatible: un consumidor que valida el enum cerrado fallaría con `PENDIENTE`.
- Se sube a la **versión mayor 5.0.0**, con migración coordinada con el grupo consumidor (se les avisa y se actualiza el mock). La 4.0.1 queda en `docs/contracts/traslados-v4.yaml`.

## Alternativas consideradas
- **Filtrar en Notificaciones** (no avisar de una reserva que después se canceló). Descartada:
  - Notificaciones recibe el `aceptada` antes que la cancelación y no puede saber que viene una. Tendría que guardar estado y demorar cada "Reserva nueva" hasta estar segura, lo que es un problema de orden y de tiempo, no una regla;
  - el problema está en Operaciones, que es la única que sabe que nadie se enteró de la reserva: la decisión va donde está la información (teórico 8: el agregado protege sus invariantes);
  - el `aceptada` igual llegaría a los demás consumidores: el clima consultaría por un traslado cancelado.
- **"Cero eventos"** al cancelar un traslado `PENDIENTE` (descartar y no escribir nada). Descartada: la **copia de Integración** y el **índice de búsqueda** quedarían inconsistentes.
  - Si el cliente cancela desde la web (CA-39), Integración no se entera y el sistema externo ve el traslado `PENDIENTE` para siempre.
  - Solr nunca lo indexa, pero la reindexación (`POST /admin/reindexacion`) lo agregaría `CANCELADO`: el índice dependería de si alguien reindexó.
  - `estado_cambiado` con `CANCELADO` los mantiene consistentes sin generar avisos.
- **Que Operaciones consuma su propio `aceptada`** y recién ahí pase a `PROGRAMADO`. Descartada: no toca el relay, pero rompe el invariante. El evento ya salió y el traslado sigue `PENDIENTE` hasta que alguien lo consume; y si ese mensaje terminara en la DLQ, quedaría `PENDIENTE` para siempre.
- **Esperar al relay dentro de la reserva** para responder `PROGRAMADO`. Descartada: le suma latencia a la operación crítica y la acopla al broker, que es justo lo que el outbox desacopla (teórico 4).
- **Chequear la salud del broker al reservar.** Descartada: es una carrera, porque el broker puede caerse justo después del chequeo. Lo que importa es si el evento salió, y eso lo sabe el relay.
- **Derivar `PENDIENTE` al leer** (mirando el outbox) sin guardarlo. Descartada: la copia de Integración y Solr no lo verían sin un evento, y los filtros por estado no funcionarían.
- **Borrar los eventos descartados.** Descartada: se pierde el historial de lo que pasó.

## Consecuencias
- **Ganamos:**
  - el estado dice la verdad: `PROGRAMADO` significa que el resto de Rumbo ya se enteró;
  - con el broker caído, el consumidor ve `PENDIENTE` en lugar de una promesa que todavía no se propagó;
  - cancelar antes de que se propague no deja avisos contradictorios;
  - la transición conserva las garantías del outbox: es atómica con `publicado_en` y no se duplica.
- **Pagamos:**
  - un estado del dominio depende de la infraestructura: con el broker caído, un traslado no se puede iniciar hasta que vuelve;
  - el relay retiene el bloqueo de esas solicitudes mientras espera la confirmación del broker (normalmente unos pocos ms; como máximo 5 s, el `TiempoConfirmacion` de `comun`). En ese lapso, una cancelación de esa misma solicitud espera. Con el broker caído, `Publicar` falla en el acto y los bloqueos se sueltan enseguida;
  - un evento más por reserva (`estado_cambiado` `PROGRAMADO`) y una versión más;
  - un cambio de contrato incompatible (5.0.0) que hay que coordinar con el consumidor;
  - la "Cancelación tardía" no le llega al operador si el traslado se canceló siendo `PENDIENTE`: el operador tampoco se había enterado de la reserva.

## Cómo se verifica
- **Dominio** (`dominio/solicitud_test.go`): la reserva nace `PENDIENTE`; `ConfirmarProgramacion` solo actúa una vez y nunca sobre un cancelado; un `PENDIENTE` no se inicia; cancelar uno pide descartar y devuelve `estado_cambiado`.
- **Aplicación** (`aplicacion/solicitudes_test.go`, `TestTrasladoPendiente`): la confirmación repetida no duplica, la cancelación descarta y no escribe `cancelacion.registrada`, y el clima se revisa con el traslado `PENDIENTE`.
- **MySQL real con testcontainers** (`adaptadores/mysql/pendiente_test.go`):
  - la migración 0003;
  - la transición junto con `publicado_en`;
  - el broker caído;
  - la cancelación de un traslado `PENDIENTE`;
  - **la carrera en los dos órdenes**: un `Publicar` frenado deja esperando a la cancelación, y una cancelación sin confirmar deja esperando al relay;
  - **`TestPendienteSinDeadlocks`**: 60 reservas y 40 cancelaciones concurrentes con el relay corriendo, sin errores y con el invariante cumplido.
- **Integración:** `TestPendienteAProgramadoPorEvento` y el test de contrato contra `traslados.yaml` 5.0.0.
- **E2E** (`TestFlujoPrincipal`): `201 PENDIENTE` y después `PROGRAMADO` por la API pública.
- **Prueba de falla** (`pruebas/fallas/pendiente-sin-broker.sh`):
  - **(a)** con RabbitMQ detenido, la reserva queda `PENDIENTE`; al levantarlo pasa a `PROGRAMADO` y llega "Reserva nueva";
  - **(b)** reservar y cancelar con el broker detenido no deja ningún aviso, y el traslado queda `CANCELADO` en la API pública y en la búsqueda.
  - Resultado en [`docs/evidencias/pendiente-sin-broker/`](../evidencias/pendiente-sin-broker/README.md).
- **Grafana:** panel 6 (`rumbo_outbox_pendientes`): sube con cada reserva mientras el broker no está y vuelve a 0 cuando vuelve.
