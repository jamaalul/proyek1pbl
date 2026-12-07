param([switch]$HostGo)

$ErrorActionPreference = 'Stop'
$root = Split-Path $PSScriptRoot -Parent
$id = 'p6b-' + [guid]::NewGuid().ToString('N')
$token = [guid]::NewGuid().ToString('N')
$password = [guid]::NewGuid().ToString('N')
$pg = "$id-pg"
$redis = "$id-redis"
$tools = "$id-go"
function Invoke-Docker {
    & docker @args
    if ($LASTEXITCODE -ne 0) { throw 'Disposable integration command failed' }
}
$keys = @('P6B_TEST_INSTANCE_TOKEN', 'P3A_TEST_DATABASE_URL', 'P3B_TEST_DATABASE_URL', 'P4_TEST_DATABASE_URL', 'P5A_TEST_DATABASE_URL', 'P5A_TEST_REDIS_ADDR')
$previous = @{}
foreach ($key in $keys) { $previous[$key] = [Environment]::GetEnvironmentVariable($key, 'Process') }
try {
    Invoke-Docker run -d --name $pg --label "p6b.owner=$id" -e "POSTGRES_PASSWORD=$password" -e 'POSTGRES_INITDB_ARGS=--auth-host=scram-sha-256' -p '127.0.0.1::5432' -p '127.0.0.1::6379' postgres:16-alpine | Out-Null
    Invoke-Docker run -d --name $redis --label "p6b.owner=$id" --network "container:$pg" redis:7-alpine --bind 0.0.0.0 --save '' --appendonly no | Out-Null
    # Readiness is bounded; only these newly created containers are contacted.
    $ready = $false
    for ($i = 0; $i -lt 60; $i++) {
        & docker exec $pg pg_isready -U postgres *> $null
        if ($LASTEXITCODE -eq 0) { $ready = $true; break }
        Start-Sleep -Seconds 1
    }
    if (!$ready) { throw 'Disposable PostgreSQL readiness timeout' }
    $pgPort = (Invoke-Docker port $pg 5432/tcp) -replace '^127.0.0.1:', ''
    $redisPort = (Invoke-Docker port $pg 6379/tcp) -replace '^127.0.0.1:', ''
    $env:P6B_TEST_INSTANCE_TOKEN = $token
    $envArgs = @('-e', "P6B_TEST_INSTANCE_TOKEN=$token")
    $dbs = @{
        P3A_TEST_DATABASE_URL = 'p3a_tx_verify'
        P3B_TEST_DATABASE_URL = 'p3b_schedule_verify'
        P4_TEST_DATABASE_URL = 'p4_clinic_verify'
        P5A_TEST_DATABASE_URL = 'p5a_pool_verify'
    }
    foreach ($entry in $dbs.GetEnumerator()) {
        Invoke-Docker exec $pg createdb -U postgres $entry.Value
        $sql = "CREATE SCHEMA p6b_test_guard; CREATE TABLE p6b_test_guard.ownership(database_name text PRIMARY KEY, token text NOT NULL); INSERT INTO p6b_test_guard.ownership VALUES (current_database(), '$token');"
        $sql | & docker exec -i $pg psql -X -v ON_ERROR_STOP=1 -U postgres -d $entry.Value | Out-Null
        if ($LASTEXITCODE -ne 0) { throw 'Ownership marker provisioning failed' }
        [Environment]::SetEnvironmentVariable($entry.Key, "postgres://postgres:${password}@127.0.0.1:$pgPort/$($entry.Value)?sslmode=disable", 'Process')
        $envArgs += @('-e', "$($entry.Key)=postgres://postgres:${password}@127.0.0.1:5432/$($entry.Value)?sslmode=disable")
    }
    Invoke-Docker exec $redis redis-cli -n 15 SET p6b:disposable-owner $token | Out-Null
    Invoke-Docker exec $redis redis-cli -n 0 SET p6b:user-sentinel untouched | Out-Null
    Invoke-Docker exec $redis redis-cli -n 0 RPUSH 'asynq:{default}:pending' user-sentinel | Out-Null
    Invoke-Docker exec $redis redis-cli -n 15 RPUSH 'asynq:{p6b-unrelated}:pending' unrelated-sentinel | Out-Null
    $env:P5A_TEST_REDIS_ADDR = "127.0.0.1:$redisPort"
    $envArgs += @('-e', 'P5A_TEST_REDIS_ADDR=127.0.0.1:6379')
    if ($HostGo) {
        Push-Location $root
        try {
            & go test ./... -count=1
            if ($LASTEXITCODE -ne 0) { throw 'Host integration tests failed' }
            & go vet ./...
            if ($LASTEXITCODE -ne 0) { throw 'Host vet failed' }
        } finally { Pop-Location }
    } else {
        # Source is read-only. Compiler and caches exist only in this disposable container.
        Invoke-Docker run --name $tools --label "p6b.owner=$id" --network "container:$pg" --mount "type=bind,source=$root,target=/src,readonly" -w /src -e GOMAXPROCS=2 @envArgs golang:1.26.5-alpine sh -ec 'apk add --no-cache build-base >/dev/null; go test -p 1 ./... -count=1; go vet ./...; go test -p 1 -race ./... -count=1'
    }
    if ((Invoke-Docker exec $redis redis-cli -n 0 GET p6b:user-sentinel) -ne 'untouched') { throw 'Redis DB0 sentinel changed' }
    if ((Invoke-Docker exec $redis redis-cli -n 0 LRANGE 'asynq:{default}:pending' 0 -1) -ne 'user-sentinel') { throw 'Redis DB0 queue changed' }
    if ((Invoke-Docker exec $redis redis-cli -n 15 LRANGE 'asynq:{p6b-unrelated}:pending' 0 -1) -ne 'unrelated-sentinel') { throw 'Unrelated queue changed' }
    foreach ($db in $dbs.Values) {
        $tables = Invoke-Docker exec $pg psql -X -At -U postgres -d $db -c "SELECT count(*) FROM information_schema.tables WHERE table_schema = 'public'"
        if ($tables -ne '0') { throw 'Integration schema cleanup left application tables' }
        $marker = Invoke-Docker exec $pg psql -X -At -U postgres -d $db -c 'SELECT count(*) FROM p6b_test_guard.ownership WHERE database_name = current_database()'
        if ($marker -ne '1') { throw 'Provisioning marker lost during cleanup' }
    }
    Write-Output 'PASS: integration gates; Redis DB0 sentinel unchanged.'
} finally {
    foreach ($key in $keys) { [Environment]::SetEnvironmentVariable($key, $previous[$key], 'Process') }
    # Exact random names only; no shared volumes, networks or existing containers.
    foreach ($name in @($tools, $redis, $pg)) {
        $owner = & docker inspect --format '{{index .Config.Labels "p6b.owner"}}' $name 2>$null
        if ($LASTEXITCODE -eq 0 -and $owner -eq $id) { Invoke-Docker rm -fv $name | Out-Null }
    }
    Write-Output "Cleanup finished for $id."
}
