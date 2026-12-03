package observabilidad

import (
	"context"
	"testing"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
)

type estadoPrueba int

// El gauge informa el estado que tiene el breaker en el momento de la lectura, sin esperar a que
// cambie: es lo que evita que quede congelado en "abierto" cuando ya no hay tráfico.
func TestEstadoCircuitoSeLeeEnCadaExportacion(t *testing.T) {
	lector := sdkmetric.NewManualReader()
	anterior := otel.GetMeterProvider()
	otel.SetMeterProvider(sdkmetric.NewMeterProvider(sdkmetric.WithReader(lector)))
	t.Cleanup(func() { otel.SetMeterProvider(anterior) })

	actual := estadoPrueba(2) // abierto
	EstadoCircuito("operaciones", func() estadoPrueba { return actual })

	if v := leerEstado(t, lector, "operaciones"); v != 2 {
		t.Fatalf("estado = %d, se esperaba 2 (abierto)", v)
	}
	actual = 1 // pasó el tiempo abierto: semiabierto, sin que nadie lo haya llamado
	if v := leerEstado(t, lector, "operaciones"); v != 1 {
		t.Fatalf("estado = %d, se esperaba 1 (semiabierto)", v)
	}
}

func leerEstado(t *testing.T, lector *sdkmetric.ManualReader, dependencia string) int64 {
	t.Helper()
	var datos metricdata.ResourceMetrics
	if err := lector.Collect(context.Background(), &datos); err != nil {
		t.Fatal(err)
	}
	for _, alcance := range datos.ScopeMetrics {
		for _, m := range alcance.Metrics {
			if m.Name != "rumbo_circuito_estado" {
				continue
			}
			for _, p := range m.Data.(metricdata.Gauge[int64]).DataPoints {
				if v, _ := p.Attributes.Value(attribute.Key("dependencia")); v.AsString() == dependencia {
					return p.Value
				}
			}
		}
	}
	t.Fatalf("no se registró rumbo_circuito_estado{dependencia=%q}", dependencia)
	return 0
}
