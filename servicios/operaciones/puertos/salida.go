package puertos

import (
	"context"
	"time"

	"github.com/francoroblesss/Rumbo/servicios/comun/mensajeria"
	"github.com/francoroblesss/Rumbo/servicios/operaciones/dominio"
)

// UnidadDeTrabajo ejecuta fn en UNA transacción: o se guarda todo (cambio + outbox + idempotencia) o nada.
type UnidadDeTrabajo interface {
	Ejecutar(ctx context.Context, fn func(ctx context.Context, tx Transaccion) error) error
}

// Transaccion es lo que el núcleo puede hacer dentro de una unidad de trabajo.
type Transaccion interface {
	ObtenerParaActualizar(ctx context.Context, id string) (*dominio.Solicitud, error) // SELECT … FOR UPDATE; ErrNoEncontrada
	Obtener(ctx context.Context, id string) (*dominio.Solicitud, error)               // lectura sin bloqueo; ErrNoEncontrada
	// Listar devuelve una página (ordenada por inicio de la franja y después por creación) y el total.
	Listar(ctx context.Context, f FiltroSolicitudes, desde, limite int) ([]*dominio.Solicitud, int, error)
	Insertar(ctx context.Context, s *dominio.Solicitud) error
	Actualizar(ctx context.Context, s *dominio.Solicitud) error
	AgregarAlOutbox(ctx context.Context, exchange, routingKey string, sobre mensajeria.Sobre) error // guarda también el contexto de traza
	// DescartarEventosPendientes marca como descartados (sin borrarlos) los eventos de la solicitud
	// que todavía no se publicaron, y devuelve cuántos: el relay ya no los publica (R-48, ADR-039).
	DescartarEventosPendientes(ctx context.Context, agregadoID string, ahora time.Time) (int64, error)
	BuscarIdempotencia(ctx context.Context, org, endpoint, clave string) (*RespuestaGuardada, error)
	GuardarIdempotencia(ctx context.Context, org, endpoint, clave, hash string, r RespuestaGuardada) error
	// FranjaParaActualizar devuelve la franja que empieza en plantilla.Inicio bloqueada hasta el
	// fin de la transacción; si nadie reservó en ella todavía, la crea con el cupo de plantilla.
	FranjaParaActualizar(ctx context.Context, plantilla dominio.Franja) (*dominio.Franja, error)
	GuardarFranja(ctx context.Context, f *dominio.Franja) error
	Franjas(ctx context.Context, desde, hasta time.Time) ([]dominio.Franja, error) // ya guardadas, sin bloqueo
}

// FiltroSolicitudes es el filtro del listado ya resuelto por la aplicación: la fecha llega como
// rango UTC [FranjaDesde, FranjaHasta) sobre el inicio de la franja.
type FiltroSolicitudes struct {
	Organizacion   string
	FranjaDesde    *time.Time
	FranjaHasta    *time.Time
	EstadoTraslado string
}

// RespuestaGuardada es la respuesta de un endpoint interno conservada para su clave de
// idempotencia.
type RespuestaGuardada struct {
	Hash       string // hash del cuerpo con el que se usó la clave
	EstadoHTTP int
	Cuerpo     []byte // JSON de la respuesta
}

// ConsultaClima es la operabilidad del aeropuerto según el proveedor de clima (ADR-012).
type ConsultaClima interface {
	Operabilidad(ctx context.Context, icao string) (dominio.Operabilidad, error) // ErrClimaNoDisponible si no se pudo saber
}

// ConfirmadorPublicacion es lo que el relay del outbox ejecuta en su transacción después de que
// el broker confirmó un evento (R-48, ADR-039). Lo implementa la aplicación: el relay no conoce
// las reglas del dominio.
type ConfirmadorPublicacion interface {
	// TiposAConfirmar son los tipos de evento que piden confirmación. El relay bloquea sus
	// solicitudes (agregado_id) ANTES de tomar los eventos del outbox: el mismo orden que el resto.
	TiposAConfirmar() []string
	ConfirmarPublicacion(ctx context.Context, tx Transaccion, tipo, agregadoID string) error
}
