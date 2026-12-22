# Windows local environment. Run in a dedicated PowerShell process.
[CmdletBinding()]
param(
    [string]$EnvFile = (Join-Path $PSScriptRoot '.local/runtime.env'),
    [ValidatePattern('^[a-z][a-z0-9-]*$')][string]$Instance = 'flowdesk-local',
    [ValidateRange(1024,65535)][int]$PgPort = 55542,
    [ValidateRange(1024,65535)][int]$RedisPort = 6399,
    [ValidateRange(1024,65535)][int]$HttpPort = 8318,
    [switch]$VerifyOnly,
    [switch]$Stop
)
$ErrorActionPreference = 'Stop'
function Test-DeskExitCode([string]$Step) {
    if ($LASTEXITCODE -ne 0) { throw "$Step failed ($LASTEXITCODE)." }
}
function New-DeskSecret {
    $bytes = New-Object byte[] 32
    $rng = [System.Security.Cryptography.RandomNumberGenerator]::Create()
    try { $rng.GetBytes($bytes) } finally { $rng.Dispose() }
    return [System.BitConverter]::ToString($bytes).Replace('-','').ToLowerInvariant()
}
$EnvFile = $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($EnvFile)
$names = 'PG_PASSWORD','REDIS_PASSWORD','PG_PORT','REDIS_PORT','DATABASE_URL','REDIS_URL','TEST_DATABASE_URL','TEST_REDIS_URL'
$prior = @{}
foreach ($key in $names) { $prior[$key] = [Environment]::GetEnvironmentVariable($key,'Process') }
Push-Location -LiteralPath $PSScriptRoot
try {
    docker info --format '{{.ServerVersion}}' | Out-Null
    Test-DeskExitCode 'Docker (start Docker Desktop first)'
    if (-not (Test-Path -LiteralPath $EnvFile -PathType Leaf)) {
        if ($PSBoundParameters.ContainsKey('EnvFile') -or $Stop) { throw 'Supply the existing environment file.' }
        $volumes = docker volume ls --format '{{.Name}}'
        Test-DeskExitCode 'Docker volumes'
        if ($volumes -contains "$($Instance)_pgdata") {
            throw 'The database already exists. Use -EnvFile with its original runtime.env or choose another -Instance and free ports.'
        }
        [void][System.IO.Directory]::CreateDirectory((Split-Path -Parent $EnvFile))
        $settings = @("PG_PASSWORD=$(New-DeskSecret)", "REDIS_PASSWORD=$(New-DeskSecret)")
        [System.IO.File]::WriteAllLines($EnvFile, [string[]]$settings, [Text.Encoding]::ASCII)
    }
    $config = @{}
    foreach ($line in Get-Content -LiteralPath $EnvFile) {
        if ($line -match '^(PG_PASSWORD|REDIS_PASSWORD)=([A-Za-z0-9_-]+)$') { $config[$Matches[1]] = $Matches[2] }
    }
    if ($config.Count -ne 2) { throw 'Missing or invalid local database credentials.' }
    $env:PG_PASSWORD = $config.PG_PASSWORD
    $env:REDIS_PASSWORD = $config.REDIS_PASSWORD
    $env:PG_PORT = "$PgPort"
    $env:REDIS_PORT = "$RedisPort"
    $compose = @('compose','--project-name',$Instance,'--env-file',$EnvFile,'-f','compose.yaml')
    if ($Stop) {
        docker @compose stop
        Test-DeskExitCode 'Stop local storage'
        return
    }
    docker @compose up -d --wait
    Test-DeskExitCode 'Start local storage'
    Push-Location -LiteralPath (Join-Path $PSScriptRoot 'web')
    try {
        npm.cmd ci --no-audit --no-fund
        Test-DeskExitCode 'Frontend dependencies'
        npm.cmd run build
        Test-DeskExitCode 'Build Vue'
        if ($VerifyOnly) {
            npm.cmd test
            Test-DeskExitCode 'Vue route checks'
        }
    } finally { Pop-Location }
    $env:DATABASE_URL = "postgres://desk:$($config.PG_PASSWORD)@127.0.0.1:$PgPort/desk?sslmode=disable"
    $env:REDIS_URL = "redis://:$($config.REDIS_PASSWORD)@127.0.0.1:$RedisPort/0"
    if ($VerifyOnly) {
        $env:TEST_DATABASE_URL = $env:DATABASE_URL
        $env:TEST_REDIS_URL = $env:REDIS_URL
        go test -count=1 -v ./...
        Test-DeskExitCode 'Go integration tests'
        go vet ./...
        Test-DeskExitCode 'Go vet'
        go build -o NUL .
        Test-DeskExitCode 'Build Go'
        Write-Host 'Verification complete.'
        return
    }
    [void][System.IO.Directory]::CreateDirectory((Join-Path $PSScriptRoot '.local'))
    go build -o .local/flowdesk.exe .
    Test-DeskExitCode 'Build Go'
    Write-Host "Visit http://127.0.0.1:$HttpPort/chat once the server is listening. Press Ctrl+C to stop."
    & .\.local\flowdesk.exe -addr "127.0.0.1:$HttpPort" -sandbox
    Test-DeskExitCode 'Local preview'
} finally {
    foreach ($key in $names) { [Environment]::SetEnvironmentVariable($key,$prior[$key],'Process') }
    Pop-Location
}
