package mysql

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"

	"github.com/francoroblesss/Rumbo/servicios/comun/mensajeria"
	"github.com/francoroblesss/Rumbo/servicios/operaciones/dominio"
	"github.com/francoroblesss/Rumbo/servicios/operaciones/puertos"
)

// transaccion implementa puertos.Transaccion con SQL explícito (ADR-005). La traducción entre
// el agregado (sin tags) y las filas vive acá: el dominio no sabe cómo se guarda.
type transaccion struct {
	tx *sql.Tx
}

var _ puertos.Transaccion = (*transaccion)(nil)

// Filas JSON de los objetos de valor (columnas cosa, origen y destino).
type cosaFila struct {
	Descripcion string   `json:"descripcion"`
	Cantidad    int      `json:"cantidad"`
	PesoKg      *float64 `json:"peso_kg"`
	VolumenM3   *float64 `json:"volumen_m3"`
}

type ubicacionFila struct {
	Nombre    string  `json:"nombre"`
	Direccion string  `json:"direccion"`
	Contacto  *string `json:"contacto"`
}

const columnas = `s.id, s.organizacion_id, s.origen_solicitud, s.referencia_externa, s.cosa, s.origen, s.destino,
	s.hora_llegada_solicitada, s.tolerancia_minutos, s.observaciones, s.estado,
	s.motivo_rechazo, s.cancelacion_estado, s.cancelacion_motivo,
	s.cancelacion_solicitada_en, s.cancelacion_tardia, s.version, s.creado_en, s.actualizado_en,
	t.id, t.estado, t.hora_llegada_comprometida, t.demora_minutos, t.finalizado_en, t.detalle_resultado,
	t.aeropuerto_extremo, t.alerta_estado, t.alerta_motivos, t.alerta_observado_en, t.franja_inicio`

const desdeSolicitudes = ` FROM solicitudes s LEFT JOIN traslados t ON t.solicitud_id = s.id`

type escaner interface{ Scan(dest ...any) error }

// leerSolicitud arma el agregado desde una fila de solicitudes + traslados.
func leerSolicitud(fila escaner) (*dominio.Solicitud, error) {
	var (
		s                                     dominio.Solicitud
		origen, estado                        string
		cosa, desde, hasta                    []byte
		cancEstado, cancMotivo                sql.NullString
		cancEn                                sql.NullTime
		cancTardia                            bool
		tID, tEstado                          sql.NullString
		tHora, tFinalizado, tObservado        sql.NullTime
		tFranja                               sql.NullTime
		tDemora                               sql.NullInt64
		tDetalle, tExtremo, tAlerta           sql.NullString
		tMotivos                              []byte
		referencia, observaciones, motivoRech sql.NullString
		horaPedida                            sql.NullTime
	)
	err := fila.Scan(&s.ID, &s.OrganizacionID, &origen, &referencia, &cosa, &desde, &hasta,
		&horaPedida, &s.ToleranciaMinutos, &observaciones, &estado,
		&motivoRech, &cancEstado, &cancMotivo,
		&cancEn, &cancTardia, &s.Version, &s.CreadoEn, &s.ActualizadoEn,
		&tID, &tEstado, &tHora, &tDemora, &tFinalizado, &tDetalle,
		&tExtremo, &tAlerta, &tMotivos, &tObservado, &tFranja)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, puertos.ErrNoEncontrada
	}
	if err != nil {
		return nil, fmt.Errorf("leer solicitud: %w", err)
	}
	s.Origen = dominio.OrigenSolicitud(origen)
	s.Estado = dominio.EstadoSolicitud(estado)
	s.ReferenciaExterna = texto(referencia)
	s.Observaciones = texto(observaciones)
	s.MotivoRechazo = texto(motivoRech)
	s.HoraLlegadaSolicitada = hora(horaPedida)
	s.CreadoEn, s.ActualizadoEn = s.CreadoEn.UTC(), s.ActualizadoEn.UTC()

	var c cosaFila
	var o, d ubicacionFila
	if err := errors.Join(json.Unmarshal(cosa, &c), json.Unmarshal(desde, &o), json.Unmarshal(hasta, &d)); err != nil {
		return nil, fmt.Errorf("leer datos de la solicitud %s: %w", s.ID, err)
	}
	s.Cosa = dominio.Cosa{Descripcion: c.Descripcion, Cantidad: c.Cantidad, PesoKg: c.PesoKg, VolumenM3: c.VolumenM3}
	s.Desde = dominio.Ubicacion{Nombre: o.Nombre, Direccion: o.Direccion, Contacto: o.Contacto}
	s.Hasta = dominio.Ubicacion{Nombre: d.Nombre, Direccion: d.Direccion, Contacto: d.Contacto}

	if cancEstado.Valid {
		s.Cancelacion = &dominio.Cancelacion{Estado: dominio.EstadoCancelacion(cancEstado.String),
			Motivo: cancMotivo.String, SolicitadaEn: cancEn.Time.UTC(), Tardia: cancTardia}
	}
	if tID.Valid {
		t := &dominio.Traslado{
			ID:                      tID.String,
			Estado:                  dominio.EstadoTraslado(tEstado.String),
			HoraLlegadaComprometida: tHora.Time.UTC(),
			FinalizadoEn:            hora(tFinalizado),
			DetalleResultado:        texto(tDetalle),
			FranjaInicio:            hora(tFranja),
		}
		if tDemora.Valid {
			demora := int(tDemora.Int64)
			t.DemoraMinutos = &demora
		}
		if tExtremo.Valid {
			extremo := dominio.Extremo(tExtremo.String)
			t.AeropuertoExtremo = &extremo
		}
		if tAlerta.Valid {
			alerta := &dominio.AlertaClimatica{Estado: dominio.EstadoAlerta(tAlerta.String), ObservadoEn: hora(tObservado)}
			if len(tMotivos) > 0 {
				if err := json.Unmarshal(tMotivos, &alerta.Motivos); err != nil {
					return nil, fmt.Errorf("leer motivos de la alerta de %s: %w", s.ID, err)
				}
			}
			t.Alerta = alerta
		}
		s.Traslado = t
	}
	return &s, nil
}

