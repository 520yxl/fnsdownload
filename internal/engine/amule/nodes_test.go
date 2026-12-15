package amule

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestManualNetworkEntries(t *testing.T) {
	for _, kad := range []bool{false, true} {
		t.Run(map[bool]string{false: "server", true: "kad"}[kad], func(t *testing.T) {
			called := false
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				called = true
				expected := "/api/v1/servers"
				if kad {
					expected = "/api/v1/kad/bootstrap"
				}
				if r.Method != "POST" || r.URL.Path != expected {
					t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
				}
				var body map[string]any
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Fatal(err)
				}
				if kad {
					if body["ip"] != "192.0.2.1" || body["port"] != float64(4672) {
						t.Errorf("bad Kad payload: %v", body)
					}
				} else {
					if body["address"] != "192.0.2.1:4672" || body["name"] != "test" {
						t.Errorf("bad server payload: %v", body)
					}
				}
				w.WriteHeader(http.StatusAccepted)
			}))
			defer s.Close()
			e := NewManaged(Config{})
			e.endpoint = s.URL
			e.process = &managedProcess{done: make(chan struct{})}
			if err := e.AddNetworkEntry(context.Background(), NetworkEntry{Host: "192.0.2.1", Port: 4672, Name: "test"}, kad); err != nil {
				t.Fatal(err)
			}
			if !called {
				t.Fatal("no native request")
			}
		})
	}
}
func TestRejectInvalidNetworkEntriesBeforeStartup(t *testing.T) {
	for _, n := range []NetworkEntry{{Host: "", Port: 4661}, {Host: "http://example.com", Port: 4661}, {Host: "a/b", Port: 4661}, {Host: "::1", Port: 4661}, {Host: "127.0.0.1", Port: 0}, {Host: "127.0.0.1", Port: 65536}} {
		e := NewManaged(Config{})
		if e.AddNetworkEntry(context.Background(), n, false) == nil {
			t.Fatalf("accepted %+v", n)
		}
		if e.process != nil {
			t.Fatal("invalid input started engine")
		}
	}
	if (NetworkEntry{Host: "example.com", Port: 4672}).Validate(true) == nil {
		t.Fatal("Kad hostname accepted")
	}
	if (NetworkEntry{Host: "server.example.com", Port: 4661}).Validate(false) != nil {
		t.Fatal("server hostname rejected")
	}
}

