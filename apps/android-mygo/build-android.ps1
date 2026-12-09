$ErrorActionPreference = 'Stop'
$gradleHome = $env:GRADLE_USER_HOME
if (-not $gradleHome) { $gradleHome = Join-Path $env:USERPROFILE '.gradle' }
$initDir = Join-Path $gradleHome 'init.d'
New-Item -ItemType Directory -Path $initDir -Force | Out-Null
$initFile = Join-Path $initDir ("moontvplus-" + [guid]::NewGuid().ToString("N") + ".gradle")
Copy-Item -LiteralPath (Join-Path $PSScriptRoot 'android-transport.init.gradle') -Destination $initFile
Push-Location $PSScriptRoot
try {
    go tool mygo build -platform android
    if ($LASTEXITCODE -ne 0) { throw "MyGo Android build exited with $LASTEXITCODE" }
} finally {
    Pop-Location
    Remove-Item -LiteralPath $initFile -ErrorAction SilentlyContinue
}
