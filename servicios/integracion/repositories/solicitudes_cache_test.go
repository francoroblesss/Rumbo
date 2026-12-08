package repositories

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/francoroblesss/Rumbo/servicios/integracion/models"
)

// cacheFalsa implementa ClienteCache en memoria y permite simular la caché caída.
type cacheFalsa struct {
	datos  map[string][]byte
	ttls   map[string]time.Duration
	caida  bool
	borros []string
	sets   int
}

func nuevaCacheFalsa() *cacheFalsa {
	return &cacheFalsa{datos: map[string][]byte{}, ttls: map[string]time.Duration{}}
}

var errCaida = errors.New("memcached no responde")

func (c *cacheFalsa) Get(clave string) ([]byte, error) {
	if c.caida {
		return nil, errCaida
	}
	return c.datos[clave], nil
}

func (c *cacheFalsa) Set(clave string, valor []byte, ttl time.Duration) error {
	c.sets++
	if c.caida {
		return errCaida
	}
	c.datos[clave], c.ttls[clave] = valor, ttl
	return nil
}

func (c *cacheFalsa) Delete(clave string) error {
	if c.caida {
		return errCaida
	}
	c.borros = append(c.borros, clave)
	delete(c.datos, clave)
	return nil
}

func solicitudDePrueba() models.SolicitudExterna {
	return models.SolicitudExterna{ID: "sol-1", OrganizacionID: "org-1",
		Vista: models.VistaSolicitud{ID: "sol-1", Estado: "RECIBIDA"}}
}

func TestCacheMissGuardaYHitNoConsultaMongo(t *testing.T) {
	mock, cache := NewSolicitudesMock(), nuevaCacheFalsa()
	_, _ = mock.Crear(context.Background(), solicitudDePrueba())
	repo := NewSolicitudesCache(mock, cache, TTLCachePorDefecto)

	if _, err := repo.BuscarPorID(context.Background(), "org-1", "sol-1"); err != nil {
		t.Fatal(err)
	}
	clave := "integracion:solicitud:org-1:sol-1:v1"
	if cache.datos[clave] == nil {
		t.Fatal("un miss tiene que guardar la solicitud en la caché")
	}
	if ttl := cache.ttls[clave]; ttl < 10*time.Minute || ttl > 10*time.Minute+100*time.Second {
		t.Fatalf("TTL fuera de 10 min + jitter de 0 a 100 s (ADR-038): %v", ttl)
	}
	s, err := repo.BuscarPorID(context.Background(), "org-1", "sol-1")
	if err != nil || s.Vista.Estado != "RECIBIDA" {
		t.Fatalf("hit incorrecto: %+v %v", s, err)
	}
	if mock.LecturasPorID != 1 {
		t.Fatalf("un hit no tiene que consultar el repositorio siguiente (lecturas: %d)", mock.LecturasPorID)
	}
}

// TestCacheUsaElTTLConfigurado: el TTL de CACHE_TTL_SOLICITUDES llega a cada Set con un jitter de
// 0 a TTL/6 (ADR-038). Con 60 s (el valor de ADR-007, que se usa para medir el antes) el jitter
// vuelve a ser de 0 a 10 s.
func TestCacheUsaElTTLConfigurado(t *testing.T) {
	casos := []struct {
		ttl, jitterMax time.Duration
	}{
		{60 * time.Second, 10 * time.Second},
		{10 * time.Minute, 100 * time.Second},
		{30 * time.Minute, 5 * time.Minute},
	}
	for _, c := range casos {
		if got := JitterMaxCache(c.ttl); got != c.jitterMax {
			t.Fatalf("jitter de %v: se esperaba %v, se obtuvo %v", c.ttl, c.jitterMax, got)
		}
		cache := nuevaCacheFalsa()
		repo := NewSolicitudesCache(NewSolicitudesMock(), cache, c.ttl)
		for i := range 50 {
			s := solicitudDePrueba()
			s.ID = fmt.Sprintf("sol-%d", i)
			s.Idempotencia.Clave = s.ID // el mock no acepta dos solicitudes con la misma clave
			if _, err := repo.siguiente.Crear(context.Background(), s); err != nil {
				t.Fatal(err)
			}
			if _, err := repo.BuscarPorID(context.Background(), "org-1", s.ID); err != nil {
				t.Fatal(err)
			}
			ttl := cache.ttls[ClaveSolicitud("org-1", s.ID)]
			if ttl < c.ttl || ttl > c.ttl+c.jitterMax {
				t.Fatalf("con TTL %v, el Set usó %v (fuera de [%v, %v])", c.ttl, ttl, c.ttl, c.ttl+c.jitterMax)
			}
		}
	}
}

