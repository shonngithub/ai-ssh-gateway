param(
    [string]$Go = 'go',
    [ValidateSet('x64', 'arm64')][string]$Architecture = 'x64',
    [switch]$Msi,
    [string]$Wix = 'wix'
)

$ErrorActionPreference = 'Stop'
Push-Location (Join-Path $PSScriptRoot '../..')
try {
    $source = Get-Content -Raw internal/gateway/gateway.go
    $match = [regex]::Match($source, '(?m)^const Version = "([0-9]+\.[0-9]+\.[0-9]+)"')
    if (!$match.Success) { throw 'Missing three-part gateway release version.' }
    $version = $match.Groups[1].Value
    $env:GOOS = 'windows'
    $env:GOARCH = @{ x64 = 'amd64'; arm64 = 'arm64' }[$Architecture]
    $env:CGO_ENABLED = '0'
    $folder = New-Item -ItemType Directory -Force "bin/v$version/$Architecture"
    $baseName = "AI-SSH-Gateway-Lite-v$version-$Architecture"
    $desktopExe = Join-Path $folder.FullName "$baseName.exe"
    $bridgeExe = Join-Path $folder.FullName 'asg.exe'
    npm --prefix frontend ci
    if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
    npm --prefix frontend run build
    if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
    & $Go build -tags 'desktop,production' -trimpath -ldflags '-H=windowsgui' -o $desktopExe ./cmd/desktop
    if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
    & $Go build -trimpath -o $bridgeExe ./cmd/asg
    if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
    if ($Msi) {
        $msiPath = Join-Path $folder.FullName "$baseName.msi"
        $wixArguments = @('build', '-arch', $Architecture, '-d', "ProductVersion=$version",
            '-d', "DesktopExePath=$desktopExe", '-d', "BridgeExePath=$bridgeExe", '-o', $msiPath, 'deploy/windows/installer.wxs')
        if ($Wix.EndsWith('.dll', [StringComparison]::OrdinalIgnoreCase)) {
            & dotnet $Wix @wixArguments
        } else {
            & $Wix @wixArguments
        }
    }
    exit $LASTEXITCODE
} finally {
    Pop-Location
}
