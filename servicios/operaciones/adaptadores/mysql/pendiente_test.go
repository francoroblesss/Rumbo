package mysql

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/francoroblesss/Rumbo/servicios/comun/mensajeria"
	"github.com/francoroblesss/Rumbo/servicios/operaciones/aplicacion"
	"github.com/francoroblesss/Rumbo/servicios/operaciones/puertos"
)

// Tests del traslado PENDIENTE contra MySQL real (R-48, ADR-039): la transición con el relay, el
// descarte al cancelar y el orden de bloqueos solicitud → outbox (el mismo en la cancelación y en
// el relay), que es lo que decide la carrera entre los dos y evita los deadlocks.

// publicadorControlado es un broker falso que se puede dar por caído o frenar en un mensaje.
type publicadorControlado struct {
	mu        sync.Mutex
	recibidos []mensajeria.Sobre
	caido     bool
	frenarEn  string        // agregado_id del mensaje en el que se frena (vacío = no frena)
	adentro   chan struct{} // se cierra al llegar al mensaje frenado
	seguir    chan struct{} // se cierra para dejarlo seguir
}

func (p *publicadorControlado) Publicar(_ context.Context, _, _ string, s mensajeria.Sobre) error {
	p.mu.Lock()
	caido, frenar := p.caido, p.frenarEn != "" && s.AgregadoID == p.frenarEn
	if frenar {
		p.frenarEn = ""
	}
	p.mu.Unlock()
	if caido {
		return errors.New("broker caído")
	}
	if frenar {
		close(p.adentro)
		<-p.seguir
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.recibidos = append(p.recibidos, s)
	return nil
}

func (p *publicadorControlado) caer(c bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.caido = c
}

// frenar hace que el próximo Publicar del agregado se quede esperando.
func (p *publicadorControlado) frenar(agregadoID string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.frenarEn, p.adentro, p.seguir = agregadoID, make(chan struct{}), make(chan struct{})
}

// tipos devuelve los tipos publicados de un agregado, en orden.
func (p *publicadorControlado) tipos(agregadoID string) []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	var r []string
	for _, s := range p.recibidos {
		if s.AgregadoID == agregadoID {
			r = append(r, s.Tipo)
		}
	}
	return r
}

// uowPausada confirma la transacción recién cuando se cierra seguir: deja ver qué pasa mientras
// una cancelación tiene tomada la solicitud y todavía no confirmó.
type uowPausada struct {
	base            puertos.UnidadDeTrabajo
	adentro, seguir chan struct{}
}

func (u *uowPausada) Ejecutar(ctx context.Context, fn func(ctx context.Context, tx puertos.Transaccion) error) error {
	return u.base.Ejecutar(ctx, func(ctx context.Context, tx puertos.Transaccion) error {
		if err := fn(ctx, tx); err != nil {
			return err
		}
		close(u.adentro)
		<-u.seguir
		return nil
	})
}

// franjaN devuelve una franja distinta para cada n (6 por día desde el 16/10, de 8 a 18 h de Córdoba).
func franjaN(n int) time.Time {
	return time.Date(2026, 10, 16+n/6, 11+2*(n%6), 0, 0, 0, time.UTC)
}

// estadoOutbox cuenta las filas del outbox de un agregado por tipo y estado de publicación.
type estadoOutbox struct{ publicados, pendientes, descartados map[string]int }

func leerOutbox(t *testing.T, uow *UnidadDeTrabajo, agregadoID string) estadoOutbox {
	t.Helper()
	e := estadoOutbox{map[string]int{}, map[string]int{}, map[string]int{}}
	filas, err := uow.db.Query(`SELECT routing_key, publicado_en IS NOT NULL, descartado_en IS NOT NULL
		FROM outbox WHERE agregado_id = ?`, agregadoID)
	if err != nil {
		t.Fatal(err)
	}
	defer filas.Close()
	for filas.Next() {
		var tipo string
		var publicado, descartado bool
		if err := filas.Scan(&tipo, &publicado, &descartado); err != nil {
			t.Fatal(err)
		}
		switch {
		case publicado:
			e.publicados[tipo]++
		case descartado:
			e.descartados[tipo]++
		default:
			e.pendientes[tipo]++
		}
	}
	return e
}

// esperarBloqueado verifica que la operación no terminó en ese lapso (está esperando un bloqueo).
func esperarBloqueado(t *testing.T, listo <-chan error, que string) {
	t.Helper()
	select {
	case err := <-listo:
		t.Fatalf("%s tenía que esperar el bloqueo y terminó (err = %v)", que, err)
	case <-time.After(500 * time.Millisecond):
	}
}

