# Access cloud containers

You can run new commands on a running container deployed to Kool.dev Cloud.

For that you should use the CLI command:

```bash
kool cloud exec <service> -c <container> -- bash
```

For more details how to use [check out the command documentation](/docs/commands/kool-cloud-exec).

## Reach a service port from your machine

`kool cloud tunnel` connects a port on your machine to a port of a service of your deployed environment, like `kubectl port-forward` but with nothing to install or configure:

```bash
kool cloud tunnel app --domain app.example.com
```

It prints the local address to use - `localhost.kool.cloud:<port>`, a name that points to `127.0.0.1`, or `127.0.0.1` itself where the name doesn't resolve there - and stays open until you press Ctrl-C:

- The local port listens on `127.0.0.1` only. A free port is picked unless you pass `--local-port 8080`.
- A service listening on several ports needs `--port` to pick one; the error lists the ports it found.
- If the connection drops (the container restarted, the network blinked), the tunnel reconnects on the same local port.
- A tunnel lasts at most 8 hours: then it closes itself and the command exits with status 1 - run it again to reopen it. Ctrl-C exits with status 0.
- With `--json` it prints the connection details as one JSON object on stdout once open (for scripts and coding agents) and everything else on stderr.

The tunnel goes through the cluster API, on port 6443. Some networks (corporate, hotel or public Wi-Fi) block that port; the command tells you so when it can't reach it.

The API token needs the `exec` permission. For more details [check out the command documentation](/docs/commands/kool-cloud-tunnel).

To reach a database, pass its name or ID instead of a service: `kool cloud tunnel --database db-orders` (`kool cloud db list` shows them). See [Managed databases](/docs/kool-cloud/managed-databases).