func (t *transaccion) ObtenerParaActualizar(ctx context.Context, id string) (*dominio.Solicitud, error) {
	// FOR UPDATE: bloquea la fila hasta el fin de la transacción, así dos operadores (o el
	// operador, el cliente y el consumidor del clima) no aplican cambios a la vez sobre la misma
	// solicitud.
	return leerSolicitud(t.tx.QueryRowContext(ctx, `SELECT `+columnas+desdeSolicitudes+` WHERE s.id = ? FOR UPDATE`, id))
}

func (t *transaccion) Obtener(ctx context.Context, id string) (*dominio.Solicitud, error) {
	return leerSolicitud(t.tx.QueryRowContext(ctx, `SELECT `+columnas+desdeSolicitudes+` WHERE s.id = ?`, id))
}

// Listar filtra por organización, rango del inicio de la franja y estado del traslado, y ordena
// por inicio de la franja y creación (§12).
func (t *transaccion) Listar(ctx context.Context, f puertos.FiltroSolicitudes, desde, limite int) ([]*dominio.Solicitud, int, error) {
	var condiciones []string
	var args []any
	if f.Organizacion != "" {
		condiciones, args = append(condiciones, "s.organizacion_id = ?"), append(args, f.Organizacion)
	}
	if f.FranjaDesde != nil && f.FranjaHasta != nil {
		condiciones = append(condiciones, "t.franja_inicio >= ? AND t.franja_inicio < ?")
		args = append(args, f.FranjaDesde.UTC(), f.FranjaHasta.UTC())
	}
	if f.EstadoTraslado != "" {
		condiciones, args = append(condiciones, "t.estado = ?"), append(args, f.EstadoTraslado)
	}
	filtro := ""
	if len(condiciones) > 0 {
		filtro = " WHERE " + strings.Join(condiciones, " AND ")
	}
	var total int
	if err := t.tx.QueryRowContext(ctx, `SELECT COUNT(*)`+desdeSolicitudes+filtro, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("contar solicitudes: %w", err)
	}
	filas, err := t.tx.QueryContext(ctx, `SELECT `+columnas+desdeSolicitudes+filtro+
		` ORDER BY t.franja_inicio, s.creado_en, s.id LIMIT ? OFFSET ?`, append(args, limite, desde)...)
	if err != nil {
		return nil, 0, fmt.Errorf("listar solicitudes: %w", err)
	}
	defer filas.Close()
	var lista []*dominio.Solicitud
	for filas.Next() {
		s, err := leerSolicitud(filas)
		if err != nil {
			return nil, 0, err
		}
		lista = append(lista, s)
	}
	return lista, total, filas.Err()
}