func TestTrasladoPendiente(t *testing.T) {
	if testing.Short() {
		t.Skip("test de integración con contenedores")
	}
	uow, _ := baseDePrueba(t)
	ctx := context.Background()
	reloj := func() time.Time { return ahora }
	casos := aplicacion.NuevasSolicitudes(uow, climaFijo{}, "SACO", palabras, calendario, reloj, "test")
	broker := &publicadorControlado{}
	relay, err := NuevoRelay(uow.db, broker, casos)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	reservar := func(t *testing.T) puertos.Vista {
		t.Helper()
		n++
		v, err := casos.Reservar(ctx, "org-1", datos(nil), franjaN(n), idem(fmt.Sprintf("clave-%03d", n)))
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	estado := func(t *testing.T, id string) (string, int64) {
		t.Helper()
		v, err := casos.Obtener(ctx, "", id)
		if err != nil {
			t.Fatal(err)
		}
		return v.Traslado.Estado, v.Version
	}

	t.Run("la migración 0003 agrega agregado_id y descartado_en", func(t *testing.T) {
		var cols int
		err := uow.db.QueryRow(`SELECT COUNT(*) FROM information_schema.columns WHERE table_schema = DATABASE()
			AND table_name = 'outbox' AND column_name IN ('agregado_id', 'descartado_en')`).Scan(&cols)
		if err != nil || cols != 2 {
			t.Fatalf("columnas = %d, err = %v", cols, err)
		}
	})

	t.Run("broker sano: PENDIENTE → PROGRAMADO con publicado_en, en la misma transacción", func(t *testing.T) {
		v := reservar(t)
		if v.Traslado.Estado != "PENDIENTE" || v.Version != 1 {
			t.Fatalf("el 201 tiene que decir PENDIENTE v1: %s v%d", v.Traslado.Estado, v.Version)
		}
		if _, err := relay.PublicarPendientes(ctx); err != nil {
			t.Fatal(err)
		}
		if e, ver := estado(t, v.ID); e != "PROGRAMADO" || ver != 2 {
			t.Fatalf("después del relay: %s v%d", e, ver)
		}
		if o := leerOutbox(t, uow, v.ID); o.publicados["operaciones.solicitud.aceptada"] != 1 || o.pendientes["operaciones.traslado.estado_cambiado"] != 1 {
			t.Fatalf("outbox = %+v", o)
		}
		if _, err := relay.PublicarPendientes(ctx); err != nil {
			t.Fatal(err)
		}
		if got := strings.Join(broker.tipos(v.ID), ","); got != "operaciones.solicitud.aceptada,operaciones.traslado.estado_cambiado" {
			t.Fatalf("publicado: %s", got)
		}
	})

	t.Run("broker caído: queda PENDIENTE hasta que vuelve", func(t *testing.T) {
		broker.caer(true)
		v := reservar(t)
		if _, err := relay.PublicarPendientes(ctx); err == nil {
			t.Fatal("con el broker caído el relay tenía que fallar")
		}
		if e, _ := estado(t, v.ID); e != "PENDIENTE" {
			t.Fatalf("con el broker caído: %s", e)
		}
		broker.caer(false)
		if _, err := relay.PublicarPendientes(ctx); err != nil {
			t.Fatal(err)
		}
		if e, ver := estado(t, v.ID); e != "PROGRAMADO" || ver != 2 {
			t.Fatalf("con el broker de vuelta: %s v%d", e, ver)
		}
		_, _ = relay.PublicarPendientes(ctx)
	})

	t.Run("cancelado siendo PENDIENTE: no sale la reserva ni cancelacion.registrada", func(t *testing.T) {
		broker.caer(true)
		v := reservar(t)
		_, _ = relay.PublicarPendientes(ctx)
		c, err := casos.Cancelar(ctx, "org-1", v.ID, "cambio de planes", nil)
		if err != nil || c.Traslado.Estado != "CANCELADO" || c.Version != 2 {
			t.Fatalf("c = %+v, err = %v", c.Traslado, err)
		}
		o := leerOutbox(t, uow, v.ID)
		if o.descartados["operaciones.solicitud.aceptada"] != 1 || o.pendientes["operaciones.traslado.estado_cambiado"] != 1 ||
			o.pendientes["operaciones.cancelacion.registrada"] != 0 {
			t.Fatalf("outbox = %+v", o)
		}
		var franja int
		if err := uow.db.QueryRow(`SELECT traslados_reservados FROM franjas WHERE inicio = ?`, franjaN(n)).Scan(&franja); err != nil || franja != 0 {
			t.Fatalf("la franja no recuperó el lugar: %d, err = %v", franja, err)
		}
		if p := contarPendientes(t, uow); p != 1 {
			t.Fatalf("rumbo_outbox_pendientes no cuenta los descartados: %d", p)
		}

		broker.caer(false)
		for range 2 {
			if _, err := relay.PublicarPendientes(ctx); err != nil {
				t.Fatal(err)
			}
		}
		if got := strings.Join(broker.tipos(v.ID), ","); got != "operaciones.traslado.estado_cambiado" {
			t.Fatalf("de una reserva cancelada siendo PENDIENTE solo sale su estado_cambiado: %s", got)
		}
		if e, ver := estado(t, v.ID); e != "CANCELADO" || ver != 2 {
			t.Fatalf("estado final: %s v%d", e, ver)
		}
	})

	t.Run("carrera, gana el relay: publica y confirma primero; la cancelación es normal", func(t *testing.T) {
		v := reservar(t)
		broker.frenar(v.ID)
		relayListo := make(chan error, 1)
		go func() { _, err := relay.PublicarPendientes(ctx); relayListo <- err }()
		<-broker.adentro // el relay tiene tomada la solicitud y está esperando al broker

		cancelacion := make(chan error, 1)
		go func() { _, err := casos.Cancelar(ctx, "org-1", v.ID, "cambio de planes", nil); cancelacion <- err }()
		esperarBloqueado(t, cancelacion, "la cancelación")

		close(broker.seguir)
		if err := <-relayListo; err != nil {
			t.Fatal(err)
		}
		if err := <-cancelacion; err != nil {
			t.Fatal(err)
		}
		o := leerOutbox(t, uow, v.ID)
		if o.publicados["operaciones.solicitud.aceptada"] != 1 || o.pendientes["operaciones.cancelacion.registrada"] != 1 || len(o.descartados) != 0 {
			t.Fatalf("outbox = %+v", o)
		}
		if e, ver := estado(t, v.ID); e != "CANCELADO" || ver != 3 {
			t.Fatalf("PENDIENTE → PROGRAMADO (relay) → CANCELADO: %s v%d", e, ver)
		}
		_, _ = relay.PublicarPendientes(ctx)
	})

	t.Run("carrera, gana la cancelación: descarta primero; el relay no publica nada de esa reserva", func(t *testing.T) {
		broker.caer(true)
		v := reservar(t)
		_, _ = relay.PublicarPendientes(ctx)
		broker.caer(false)

		pausa := &uowPausada{base: uow, adentro: make(chan struct{}), seguir: make(chan struct{})}
		casosPausados := aplicacion.NuevasSolicitudes(pausa, climaFijo{}, "SACO", palabras, calendario, reloj, "test")
		cancelacion := make(chan error, 1)
		go func() {
			_, err := casosPausados.Cancelar(ctx, "org-1", v.ID, "cambio de planes", nil)
			cancelacion <- err
		}()
		<-pausa.adentro // la cancelación descartó pero todavía no confirmó

		relayListo := make(chan error, 1)
		go func() { _, err := relay.PublicarPendientes(ctx); relayListo <- err }()
		esperarBloqueado(t, relayListo, "el relay")

		close(pausa.seguir)
		if err := <-cancelacion; err != nil {
			t.Fatal(err)
		}
		if err := <-relayListo; err != nil {
			t.Fatal(err)
		}
		for range 2 {
			_, _ = relay.PublicarPendientes(ctx)
		}
		if got := strings.Join(broker.tipos(v.ID), ","); got != "operaciones.traslado.estado_cambiado" {
			t.Fatalf("solo tenía que salir el estado_cambiado: %s", got)
		}
		if e, _ := estado(t, v.ID); e != "CANCELADO" {
			t.Fatalf("estado final: %s", e)
		}
	})

	// ADR-040: el relay procesa un evento por transacción. Mientras espera la confirmación de una
	// reserva, solo esa solicitud está tomada: cancelar otra de la misma vuelta no espera.
	t.Run("un evento por transacción: la cancelación de otra solicitud de la misma vuelta no espera", func(t *testing.T) {
		broker.caer(true)
		a, b := reservar(t), reservar(t)
		_, _ = relay.PublicarPendientes(ctx)
		broker.caer(false)

		broker.frenar(a.ID)
		relayListo := make(chan error, 1)
		go func() { _, err := relay.PublicarPendientes(ctx); relayListo <- err }()
		<-broker.adentro // el relay leyó a y b en la misma vuelta y está esperando la confirmación de a

		cancelacion := make(chan error, 1)
		go func() { _, err := casos.Cancelar(ctx, "org-1", b.ID, "cambio de planes", nil); cancelacion <- err }()
		select {
		case err := <-cancelacion:
			if err != nil {
				close(broker.seguir)
				t.Fatal(err)
			}
		case <-time.After(3 * time.Second):
			close(broker.seguir)
			<-cancelacion
			t.Fatal("la cancelación de b esperó al relay, que estaba publicando a")
		}
		if e, _ := estado(t, a.ID); e != "PENDIENTE" {
			t.Fatalf("mientras el broker no confirma, a sigue PENDIENTE: %s", e)
		}

		close(broker.seguir)
		if err := <-relayListo; err != nil {
			t.Fatal(err)
		}
		for range 2 {
			_, _ = relay.PublicarPendientes(ctx)
		}
		if e, _ := estado(t, a.ID); e != "PROGRAMADO" {
			t.Fatalf("a: %s", e)
		}
		if got := strings.Join(broker.tipos(b.ID), ","); got != "operaciones.traslado.estado_cambiado" {
			t.Fatalf("b se canceló siendo PENDIENTE: solo sale su estado_cambiado, salió %s", got)
		}
		if e, _ := estado(t, b.ID); e != "CANCELADO" {
			t.Fatalf("b: %s", e)
		}
	})
}

// TestPendienteSinDeadlocks corre a la vez reservas, cancelaciones (de traslados PENDIENTE y
// PROGRAMADO) y el relay con su confirmación, y verifica que no haya deadlocks (error 1213) ni
// otros errores, y que al final se cumpla el invariante de R-48:
//   - ninguna reserva queda PENDIENTE con el broker sano;
//   - una reserva con la aceptada descartada no publicó ni la aceptada ni cancelacion.registrada;
//   - una reserva con la aceptada publicada no tiene nada descartado.
func TestPendienteSinDeadlocks(t *testing.T) {
	if testing.Short() {
		t.Skip("test de integración con contenedores")
	}
	uow, _ := baseDePrueba(t)
	ctx := context.Background()
	casos := aplicacion.NuevasSolicitudes(uow, climaFijo{}, "SACO", palabras, calendario, func() time.Time { return ahora }, "test")
	broker := &publicadorControlado{}
	relay, err := NuevoRelay(uow.db, broker, casos)
	if err != nil {
		t.Fatal(err)
	}

	const reservas = 60
	var errores []error
	var mu sync.Mutex
	anotar := func(err error) {
		if err != nil {
			mu.Lock()
			errores = append(errores, err)
			mu.Unlock()
		}
	}

	// El relay corre sin pausa mientras dura la prueba (en producción, cada 500 ms).
	var fin atomic.Bool
	relayListo := make(chan struct{})
	go func() {
		defer close(relayListo)
		for !fin.Load() {
			_, err := relay.PublicarPendientes(ctx)
			anotar(err)
		}
	}()

	ids := make([]string, reservas)
	var wg sync.WaitGroup
	for i := range reservas {
		wg.Add(1)
		go func() {
			defer wg.Done()
			v, err := casos.Reservar(ctx, "org-1", datos(nil), franjaN(i), idem(fmt.Sprintf("clave-%03d", i)))
			if err != nil {
				anotar(err)
				return
			}
			ids[i] = v.ID
			// Dos de cada tres se cancelan enseguida: algunas siguen PENDIENTE, otras ya son PROGRAMADO.
			if i%3 != 0 {
				if i%2 == 0 {
					time.Sleep(time.Duration(i%7) * time.Millisecond)
				}
				_, err := casos.Cancelar(ctx, "org-1", v.ID, "cambio de planes", nil)
				anotar(err)
			}
		}()
	}
	wg.Wait()
	fin.Store(true)
	<-relayListo
	for range 5 {
		_, err := relay.PublicarPendientes(ctx)
		anotar(err)
	}
	for _, err := range errores {
		t.Errorf("error inesperado (¿deadlock?): %v", err)
	}

	descartadas, normales := 0, 0
	for _, id := range ids {
		if id == "" {
			continue
		}
		e, err := casos.Obtener(ctx, "", id)
		if err != nil {
			t.Fatal(err)
		}
		o := leerOutbox(t, uow, id)
		if e.Traslado.Estado == "PENDIENTE" || len(o.pendientes) != 0 {
			t.Errorf("%s: quedó %s con pendientes %v", id, e.Traslado.Estado, o.pendientes)
		}
		switch {
		case o.descartados["operaciones.solicitud.aceptada"] == 1:
			descartadas++
			if len(broker.tipos(id)) != 1 || o.publicados["operaciones.cancelacion.registrada"] != 0 || e.Traslado.Estado != "CANCELADO" {
				t.Errorf("%s: cancelada siendo PENDIENTE pero publicó %v", id, broker.tipos(id))
			}
		case o.publicados["operaciones.solicitud.aceptada"] == 1:
			normales++
			if len(o.descartados) != 0 {
				t.Errorf("%s: publicada y con descartados %v", id, o.descartados)
			}
		default:
			t.Errorf("%s: la aceptada no está ni publicada ni descartada: %+v", id, o)
		}
	}
	t.Logf("reservas: %d; canceladas siendo PENDIENTE: %d; con la reserva publicada: %d", reservas, descartadas, normales)
}
