package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
)

type fakePinger struct{ err error }

func (f fakePinger) Ping(context.Context) error { return f.err }

func discardLogger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func getHealth(t *testing.T, pg, rd Pinger) (*http.Response, healthResponse) {
	t.Helper()
	srv := httptest.NewServer(NewServer(discardLogger(), Deps{PG: pg, Redis: rd}).Handler())
	t.Cleanup(srv.Close)
	res, err := http.Get(srv.URL + "/api/health")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = res.Body.Close() })
	var body healthResponse
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	return res, body
}

func TestHealthOK(t *testing.T) {
	res, body := getHealth(t, fakePinger{}, fakePinger{})
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", res.StatusCode)
	}
	if body.Status != "ok" || body.Checks["postgres"] != "ok" || body.Checks["redis"] != "ok" {
		t.Fatalf("body = %+v, want all ok", body)
	}
}

func TestHealthDegradedWhenDependencyDown(t *testing.T) {
	res, body := getHealth(t, fakePinger{err: errors.New("conn refused")}, fakePinger{})
	if res.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", res.StatusCode)
	}
	if body.Status != "degraded" || body.Checks["postgres"] != "conn refused" {
		t.Fatalf("body = %+v, want degraded postgres", body)
	}
	if body.Checks["redis"] != "ok" {
		t.Fatalf("redis check = %q, want ok", body.Checks["redis"])
	}
}

func TestUnknownRouteIs404(t *testing.T) {
	srv := httptest.NewServer(NewServer(discardLogger(), Deps{PG: fakePinger{}, Redis: fakePinger{}}).Handler())
	t.Cleanup(srv.Close)
	res, err := http.Get(srv.URL + "/api/nope")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", res.StatusCode)
	}
}
