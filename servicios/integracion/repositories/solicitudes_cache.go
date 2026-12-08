package repositories

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"time"

	"github.com/bradfitz/gomemcache/memcache"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/francoroblesss/Rumbo/servicios/comun/observabilidad"
	"github.com/francoroblesss/Rumbo/servicios/integracion/models"
)

// Parámetros de la caché de solicitudes (ADR-007; TTL de ADR-038).
const (
	// TTLCachePorDefecto es el TTL si no se configura CACHE_TTL_SOLICITUDES. La frescura la da la
	// invalidación por evento: el TTL es la red de seguridad por si se pierde un Delete, y es largo
	// porque quien reservó consulta cada algunos minutos, no cada segundos (ADR-038).
	TTLCachePorDefecto = 10 * time.Minute
	// DivisorJitterCache: el jitter va de 0 a TTL/6, la misma proporción que 10 s sobre 60 s
	// (ADR-007). Así las claves no vencen todas juntas (cache stampede) con cualquier TTL.
	DivisorJitterCache = 6
	TimeoutCache       = 100 * time.Millisecond
	nombreCache        = "solicitudes"
)

// JitterMaxCache es el jitter máximo que se suma a un TTL.
func JitterMaxCache(ttl time.Duration) time.Duration { return ttl / DivisorJitterCache }

// ClienteCache es lo mínimo que el decorador necesita de una caché clave-valor. Get devuelve
// (nil, nil) cuando la clave no está (miss) y un error solo si la caché falló.
type ClienteCache interface {
	Get(clave string) ([]byte, error)
	Set(clave string, valor []byte, ttl time.Duration) error
	Delete(clave string) error
}

// ClaveSolicitud arma la clave de una solicitud. Incluye la organización para que nunca se sirva
// la solicitud de una organización a otra (teórico 3: la clave incluye todo lo que cambia la
// respuesta); el sufijo v1 permite cambiar el formato del valor sin leer datos viejos.
func ClaveSolicitud(organizacionID, id string) string {
	return "integracion:solicitud:" + organizacionID + ":" + id + ":v1"
}

// SolicitudesCache es el decorador cache-aside del repositorio (clase práctica 3): cumple la
// misma interfaz, atiende BuscarPorID desde Memcached y delega todo lo demás. La caché no es
// fuente de verdad: si falla, se lee de MongoDB y el consumidor nunca ve el error.
type SolicitudesCache struct {
	siguiente   SolicitudesRepository
	cache       ClienteCache
	ttl         time.Duration
	operaciones metric.Int64Counter
	duracion    metric.Float64Histogram
}

var _ SolicitudesRepository = (*SolicitudesCache)(nil)

// NewSolicitudesCache envuelve al repositorio siguiente con la caché. ttl es el TTL base de cada
// clave; a cada Set se le suma un jitter de 0 a ttl/6.
func NewSolicitudesCache(siguiente SolicitudesRepository, cache ClienteCache, ttl time.Duration) *SolicitudesCache {
	contador, _ := observabilidad.Medidor().Int64Counter("rumbo_cache_operaciones_total",
		metric.WithDescription("Operaciones de caché por resultado"))
	// Buckets en segundos explícitos: con los de OpenTelemetry (pensados en ms) todo cae en el
	// primero (docs/POSTMORTEM.md).
	duracion, _ := observabilidad.Medidor().Float64Histogram("rumbo_cache_lectura_duracion_segundos",
		metric.WithDescription("Duración de la consulta por id según el resultado de la caché (hit: Memcached; miss y error: MongoDB)"),
		metric.WithUnit("s"),
		metric.WithExplicitBucketBoundaries(0.0005, 0.001, 0.0025, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1))
	return &SolicitudesCache{siguiente: siguiente, cache: cache, ttl: ttl, operaciones: contador, duracion: duracion}
}

// BuscarPorID mide la consulta completa (caché y, si hace falta, MongoDB) según el resultado de la
// caché: así se ve cuánto tarda con Memcached y cuánto sin él (panel 16 del tablero).
func (c *SolicitudesCache) BuscarPorID(ctx context.Context, organizacionID, id string) (models.SolicitudExterna, error) {
	inicio := time.Now()
	resultado := "miss"
	defer func() {
		c.duracion.Record(ctx, time.Since(inicio).Seconds(), metric.WithAttributes(
			attribute.String("cache", nombreCache), attribute.String("resultado", resultado)))
	}()

	clave := ClaveSolicitud(organizacionID, id)
	valor, err := c.cache.Get(clave)
	lecturaFallida := err != nil
	switch {
	case lecturaFallida:
		resultado = "error"
		c.degradar(ctx, "leer", clave, err)
	case valor != nil:
		var s models.SolicitudExterna
		if errJSON := json.Unmarshal(valor, &s); errJSON != nil {
			resultado = "error"
			c.degradar(ctx, "decodificar", clave, errJSON)
			break
		}
		resultado = "hit"
		c.contar(ctx, "hit")
		return s, nil
	default:
		c.contar(ctx, "miss")
	}

	s, err := c.siguiente.BuscarPorID(ctx, organizacionID, id)
	if err != nil {
		return s, err
	}
	// Si la lectura ya falló, Memcached está caído o lento: guardar pagaría otro timeout de 100 ms
	// para nada (la consulta pasaba de ~120 a ~240 ms). Se prueba de nuevo en la próxima lectura.
	if lecturaFallida {
		return s, nil
	}
	if crudo, errJSON := json.Marshal(s); errJSON == nil {
		// Jitter en el TTL para que las claves no venzan todas juntas (cache stampede).
		ttl := c.ttl + time.Duration(rand.Int64N(int64(JitterMaxCache(c.ttl))+1))
		if errSet := c.cache.Set(clave, crudo, ttl); errSet != nil {
			// No guardar es aceptable: la próxima lectura vuelve a ser un miss.
			slog.WarnContext(ctx, "no se pudo guardar en la caché", slog.String("clave", clave), slog.String("error", errSet.Error()))
		}
	}
	return s, nil
}

