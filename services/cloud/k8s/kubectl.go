package k8s

import (
	"encoding/json"
	"errors"
	"fmt"
	"kool-dev/kool/core/builder"
	"kool-dev/kool/core/shell"
	"kool-dev/kool/services/cloud/api"
	"os"
)

type K8S interface {
	Authenticate(string, string, string) (string, error)
	Kubectl(shell.PathChecker) (builder.Command, error)
	Cleanup(shell.OutputWritter)
}

type DefaultK8S struct {
	deployExec api.DeployExec
	resp       *api.DeployExecResponse
	configPath string
}

// NewDefaultK8S returns a new pointer for DefaultK8S with dependencies
func NewDefaultK8S() *DefaultK8S {
	return &DefaultK8S{
		deployExec: *api.NewDeployExec(),
	}
}

func (k *DefaultK8S) Authenticate(domain, service, cluster string) (cloudService string, err error) {
	k.deployExec.Body().Set("domain", domain)
	k.deployExec.Body().Set("service", service)
	k.deployExec.Body().Set("cluster", cluster)

	if k.resp, err = k.deployExec.Call(); err != nil {
		return
	}

	if k.resp.Token == "" {
		err = fmt.Errorf("failed to generate access credentials to cloud deploy")
		return
	}

	cloudService = k.resp.Path

	// Keep credentials out of argv, isolate simultaneous sessions and ignore
	// any unrelated kubeconfig that happens to be on this machine.
	file, err := os.CreateTemp("", "kool-kube-*")
	if err != nil {
		return "", err
	}
	type obj = map[string]any
	config := obj{
		"apiVersion": "v1", "kind": "Config", "current-context": "kool",
		"clusters": []obj{{"name": "kool", "cluster": obj{"server": k.resp.Server, "certificate-authority-data": []byte(k.resp.CA)}}},
		"users":    []obj{{"name": "kool", "user": obj{"token": k.resp.Token}}},
		"contexts": []obj{{"name": "kool", "context": obj{"cluster": "kool", "user": "kool", "namespace": k.resp.Namespace}}},
	}
	if err = errors.Join(json.NewEncoder(file).Encode(config), file.Close()); err != nil {
		_ = os.Remove(file.Name())
		return "", err
	}
	k.configPath = file.Name()
	return
}

func (k *DefaultK8S) Kubectl(looker shell.PathChecker) (kube builder.Command, err error) {
	if k.configPath == "" {
		err = errors.New("calling kubectl but did not authenticate")
		return
	}

	kube = builder.NewCommand("kubectl")

	if looker.LookPath(kube) != nil {
		// we do not have 'kubectl' on current path... let's use a container!
		kool := builder.NewCommand("kool")
		kool.AppendArgs(
			"docker", "--",
			"-v", k.configPath+":/tmp/kool-config:ro",
			"kooldev/toolkit:full",
			kube.Cmd(), "--kubeconfig", "/tmp/kool-config",
		)
		kube = kool
	} else {
		kube.AppendArgs("--kubeconfig", k.configPath)
	}

	return
}

func (k *DefaultK8S) Cleanup(out shell.OutputWritter) {
	if k.configPath == "" {
		return
	}
	if err := os.Remove(k.configPath); err != nil {
		out.Warning("failed to clear up temporary file; error:", err.Error())
	}
	k.configPath = ""
}