// valores devuelve las columnas de la solicitud en el orden de las sentencias de abajo.
func valores(s *dominio.Solicitud) ([]any, error) {
	cosa, err1 := json.Marshal(cosaFila{Descripcion: s.Cosa.Descripcion, Cantidad: s.Cosa.Cantidad, PesoKg: s.Cosa.PesoKg, VolumenM3: s.Cosa.VolumenM3})
	desde, err2 := json.Marshal(ubicacionFila{Nombre: s.Desde.Nombre, Direccion: s.Desde.Direccion, Contacto: s.Desde.Contacto})
	hasta, err3 := json.Marshal(ubicacionFila{Nombre: s.Hasta.Nombre, Direccion: s.Hasta.Direccion, Contacto: s.Hasta.Contacto})
	if err := errors.Join(err1, err2, err3); err != nil {
		return nil, fmt.Errorf("serializar la solicitud %s: %w", s.ID, err)
	}
	var cancEn *time.Time
	var cancEstado, cancMotivo *string
	cancTardia := false
	if c := s.Cancelacion; c != nil {
		estado := string(c.Estado)
		cancEstado, cancMotivo, cancEn, cancTardia = &estado, &c.Motivo, &c.SolicitadaEn, c.Tardia
	}
	return []any{s.OrganizacionID, string(s.Origen), s.ReferenciaExterna, string(cosa), string(desde), string(hasta),
		utc(s.HoraLlegadaSolicitada), s.ToleranciaMinutos, s.Observaciones, string(s.Estado),
		s.MotivoRechazo, cancEstado, cancMotivo, utc(cancEn), cancTardia, s.Version,
		s.CreadoEn.UTC(), s.ActualizadoEn.UTC(), s.ID}, nil
}

