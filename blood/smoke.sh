#!/bin/sh
set -eu
kool="$(cd "$(dirname "$0")" && pwd)/kool"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
cd "$tmp"
export HOME="$tmp" PATH="$tmp:$PATH"
unset KOOL_VERBOSE KOOL_OUTPUT KOOL_CLOUD_TEAM KOOL_CLOUD_PROJECT KOOL_API_URL
unset KOOL_DEPLOY_DOMAIN KOOL_GLOBAL_NETWORK KOOL_WORKSPACE_SOURCE_PROJECT
unset COMPOSE_PROJECT_NAME COMPOSE_FILE

# Never contact a registry, cluster, or the Cloud API.
cat > docker <<'EOF'
#!/bin/sh
case "$*" in
    "login -u demo --password-stdin registry.example") test "$(cat)" = "test-password" ;;
    "buildx build "*)
        test -z "${KOOL_API_TOKEN-}" || exit 4
        while test "$1" != "--metadata-file"; do shift; done
        echo '{"containerimage.digest":"sha256:123"}' > "$2" ;;
    "network ls "*) echo abc ;;
    "compose exec -T app cat /etc/passwd") exit 0 ;;
    "compose config --services") printf 'web\napp\n' ;;
    "compose logs --tail 25 --no-color app") printf 'app-1 | café\napp-2 | last' ;;
    "compose ps --all --quiet app") echo abcd ;;
    "compose ps --all --quiet web") exit 0 ;;
    "ps --all --format "*) echo 'Up 4 hours|8080/tcp' ;;
    *) printf '<%s>\n' "$@" ;;
esac
EOF
cat > kubectl <<'EOF'
#!/bin/sh
if test "$1" = --kubeconfig; then
    test -z "${KOOL_API_TOKEN-}" && test -z "${KUBECONFIG-}" || exit 3
    case "$*" in *cluster-session-token*) exit 4 ;; esac
    grep -q '"token":"cluster-session-token"' < "$2" || exit 5
    if test "$3" = exec && test "$2" != /dev/fd/3; then
        test "$(stat -c %a "$2")" = 600 || exit 6
        cat
        exit
    fi
fi
printf '<%s>\n' "$@"
EOF
cat > curl <<'EOF'
#!/bin/sh
case "$*" in
    *sample-test-token*|*secret-body*|*pasted-token*|*device-token*) exit 3 ;;
    *"https://kool.dev/api/auth/device/token"*)
        test "$(cat)" = abc || exit 4
        echo '{"access_token":"device-token","user":{"email":"user@example.com"}}' ;;
    *"https://kool.dev/api/auth/device"*)
        cat >/dev/null
        echo '{"device_code":"abc","verification_uri":"https://kool.dev/device","user_code":"ABC-123","interval":1,"expires_in":10}' ;;
    *"https://kool.dev/api/auth/token") test "$KOOL_API_TOKEN" = device-token || exit 4; echo '{}' ;;
    *"https://kool.dev/api/build/create"*)
        test "$(cat)" = 'domain=demo.example' || exit 4
        echo '{"build":{"id":23},"stuff":{"image_prefix":"registry.example","image_repository":"demo","image_tag":"tag"},"docker":{"login":"demo","password":"test-password"}}' ;;
    *"https://kool.dev/api/build/finish"*) grep -q '^id=23&images=.*sha256' || exit 4; echo '{}' ;;
    *"https://kool.dev/api/build/23") echo '{"status":"ready","images":{"app":{"ref":"demo:app","source":"build"}}}' ;;
    *"use_build=23"*"https://kool.dev/api/deploy/create") echo '{"deploy":{"id":17},"build":{"id":23}}' ;;
    *"https://kool.dev/api/deploy/create")
        while test "$1" != "--form"; do shift; done
        archive=${2#deploy=@}
        test "$(tar tzf "${archive%;*}" | sort)" = 'docker-compose.yml
kool.cloud.yml' || exit 5
        echo '{"deploy":{"id":17,"url":"https://demo.example","environment":{"name":"demo"}}}' ;;
    *"https://kool.dev/api/deploy/start"*) grep -q '^id=17&images=' || exit 4; echo '{}' ;;
    *"https://kool.dev/api/deploy/17/status") echo '{"status":"success"}' ;;
    *"https://kool.dev/api/deploy?domain=demo.example") echo '{"environment":{"id":17}}' ;;
    *"https://kool.dev/api/auth/whoami") echo '{"kind":"team"}' ;;
    *"https://kool.dev/api/deploy/exec"*)
        test "$(cat)" = 'domain=demo.example&service=app&cluster=' || exit 4
        echo '{"server":"https://cluster.example","path":"deployment/app","namespace":"demo","token":"cluster-session-token","ca.crt":"-----BEGIN CERTIFICATE-----"}' ;;
    *"https://kool.dev/api/db/list") echo '[]' ;;
    *"PUT"*"https://kool.dev/api/environments/demo.example/secrets/DEMO"*)
        test "$(cat)" = '{"value":"secret-body"}' || exit 4
        echo '{"name":"DEMO","created":true}' ;;
    *"DELETE"*"https://kool.dev/api/environments/demo.example/secrets/DEMO"*) echo '{"name":"DEMO"}' ;;
    *"https://kool.dev/api/environments/demo.example/secrets") echo '{"secrets":[]}' ;;
    *"https://kool.dev/api/watch/sites?environment=demo.example") echo '{"sites":[]}' ;;
    *) exit 2 ;;
