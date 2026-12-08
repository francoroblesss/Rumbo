-- Traslado PENDIENTE (R-48, ADR-039). Cancelar un traslado PENDIENTE descarta los eventos de su
-- solicitud que todavía no salieron: no se borran (queda el historial), se marcan con
-- descartado_en y el relay no los publica.
-- agregado_id (la solicitud del evento) con índice: la cancelación marca solo las filas de esa
-- solicitud, sin recorrer el outbox buscando dentro del JSON (y sin bloquear todas sus filas).
ALTER TABLE outbox
  ADD COLUMN agregado_id VARCHAR(64) NULL,
  ADD COLUMN descartado_en DATETIME(6) NULL,
  ADD INDEX idx_agregado_pendiente (agregado_id, publicado_en);
UPDATE outbox SET agregado_id = JSON_UNQUOTE(JSON_EXTRACT(sobre, '$.agregado_id')) WHERE agregado_id IS NULL;