func (t *transaccion) Insertar(ctx context.Context, s *dominio.Solicitud) error {
	v, err := valores(s)
	if err != nil {
		return err
	}
	if _, err := t.tx.ExecContext(ctx, `INSERT INTO solicitudes (organizacion_id, origen_solicitud,
		referencia_externa, cosa, origen, destino, hora_llegada_solicitada, tolerancia_minutos, observaciones,
		estado, motivo_rechazo, cancelacion_estado,
		cancelacion_motivo, cancelacion_solicitada_en, cancelacion_tardia, version, creado_en, actualizado_en, id)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, v...); err != nil {
		return fmt.Errorf("insertar solicitud: %w", err)
	}
	return t.guardarTraslado(ctx, s)
}

func (t *transaccion) Actualizar(ctx context.Context, s *dominio.Solicitud) error {
	v, err := valores(s)
	if err != nil {
		return err
	}
	if _, err := t.tx.ExecContext(ctx, `UPDATE solicitudes SET organizacion_id = ?, origen_solicitud = ?,
		referencia_externa = ?, cosa = ?, origen = ?, destino = ?, hora_llegada_solicitada = ?,
		tolerancia_minutos = ?, observaciones = ?, estado = ?,
		motivo_rechazo = ?, cancelacion_estado = ?, cancelacion_motivo = ?,
		cancelacion_solicitada_en = ?, cancelacion_tardia = ?, version = ?, creado_en = ?, actualizado_en = ? WHERE id = ?`, v...); err != nil {
		return fmt.Errorf("actualizar solicitud: %w", err)
	}
	return t.guardarTraslado(ctx, s)
}

// guardarTraslado inserta o actualiza el traslado de la solicitud, si tiene.
func (t *transaccion) guardarTraslado(ctx context.Context, s *dominio.Solicitud) error {
	tr := s.Traslado
	if tr == nil {
		return nil
	}
	var extremo, alertaEstado *string
	var motivos *string
	var observado *time.Time
	if tr.AeropuertoExtremo != nil {
		e := string(*tr.AeropuertoExtremo)
		extremo = &e
	}
	if a := tr.Alerta; a != nil {
		e := string(a.Estado)
		alertaEstado, observado = &e, a.ObservadoEn
		lista := a.Motivos
		if lista == nil {
			lista = []string{}
		}
		crudo, err := json.Marshal(lista)
		if err != nil {
			return fmt.Errorf("serializar motivos: %w", err)
		}
		m := string(crudo)
		motivos = &m
	}
	_, err := t.tx.ExecContext(ctx, `INSERT INTO traslados (id, solicitud_id, estado, hora_llegada_comprometida,
		demora_minutos, finalizado_en, detalle_resultado, aeropuerto_extremo, alerta_estado, alerta_motivos,
		alerta_observado_en, franja_inicio) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON DUPLICATE KEY UPDATE estado = VALUES(estado), hora_llegada_comprometida = VALUES(hora_llegada_comprometida),
		demora_minutos = VALUES(demora_minutos), finalizado_en = VALUES(finalizado_en),
		detalle_resultado = VALUES(detalle_resultado), aeropuerto_extremo = VALUES(aeropuerto_extremo),
		alerta_estado = VALUES(alerta_estado), alerta_motivos = VALUES(alerta_motivos),
		alerta_observado_en = VALUES(alerta_observado_en), franja_inicio = VALUES(franja_inicio)`,
		tr.ID, s.ID, string(tr.Estado), tr.HoraLlegadaComprometida.UTC(), tr.DemoraMinutos, utc(tr.FinalizadoEn),
		tr.DetalleResultado, extremo, alertaEstado, motivos, utc(observado), utc(tr.FranjaInicio))
	if err != nil {
		return fmt.Errorf("guardar traslado: %w", err)
	}
	return nil
}

func (t *transaccion) AgregarAlOutbox(ctx context.Context, exchange, routingKey string, sobre mensajeria.Sobre) error {
	cuerpo, err := json.Marshal(sobre)
	if err != nil {
		return fmt.Errorf("serializar sobre: %w", err)
	}
	// El relay publica después y en otro contexto: se guarda la traza para continuarla
	// (docs/interfaces-internas.md §9).
	traza := propagation.MapCarrier{}
	otel.GetTextMapPropagator().Inject(ctx, traza)
	contexto, err := json.Marshal(traza)
	if err != nil {
		return fmt.Errorf("serializar contexto de traza: %w", err)
	}
	if _, err := t.tx.ExecContext(ctx, `INSERT INTO outbox (mensaje_id, exchange_nombre, routing_key, agregado_id,
		sobre, contexto_traza, creado_en) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		sobre.ID, exchange, routingKey, sobre.AgregadoID, string(cuerpo), string(contexto), time.Now().UTC()); err != nil {
		return fmt.Errorf("agregar al outbox: %w", err)
	}
	return nil
}

// DescartarEventosPendientes marca descartado_en en los eventos sin publicar de la solicitud
// (R-48, ADR-039). Usa el índice (agregado_id, publicado_en): bloquea solo las filas de esa
// solicitud. Se llama con la solicitud ya bloqueada, que es lo que la ordena contra el relay.
func (t *transaccion) DescartarEventosPendientes(ctx context.Context, agregadoID string, ahora time.Time) (int64, error) {
	res, err := t.tx.ExecContext(ctx, `UPDATE outbox SET descartado_en = ?
		WHERE agregado_id = ? AND publicado_en IS NULL AND descartado_en IS NULL`, ahora.UTC(), agregadoID)
	if err != nil {
		return 0, fmt.Errorf("descartar eventos pendientes: %w", err)
	}
	return res.RowsAffected()
}

const columnasFranja = `inicio, fin, cupo_traslados, cupo_kg, traslados_reservados, kg_reservados`

func leerFranja(fila escaner) (dominio.Franja, error) {
	var f dominio.Franja
	if err := fila.Scan(&f.Inicio, &f.Fin, &f.CupoTraslados, &f.CupoKg, &f.TrasladosReservados, &f.KgReservados); err != nil {
		return dominio.Franja{}, fmt.Errorf("leer franja: %w", err)
	}
	f.Inicio, f.Fin = f.Inicio.UTC(), f.Fin.UTC()
	return f, nil
}

