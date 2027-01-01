package release

import (
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/ccn8-caleb/build-helpers/internal/clitest"
)

// These tests run the bh release steps end to end the way a pipeline does:
// configured through pipeline variables, against fake cloud CLIs.

const (
	ecr       = "123456789012.dkr.ecr.us-east-1.amazonaws.com"
	ecrPublic = "public.ecr.aws/acme"
	acr       = "myregistry.azurecr.io"
	tag       = "main__1a2b3c4d-42"
	tdV1      = "arn:aws:ecs:us-east-1:123456789012:task-definition/api:1"
	tdV2      = "arn:aws:ecs:us-east-1:123456789012:task-definition/api:2"
)

// pipeline is a GitHub Actions job on main, run 42.
func pipeline(t *testing.T, registry string) *clitest.Env {
	env := clitest.New(t)
	env.Set("GITHUB_ACTIONS", "true")
	env.Set("GITHUB_REF_NAME", "main")
	env.Set("GITHUB_SHA", "1a2b3c4d5e6f7a8b9c0d1e2f3a4b5c6d7e8f9a0b")
	env.Set("GITHUB_RUN_NUMBER", "42")
	env.Set("DOCKER_REGISTRY_URI", registry)
	env.Set("SOURCE_IMAGE", "myapp-api")
	env.Set("CONTAINER_SERVICE", "api")
	return env
}

func TestPush(t *testing.T) {
	env := pipeline(t, ecr)
	env.Set("TAG", "auto,stable")
	env.On("aws", clitest.Reply{Stdout: "ecr-token\n"}, "ecr get-login-password --region us-east-1")
	env.On("docker", clitest.Reply{})

	r := env.Run(Command(), "release", "push")
	env.Expect(r, 0)
	repo := ecr + "/myapp-api"
	if r.Stdout != repo+":"+tag+"\n"+repo+":stable\n" {
		t.Errorf("stdout = %q", r.Stdout)
	}
	if login := env.MustCall("docker", "login --username AWS --password-stdin "+ecr); login.Stdin != "ecr-token" {
		t.Errorf("docker login got %q on stdin, want the token", login.Stdin)
	}
	env.MustCall("docker", "tag myapp-api:latest "+repo+":"+tag)
	env.MustCall("docker", "push "+repo+":stable")
	if strings.Contains(r.Stderr, "ecr-token") {
		t.Error("the registry token was logged")
	}
}

func TestPushFails(t *testing.T) {
	env := pipeline(t, acr)
	env.On("az", clitest.Reply{}, "acr login --name myregistry")
	env.On("docker", clitest.Reply{}, "tag")
	env.On("docker", clitest.Reply{Exit: 1, Stderr: "denied: requested access to the resource is denied\n"}, "push")
	r := env.Run(Command(), "release", "push")
	env.Expect(r, 1)
	if !strings.Contains(r.Stderr, "pushing "+acr+"/myapp-api:"+tag) {
		t.Errorf("stderr:\n%s", r.Stderr)
	}

	env = pipeline(t, acr)
	env.On("az", clitest.Reply{Exit: 1, Stderr: "Please run 'az login'\n"})
	r = env.Run(Command(), "release", "push")
	env.Expect(r, 1)
	if !strings.Contains(r.Stderr, "login to "+acr+" failed") {
		t.Errorf("stderr:\n%s", r.Stderr)
	}
	env.MustNotCall("docker")
}

func services(deps string, desired int) string {
	return `{"services":[{"serviceName":"api","status":"ACTIVE","desiredCount":` + strconv.Itoa(desired) +
		`,"taskDefinition":"` + tdV1 + `","deployments":[` + deps + `]}]}`
}