// AplicarVista actualiza la fuente y, si cambió, borra la clave: primero la fuente y recién
// después la caché (teórico 3). Borrar es más seguro que actualizar dos lugares.
func (c *SolicitudesCache) AplicarVista(ctx context.Context, id string, version int64, vista models.VistaSolicitud, ahora time.Time) (string, bool, error) {
	organizacionID, aplicado, err := c.siguiente.AplicarVista(ctx, id, version, vista, ahora)
	if err != nil || !aplicado {
		return organizacionID, aplicado, err
	}
	clave := ClaveSolicitud(organizacionID, id)
	if errDel := c.cache.Delete(clave); errDel != nil {
		// El TTL acota cuánto puede durar la copia vieja (hasta ttl + ttl/6, ADR-038).
		c.degradar(ctx, "invalidar", clave, errDel)
	}
	return organizacionID, aplicado, nil
}

func (c *SolicitudesCache) Crear(ctx context.Context, s models.SolicitudExterna) (models.SolicitudExterna, error) {
	return c.siguiente.Crear(ctx, s)
}

func (c *SolicitudesCache) Listar(ctx context.Context, f FiltroListado) ([]models.SolicitudExterna, int64, error) {
	return c.siguiente.Listar(ctx, f)
}

func (c *SolicitudesCache) BuscarPorClave(ctx context.Context, organizacionID, clave string) (models.SolicitudExterna, error) {
	return c.siguiente.BuscarPorClave(ctx, organizacionID, clave)
}

// degradar registra un fallo de la caché sin cortar la operación (degradación elegante).
func (c *SolicitudesCache) degradar(ctx context.Context, operacion, clave string, err error) {
	slog.WarnContext(ctx, "la caché falló, se sigue con MongoDB", slog.String("operacion", operacion),
		slog.String("clave", clave), slog.String("error", err.Error()))
	c.contar(ctx, "error")
}

func (c *SolicitudesCache) contar(ctx context.Context, resultado string) {
	c.operaciones.Add(ctx, 1, metric.WithAttributes(attribute.String("cache", nombreCache),
		attribute.String("resultado", resultado)))
}

// Memcached adapta github.com/bradfitz/gomemcache a ClienteCache.
type Memcached struct {
	cliente *memcache.Client
}

// NewMemcached crea el cliente con un timeout corto: una caché lenta no puede frenar la consulta.
func NewMemcached(direccion string) *Memcached {
	cliente := memcache.New(direccion)
	cliente.Timeout = TimeoutCache
	return &Memcached{cliente: cliente}
}

func (m *Memcached) Get(clave string) ([]byte, error) {
	item, err := m.cliente.Get(clave)
	if errors.Is(err, memcache.ErrCacheMiss) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("memcached get: %w", err)
	}
	return item.Value, nil
}

func (m *Memcached) Set(clave string, valor []byte, ttl time.Duration) error {
	if err := m.cliente.Set(&memcache.Item{Key: clave, Value: valor, Expiration: int32(ttl.Seconds())}); err != nil {
		return fmt.Errorf("memcached set: %w", err)
	}
	return nil
}

func (m *Memcached) Delete(clave string) error {
	err := m.cliente.Delete(clave)
	if err != nil && !errors.Is(err, memcache.ErrCacheMiss) {
		return fmt.Errorf("memcached delete: %w", err)
	}
	return nil
}

// ConCacheOpcional arma el repositorio con el decorador cache-aside de Memcached (ADR-007) si
// hay una dirección, o devuelve el de MongoDB tal cual si no la hay. En la nube no hay
// Memcached (ADR-026): sin caché, la lectura va directo a MongoDB, que es la misma degradación
// que cuando Memcached está caído. ttl es el de CACHE_TTL_SOLICITUDES (ADR-038).
func ConCacheOpcional(base SolicitudesRepository, memcachedAddr string, ttl time.Duration) SolicitudesRepository {
	if memcachedAddr == "" {
		return base
	}
	return NewSolicitudesCache(base, NewMemcached(memcachedAddr), ttl)
}
