package mysql

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/propagation"

	"github.com/francoroblesss/Rumbo/servicios/comun/mensajeria"
	"github.com/francoroblesss/Rumbo/servicios/comun/observabilidad"
	"github.com/francoroblesss/Rumbo/servicios/operaciones/puertos"
)

// IntervaloRelay es cada cuánto el relay busca eventos pendientes en el outbox.
const IntervaloRelay = 500 * time.Millisecond

// LoteRelay es cuántos eventos publica por vuelta.
const LoteRelay = 100

// Publicador es lo que el relay necesita del broker (lo cumple *mensajeria.Publicador).
type Publicador interface {
	Publicar(ctx context.Context, exchange, routingKey string, s mensajeria.Sobre) error
}

// Relay publica en RabbitMQ los eventos guardados en el outbox (patrón outbox, teórico 2 y 4).
// El cambio de negocio y su evento se confirmaron juntos en MySQL; el relay los publica después.
// Si el servicio cae entre medio, el evento sigue en el outbox y se publica al volver. Como puede
// publicar dos veces (cae después de publicar y antes de marcar), los consumidores son idempotentes.
//
// Desde ADR-039, después de que el broker confirma un evento de los TiposAConfirmar (la reserva),
// el relay llama al confirmador en su misma transacción: el traslado pasa de PENDIENTE a
// PROGRAMADO junto con publicado_en. Los eventos descartados (cancelados siendo PENDIENTE) no se
// publican.
type Relay struct {
	db          *sql.DB
	publicador  Publicador
	confirmador puertos.ConfirmadorPublicacion // nil: solo publica
}

