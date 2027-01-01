//go:build e2e

package e2e

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// The GitOps check bootstraps infra-nexus's GitOps layer on a cluster the
// way infra-nexus's kubernetes/README.md does, at the pinned infra-nexus
// commit, then checks it from outside the cluster:
//
//  1. Flux installs the platform modules (Envoy Gateway, cert-manager,
//     external-secrets and what's built on them) and the apps, and every
//     Kustomization gets Ready
//  2. the Gateway's load balancer redirects HTTP to HTTPS
//  3. over HTTPS, with the certificate checked against the cluster's private
//     CA, podinfo answers with the message external-secrets read from the
//     cloud's secret store
//
// It fails, rather than skips, when the pinned infra-nexus has no GitOps
// layer for the cluster or the environment doesn't output the values Flux
// substitutes: a skip would hide that a new pin moved them.

// nexusDir is the infra-nexus checkout, relative to this package.
const nexusDir = "../.nexus"

// gitops runs the GitOps check on a cluster. cluster is the infra-nexus
// cluster directory (eks, aks); env the environment whose Terraform outputs
// flux_cluster_settings; storeSays a string podinfo's message must contain,
// which only the cloud's secret store has.
func gitops(t *testing.T, kc, cluster, env, storeSays string) {
	t.Helper()
	if _, err := os.Stat(filepath.Join(nexusDir, "kubernetes/clusters", cluster, "kustomization.yaml")); err != nil {
		t.Fatalf("infra-nexus at NEXUS_REF has no GitOps configuration for %s: %v", cluster, err)
	}
	settings := mapOutput(t, env, "flux_cluster_settings")
	kubectl := func(args ...string) result {
		return run(t, nil, "kubectl", append([]string{"--kubeconfig", kc}, args...)...)
	}

	// Flux and its CRDs first: the cluster's directory uses them.
	if r := kubectl("apply", "-k", filepath.Join(nexusDir, "kubernetes/flux-system")); r.code != 0 {
		t.Fatal("installing Flux failed")
	}
	if r := kubectl("wait", "--for=condition=Established", "crd", "-l", "app.kubernetes.io/part-of=flux", "--timeout", "2m"); r.code != 0 {
		t.Fatal("Flux's CRDs weren't established")
	}
	if r := kubectl("-n", "flux-system", "rollout", "status", "--timeout", "5m",
		"deployment/source-controller", "deployment/kustomize-controller", "deployment/helm-controller"); r.code != 0 {
		t.Fatal("Flux's controllers didn't roll out")
	}

	// The values Flux substitutes, from the environment's outputs.
	cm, err := json.Marshal(map[string]any{
		"apiVersion": "v1", "kind": "ConfigMap",
		"metadata": map[string]string{"name": "cluster-settings", "namespace": "flux-system"},
		"data":     settings,
	})
	if err != nil {
		t.Fatal(err)
	}
	cmFile := filepath.Join(t.TempDir(), "cluster-settings.json")
	if err := os.WriteFile(cmFile, cm, 0o600); err != nil {
		t.Fatal(err)
	}
	if r := kubectl("apply", "-f", cmFile); r.code != 0 {
		t.Fatal("creating the cluster-settings ConfigMap failed")
	}

	// The cluster's directory, with Flux fetching the pinned commit instead
	// of the newest release, and not syncing the directory itself (which
	// would put the release range back).
	if r := kubectl("apply", "-k", pinnedCluster(t, cluster)); r.code != 0 {
		t.Fatalf("applying kubernetes/clusters/%s failed", cluster)
	}
	waitForFlux(t, kubectl, "20m")

	addr := gatewayAddress(t, kubectl)
	ca := kubectl("-n", "envoy-gateway-system", "get", "secret", "public-gateway-tls", "-o", `jsonpath={.data.ca\.crt}`)
	pem, err := base64.StdEncoding.DecodeString(strings.TrimSpace(ca.stdout))
	if err != nil || ca.code != 0 {
		t.Fatalf("reading the Gateway certificate's CA failed: %v", err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(pem) {
		t.Fatal("the Gateway certificate's CA isn't a PEM certificate")
	}

	t.Run("http_redirects", func(t *testing.T) {
		client := &http.Client{
			Timeout:       10 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}
		resp := retryGet(t, client, "http://"+addr+"/")
		if resp.code != http.StatusMovedPermanently || !strings.HasPrefix(resp.location, "https://") {
			t.Fatalf("got %d to %q, want 301 to https://", resp.code, resp.location)
		}
	})
	t.Run("https_secret", func(t *testing.T) {
		client := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{
			TLSClientConfig: &tls.Config{
				RootCAs:    roots,
				ServerName: "public-gateway.envoy-gateway-system.svc.cluster.local",
				MinVersion: tls.VersionTLS12,
			},
		}}
		resp := retryGet(t, client, "https://"+addr+"/")
		if resp.code != http.StatusOK {
			t.Fatalf("got %d, want 200", resp.code)
		}
		for _, want := range []string{storeSays, "through external-secrets"} {
			if !strings.Contains(resp.body, want) {
				t.Errorf("podinfo's answer doesn't say %q", want)
			}
		}
	})
}

// publicCertificate gives the AKS cluster's Gateway a public hostname and a
// Let's Encrypt staging certificate for it, the way infra-nexus's
// kubernetes/README.md describes, and checks the certificate from outside.
// The hostname is the free one Azure gives a public IP with a DNS label. The
// patches go into Flux's gateway Kustomization instead of infra-nexus, and
// Flux applies them. It runs after gitops, which needs the private CA's
// certificate that this replaces.
func publicCertificate(t *testing.T, kc, group, storeSays string) {
	t.Run("public_certificate", func(t *testing.T) {
		kubectl := func(args ...string) result {
			return run(t, nil, "kubectl", append([]string{"--kubeconfig", kc}, args...)...)
		}
		location := run(t, nil, "az", "group", "show", "-n", group, "--query", "location", "-o", "tsv")
		if location.code != 0 {
			t.Fatal("reading the environment's location failed")
		}
		label := "bh-e2e-" + runID
		host := label + "." + strings.TrimSpace(location.stdout) + ".cloudapp.azure.com"
		addr := gatewayAddress(t, kubectl)

		type patch struct {
			Target map[string]string `json:"target"`
			Patch  string            `json:"patch"`
		}
		apply := func(patches ...patch) {
			t.Helper()
			b, err := json.Marshal(map[string]any{"spec": map[string]any{"patches": patches}})
			if err != nil {
				t.Fatal(err)
			}
			if r := kubectl("-n", "flux-system", "patch", "kustomizations.kustomize.toolkit.fluxcd.io", "gateway", "--type", "merge", "-p", string(b)); r.code != 0 {
				t.Fatal("patching Flux's gateway Kustomization failed")
			}
		}
		dns := patch{map[string]string{"kind": "EnvoyProxy", "name": "public"}, `- op: add
  path: /spec/provider/kubernetes/envoyService/annotations
  value:
    service.beta.kubernetes.io/azure-dns-label-name: ` + label + "\n"}
		certificate := patch{map[string]string{"kind": "Certificate", "name": "public-gateway"}, `- op: replace
  path: /spec/issuerRef/name
  value: letsencrypt-staging
- op: replace
  path: /spec/dnsNames
  value: [` + host + "]\n"}

		// The name has to resolve before the certificate is asked for: asking
		// too early makes resolvers remember that it doesn't exist. So this
		// asks a public one, not the machine's own.
		apply(dns)
		public := &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, "1.1.1.1:53")
		}}
		eventually(t, 10*time.Minute, host+" to resolve", func() bool {
			ips, err := public.LookupHost(context.Background(), host)
			t.Logf("%s: %v %v", host, ips, err)
			return slices.Contains(ips, addr)
		})
		apply(dns, certificate)

		// Nothing trusts staging certificates, so the client doesn't verify
		// the chain; the test checks the issuer and the name instead.
		insecure := &tls.Config{InsecureSkipVerify: true, MinVersion: tls.VersionTLS12}
		t.Cleanup(func() {
			if t.Failed() {
				kubectl("-n", "envoy-gateway-system", "describe", "certificates,certificaterequests,orders,challenges")
			}
		})
		eventually(t, 10*time.Minute, "a certificate from Let's Encrypt's staging service", func() bool {
			conn, err := tls.DialWithDialer(&net.Dialer{Timeout: 10 * time.Second}, "tcp", host+":443", insecure)
			if err != nil {
				t.Logf("%s: %v", host, err)
				return false
			}
			defer conn.Close()
			leaf := conn.ConnectionState().PeerCertificates[0]
			t.Logf("%s: issued by %s for %v", host, leaf.Issuer, leaf.DNSNames)
			return strings.Contains(leaf.Issuer.String(), "STAGING") && leaf.VerifyHostname(host) == nil
		})
		client := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{TLSClientConfig: insecure}}
		if resp := retryGet(t, client, "https://"+host+"/"); resp.code != http.StatusOK || !strings.Contains(resp.body, storeSays) {
			t.Errorf("got %d, want 200 from podinfo", resp.code)
		}
	})
}

