# Hooks

You have the ability to define hooks to run before or after every deploy you make.

These hooks will run using the very same image that is being deployed. This is usually needed for common routines, such as running database migrations, sending alerts of updates to some other service, etc.

# Before and After

To illustrate the options you have in the `kool.cloud.yml` file:

```yaml
services:
  app:
    # ...

    # The 'before' hook runs as an init container of every new pod, before the
    # app container starts. That includes the first deploy, and also every restart,
    # reschedule and extra replica, so keep it idempotent.
    before:
      - [ sh, run-database-migrations.sh, arg1, arg2 ]

    # The 'after' hook runs once per deploy, as a Job, after the new pods are up.
    after:
      - [ sh, run-cache-version-update.sh, arg1, arg2 ]
```

## Failures on lifecycle hooks

Please notice that these lifecycle hooks are required for the new deploy to be successful—this means that **if any of them fail**—either `before` or `after` newly deployed container versions are running—**the whole deploy is going to be rolled back**. As you can imagine, this poses a challenge, especially on database migrations since they can be problematic and not backwards compatible with the previously running container version.

## When each hook runs

- `before` runs as an init container of **every new pod**: on the first deploy, on every later deploy, and whenever a pod is restarted, rescheduled or added by `replicas`. If it fails, the pod never starts and the deploy fails. Because it can run many times, and in parallel when there are several replicas, keep it idempotent.
- `after` runs **once per deploy**, as a Job, after the new pods are up. If it fails, the release is rolled back.