func TestDeployECSCanary(t *testing.T) {
	env := pipeline(t, ecr)
	env.Set("CONTAINER_CLUSTER", "staging")
	env.Set("DEPLOYMENT_MODE", "canary")
	// At 0 before the canary; then a rollout of tdV2 that completes.
	env.On("aws", clitest.Reply{Once: true, Stdout: services(`{"status":"PRIMARY","taskDefinition":"`+tdV1+`","rolloutState":"COMPLETED"}`, 0)}, "ecs describe-services")
	env.On("aws", clitest.Reply{Stdout: services(`{"status":"PRIMARY","taskDefinition":"`+tdV2+`","desiredCount":1,"runningCount":1,"rolloutState":"COMPLETED"}`, 1)}, "ecs describe-services")
	env.On("aws", clitest.Reply{Stdout: `{"taskDefinition":{"family":"api","containerDefinitions":[{"name":"api","image":"old"}]}}`}, "ecs describe-task-definition")
	env.On("aws", clitest.Reply{Stdout: `{"taskDefinition":{"taskDefinitionArn":"` + tdV2 + `"}}`}, "ecs register-task-definition")
	env.On("aws", clitest.Reply{Stdout: "{}"}, "ecs update-service")

	r := env.Run(Command(), "release", "deploy")
	env.Expect(r, 0)
	if r.Stdout != ecr+"/myapp-api:"+tag+"\n" {
		t.Errorf("stdout = %q, want the deployed reference", r.Stdout)
	}
	env.MustCall("aws", "ecs update-service --cluster staging --service api --desired-count 1 --output json")
	// ECS keeps the aws CLI's region: the registry's may differ on purpose.
	env.MustNotCall("aws", "ecs", "--region")
	env.MustCall("aws", "ecs update-service", "--task-definition "+tdV2)
	if !strings.Contains(r.Stderr, "api: canary: scaling 0 -> 1") {
		t.Errorf("stderr:\n%s", r.Stderr)
	}
}

const (
	appBefore = `{"name":"api","properties":{"provisioningState":"Succeeded","latestRevisionName":"api--r1","latestReadyRevisionName":"api--r1",` +
		`"template":{"containers":[{"name":"api","image":"old"}],"scale":{"minReplicas":0}}}}`
	appAfter = `{"name":"api","properties":{"provisioningState":"Succeeded","latestRevisionName":"api--r2","latestReadyRevisionName":"api--r1",` +
		`"template":{"containers":[{"name":"api","image":"new"}],"scale":{"minReplicas":1}}}}`
	revFailed = `{"name":"api--r2","properties":{"provisioningState":"Provisioned","runningState":"ActivationFailed","healthState":"None"}}`
)

func TestDeployACACanaryFails(t *testing.T) {
	env := pipeline(t, acr)
	env.Set("CONTAINER_GROUP", "rg")
	env.On("az", clitest.Reply{Once: true, Stdout: appBefore}, "containerapp show")
	env.On("az", clitest.Reply{Stdout: appAfter}, "containerapp show")
	env.On("az", clitest.Reply{Stdout: appAfter}, "containerapp update")
	env.On("az", clitest.Reply{Stdout: revFailed}, "containerapp revision show")
	env.On("az", clitest.Reply{Stdout: ""}, "containerapp logs show")

	r := env.Run(Command(), "release", "deploy", "--mode", "canary")
	env.Expect(r, 1)
	env.MustCall("az", "containerapp update", "--image "+acr+"/myapp-api:"+tag, "--min-replicas 1")
	env.MustCall("az", "containerapp update --name api --resource-group rg --min-replicas 0")
	for _, want := range []string{"api: canary: min replicas 1", "canary failed, setting min replicas back to 0", "gave up starting the revision"} {
		if !strings.Contains(r.Stderr, want) {
			t.Errorf("stderr lacks %q:\n%s", want, r.Stderr)
		}
	}
	if r.Stdout != "" {
		t.Errorf("stdout = %q on failure", r.Stdout)
	}
}

// #48: Azure rejects the canary's image while updating the app. The app then
// still shows its old image and minimum, and only its state is Failed.
func TestDeployACACanaryRejectedImage(t *testing.T) {
	env := pipeline(t, acr)
	env.Set("CONTAINER_GROUP", "rg")
	env.On("az", clitest.Reply{Once: true, Stdout: appBefore}, "containerapp show")
	env.On("az", clitest.Reply{Once: true, Stdout: strings.Replace(appBefore, "Succeeded", "Failed", 1)}, "containerapp show")
	env.On("az", clitest.Reply{Stdout: appBefore}, "containerapp show")
	env.On("az", clitest.Reply{Stderr: "ERROR: DENIED\n", Exit: 1}, "containerapp update", "--image "+acr)
	env.On("az", clitest.Reply{Stdout: appBefore}, "containerapp update", "--image old")

	r := env.Run(Command(), "release", "deploy", "--mode", "canary")
	env.Expect(r, 1)
	env.MustCall("az", "containerapp update", "--image old --min-replicas 0")
	for _, want := range []string{"DENIED", "api: back on old", "api: min replicas already 0"} {
		if !strings.Contains(r.Stderr, want) {
			t.Errorf("stderr lacks %q:\n%s", want, r.Stderr)
		}
	}
	if strings.Contains(r.Stderr, "failed too") {
		t.Errorf("the pre-environment wasn't scaled back:\n%s", r.Stderr)
	}
}

