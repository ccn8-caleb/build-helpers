package release

import (
	"context"
	"io"
	"os"

	"github.com/ccn8-caleb/build-helpers/internal/cli"
	"github.com/ccn8-caleb/build-helpers/tasks/kubernetes"
)

// TargetK8s is a Kubernetes deployment: on AKS, EKS, or any cluster in a
// kubeconfig context.
const TargetK8s = "k8s"

// k8sTarget deploys to Kubernetes.
var k8sTarget = target{
	name: TargetK8s,
	check: func(f *targetFlags, provider string) error {
		switch {
		case f.ecs.Service == "":
			return cli.Usagef("a Kubernetes deploy needs --service (CONTAINER_SERVICE), the deployment name")
		case f.kube.Context != "":
			return nil
		case f.ecs.Cluster == "":
			return cli.Usagef("a Kubernetes deploy needs --context (KUBE_CONTEXT), or --cluster (CONTAINER_CLUSTER) for bh to fetch AKS or EKS credentials")
		}
		if _, err := kubernetes.CredentialsCommand(f.managedCluster(provider, ""), "x"); err != nil {
			return cli.Usagef("%v", err)
		}
		return nil
	},
	open: func(ctx context.Context, f *targetFlags, provider, registryRegion string, log io.Writer) (*service, error) {
		c, done, err := f.kubeClient(ctx, provider, registryRegion, log)
		if err != nil {
			return nil, err
		}
		s := k8sService(c, f)
		s.close = done
		return s, nil
	},
}

// k8sService is the deployment the flags name. A canary is scaled up by the
// client's Deploy, before the image changes.
func k8sService(c *kubernetes.Client, f *targetFlags) *service {
	name := f.ecs.Service
	return &service{
		name: name, log: c.Log,
		deploy: func(ctx context.Context, image string, canary *int, wait bool) error {
			_, err := c.Deploy(ctx, name, f.container, image, canary, wait)
			return err
		},
		toZero: func(ctx context.Context, wait bool) error {
			return c.Scale(ctx, name, 0, wait)
		},
		zeroing: "scaling back to 0",
		close:   func() {},
	}
}

// managedCluster describes the AKS or EKS cluster to fetch credentials for.
// registryRegion is the region to use when --region isn't set, or "" to
// leave it to the aws CLI.
func (f *targetFlags) managedCluster(provider, registryRegion string) kubernetes.Cluster {
	region := f.ecs.Region
	if region == "" {
		region = registryRegion
	}
	return kubernetes.Cluster{Provider: provider, Name: f.ecs.Cluster, Group: f.group, Region: region}
}

// kubeClient returns a kubectl client for the deployment's cluster: the
// kubeconfig context when one is set, or else a temporary kubeconfig with
// the AKS or EKS cluster's credentials, which done removes.
func (f *targetFlags) kubeClient(ctx context.Context, provider, registryRegion string, log io.Writer) (c *kubernetes.Client, done func(), err error) {
	if f.kube.Context != "" {
		return kubernetes.NewClient("", f.kube.Context, f.kube.Namespace, log), func() {}, nil
	}
	dir, err := os.MkdirTemp("", "bh-kubeconfig-")
	if err != nil {
		return nil, nil, err
	}
	done = func() { os.RemoveAll(dir) }
	kubeconfig, err := kubernetes.FetchCredentials(ctx, f.managedCluster(provider, registryRegion), dir, log)
	if err != nil {
		done()
		return nil, nil, cli.Failf("%v", err)
	}
	return kubernetes.NewClient(kubeconfig, "", f.kube.Namespace, log), done, nil
}
