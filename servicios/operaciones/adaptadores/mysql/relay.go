package mysql

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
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

// LoteRelay es cuántos eventos lee por vuelta (los publica de a uno, cada uno en su transacción).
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
// el relay llama al confirmador en la misma transacción del evento (una por evento, ADR-040): el traslado pasa de PENDIENTE a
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

// PublicarPendientes publica los eventos pendientes de a uno, cada uno en su propia transacción
// (ADR-040): una solicitud queda retenida como máximo lo que tarda la confirmación de su mensaje,
// no la de toda la vuelta. Primero lee sin bloquear hasta LoteRelay candidatos, en orden de id, y
// después los procesa en ese orden con publicarUno.
//
// Ante el primer error de publicación corta la vuelta: lo ya publicado quedó confirmado y el resto
// sigue pendiente, así se respeta el orden. Un evento descartado mientras tanto, o tomado por otra
// réplica, se saltea.
func (r *Relay) PublicarPendientes(ctx context.Context) (int, error) {
	candidatos, err := leerPendientes(ctx, r.db, `SELECT id, exchange_nombre, routing_key, agregado_id FROM outbox
		WHERE publicado_en IS NULL AND descartado_en IS NULL ORDER BY id LIMIT ?`, LoteRelay)
	if err != nil {
		return 0, err
	}
	var tipos []string
	if r.confirmador != nil {
		tipos = r.confirmador.TiposAConfirmar()
	}
	publicados := 0
	for _, c := range candidatos {
		publicado, err := r.publicarUno(ctx, c, tipos)
		if err != nil {
			return publicados, err
		}
		if publicado {
			publicados++
		}
	}
	return publicados, nil
}

// publicarUno procesa un evento en una transacción READ COMMITTED (sin bloqueos de rango: no frena
// los INSERT al outbox de las reservas), con el mismo orden de bloqueos que la cancelación
// (ADR-039): primero la solicitud y después el outbox.
//  1. Si el evento pide confirmación (la reserva), bloquea su solicitud (FOR UPDATE). Si una
//     cancelación la tiene tomada, espera a que termine.
//  2. Relee la fila del outbox con FOR UPDATE SKIP LOCKED: si una cancelación la descartó mientras
//     esperaba, o la tomó otra réplica (ADR-013), no hay nada que hacer.
//  3. Publica con confirmación del broker, marca publicado_en y, si corresponde, llama al
//     confirmador (PENDIENTE → PROGRAMADO), y confirma la transacción.
//
// Devuelve si publicó.
func (r *Relay) publicarUno(ctx context.Context, c pendiente, tipos []string) (bool, error) {
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return false, fmt.Errorf("iniciar transacción del relay: %w", err)
	}
	defer tx.Rollback()

	if slices.Contains(tipos, c.routingKey) && c.agregadoID.Valid {
		var id string
		err := tx.QueryRowContext(ctx, `SELECT id FROM solicitudes WHERE id = ? FOR UPDATE`, c.agregadoID.String).Scan(&id)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return false, fmt.Errorf("bloquear la solicitud del relay: %w", err)
		}
	}

	filas, err := leerPendientes(ctx, tx, `SELECT id, exchange_nombre, routing_key, agregado_id, sobre, contexto_traza
		FROM outbox WHERE id = ? AND publicado_en IS NULL AND descartado_en IS NULL FOR UPDATE SKIP LOCKED`, c.id)
	if err != nil || len(filas) == 0 {
		return false, err
	}
	if err := r.publicar(ctx, tx, filas[0], tipos); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("confirmar el relay: %w", err)
	}
	return true, nil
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

// consultor es lo que leerPendientes necesita: lo cumplen *sql.DB y *sql.Tx.
type consultor interface {
	QueryContext(ctx context.Context, consulta string, args ...any) (*sql.Rows, error)
}

// leerPendientes lee filas del outbox: con 4 columnas (sin sobre ni traza) o con 6.
func leerPendientes(ctx context.Context, db consultor, consulta string, args ...any) ([]pendiente, error) {
	filas, err := db.QueryContext(ctx, consulta, args...)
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