// NuevoRelay arma el relay y registra el gauge rumbo_outbox_pendientes (sin contar descartados).
func NuevoRelay(db *sql.DB, publicador Publicador, confirmador puertos.ConfirmadorPublicacion) (*Relay, error) {
	r := &Relay{db: db, publicador: publicador, confirmador: confirmador}
	atributos := metric.WithAttributes(attribute.String("servicio", "operaciones"))
	_, err := observabilidad.Medidor().Int64ObservableGauge("rumbo_outbox_pendientes",
		metric.WithDescription("Eventos del outbox todavía no publicados (sin contar los descartados)"),
		metric.WithInt64Callback(func(ctx context.Context, o metric.Int64Observer) error {
			var pendientes int64
			if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM outbox
				WHERE publicado_en IS NULL AND descartado_en IS NULL`).Scan(&pendientes); err != nil {
				return err
			}
			o.Observe(pendientes, atributos)
			return nil
		}))
	if err != nil {
		return nil, fmt.Errorf("registrar métrica del outbox: %w", err)
	}
	return r, nil
}

// Ejecutar publica cada IntervaloRelay hasta que se cancele ctx.
func (r *Relay) Ejecutar(ctx context.Context) {
	ticker := time.NewTicker(IntervaloRelay)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if _, err := r.PublicarPendientes(ctx); err != nil && ctx.Err() == nil {
				slog.ErrorContext(ctx, "el relay del outbox no pudo publicar", slog.String("error", err.Error()))
			}
		}
	}
}

// pendiente es una fila del outbox por publicar.
type pendiente struct {
	id                   int64
	exchange, routingKey string
	agregadoID           sql.NullString
	sobre, traza         []byte
}

// PublicarPendientes publica una tanda en una transacción READ COMMITTED (sin bloqueos de rango:
// no frena los INSERT al outbox de las reservas). Orden de bloqueos, el mismo que la cancelación
// (ADR-039): primero las solicitudes y después el outbox.
//  1. Lee sin bloquear qué eventos están pendientes.
//  2. Bloquea (FOR UPDATE, por id) las solicitudes de los eventos que piden confirmación. Si una
//     cancelación tiene tomada alguna, espera a que termine.
//  3. Bloquea esas filas del outbox (FOR UPDATE SKIP LOCKED: si hubiera otra réplica, no publica
//     las mismas, ADR-013), descartando las que una cancelación marcó mientras esperaba.
//  4. Publica cada una con confirmación del broker, marca publicado_en y, si corresponde, llama
//     al confirmador (PENDIENTE → PROGRAMADO), todo en la misma transacción.
//
// Ante el primer error se corta la tanda: se confirma lo publicado y el resto queda pendiente,
// así se respeta el orden.
func (r *Relay) PublicarPendientes(ctx context.Context) (int, error) {
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return 0, fmt.Errorf("iniciar transacción del relay: %w", err)
	}
	defer tx.Rollback()

	// 1. Qué hay pendiente, sin bloquear.
	candidatos, err := leerPendientes(ctx, tx, `SELECT id, exchange_nombre, routing_key, agregado_id FROM outbox
		WHERE publicado_en IS NULL AND descartado_en IS NULL ORDER BY id LIMIT ?`, LoteRelay)
	if err != nil || len(candidatos) == 0 {
		return 0, err
	}

	// 2. Las solicitudes de los eventos que piden confirmación, en orden de id.
	var tipos []string
	if r.confirmador != nil {
		tipos = r.confirmador.TiposAConfirmar()
	}
	ids := make([]any, 0, len(candidatos))
	var solicitudes []any
	for _, c := range candidatos {
		ids = append(ids, c.id)
		if slices.Contains(tipos, c.routingKey) && c.agregadoID.Valid && !slices.Contains(solicitudes, any(c.agregadoID.String)) {
			solicitudes = append(solicitudes, c.agregadoID.String)
		}
	}
	if len(solicitudes) > 0 {
		filas, err := tx.QueryContext(ctx, `SELECT id FROM solicitudes WHERE id IN (`+marcas(len(solicitudes))+`)
			ORDER BY id FOR UPDATE`, solicitudes...)
		if err != nil {
			return 0, fmt.Errorf("bloquear solicitudes del relay: %w", err)
		}
		filas.Close()
	}

	// 3. Las filas del outbox, releídas con bloqueo: las descartadas mientras tanto ya no están.
	lote, err := leerPendientes(ctx, tx, `SELECT id, exchange_nombre, routing_key, agregado_id, sobre, contexto_traza
		FROM outbox WHERE id IN (`+marcas(len(ids))+`) AND publicado_en IS NULL AND descartado_en IS NULL
		ORDER BY id FOR UPDATE SKIP LOCKED`, ids...)
	if err != nil {
		return 0, err
	}

	// 4. Publicar, marcar y confirmar.
	publicados := 0
	var errPublicar error
	for _, p := range lote {
		if errPublicar = r.publicar(ctx, tx, p, tipos); errPublicar != nil {
			break
		}
		publicados++
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("confirmar el relay: %w", err)
	}
	return publicados, errPublicar
}

// publicar publica una fila, la marca publicada y, si su tipo lo pide, llama al confirmador.
func (r *Relay) publicar(ctx context.Context, tx *sql.Tx, p pendiente, tipos []string) error {
	var sobre mensajeria.Sobre
	if err := json.Unmarshal(p.sobre, &sobre); err != nil {
		return fmt.Errorf("sobre inválido en el outbox (id %d): %w", p.id, err)
	}
	// La publicación continúa la traza del pedido que generó el evento.
	ctxMensaje := ctx
	if len(p.traza) > 0 {
		traza := propagation.MapCarrier{}
		if json.Unmarshal(p.traza, &traza) == nil {
			ctxMensaje = otel.GetTextMapPropagator().Extract(ctx, traza)
		}
	}
	if sobre.CorrelationID != "" {
		ctxMensaje = observabilidad.ConCorrelacion(ctxMensaje, sobre.CorrelationID)
	}
	if err := r.publicador.Publicar(ctxMensaje, p.exchange, p.routingKey, sobre); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE outbox SET publicado_en = ? WHERE id = ?`, time.Now().UTC(), p.id); err != nil {
		return fmt.Errorf("marcar publicado: %w", err)
	}
	if slices.Contains(tipos, p.routingKey) && p.agregadoID.Valid {
		if err := r.confirmador.ConfirmarPublicacion(ctxMensaje, &transaccion{tx: tx}, p.routingKey, p.agregadoID.String); err != nil {
			return fmt.Errorf("confirmar la publicación (id %d): %w", p.id, err)
		}
	}
	return nil
}

// leerPendientes lee filas del outbox: con 4 columnas (sin sobre ni traza) o con 6.
func leerPendientes(ctx context.Context, tx *sql.Tx, consulta string, args ...any) ([]pendiente, error) {
	filas, err := tx.QueryContext(ctx, consulta, args...)
	if err != nil {
		return nil, fmt.Errorf("leer outbox: %w", err)
	}
	defer filas.Close()
	columnas, err := filas.Columns()
	if err != nil {
		return nil, fmt.Errorf("leer outbox: %w", err)
	}
	var lote []pendiente
	for filas.Next() {
		var p pendiente
		destino := []any{&p.id, &p.exchange, &p.routingKey, &p.agregadoID}
		if len(columnas) == 6 {
			destino = append(destino, &p.sobre, &p.traza)
		}
		if err := filas.Scan(destino...); err != nil {
			return nil, fmt.Errorf("leer fila del outbox: %w", err)
		}
		lote = append(lote, p)
	}
	if err := filas.Err(); err != nil {
		return nil, fmt.Errorf("leer outbox: %w", err)
	}
	return lote, nil
}

// marcas devuelve "?, ?, …" con n marcas para un IN.
func marcas(n int) string {
	return strings.TrimSuffix(strings.Repeat("?, ", n), ", ")
}
