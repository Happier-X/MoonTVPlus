param(
    [string]$OutputDirectory = (Join-Path $env:LOCALAPPDATA "MoonTVPlusBuilds\Windows-amd64"),
    [string]$Go = "go"
)

$ErrorActionPreference = "Stop"
$OutputDirectory = [IO.Path]::GetFullPath($OutputDirectory)
if (-not (Get-Command $Go -ErrorAction SilentlyContinue)) {
    throw "需要 Go 1.27.3 或更新版本。可以通过 -Go 指定 go.exe 的完整路径。"
}

$previousGOOS, $previousGOARCH, $previousCGO = $env:GOOS, $env:GOARCH, $env:CGO_ENABLED
Push-Location $PSScriptRoot
try {
    $env:GOOS = "windows"
    $env:GOARCH = "amd64"
    $env:CGO_ENABLED = "0"
    $null = New-Item -ItemType Directory -Force -Path $OutputDirectory
    $exe = Join-Path $OutputDirectory "MoonTVPlus.exe"
    & $Go build -mod=readonly -trimpath -ldflags="-H windowsgui" -o $exe .
    if ($LASTEXITCODE -ne 0) {
        throw "Windows amd64 构建失败（退出码 $LASTEXITCODE）。"
    }
    Get-Content -Path "windows-player/LICENSE", "windows-player/LICENSE-APACHE-2.0" |
        Set-Content -Encoding utf8 -Path (Join-Path $OutputDirectory "HLS.js-LICENSE.txt")
    Write-Output $exe
} finally {
    $env:GOOS, $env:GOARCH, $env:CGO_ENABLED = $previousGOOS, $previousGOARCH, $previousCGO
    Pop-Location
}