func (t *transaccion) FranjaParaActualizar(ctx context.Context, plantilla dominio.Franja) (*dominio.Franja, error) {
	// ON DUPLICATE KEY UPDATE (y no INSERT IGNORE): si la fila ya existe, toma el bloqueo
	// exclusivo de entrada. INSERT IGNORE tomaría uno compartido, y dos reservas simultáneas
	// quedarían esperándose al pedir FOR UPDATE (deadlock).
	if _, err := t.tx.ExecContext(ctx, `INSERT INTO franjas (inicio, fin, cupo_traslados, cupo_kg)
		VALUES (?, ?, ?, ?) ON DUPLICATE KEY UPDATE inicio = inicio`,
		plantilla.Inicio.UTC(), plantilla.Fin.UTC(), plantilla.CupoTraslados, plantilla.CupoKg); err != nil {
		return nil, fmt.Errorf("crear franja: %w", err)
	}
	// FOR UPDATE: la franja queda bloqueada hasta el fin de la transacción. Otra reserva sobre la
	// misma franja espera acá y, cuando entra, ve el cupo ya descontado (D4, ADR-022).
	f, err := leerFranja(t.tx.QueryRowContext(ctx, `SELECT `+columnasFranja+` FROM franjas WHERE inicio = ? FOR UPDATE`,
		plantilla.Inicio.UTC()))
	if err != nil {
		return nil, err
	}
	return &f, nil
}

func (t *transaccion) GuardarFranja(ctx context.Context, f *dominio.Franja) error {
	if _, err := t.tx.ExecContext(ctx, `UPDATE franjas SET traslados_reservados = ?, kg_reservados = ? WHERE inicio = ?`,
		f.TrasladosReservados, f.KgReservados, f.Inicio.UTC()); err != nil {
		return fmt.Errorf("guardar franja: %w", err)
	}
	return nil
}

func (t *transaccion) Franjas(ctx context.Context, desde, hasta time.Time) ([]dominio.Franja, error) {
	filas, err := t.tx.QueryContext(ctx, `SELECT `+columnasFranja+` FROM franjas WHERE inicio BETWEEN ? AND ? ORDER BY inicio`,
		desde.UTC(), hasta.UTC())
	if err != nil {
		return nil, fmt.Errorf("listar franjas: %w", err)
	}
	defer filas.Close()
	var franjas []dominio.Franja
	for filas.Next() {
		f, err := leerFranja(filas)
		if err != nil {
			return nil, err
		}
		franjas = append(franjas, f)
	}
	return franjas, filas.Err()
}

func (t *transaccion) BuscarIdempotencia(ctx context.Context, org, endpoint, clave string) (*puertos.RespuestaGuardada, error) {
	var r puertos.RespuestaGuardada
	err := t.tx.QueryRowContext(ctx, `SELECT hash_cuerpo, estado_http, respuesta FROM claves_idempotencia
		WHERE organizacion_id = ? AND endpoint = ? AND clave = ?`, org, endpoint, clave).Scan(&r.Hash, &r.EstadoHTTP, &r.Cuerpo)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("buscar clave de idempotencia: %w", err)
	}
	return &r, nil
}

func (t *transaccion) GuardarIdempotencia(ctx context.Context, org, endpoint, clave, hash string, r puertos.RespuestaGuardada) error {
	if _, err := t.tx.ExecContext(ctx, `INSERT INTO claves_idempotencia (organizacion_id, endpoint, clave,
		hash_cuerpo, estado_http, respuesta, creada_en) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		org, endpoint, clave, hash, r.EstadoHTTP, string(r.Cuerpo), time.Now().UTC()); err != nil {
		return fmt.Errorf("guardar clave de idempotencia: %w", err)
	}
	return nil
}

func texto(v sql.NullString) *string {
	if !v.Valid {
		return nil
	}
	return &v.String
}

func hora(v sql.NullTime) *time.Time {
	if !v.Valid {
		return nil
	}
	t := v.Time.UTC()
	return &t
}

// utc pasa una hora opcional a UTC (todo se guarda en UTC).
func utc(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}