esac
printf '\n200'
EOF
chmod +x docker kubectl curl
test "$("$kool" kubectl port-forward pod/app 8080:80)" = '<port-forward>
<pod/app>
<8080:80>'
test "$("$kool" exec app echo 'two words' </dev/null | tail -3)" = '<app>
<echo>
<two words>'
test "$("$kool" restart --rebuild app | grep -E '^<(rm|pull|build|up)>$')" = '<rm>
<pull>
<build>
<up>'
test "$("$kool" start -f --profile dev app)" = '<compose>
<up>
<--force-recreate>
<--profile>
<dev>
<app>'
"$kool" --output json status | grep -q '"count":2'
test "$("$kool" --output json logs app)" = '{"service":"app","message":"café"}
{"service":"app","message":"last"}'
"$kool" share --port 80 | grep -q '^<app:80>$'
"$kool" docker -n local alpine true | grep -q '^<--network>$'
export KOOL_API_TOKEN=sample-test-token
if test "$(uname -s)" = Linux; then
    test "$(echo input | "$kool" cloud exec --domain demo.example app -- cat)" = input
    test "$(KUBECONFIG=/bad "$kool" cloud logs --domain demo.example app -f -t 8)" = '<--kubeconfig>
</dev/stdin>
<logs>
<-f>
<--tail>
<8>
<deployment/app>
<-c>
<default>'
    if command -v script >/dev/null; then
        export KOOL_TEST_BINARY="$kool"
        script -qec '"$KOOL_TEST_BINARY" cloud exec --domain demo.example app -- echo "two words"' /dev/null </dev/null >pty
        grep -q '<two words>' pty
        grep -q '</dev/fd/3>' pty
    fi
fi
test "$("$kool" cloud db list --json)" = '[]'
"$kool" cloud whoami --json | grep -q '"source":"env"'
echo pasted-token | "$kool" cloud login --with-token --json | grep -q '"api_url"'
test "$(stat -c %a .kool/credentials.json)" = 600
"$kool" cloud whoami --json | grep -q '"source":"login"'
"$kool" cloud whoami --json --token override | grep -q '"source":"flag"'
"$kool" cloud logout --json | grep -q '"revoked":false'
test ! -f .kool/credentials.json
"$kool" cloud login --no-browser --json | grep -q '"kind":"user"'
"$kool" cloud logout --json | grep -q '"revoked":true'
if "$kool" cloud destroy --domain demo.example --json 2>err; then exit 1; fi
grep -q confirmation_required err
"$kool" cloud destroy --domain demo.example --json --yes | grep -q '"environment_id":17'
test "$("$kool" cloud secret list --json --domain demo.example)" = '{"secrets":[]}'
test "$(echo secret-body | "$kool" cloud secret set DEMO --json --domain demo.example)" = '{"name":"DEMO","created":true}'
test "$("$kool" cloud secret rm DEMO --yes --json --domain demo.example)" = '{"name":"DEMO"}'
test "$("$kool" cloud watch status --domain demo.example --json)" = '{"sites":[]}'
info=$("$kool" --output json info)
case "$info" in *sample-test-token*) exit 1 ;; esac
unset KOOL_API_TOKEN

