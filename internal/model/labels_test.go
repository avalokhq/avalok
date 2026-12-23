package model

import "testing"

func TestWithoutReserved(t *testing.T) {
	in := Labels{"team": "a", LabelService: "payments", LabelServiceID: "svc_1", "avalok.io/anything": "x", "app.kubernetes.io/name": "web"}
	got := in.WithoutReserved()
	if len(got) != 2 || got["team"] != "a" || got["app.kubernetes.io/name"] != "web" {
		t.Fatalf("WithoutReserved = %v", got)
	}
	if len(in) != 5 {
		t.Fatal("WithoutReserved changed its input")
	}
}
