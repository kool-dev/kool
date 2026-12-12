# Laravel Octane on Kool Cloud
Start from [laravel.md](laravel.md): the env file, migrations, queue, scheduler, `storage` and HTTPS notes all apply. This file is only what changes when the app runs on Octane (the `laravel+octane` preset: Swoole or RoadRunner) instead of php-fpm and nginx.

## Swoole
```yaml
# kool.cloud.yml: the app service only; keep the rest from laravel.md
services:
  app:
    build: .
    expose: 8000                     # Octane's default; the server runs as `kool`, not root, so don't rely on binding 80
    public: true
    size: small
    root: /app
    environment: kool.deploy.env
    readinessProbe:
      httpGet: { path: /up, port: 8000 }
```
```dockerfile
# Dockerfile: the prod image with the swoole extension. Its entrypoint runs every command
# except php-fpm, sh and bash as `kool`: the server, hooks, daemons and cron alike. Don't add USER.
FROM kooldev/php:8.4-swoole-prod AS app
COPY --chown=kool:kool composer.json composer.lock /app/
RUN composer install --no-dev --prefer-dist --no-progress --no-scripts --no-autoloader
COPY --chown=kool:kool . /app
RUN composer install --no-dev --prefer-dist --no-progress --optimize-autoloader

# the assets stage and the final COPY of public/build are the same as in laravel.md
CMD ["php", "artisan", "octane:start", "--server=swoole", "--host=0.0.0.0", "--port=8000", "--workers=2", "--task-workers=1"]
```
- The image tags are `kooldev/php:<8.2 to 8.5>-swoole-prod`; match composer.json's PHP version. The preset's dev image (`kooldev/php:8.2-swoole`) has dev tooling and is not for production.
- **CMD, not the preset's command.** Local dev runs `octane:start ... --port=80 --watch --poll`. Drop `--watch` and `--poll` (they need chokidar and a source mount), and the image's default CMD is `php-fpm`, so set CMD yourself.
- **Workers.** Every worker and task worker boots the whole app and holds it in memory. Left on `auto`, Octane before 2.15 (and RoadRunner) starts one per CPU core of the node, not of the container's `size`: an out-of-memory kill at a small size. Set `--workers` and `--task-workers` (2 and 1 at `small`) and raise them with `size`.

## RoadRunner
- Build on `kooldev/php:8.4-prod` (or your PHP version), with the same composer steps, and `CMD ["php", "artisan", "octane:start", "--server=roadrunner", "--host=0.0.0.0", "--port=8000", "--rpc-port=6001", "--workers=2"]`.
- RoadRunner is a separate `rr` binary, which `octane:install --server=roadrunner` downloaded into the project root on your machine. Add `rr` to `.dockerignore` (it is built for your machine, not the cluster) and put one in the image instead: `COPY --from=ghcr.io/roadrunner-server/roadrunner:<version> /usr/bin/rr /usr/local/bin/rr`, with the version spiral/roadrunner has in composer.lock (Octane finds `rr` on the PATH). `RUN ./vendor/bin/rr get-binary -n` works too, but it calls the GitHub API unauthenticated and fails when the build machine hits its rate limit. Keep `.rr.yaml` in the image.
- Run the image locally before the first deploy (`docker run --rm -p 8000:8000 <image>`, then curl `/up`): a missing or wrong-arch `rr` only shows when the server starts.

## Octane rules
- Octane keeps the app in memory between requests: no state in static properties or singletons that hold request data. Code changes need a deploy, which replaces the pods.
- Hooks, daemons and cron use the same image and are passed as arguments to its entrypoint, so `[php, artisan, migrate, --force]` and `[php, artisan, queue:work]` work as in laravel.md; they don't start Octane.
