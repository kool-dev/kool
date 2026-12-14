Most of the time, the web applications you are going to deploy will usually have their accompanying database.

Kool.dev Cloud offers two ways for you to deploy your databases:

1. Deploy databases as regular containers.
2. Use a managed database on a shared structure.
3. Use a dedicated Database Custom Resource (i.e., RDS dedicated instance).

All of these options come with basic daily backup routines for your safety.

### Deploy Databases as Regular Containers

Deploying a container that is going to run your database is pretty straightforward—just like you have it in your local `docker-compose.yml` for your local environment, you can deploy that very same container. The benefit of this is you have full control over your container configuration and can use any type of database.

#### Caveats of deploying databases on containers are

- **Persistent disk storage**: by default, deployed containers are ephemeral and DO NOT have any disk persistent storage. This may cause problems if you deploy a database and upon restart, all your data is lost. **You must make sure to include in your container deploy configuration a `persistent` disk storage**, so upon restarts, your data is kept safe and is no longer ephemeral.
- **Environment variables**: your database image may require specific environment variables to determine credentials and other settings. You need to make sure you set them correctly, different from your local ones.

### Managed Database in a Shared Structure

This option is the easiest to get started with but currently only supports MySQL 8 database deployments.

If you have a MySQL database in your `docker-compose.yml`, you can just assign that service the `cloud: true` on your `kool.cloud.yml`, and Kool.dev Cloud is going to set up a new database on a running shared RDS instance.

This managed option will provide you with variable placeholders for you to get a hold of the credentials automatically generated as well as the database name/host.

Here is the list of Kool.dev variables placeholders available and how you would use them in your environment variables definition to use the managed database:

```
DB_HOST="{{KOOL_DATABASE_HOST}}"
DB_PORT={{KOOL_DATABASE_PORT}}
DB_DATABASE="{{KOOL_DATABASE_DATABASE}}"
DB_USERNAME="{{KOOL_DATABASE_USERNAME}}"
DB_PASSWORD="{{KOOL_DATABASE_PASSWORD}}"
```

The placeholders always have the `{{PLACEHOLDER}}` syntax. When used anywhere in your `kool.cloud.yml` configuration, they are going to be replaced by their managed values when deploying.

#### Connecting to a managed database from your machine

A managed database is not reachable from the internet. To use it from your machine - a database client, a migration, a one-off query - open a tunnel to it:

```bash
# the database service of an environment
kool cloud tunnel database --domain app.example.com

# or any database of your team by its name or ID, no environment needed
kool cloud tunnel --database db-orders
kool cloud tunnel --database 42
```

`kool cloud db list` lists the databases your API token reaches - the managed databases and the shared databases of your environments' services - with their name, kind, engine, version, status, where they run and ID. The names are the ones the dashboard shows; a managed database also answers to the name it was created with (`orders` for `db-orders`). Database names are unique within a team.

The command prints a ready-to-use URL, such as `mysql://app:****@localhost.kool.cloud:54321/app`, and keeps the tunnel open until you press Ctrl-C. The password is masked unless you pass `--show-password`; `--json` prints the connection details as one JSON object, for scripts and coding agents. `localhost.kool.cloud` points to `127.0.0.1`: the tunnel listens on your machine only (where the name doesn't resolve to `127.0.0.1` alone, the command prints `127.0.0.1` instead). A tunnel lasts at most 8 hours, then closes itself (exit status 1); run the command again to reopen it.

TLS works through the tunnel, but the server certificate won't match `localhost`: use `ssl-mode=REQUIRED` (MySQL) or `sslmode=require` (PostgreSQL) rather than `VERIFY_IDENTITY` / `verify-full`.

#### Reading a database's credentials

`kool cloud db secret` prints what an application connects with - host, port, database, username, password and a connection URL:

```bash
kool cloud db secret db-orders
kool cloud db secret db-orders --field password   # one value alone, for scripts
kool cloud db secret db-orders --json
```

The host is the address inside the cluster, which your deployed services use; from your machine, open a tunnel. The credentials are printed on stdout only, every read is recorded in your team's activity log, and admin passwords are never returned.

The API token needs the `database` permission. A token scoped to one environment reaches only the managed databases linked to that environment and that environment's own shared databases; use a team or project token for the others. For more details check out the [`kool cloud tunnel`](/docs/commands/kool-cloud-tunnel) and [`kool cloud db`](/docs/commands/kool-cloud-db) command documentation.

#### Caveats of using managed shared database

- Currently, **only supports MySQL 8** deployments.
- Being a shared resource, top performance is not guaranteed (unless you have it running in your own Cloud vendor account in the Enterprise offer).
- Best suited for development and staging workloads.

### Dedicated Database Resource

You can have any sort of custom resource for your application, including dedicated databases (i.e., RDS or ElastiCache).

As this is not yet fully automated, you need to [contact our support to set it up](mailto:contact@kool.dev) for you in your account.

One of the benefits is having total control of your setup not only on disk/computing performance but as well as tailored backup and replication options.