const (
	k8sBefore = `{"metadata":{"name":"api","generation":1},"spec":{"replicas":2,"selector":{"matchLabels":{"app":"api"}},` +
		`"template":{"spec":{"containers":[{"name":"api","image":"old"}]}}},"status":{"observedGeneration":1,"replicas":2,"updatedReplicas":2,"availableReplicas":2}}`
	k8sAfter = `{"metadata":{"name":"api","generation":2},"spec":{"replicas":2,"selector":{"matchLabels":{"app":"api"}},` +
		`"template":{"spec":{"containers":[{"name":"api","image":"` + acr + `/myapp-api:` + tag + `"}]}}},"status":{"observedGeneration":2,"replicas":2,"updatedReplicas":2,"availableReplicas":2}}`
)

func TestDeployAKS(t *testing.T) {
	env := pipeline(t, acr)
	env.Set("CONTAINER_GROUP", "rg")
	env.Set("CONTAINER_CLUSTER", "aks1") // an Azure registry and a cluster: AKS
	env.On("az", clitest.Reply{Script: `printf 'apiVersion: v1\n' > "$8"`}, "aks get-credentials --resource-group rg --name aks1")
	env.On("kubectl", clitest.Reply{Once: true, Stdout: k8sBefore}, "get deployment api")
	env.On("kubectl", clitest.Reply{Stdout: k8sAfter}, "get deployment api")
	env.On("kubectl", clitest.Reply{}, "set image")

	r := env.Run(Command(), "release", "deploy")
	env.Expect(r, 0)
	creds := env.MustCall("az", "aks get-credentials")
	kubeconfig := creds.Args[7]
	env.MustCall("kubectl", "set image deployment/api api="+acr+"/myapp-api:"+tag+" --kubeconfig "+kubeconfig)
	env.MustNotCall("kubelogin")
	if _, err := os.Stat(kubeconfig); !os.IsNotExist(err) {
		t.Errorf("temporary kubeconfig %s left behind (%v)", kubeconfig, err)
	}
}

// The EKS cluster is in the registry's region unless --region says
// otherwise. ECR Public has no region, so the aws CLI's own is used.
func TestDeployEKS(t *testing.T) {
	for _, tt := range []struct {
		name, registry string
		args           []string
		want           string // the region asked for; "" for none
	}{
		{name: "private ECR", registry: ecr, want: "us-east-1"},
		{name: "ECR Public", registry: ecrPublic},
		{name: "ECR Public with --region", registry: ecrPublic, args: []string{"--region", "eu-west-1"}, want: "eu-west-1"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			env := pipeline(t, tt.registry)
			env.Set("DEPLOY_TARGET", "k8s")
			env.Set("CONTAINER_CLUSTER", "eks1")
			env.On("aws", clitest.Reply{Script: `printf 'apiVersion: v1\n' > "$6"`}, "eks update-kubeconfig --name eks1")
			env.On("kubectl", clitest.Reply{Once: true, Stdout: k8sBefore}, "get deployment api")
			env.On("kubectl", clitest.Reply{Stdout: strings.ReplaceAll(k8sAfter, acr, tt.registry)}, "get deployment api")
			env.On("kubectl", clitest.Reply{}, "set image")

			env.Expect(env.Run(Command(), append([]string{"release", "deploy"}, tt.args...)...), 0)
			creds := strings.Join(env.MustCall("aws", "eks update-kubeconfig").Args, " ")
			if _, region, _ := strings.Cut(creds, " --region "); region != tt.want {
				t.Errorf("aws %s: region %q, want %q", creds, region, tt.want)
			}
			env.MustCall("kubectl", "set image deployment/api api="+tt.registry+"/myapp-api:"+tag)
		})
	}
}

