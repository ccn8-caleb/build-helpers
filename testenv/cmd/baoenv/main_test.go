package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// fakeBao serves the AWS engine's credentials and records calls.
func fakeBao(t *testing.T) (*httptest.Server, *[]string) {
	var mu sync.Mutex
	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls = append(calls, r.Method+" "+r.URL.Path+"?"+r.URL.RawQuery)
		mu.Unlock()
		if r.Header.Get("X-Vault-Token") != "consumer-token" {
			w.WriteHeader(http.StatusForbidden)
			json.NewEncoder(w).Encode(map[string]any{"errors": []string{"permission denied"}})
			return
		}
		switch {
		case r.URL.Path == "/v1/aws/creds/build-helpers":
			json.NewEncoder(w).Encode(map[string]any{
				"lease_id": "aws/creds/build-helpers/abcdefghijkl",
				"data":     map[string]any{"access_key": "ASIA1", "secret_key": "s3cr3t", "security_token": "sess"},
			})
		case strings.HasPrefix(r.URL.Path, "/v1/sys/leases/revoke/"):
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &calls
}

func TestRunAWS(t *testing.T) {
	srv, calls := fakeBao(t)
	t.Setenv("OPENBAO_ADDR", srv.URL)
	t.Setenv("OPENBAO_TOKEN", "consumer-token")
	t.Setenv("AWS_PROFILE", "my-admin-profile") // must not win over the fetched credentials

	check := `test "$AWS_ACCESS_KEY_ID" = ASIA1 && test "$AWS_SECRET_ACCESS_KEY" = s3cr3t && test "$AWS_SESSION_TOKEN" = sess && test -z "$AWS_PROFILE" && exit 7`
	code, err := run("aws", "build-helpers", "2h", []string{"sh", "-c", check})
	if err != nil || code != 7 {
		t.Fatalf("code %d, err %v: the command didn't see the credentials (or its exit code was lost)", code, err)
	}
	got := strings.Join(*calls, "\n")
	if !strings.Contains(got, "GET /v1/aws/creds/build-helpers?ttl=2h") {
		t.Errorf("credentials not requested with the TTL:\n%s", got)
	}
	if !strings.Contains(got, "PUT /v1/sys/leases/revoke/aws/creds/build-helpers/abcdefghijkl") {
		t.Errorf("lease not revoked afterwards:\n%s", got)
	}
}

func TestRunForbidden(t *testing.T) {
	srv, _ := fakeBao(t)
	t.Setenv("OPENBAO_ADDR", srv.URL)
	t.Setenv("OPENBAO_TOKEN", "wrong")
	if _, err := run("aws", "build-helpers", "1h", []string{"true"}); err == nil || !strings.Contains(err.Error(), "403") {
		t.Errorf("err = %v", err)
	}
}

func TestEnvMapping(t *testing.T) {
	if env, err := AWSEnv(map[string]any{"access_key": "a", "secret_key": "b", "session_token": "c"}); err != nil || env["AWS_SESSION_TOKEN"] != "c" {
		t.Errorf("session_token: %v %v", env, err)
	}
	if _, err := AWSEnv(map[string]any{"access_key": "a", "secret_key": "b"}); err == nil {
		t.Error("credentials without a session token accepted")
	}
	env, err := AzureEnv(map[string]any{"client_id": "c", "client_secret": "s"}, map[string]any{"tenant_id": "t", "subscription_id": "sub"})
	if err != nil || env["ARM_TENANT_ID"] != "t" || env["ARM_CLIENT_SECRET"] != "s" {
		t.Errorf("azure: %v %v", env, err)
	}
	if _, err := AzureEnv(map[string]any{"client_id": "c"}, map[string]any{}); err == nil {
		t.Error("incomplete Azure credentials accepted")
	}
	out := environ([]string{"PATH=/bin", "AWS_PROFILE=x", "ARM_USE_OIDC=true", "AWS_ACCESS_KEY_ID=old"}, map[string]string{"AWS_ACCESS_KEY_ID": "new"})
	joined := strings.Join(out, " ")
	if strings.Contains(joined, "AWS_PROFILE") || strings.Contains(joined, "ARM_USE_OIDC") || strings.Contains(joined, "=old") || !strings.Contains(joined, "AWS_ACCESS_KEY_ID=new") {
		t.Errorf("environ = %v", out)
	}
	if s := shortLease("azure/creds/build-helpers/0123456789abcdef"); s != "azure/creds/build-helpers/01234567…" {
		t.Errorf("shortLease = %q", s)
	}
}