// waitForFlux waits until every Kustomization is Ready: one per platform
// module and per app, whatever infra-nexus calls them. flux-system, the
// cluster's own directory, is left out, since pinnedCluster suspends it.
func waitForFlux(t *testing.T, kubectl func(...string) result, timeout string) {
	t.Helper()
	list := kubectl("-n", "flux-system", "get", "kustomizations", "-o", "name")
	var names []string
	for _, name := range strings.Fields(list.stdout) {
		if !strings.HasSuffix(name, "/flux-system") {
			names = append(names, name)
		}
	}
	if list.code != 0 || len(names) == 0 {
		t.Fatal("the cluster has no Kustomizations to wait for")
	}
	args := append([]string{"-n", "flux-system", "wait", "--for=condition=Ready", "--timeout", timeout}, names...)
	if r := kubectl(args...); r.code != 0 {
		kubectl("get", "gitrepositories,kustomizations,helmreleases", "-A")
		kubectl("-n", "flux-system", "get", "events", "--sort-by", ".lastTimestamp")
		t.Fatal("Flux didn't get every Kustomization Ready")
	}
}

// mapOutput reads one Terraform output that's a map of strings.
func mapOutput(t *testing.T, env, name string) map[string]string {
	t.Helper()
	out, err := exec.Command("terraform", "-chdir="+envDir+env, "output", "-json", name).Output()
	if err != nil {
		t.Fatalf("the %s environment has no %s output: %v", env, name, err)
	}
	var m map[string]string
	if err := json.Unmarshal(out, &m); err != nil {
		t.Fatalf("the %s output isn't a map of strings: %v", name, err)
	}
	return m
}

