package observabilidad

import (
	"context"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

// EstadoCircuito publica rumbo_circuito_estado{dependencia} (0 cerrado, 1 semiabierto, 2 abierto,
// interfaces-internas §8) leyendo el estado del breaker cada vez que se exportan las métricas.
//
// Antes el gauge se registraba solo al cambiar de estado. gobreaker pasa de abierto a semiabierto
// recién cuando alguien le pregunta su estado (con el próximo pedido), así que una réplica que
// después de una caída no volvía a llamar a la dependencia quedaba informando "abierto" para
// siempre: panel 8 en rojo y la alerta "Circuito abierto" disparada con todo sano. Un gauge
// observable dice el estado real en cada lectura (teórico 7: decir la verdad sobre el estado).
//
// estado es el método State del breaker (por ejemplo, breaker.State de gobreaker): sus valores
// coinciden con los del gauge. Leerlo también aplica la transición por tiempo, que gobreaker
// informa con OnStateChange como cualquier otra.
func EstadoCircuito[E ~int](dependencia string, estado func() E) {
	atributos := metric.WithAttributes(attribute.String("dependencia", dependencia))
	_, _ = Medidor().Int64ObservableGauge("rumbo_circuito_estado",
		metric.WithDescription("Estado del circuit breaker: 0 cerrado, 1 semiabierto, 2 abierto"),
		metric.WithInt64Callback(func(_ context.Context, o metric.Int64Observer) error {
			o.Observe(int64(estado()), atributos)
			return nil
		}))
}
