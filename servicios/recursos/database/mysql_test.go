package database

import (
	"context"
	"testing"

	tcmysql "github.com/testcontainers/testcontainers-go/modules/mysql"
)

// Recursos está en esqueleto (ADR-024): lo único que hace es arrancar con su base propia. Este
// test de integración prueba esa parte contra un MySQL 8.4 real (testcontainers), como los de
// Operaciones. /salud y el secreto interno son de comun y se testean ahí.

func TestConectarConMySQLReal(t *testing.T) {
	if testing.Short() {
		t.Skip("necesita Docker")
	}
	ctx := context.Background()
	contenedor, err := tcmysql.Run(ctx, "mysql:8.4",
		tcmysql.WithDatabase("recursos"), tcmysql.WithUsername("recursos"), tcmysql.WithPassword("prueba"))
	if err != nil {
		t.Fatalf("levantar MySQL (¿Docker está corriendo?): %v", err)
	}
	t.Cleanup(func() { _ = contenedor.Terminate(context.Background()) })
	dsn, err := contenedor.ConnectionString(ctx, "parseTime=true")
	if err != nil {
		t.Fatal(err)
	}

	db, err := Conectar(ctx, dsn)
	if err != nil {
		t.Fatalf("conectar: %v", err)
	}
	defer db.Close()
	var base string
	if err := db.QueryRowContext(ctx, "SELECT DATABASE()").Scan(&base); err != nil || base != "recursos" {
		t.Fatalf("base = %q (%v), se esperaba la base propia del servicio", base, err)
	}
}

// Si MySQL no responde, Conectar devuelve el error (y main corta el proceso para que Docker lo
// reinicie) en lugar de dejar un pool que falla en cada request.
func TestConectarFallaSinMySQL(t *testing.T) {
	_, err := Conectar(context.Background(), "recursos:prueba@tcp(127.0.0.1:1)/recursos?parseTime=true")
	if err == nil {
		t.Fatal("se esperaba un error sin MySQL")
	}
}
