# Builds the homepage and the Linux server, copies them to ser8 and restarts
# the systemd unit. Secrets stay on ser8 (the unit's environment); this script
# never reads or copies .env.
#
# Remote layout (the unit's WorkingDirectory is $RemoteDir):
#   $RemoteDir/dashboard      server binary
#   $RemoteDir/web/dist/      built homepage (DASHBOARD_WEB_DIR default)
#   $RemoteDir/dashboard.db   SQLite, untouched by deploys
[CmdletBinding()]
param(
    [string]$SshHost = 'ser8',
    [string]$RemoteDir = '~/dashboard',
    [string]$Unit = 'dashboard',
    [string]$GoArch = 'amd64'
)

$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $true
$root = Split-Path -Parent $PSScriptRoot
$stage = Join-Path ([IO.Path]::GetTempPath()) "dashboard-deploy-$PID"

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
    Invoke-Checked 'prepare remote' { ssh $SshHost "mkdir -p $RemoteDir/web && rm -rf $RemoteDir/dashboard.new $RemoteDir/web/dist.new" }
    Invoke-Checked 'upload server' { scp (Join-Path $stage 'dashboard') "${SshHost}:$RemoteDir/dashboard.new" }
    Invoke-Checked 'upload web' { scp -r (Join-Path $root 'web/dist') "${SshHost}:$RemoteDir/web/dist.new" }

    $swap = @(
        "cd $RemoteDir",
        'chmod +x dashboard.new',
        'mv -f dashboard.new dashboard',
        'rm -rf web/dist.old',
        '{ [ ! -d web/dist ] || mv web/dist web/dist.old; }',
        'mv web/dist.new web/dist',
        "sudo systemctl restart $Unit",
        "systemctl is-active $Unit"
    ) -join ' && '
    Invoke-Checked 'swap and restart' { ssh -t $SshHost $swap }
    Write-Host "deployed to ${SshHost}:$RemoteDir ($Unit restarted)"
} finally {
    Remove-Item -Recurse -Force $stage -ErrorAction SilentlyContinue
}