func TestDeployAKSCredentialsFail(t *testing.T) {
	env := pipeline(t, acr)
	env.Set("CONTAINER_GROUP", "rg")
	env.Set("CONTAINER_CLUSTER", "aks1")
	env.On("az", clitest.Reply{Exit: 1, Stderr: "ResourceNotFound\n"})
	r := env.Run(Command(), "release", "deploy")
	env.Expect(r, 1)
	env.MustNotCall("kubectl")
	if entries, _ := os.ReadDir(os.Getenv("TMPDIR")); len(entries) != 0 {
		t.Errorf("temporary files left behind: %v", entries)
	}
}

func TestCleanup(t *testing.T) {
	t.Run("ecs", func(t *testing.T) {
		env := clitest.New(t)
		env.Set("HOST_PROVIDER", "aws")
		env.Set("DOCKER_REGISTRY_URI", ecr)
		env.On("aws", clitest.Reply{Once: true, Stdout: services(`{"status":"PRIMARY","taskDefinition":"`+tdV1+`","desiredCount":1,"runningCount":1}`, 1)}, "describe-services")
		env.On("aws", clitest.Reply{Stdout: services(`{"status":"PRIMARY","taskDefinition":"`+tdV1+`"}`, 0)}, "describe-services")
		env.On("aws", clitest.Reply{Stdout: "{}"}, "update-service")
		env.Expect(env.Run(Command(), "release", "cleanup", "-c", "staging", "-s", "api-pre"), 0)
		env.MustCall("aws", "update-service --cluster staging --service api-pre --desired-count 0")
		env.MustNotCall("aws", "ecs", "--region") // ECS keeps the aws CLI's region, as for deploy
	})
	t.Run("aca from the registry", func(t *testing.T) {
		env := clitest.New(t)
		env.Set("DOCKER_REGISTRY_URI", acr)
		env.On("az", clitest.Reply{Once: true, Stdout: appAfter}, "containerapp show")
		env.On("az", clitest.Reply{Stdout: appBefore}, "containerapp show")
		env.On("az", clitest.Reply{Stdout: appBefore}, "containerapp update")
		env.On("az", clitest.Reply{Stdout: `{"name":"api--r1","properties":{"provisioningState":"Provisioned","runningState":"Running"}}`}, "revision show")
		env.Expect(env.Run(Command(), "release", "cleanup", "-g", "rg", "-s", "api"), 0)
		env.MustCall("az", "containerapp update", "--min-replicas 0")
	})
	// The minimum is already 0, but only on the latest revision.
	t.Run("aca with another revision running", func(t *testing.T) {
		env := clitest.New(t)
		env.Set("DOCKER_REGISTRY_URI", acr)
		env.On("az", clitest.Reply{Stdout: strings.Replace(appBefore, `"template"`, `"configuration":{"activeRevisionsMode":"Multiple"},"template"`, 1)}, "containerapp show")
		env.On("az", clitest.Reply{Stdout: `{"name":"api--r1","properties":{"provisioningState":"Provisioned","runningState":"ScaledToZero"}}`}, "revision show")
		env.On("az", clitest.Reply{Stdout: `[{"name":"api--r1","properties":{"active":true,"template":{"scale":{"minReplicas":0}}}},` +
			`{"name":"api--r0","properties":{"active":true,"trafficWeight":100,"template":{"scale":{"minReplicas":1}}}}]`}, "revision list")
		r := env.Run(Command(), "release", "cleanup", "-g", "rg", "-s", "api")
		env.Expect(r, 1)
		for _, want := range []string{"api: min replicas already 0", "api--r0: minimum 1, 100% of the traffic",
			"az containerapp revision deactivate --name api --resource-group rg --revision api--r0"} {
			if !strings.Contains(r.Stderr, want) {
				t.Errorf("stderr lacks %q:\n%s", want, r.Stderr)
			}
		}
		env.MustNotCall("az", "deactivate")
	})
	t.Run("k8s context", func(t *testing.T) {
		env := clitest.New(t)
		env.On("kubectl", clitest.Reply{Once: true, Stdout: k8sBefore}, "get deployment api")
		env.On("kubectl", clitest.Reply{Stdout: `{"metadata":{"name":"api","generation":2},"spec":{"replicas":0},"status":{"observedGeneration":2}}`}, "get deployment api")
		env.On("kubectl", clitest.Reply{}, "scale")
		env.Expect(env.Run(Command(), "release", "cleanup", "--context", "staging", "-s", "api"), 0)
		env.MustCall("kubectl", "scale deployment api --replicas 0 --context staging")
	})
	// EKS is in the registry's region unless --region says otherwise, as for
	// deploy.
	for _, tt := range []struct {
		name, registry, provider string
		args                     []string
		want                     string // the end of the credentials command
	}{
		{name: "eks", registry: ecr, want: " --region us-east-1"},
		{name: "eks with the provider set", registry: ecr, provider: "aws", want: " --region us-east-1"},
		{name: "eks with --region", registry: ecr, args: []string{"--region", "eu-west-1"}, want: " --region eu-west-1"},
		{name: "eks without a registry", provider: "aws"},
		{name: "eks with ECR Public, which has no region", registry: ecrPublic},
	} {
		t.Run(tt.name, func(t *testing.T) {
			env := clitest.New(t)
			env.Set("DEPLOY_TARGET", "k8s")
			if tt.registry != "" {
				env.Set("DOCKER_REGISTRY_URI", tt.registry)
			}
			if tt.provider != "" {
				env.Set("HOST_PROVIDER", tt.provider)
			}
			env.On("aws", clitest.Reply{Script: `printf 'apiVersion: v1\n' > "$6"`}, "eks update-kubeconfig --name eks1")
			env.On("kubectl", clitest.Reply{Once: true, Stdout: k8sBefore}, "get deployment api")
			env.On("kubectl", clitest.Reply{Stdout: `{"metadata":{"name":"api","generation":2},"spec":{"replicas":0},"status":{"observedGeneration":2}}`}, "get deployment api")
			env.On("kubectl", clitest.Reply{}, "scale")
			env.Expect(env.Run(Command(), append([]string{"release", "cleanup", "-c", "eks1", "-s", "api"}, tt.args...)...), 0)
			creds := strings.Join(env.MustCall("aws", "eks update-kubeconfig").Args, " ")
			if _, region, _ := strings.Cut(creds, " --region "); (tt.want == "" && region != "") || !strings.HasSuffix(creds, tt.want) {
				t.Errorf("aws %s, want it to end in %q", creds, tt.want)
			}
			env.MustCall("kubectl", "scale deployment api --replicas 0")
		})
	}
	t.Run("fails", func(t *testing.T) {
		env := clitest.New(t)
		env.On("aws", clitest.Reply{Exit: 255})
		env.Expect(env.Run(Command(), "release", "cleanup", "-p", "aws", "-c", "staging", "-s", "api"), 1)
	})
}