cat > docker-compose.yml <<'EOF'
services:
  worker:
    image: busybox
  app:
    image: nginx
    ports: ["8080:80"]
EOF
"$kool" cloud setup --dry-run --json | grep -q '"public":"app"'
test ! -e kool.cloud.yml
"$kool" cloud setup -y --no-agents-md --service app --port app=81 >/dev/null
grep -q 'expose: 81' kool.cloud.yml
grep -q 'deploy: false' kool.cloud.yml
KOOL_API_TOKEN=sample-test-token "$kool" cloud deploy --domain demo.example --json | grep -q '"deploy_id":17'
echo 'FROM busybox' > Dockerfile
printf 'version: "1.0"\nservices:\n  app:\n    build: .\n' > kool.cloud.yml
KOOL_API_TOKEN=sample-test-token "$kool" cloud build --domain demo.example --json | grep -q '"build_id":"23"'
KOOL_API_TOKEN=sample-test-token "$kool" cloud deploy --domain demo.example --use-build=23 --json | grep -q 'demo:app'
"$kool" --output json agents prompt | grep -q '"skills_index":'

mkdir project kool
echo 'scripts: {global: echo global}' > kool/kool.yaml
cat > project/kool.yml <<'EOF'
scripts:
  show: printf '<%s>\n'
  fail: sh -c 'exit 42'
  multi: [kool run greet, echo done]
  greet: echo "$GREETING"
  abort: [kool run fail, touch should-not-exist]
EOF
echo 'GREETING=base' > project/.env
echo 'GREETING=local' > project/.env.local
unset GREETING
test "$("$kool" -w project run show 'two words' '$(echo bad)')" = '<two words>
<$(echo bad)>'
test "$("$kool" -w project run multi)" = 'local
done'
test "$("$kool" -w project run -e GREETING=override greet)" = override
test "$("$kool" -w project run global)" = global
"$kool" -w project run --json | grep -q '"name":"multi"'
status=0
"$kool" -w project run abort || status=$?
test "$status" = 42
test ! -e project/should-not-exist

"$kool" create golang-cli hello -y --no-agents-md
test -s hello/kool.yml
test ! -e hello/AGENTS.md
if command -v yq >/dev/null && yq --version | grep -q 'mikefarah/yq.*version v4'; then
    "$kool" create nginx site -y
    test -s site/public/index.html
    test -s site/AGENTS.md
    "$kool" -w site recipe redis-7
    test "$(yq '.services.app.image' site/docker-compose.yml)" = kooldev/nginx:static
    yq -e '.services | length > 1' site/docker-compose.yml >/dev/null
fi

cat > kool.yml <<'EOF'
proxy:
  domain: demo.test
  routes:
    app:
      ports: ['80:80']
EOF
COMPOSE_PROJECT_NAME=demo "$kool" proxy aliases | grep -q kool-ace75ef9c56acd40

# Compare with a separately built reference when available.
if test -x "$kool-go"; then
    for cmd in create preset recipe agents start stop restart status logs exec run docker share proxy cloud info self-update completion; do
        (cd project && "$kool" "$cmd" --help) >actual 2>&1
        (cd project && "$kool-go" "$cmd" --help) >expected 2>&1
        cmp expected actual
    done
    for shell in bash zsh fish powershell; do
        "$kool" completion "$shell" >actual
        "$kool-go" completion "$shell" >expected
        cmp expected actual
    done
    "$kool" cloud deploy --help >actual
    "$kool-go" cloud deploy --help >expected
    cmp expected actual
    "$kool" run --json >actual
    "$kool-go" run --json >expected
    cmp expected actual
fi
echo 'Kool smoke tests passed.'
