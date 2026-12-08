package config

import (
	"log"
	"os"
	"time"
)

// Config reúne la configuración del servicio. Se lee de variables de entorno para que
// funcione igual en Docker Compose (host = nombre del servicio) y en local (localhost).
type Config struct {
	Puerto         string // puerto HTTP
	MongoURI       string // base propia del servicio
	RabbitURI      string // broker de mensajes
	OperacionesURL string // servicio Operaciones
	// TimeoutOperaciones es el límite de cada intento a Operaciones: 1 s por defecto (ADR-035); en
	// la nube, donde cada consulta de Operaciones a MySQL cruza internet, más (ADR-037).
	TimeoutOperaciones time.Duration
	MemcachedAddr      string // caché distribuida de la consulta por id (ADR-007); vacío = sin caché (nube, ADR-026)
	// TTLCache es el TTL de la caché de la consulta por id: 10 min por defecto (ADR-038).
	TTLCache time.Duration
}

// Cargar lee la configuración del entorno. Las URIs con credenciales no tienen valor por
// defecto: los secretos nunca se escriben en el código (consigna §2.12) y salen de .env.
func Cargar() Config {
	return Config{
		Puerto:             valor("PUERTO", "8085"),
		MongoURI:           obligatorio("MONGO_URI"),
		RabbitURI:          obligatorio("RABBITMQ_URI"),
		OperacionesURL:     valor("OPERACIONES_URL", "http://localhost:8082"),
		TimeoutOperaciones: duracion("OPERACIONES_TIMEOUT_INTENTO", "1s"),
		MemcachedAddr:      os.Getenv("MEMCACHED_ADDR"),
		TTLCache:           duracion("CACHE_TTL_SOLICITUDES", "10m"),
	}
}

// valor devuelve la variable de entorno o, si no está definida, el valor por defecto.
func valor(nombre, porDefecto string) string {
	if v := os.Getenv(nombre); v != "" {
		return v
	}
	return porDefecto
}

// duracion lee una duración de Go ("1s", "3s", "1500ms", "10m") o termina el servicio si no es válida.
func duracion(nombre, porDefecto string) time.Duration {
	d, err := time.ParseDuration(valor(nombre, porDefecto))
	if err != nil || d <= 0 {
		log.Fatalf("%s tiene que ser una duración positiva, como 1s, 3s o 10m", nombre)
	}
	return d
}

// obligatorio devuelve la variable de entorno o termina el servicio si no está definida.
func obligatorio(nombre string) string {
	v := os.Getenv(nombre)
	if v == "" {
		log.Fatalf("falta la variable de entorno %s (ver .env.example)", nombre)
	}
	return v
}
