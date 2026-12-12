$ErrorActionPreference = 'Stop'
$gradleHome = $env:GRADLE_USER_HOME
if (-not $gradleHome) { $gradleHome = Join-Path $env:USERPROFILE '.gradle' }
$initDir = Join-Path $gradleHome 'init.d'
New-Item -ItemType Directory -Path $initDir -Force | Out-Null
$initFile = Join-Path $initDir ("moontvplus-" + [guid]::NewGuid().ToString("N") + ".gradle")
Push-Location $PSScriptRoot
$config = Join-Path $PSScriptRoot 'mygo.json'
$original = [IO.File]::ReadAllBytes($config)
$previousFlags = $env:MYGO_LDFLAGS
try {
    $preview = Get-Content -LiteralPath $config -Raw | ConvertFrom-Json
    $preview.slug = 'moontvplus-mygo-preview'
    $preview.identifier = 'com.moontvplus.mygo.preview'
    $preview.version = '0.3.3'
    $preview.android.identifier = $preview.identifier
    $preview.android.PSObject.Properties.Remove('versionCode')
    $preview.android.PSObject.Properties.Remove('keystore')
    $preview.android.PSObject.Properties.Remove('keyAlias')
    $preview | ConvertTo-Json -Depth 10 | Set-Content -LiteralPath $config -Encoding utf8NoBOM
    Copy-Item -LiteralPath (Join-Path $PSScriptRoot 'android-transport.init.gradle') -Destination $initFile
    $env:MYGO_LDFLAGS = "$previousFlags -X main.previewLANHTTP=1".Trim()
    go tool mygo build -platform android -debug -o build/preview
    if ($LASTEXITCODE -ne 0) { throw "Android preview build exited with $LASTEXITCODE" }
} finally {
    [IO.File]::WriteAllBytes($config, $original)
    $env:MYGO_LDFLAGS = $previousFlags
    Pop-Location
    Remove-Item -LiteralPath $initFile -ErrorAction SilentlyContinue
}