// pinnedCluster writes a kustomization over infra-nexus's cluster directory
// that pins Flux's GitRepository to the checked-out commit and suspends the
// flux-system Kustomization, and returns its directory. It's inside the
// checkout, since kustomize takes no absolute paths, and removed after the
// test.
func pinnedCluster(t *testing.T, cluster string) string {
	t.Helper()
	commit, err := exec.Command("git", "-C", nexusDir, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatalf("reading infra-nexus's commit: %v", err)
	}
	dir := filepath.Join(nexusDir, ".e2e-gitops-"+cluster)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	k := fmt.Sprintf(`apiVersion: kustomize.config.k8s.io/v1beta1
kind: Kustomization
resources:
  - ../kubernetes/clusters/%s
patches:
  - target:
      kind: GitRepository
      name: flux-system
    patch: |
      - op: replace
        path: /spec/ref
        value:
          commit: %s
  - target:
      group: kustomize.toolkit.fluxcd.io
      kind: Kustomization
      name: flux-system
    patch: |
      - op: add
        path: /spec/suspend
        value: true
`, cluster, strings.TrimSpace(string(commit)))
	if err := os.WriteFile(filepath.Join(dir, "kustomization.yaml"), []byte(k), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

// gatewayAddress waits for the Gateway's load balancer Service to get an
// address and returns it: a hostname on AWS, an IP on Azure.
func gatewayAddress(t *testing.T, kubectl func(...string) result) string {
	t.Helper()
	deadline := time.Now().Add(10 * time.Minute)
	for {
		r := kubectl("-n", "envoy-gateway-system", "get", "service", "public-gateway", "-o",
			"jsonpath={.status.loadBalancer.ingress[0].hostname}{.status.loadBalancer.ingress[0].ip}")
		if addr := strings.TrimSpace(r.stdout); r.code == 0 && addr != "" {
			return addr
		}
		if time.Now().After(deadline) {
			t.Fatal("the Gateway's load balancer got no address")
		}
		time.Sleep(15 * time.Second)
	}
}

// response is what retryGet saw.
type response struct {
	code           int
	location, body string
}

// retryGet GETs a URL until it answers, for up to 10 minutes: a new load
// balancer's DNS name takes minutes to resolve, and its targets to pass
// their health checks.
func retryGet(t *testing.T, client *http.Client, url string) response {
	t.Helper()
	deadline := time.Now().Add(10 * time.Minute)
	for {
		resp, err := client.Get(url)
		if err == nil {
			body, rerr := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
			resp.Body.Close()
			if rerr == nil && resp.StatusCode < 500 {
				t.Logf("GET %s: %d\n%s", url, resp.StatusCode, body)
				return response{code: resp.StatusCode, location: resp.Header.Get("Location"), body: string(body)}
			}
			err = fmt.Errorf("status %d %v", resp.StatusCode, rerr)
		}
		if time.Now().After(deadline) {
			t.Fatalf("GET %s: %v", url, err)
		}
		t.Logf("GET %s: %v; retrying", url, err)
		time.Sleep(15 * time.Second)
	}
}