func TestCacheLaClaveIncluyeLaOrganizacion(t *testing.T) {
	mock, cache := NewSolicitudesMock(), nuevaCacheFalsa()
	_, _ = mock.Crear(context.Background(), solicitudDePrueba())
	repo := NewSolicitudesCache(mock, cache, TTLCachePorDefecto)
	_, _ = repo.BuscarPorID(context.Background(), "org-1", "sol-1")
	if _, err := repo.BuscarPorID(context.Background(), "org-otra", "sol-1"); !errors.Is(err, ErrNoEncontrada) {
		t.Fatalf("otra organización no puede leer la copia en caché: %v", err)
	}
}

func TestCacheCaidaDegradaAMongo(t *testing.T) {
	mock, cache := NewSolicitudesMock(), nuevaCacheFalsa()
	_, _ = mock.Crear(context.Background(), solicitudDePrueba())
	cache.caida = true
	repo := NewSolicitudesCache(mock, cache, TTLCachePorDefecto)
	s, err := repo.BuscarPorID(context.Background(), "org-1", "sol-1")
	if err != nil || s.ID != "sol-1" {
		t.Fatalf("con la caché caída se tiene que responder desde MongoDB, sin error: %v", err)
	}
	if mock.LecturasPorID != 1 {
		t.Fatal("se tenía que leer de MongoDB")
	}
	if cache.sets != 0 {
		t.Fatalf("con la lectura fallida no se intenta guardar (pagaría otro timeout): %d Set", cache.sets)
	}
}

func TestCacheAplicarVistaBorraLaClave(t *testing.T) {
	mock, cache := NewSolicitudesMock(), nuevaCacheFalsa()
	_, _ = mock.Crear(context.Background(), solicitudDePrueba())
	repo := NewSolicitudesCache(mock, cache, TTLCachePorDefecto)
	_, _ = repo.BuscarPorID(context.Background(), "org-1", "sol-1")

	_, aplicado, err := repo.AplicarVista(context.Background(), "sol-1", 2, models.VistaSolicitud{ID: "sol-1", Estado: "ACEPTADA"}, time.Now())
	if err != nil || !aplicado {
		t.Fatalf("no se aplicó: %v", err)
	}
	if len(cache.borros) != 1 || cache.borros[0] != "integracion:solicitud:org-1:sol-1:v1" {
		t.Fatalf("aplicar la vista tiene que borrar la clave: %v", cache.borros)
	}
	s, _ := repo.BuscarPorID(context.Background(), "org-1", "sol-1")
	if s.Vista.Estado != "ACEPTADA" {
		t.Fatal("después de invalidar se tiene que leer el estado nuevo")
	}

	// Un evento viejo no cambia nada y no borra.
	_, aplicado, _ = repo.AplicarVista(context.Background(), "sol-1", 1, models.VistaSolicitud{}, time.Now())
	if aplicado || len(cache.borros) != 1 {
		t.Fatal("un evento viejo no tiene que invalidar")
	}
}

func TestSinDireccionDeMemcachedNoSeArmaLaCache(t *testing.T) {
	base := NewSolicitudesMock()
	if repo := ConCacheOpcional(base, "", TTLCachePorDefecto); repo != SolicitudesRepository(base) {
		t.Fatalf("sin MEMCACHED_ADDR se esperaba el repositorio base, se obtuvo %T", repo)
	}
	if _, ok := ConCacheOpcional(base, "memcached:11211", TTLCachePorDefecto).(*SolicitudesCache); !ok {
		t.Fatal("con MEMCACHED_ADDR se esperaba el decorador de caché")
	}
}
