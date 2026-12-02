package kubernetes

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/ccn8-caleb/build-helpers/internal/execx"
)

// Cluster is a managed Kubernetes cluster whose credentials bh can fetch.
type Cluster struct {
	Provider string // "aws" (EKS) or "azure" (AKS)
	Name     string
	Group    string // AKS: the resource group
	Region   string // EKS: the region (default: the aws CLI's configuration)
}

// CredentialsCommand returns the command that writes the cluster's
// credentials into the kubeconfig file. Each provider's CLI must already
// be signed in.
func CredentialsCommand(c Cluster, file string) ([]string, error) {
	switch c.Provider {
	case "aws":
		args := []string{"aws", "eks", "update-kubeconfig", "--name", c.Name, "--kubeconfig", file}
		if c.Region != "" {
			args = append(args, "--region", c.Region)
		}
		return args, nil
	case "azure":
		if c.Group == "" {
			return nil, fmt.Errorf("an AKS cluster needs its resource group (--group, CONTAINER_GROUP)")
		}
		return []string{"az", "aks", "get-credentials", "--resource-group", c.Group, "--name", c.Name,
			"--file", file, "--overwrite-existing"}, nil
	}
	return nil, fmt.Errorf("can't fetch cluster credentials for provider %q (want aws or azure); set a kubeconfig context instead", c.Provider)
}

// KubeloginCommand returns the command that switches an AKS kubeconfig to
// sign in through the Azure CLI, or nil when the kubeconfig doesn't use
// kubelogin. AKS clusters with Microsoft Entra ID authentication get a
// kubeconfig that runs kubelogin in device-code mode, which waits for a
// person to sign in; pipelines need the Azure CLI's existing sign-in.
func KubeloginCommand(kubeconfig []byte, file string) []string {
	if !strings.Contains(string(kubeconfig), "kubelogin") {
		return nil
	}
	return []string{"kubelogin", "convert-kubeconfig", "-l", "azurecli", "--kubeconfig", file}
}

// FetchCredentials writes the cluster's credentials into a new kubeconfig
// file in dir and returns its path. The user's own kubeconfig is never
// read or changed.
func FetchCredentials(ctx context.Context, c Cluster, dir string, log io.Writer) (string, error) {
	file := filepath.Join(dir, "kubeconfig")
	args, err := CredentialsCommand(c, file)
	if err != nil {
		return "", err
	}
	fmt.Fprintf(log, "Fetching credentials for cluster %s (%s)\n", c.Name, c.Provider)
	if err := execx.RunLog(ctx, "", args[0], args[1:]...); err != nil {
		return "", fmt.Errorf("fetching credentials for %s: %w", c.Name, err)
	}
	if c.Provider == "azure" {
		data, err := os.ReadFile(file)
		if err != nil {
			return "", err
		}
		if conv := KubeloginCommand(data, file); conv != nil {
			if err := execx.RunLog(ctx, "", conv[0], conv[1:]...); err != nil {
				return "", fmt.Errorf("switching the kubeconfig to Azure CLI sign-in: %w", err)
			}
		}
	}
	return file, nil
}
