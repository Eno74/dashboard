# Builds the homepage and the Linux server, copies them to the server and restarts
# the systemd unit. Secrets stay on the server (the unit's environment); this script
# never reads or copies .env.
#
# Where to deploy is not in the repository. Each value comes from its parameter, else the
# environment variable, else the uncommitted scripts/deploy.env (copy scripts/deploy.env.example):
#   -SshHost    DASHBOARD_DEPLOY_SSH_HOST
#   -RemoteDir  DASHBOARD_DEPLOY_DIR
#   -Binary     DASHBOARD_DEPLOY_BINARY
#
# Remote layout, matching /etc/systemd/system/dashboard.service on the server
# (WorkingDirectory is $RemoteDir):
#   $RemoteDir/$Binary        server binary (ExecStart)
#   $RemoteDir/web/dist/      built homepage (DASHBOARD_WEB_DIR)
#   $RemoteDir/dashboard.db   SQLite, untouched by deploys
#   $RemoteDir/server.env     secrets (EnvironmentFile), untouched by deploys
[CmdletBinding()]
param(
    [string]$SshHost,
    [string]$RemoteDir,
    [string]$Binary,
    [string]$Unit = 'dashboard',
    [string]$GoArch = 'amd64'
)

$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $true
$root = Split-Path -Parent $PSScriptRoot
$stage = Join-Path ([IO.Path]::GetTempPath()) "dashboard-deploy-$PID"

$localFile = Join-Path $PSScriptRoot 'deploy.env'
$localValues = @{}
if (Test-Path -LiteralPath $localFile) {
    foreach ($line in Get-Content -LiteralPath $localFile -Encoding UTF8) {
        if ($line -match '^\s*(\w+)\s*=\s*(.*?)\s*$') { $localValues[$Matches[1]] = $Matches[2] }
    }
}
function Get-DeployValue([string]$Given, [string]$Name) {
    foreach ($value in $Given, [Environment]::GetEnvironmentVariable($Name), $localValues[$Name]) {
        if (-not [string]::IsNullOrWhiteSpace($value)) { return $value.Trim() }
    }
}

$SshHost = Get-DeployValue $SshHost 'DASHBOARD_DEPLOY_SSH_HOST'
$RemoteDir = Get-DeployValue $RemoteDir 'DASHBOARD_DEPLOY_DIR'
$Binary = Get-DeployValue $Binary 'DASHBOARD_DEPLOY_BINARY'

# Stop before anything is built or sent.
$missing = @(
    if (-not $SshHost) { 'DASHBOARD_DEPLOY_SSH_HOST (ssh destination, account@host)' }
    if (-not $RemoteDir) { 'DASHBOARD_DEPLOY_DIR (absolute directory of the service on the server)' }
    if (-not $Binary) { 'DASHBOARD_DEPLOY_BINARY (server binary file name in that directory)' }
)
if ($missing) {
    throw "nothing deployed, missing: $($missing -join '; '). Set them in scripts/deploy.env (copy scripts/deploy.env.example) or as environment variables."
}

function Invoke-Checked([string]$Name, [scriptblock]$Command) {
    & $Command
    if ($LASTEXITCODE -ne 0) { throw "$Name failed (exit $LASTEXITCODE)" }
}

try {
    New-Item -ItemType Directory -Path $stage | Out-Null

    Invoke-Checked 'web build' { npm --prefix (Join-Path $root 'web') run build }

    $env:GOOS = 'linux'; $env:GOARCH = $GoArch; $env:CGO_ENABLED = '0'
    try {
        Push-Location $root
        Invoke-Checked 'go build' { go build -trimpath -o (Join-Path $stage 'dashboard') ./cmd/server }
    } finally {
        Pop-Location
        Remove-Item Env:GOOS, Env:GOARCH, Env:CGO_ENABLED
    }

    # Upload next to the live files, then swap in one remote step so a failed
    # upload leaves the running version intact.
    Invoke-Checked 'prepare remote' { ssh $SshHost "mkdir -p $RemoteDir/web && rm -rf $RemoteDir/$Binary.new $RemoteDir/web/dist.new" }
    Invoke-Checked 'upload server' { scp (Join-Path $stage 'dashboard') "${SshHost}:$RemoteDir/$Binary.new" }
    Invoke-Checked 'upload web' { scp -r (Join-Path $root 'web/dist') "${SshHost}:$RemoteDir/web/dist.new" }

    $swap = @(
        "cd $RemoteDir",
        "chmod +x $Binary.new",
        "mv -f $Binary.new $Binary",
        'rm -rf web/dist.old',
        '{ [ ! -d web/dist ] || mv web/dist web/dist.old; }',
        'mv web/dist.new web/dist',
        "sudo -n systemctl restart $Unit",
        "systemctl is-active $Unit"
    ) -join ' && '
    Invoke-Checked 'swap and restart' { ssh $SshHost $swap }
    Write-Host "deployed to ${SshHost}:$RemoteDir ($Unit restarted)"
} finally {
    Remove-Item -Recurse -Force $stage -ErrorAction SilentlyContinue
}
