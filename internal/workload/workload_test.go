package workload

import (
	"strings"
	"testing"
)

func TestPickContainer(t *testing.T) {
	two := []string{"api", "log-router"}
	tests := []struct {
		names            []string
		container, owner string
		want             int
		wantErr          string
	}{
		{two, "log-router", "x", 1, ""},
		{two, "", "api", 0, ""},
		{[]string{"web"}, "", "api", 0, ""},
		{two, "", "worker", -1, "api, log-router"},
		{two, "nope", "api", -1, `no container named "nope"`},
		{nil, "", "api", -1, "no containers"},
	}
	for _, tt := range tests {
		got, err := PickContainer(tt.names, tt.container, tt.owner)
		if got != tt.want || (err == nil) != (tt.wantErr == "") || (err != nil && !strings.Contains(err.Error(), tt.wantErr)) {
			t.Errorf("PickContainer(%v, %q, %q) = %d, %v; want %d, %q", tt.names, tt.container, tt.owner, got, err, tt.want, tt.wantErr)
		}
	}
}
