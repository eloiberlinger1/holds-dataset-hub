package main

import (
	"net"
	"testing"
	"time"

	"github.com/setrsoft/holds-dataset-hub/backend/internal/database/dbtest"
)

// An error at the start must end the program, not leave it waiting for the background sync.
func TestServeEndsWhenTheAddressIsTaken(t *testing.T) {
	t.Setenv("PGDATABASE", dbtest.New(t).Config().ConnConfig.Database)
	t.Setenv("PUBLIC_URL", "http://localhost:5176")
	taken, err := new(net.ListenConfig).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = taken.Close() }()
	t.Setenv("LISTEN_ADDR", taken.Addr().String())

	ended := make(chan error, 1)
	go func() { ended <- serve(t.Context()) }()
	select {
	case err := <-ended:
		if err == nil {
			t.Error("serve succeeded on a taken address")
		}
	case <-time.After(20 * time.Second):
		t.Fatal("serve did not end")
	}
}
