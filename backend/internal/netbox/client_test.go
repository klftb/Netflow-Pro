package netbox

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestFetchPrefixes_NetBox4ScopeAndVRF(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/ipam/prefixes/" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") != "Token test-tok" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if !strings.Contains(r.URL.Query().Get("fields"), "scope") {
			t.Errorf("expected fields projection to include scope, got %q", r.URL.RawQuery)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"count": 2,
			"next": null,
			"results": [
				{
					"id": 101,
					"prefix": "192.0.2.0/24",
					"description": "IDC-A Server",
					"vrf": {"name": "IDC_A_DC"},
					"scope_type": "dcim.site",
					"scope": {"name": "IDC-A"},
					"site": null,
					"tenant": null,
					"role": null
				},
				{
					"id": 102,
					"prefix": "198.51.100.0/24",
					"description": "",
					"vrf": null,
					"site": {"name": "LegacySite"},
					"tenant": {"name": "R&D"},
					"role": {"name": "Engineering"}
				}
			]
		}`))
	}))
	defer srv.Close()

	c := NewClient(srv.URL+"/api/", "test-tok")
	prefixes, err := c.FetchPrefixes(context.Background())
	if err != nil {
		t.Fatalf("FetchPrefixes failed: %v", err)
	}
	if len(prefixes) != 2 {
		t.Fatalf("expected 2 prefixes, got %d", len(prefixes))
	}
	if prefixes[0].Site != "IDC-A" || prefixes[0].Role != "IDC_A_DC" {
		t.Fatalf("expected NetBox 4.x scope/vrf fallback mapped to Site/Role, got %+v", prefixes[0])
	}
	if prefixes[1].Site != "LegacySite" || prefixes[1].Tenant != "R&D" || prefixes[1].Role != "Engineering" {
		t.Fatalf("expected NetBox 3.x fields preserved, got %+v", prefixes[1])
	}
}

func TestFetchDeltaAndDeletedObjects(t *testing.T) {
	since := time.Date(2026, 12, 20, 8, 0, 0, 0, time.UTC)
	var sawIPSince, sawDelQuery bool

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/ipam/ip-addresses/":
			if r.URL.Query().Get("last_updated__gte") == "2026-12-20T08:00:00Z" && strings.Contains(r.URL.Query().Get("fields"), "assigned_object") {
				sawIPSince = true
			}
			_, _ = w.Write([]byte(`{
				"count": 1,
				"next": null,
				"results": [{
					"id": 9,
					"address": "198.51.100.44/24",
					"dns_name": "ws-01.example.com",
					"description": "",
					"assigned_object": {"device": {"name": "sw-01"}}
				}]
			}`))
		case "/api/core/object-changes/":
			if r.URL.Query().Get("action") == "delete" && r.URL.Query().Get("changed_object_type") == "ipam.ipaddress" && r.URL.Query().Get("time__gte") == "2026-12-20T08:00:00Z" {
				sawDelQuery = true
				_, _ = w.Write([]byte(`{
					"count": 2,
					"next": null,
					"results": [
						{"object_repr": "198.51.100.99/24", "prechange_data": {"address": "198.51.100.99/24"}},
						{"object_repr": "198.51.100.100/24", "prechange_data": null}
					]
				}`))
				return
			}
			http.NotFound(w, r)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := NewClient(srv.URL+"/api/", "test-tok")
	hosts, err := c.FetchIPsSince(context.Background(), since)
	if err != nil {
		t.Fatalf("FetchIPsSince failed: %v", err)
	}
	if !sawIPSince || len(hosts) != 1 || hosts[0].IP != "198.51.100.44" || hosts[0].Hostname != "sw-01" {
		t.Fatalf("unexpected delta IP result: sawIPSince=%v hosts=%+v", sawIPSince, hosts)
	}

	dels, err := c.FetchDeletedObjectsSince(context.Background(), "ipam.ipaddress", since)
	if err != nil {
		t.Fatalf("FetchDeletedObjectsSince failed: %v", err)
	}
	if !sawDelQuery || len(dels) != 2 || dels[0] != "198.51.100.99" || dels[1] != "198.51.100.100" {
		t.Fatalf("unexpected deleted IP list: sawDelQuery=%v dels=%v", sawDelQuery, dels)
	}

	// NetBox 3.x 404 fallback must succeed cleanly with empty list
	prefixesDel, err := c.FetchDeletedObjectsSince(context.Background(), "ipam.prefix", since)
	if err != nil || len(prefixesDel) != 0 {
		t.Fatalf("expected 404 fallback to empty nil slice, got %v err=%v", prefixesDel, err)
	}
}
