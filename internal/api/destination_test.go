package api

import "testing"

func TestDestinationChanged(t *testing.T) {
	old := map[string]any{"host": "db1.internal", "port": float64(22), "username": "ops"}
	cases := []struct {
		next map[string]any
		want bool
	}{
		{map[string]any{"host": "db1.internal", "port": float64(22), "username": "root"}, false},
		{map[string]any{"host": "db1.internal", "port": float64(22), "insecure_ignore_host_key": false}, false},
		{map[string]any{"host": "evil.example.com", "port": float64(22)}, true},
		{map[string]any{"host": "db1.internal", "port": float64(2222)}, true},
		{map[string]any{"host": "db1.internal", "port": float64(22), "insecure_ignore_host_key": true}, true},
	}
	for i, c := range cases {
		if got := destinationChanged(old, c.next); got != c.want {
			t.Errorf("case %d: destinationChanged = %v, want %v", i, got, c.want)
		}
	}
}