func TestCommandUsage(t *testing.T) {
	for _, tt := range []struct {
		registry string
		args     []string
	}{
		{ecr, []string{"release", "deploy", "--mode", "blue-green"}},
		{ecr, []string{"release", "deploy"}},                        // ECS without a cluster
		{acr, []string{"release", "deploy"}},                        // Container Apps without a group
		{"registry.example.com", []string{"release", "deploy"}},     // can't tell the target
		{ecr, []string{"release", "deploy", "--target", "lambda"}},  // unknown target
		{ecr, []string{"release", "deploy", "--provider", "azure"}}, // registry mismatch
		{ecr, []string{"release", "deploy", "--target", "k8s"}},     // no context or cluster
		{"", []string{"release", "cleanup", "-s", "api"}},           // no provider or target
		{"", []string{"release", "push"}},                           // no registry
	} {
		env := pipeline(t, tt.registry)
		if tt.registry == "" {
			os.Unsetenv("DOCKER_REGISTRY_URI")
		}
		if r := env.Run(Command(), tt.args...); r.Code != 2 {
			t.Errorf("%s %q: exit %d, want 2\n%s", tt.registry, tt.args, r.Code, r.Stderr)
		}
		if calls := env.Calls(); len(calls) != 0 {
			t.Errorf("%q: tools called on bad usage: %v", tt.args, calls)
		}
	}
}
