package auth

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestValidarClienteHTTP(t *testing.T) {
	ok := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"usuario":"emp","rol":"empleado","vigente":true}`))
	}))
	defer ok.Close()
	if s, c := NuevoClienteHTTP(ok.URL).Validar("t"); c != 200 || s.Rol != "empleado" {
		t.Fatalf("esperaba sesión empleado, obtuve %v %d", s, c)
	}

	no := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"motivo":"vencida"}`, 401)
	}))
	defer no.Close()
	if s, c := NuevoClienteHTTP(no.URL).Validar("t"); s != nil || c != 401 {
		t.Fatalf("esperaba 401, obtuve %v %d", s, c)
	}

	caido := httptest.NewServer(http.NotFoundHandler())
	url := caido.URL
	caido.Close() // el servicio de autenticación "se cae"
	if s, c := NuevoClienteHTTP(url).Validar("t"); s != nil || c != 503 {
		t.Fatalf("falla cerrada: esperaba 503, obtuve %v %d", s, c)
	}
}
