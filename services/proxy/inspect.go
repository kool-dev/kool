package proxy

import (
	"fmt"
	"kool-dev/kool/core/environment"
	"kool-dev/kool/core/shell"
	"os/exec"
	"strings"
)

func listenerName(port int) string { return fmt.Sprintf("kool-edge-%d", port) }

func Inspect(env environment.EnvStorage, status bool) ([]map[string]any, error) {
	m := NewManager(shell.NewShell(), env).(*DefaultManager)
	cfg, err := m.loadConfig()
	rows := []map[string]any{}
	if err != nil || cfg == nil {
		return rows, err
	}
	for _, r := range cfg.Routes {
		scheme := "http"
		if r.HTTPS {
			scheme = "https"
		}
		row := map[string]any{"service": r.Service, "hosts": m.routeHosts(r), "port": r.Listen, "scheme": scheme, "listener": "", "target": r.Target, "alias": m.alias(r.Service)}
		if status {
			name := listenerName(r.Listen)
			if env.Get("KOOL_PROXY_DRIVER") == "caddy" {
				name = caddyContainer
			}
			state, e := exec.Command("docker", "ps", "-a", "--filter", "name=^/"+name+"$", "--format", "{{.State}}").Output()
			if e != nil {
				return nil, fmt.Errorf("inspect listener: %w", e)
			}
			if len(state) == 0 {
				row["listener"] = "missing"
			} else {
				row["listener"] = strings.TrimSpace(string(state))
			}
		}
		rows = append(rows, row)
	}
	return rows, nil
}
