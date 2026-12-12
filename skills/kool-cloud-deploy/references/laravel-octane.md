# Laravel Octane on Kool Cloud
Start from [laravel.md](laravel.md): the env file, migrations, queue, scheduler, `storage` and HTTPS notes all apply. This file is only what changes when the app runs on Octane (the `laravel+octane` preset: Swoole or RoadRunner) instead of php-fpm and nginx.

## Swoole
```yaml
# kool.cloud.yml: the app service only; keep the rest from laravel.md
services:
  app:
    build: .
    expose: 8000                     # Octane's default port; the app runs as an unprivileged user, so not 80
    public: true
    size: small
    root: /app
    environment: kool.deploy.env
    readinessProbe:
      httpGet: { path: /up, port: 8000 }
```
```dockerfile
# Dockerfile: the prod image with the swoole extension. Its entrypoint runs any command
# other than php-fpm as `kool`: the server, hooks, daemons and cron alike. Don't add USER.
FROM kooldev/php:8.4-swoole-prod AS app
COPY --chown=kool:kool composer.json composer.lock /app/
RUN composer install --no-dev --prefer-dist --no-progress --no-scripts --no-autoloader
COPY --chown=kool:kool . /app
RUN composer install --no-dev --prefer-dist --no-progress --optimize-autoloader

# the assets stage and the final COPY of public/build are the same as in laravel.md
CMD ["php", "artisan", "octane:start", "--server=swoole", "--host=0.0.0.0", "--port=8000", "--workers=2"]
```
- The image tags are `kooldev/php:<8.2 to 8.5>-swoole-prod`; match composer.json's PHP version. The preset's dev image (`kooldev/php:8.2-swoole`) has dev tooling and is not for production.
- **CMD, not the preset's command.** Local dev runs `octane:start ... --port=80 --watch --poll`. Drop `--watch` and `--poll` (they need chokidar and a source mount), and the image's default CMD is `php-fpm`, so set CMD yourself.
- **Workers.** Without `--workers`, Octane starts one worker per CPU core of the node, not of the container's `size`, and each holds the whole app in memory: an out-of-memory kill at a small size. Set `--workers` (2 at `small`) and raise both together.

## RoadRunner
- Build on `kooldev/php:8.4-prod` (or your PHP version), with the same composer steps, and `CMD ["php", "artisan", "octane:start", "--server=roadrunner", "--host=0.0.0.0", "--port=8000", "--rpc-port=6001", "--workers=2"]`.
- RoadRunner is a separate `rr` binary, which `octane:install --server=roadrunner` downloaded into the project root on your machine. Add `rr` to `.dockerignore` (it is built for your machine, not the cluster) and download it in the image instead, after `composer install`: `RUN ./vendor/bin/rr get-binary -n`. Keep `.rr.yaml` in the image.
- Run the image locally before the first deploy (`docker run --rm -p 8000:8000 <image>`, then curl `/up`): a missing or wrong-arch `rr` only shows when the server starts.

## Octane rules
- Octane keeps the app in memory between requests: no state in static properties or singletons that hold request data. Code changes need a deploy, which replaces the pods.
- Hooks, daemons and cron use the same image and are passed as arguments to its entrypoint, so `[php, artisan, migrate, --force]` and `[php, artisan, queue:work]` work as in laravel.md; they don't start Octane.
