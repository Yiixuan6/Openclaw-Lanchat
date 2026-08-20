param(
    [switch]$SkipInstall
)

$ErrorActionPreference = 'Stop'
$projectRoot = (Resolve-Path (Join-Path $PSScriptRoot '..')).Path
$webDirectory = Join-Path $projectRoot 'web'
$webBuild = Join-Path $webDirectory 'dist'
$embeddedDirectory = Join-Path $projectRoot 'internal\webui\dist'
$binDirectory = Join-Path $projectRoot 'bin'
$goCacheDirectory = Join-Path $projectRoot '.cache\go-build'
$goTempDirectory = Join-Path $projectRoot '.cache\go-tmp'
$releaseRoot = Join-Path $projectRoot 'release\lan-chat-tools-v3.4.3.1-linux-amd64'
$archivePath = Join-Path $projectRoot 'release\lan-chat-tools-v3.4.3.1-linux-amd64-20260811.zip'
$npmCommand = (Get-Command npm.cmd -ErrorAction Stop).Source

if (-not $embeddedDirectory.StartsWith($projectRoot, [System.StringComparison]::OrdinalIgnoreCase)) {
    throw 'Embedded asset directory is outside the project root.'
}
if (-not $releaseRoot.StartsWith($projectRoot, [System.StringComparison]::OrdinalIgnoreCase)) {
    throw 'Release directory is outside the project root.'
}

Push-Location $webDirectory
try {
    if (-not $SkipInstall) {
        & $env:ComSpec /d /s /c "`"$npmCommand`" ci"
        if ($LASTEXITCODE -ne 0) { throw "npm ci failed with exit code $LASTEXITCODE" }
    }
    & $env:ComSpec /d /s /c "`"$npmCommand`" run check"
    if ($LASTEXITCODE -ne 0) { throw "npm run check failed with exit code $LASTEXITCODE" }
    & $env:ComSpec /d /s /c "`"$npmCommand`" run build"
    if ($LASTEXITCODE -ne 0) { throw "npm run build failed with exit code $LASTEXITCODE" }
} finally {
    Pop-Location
}

if (Test-Path -LiteralPath $embeddedDirectory) {
    Remove-Item -LiteralPath $embeddedDirectory -Recurse -Force
}
New-Item -ItemType Directory -Force -Path $embeddedDirectory | Out-Null
Copy-Item -Path (Join-Path $webBuild '*') -Destination $embeddedDirectory -Recurse -Force

Push-Location $projectRoot
$previousGoCache = $env:GOCACHE
$previousGoTemp = $env:GOTMPDIR
try {
    $env:GOCACHE = $goCacheDirectory
    $env:GOTMPDIR = $goTempDirectory
    New-Item -ItemType Directory -Force -Path $goCacheDirectory, $goTempDirectory | Out-Null
    go test -buildvcs=false ./...
    if ($LASTEXITCODE -ne 0) { throw "go test failed with exit code $LASTEXITCODE" }
    go vet -buildvcs=false ./...
    if ($LASTEXITCODE -ne 0) { throw "go vet failed with exit code $LASTEXITCODE" }
    go mod verify
    if ($LASTEXITCODE -ne 0) { throw "go mod verify failed with exit code $LASTEXITCODE" }
    New-Item -ItemType Directory -Force -Path $binDirectory | Out-Null
    $previousGoOS = $env:GOOS
    $previousGoArch = $env:GOARCH
    $previousCGO = $env:CGO_ENABLED
    try {
        $env:GOOS = 'linux'
        $env:GOARCH = 'amd64'
        $env:CGO_ENABLED = '0'
        go build -buildvcs=false -trimpath -ldflags '-s -w' -o (Join-Path $binDirectory 'lan-chat-linux-amd64') ./cmd/lan-chat
        if ($LASTEXITCODE -ne 0) { throw "linux amd64 build failed with exit code $LASTEXITCODE" }
    } finally {
        $env:GOOS = $previousGoOS
        $env:GOARCH = $previousGoArch
        $env:CGO_ENABLED = $previousCGO
    }
} finally {
    $env:GOCACHE = $previousGoCache
    $env:GOTMPDIR = $previousGoTemp
    Pop-Location
}

Push-Location (Join-Path $projectRoot 'toolbox-worker')
try {
    python -m unittest -v test_worker.py
    if ($LASTEXITCODE -ne 0) { throw "toolbox worker tests failed with exit code $LASTEXITCODE" }
    python -m py_compile worker.py
    if ($LASTEXITCODE -ne 0) { throw "toolbox worker compile check failed with exit code $LASTEXITCODE" }
} finally {
    Pop-Location
}

Push-Location $projectRoot
try {
    python -m unittest discover -s tools -p 'test_*.py'
    if ($LASTEXITCODE -ne 0) { throw "lan-artifact tests failed with exit code $LASTEXITCODE" }
    python -m py_compile (Join-Path $projectRoot 'tools\lan-artifact.py')
    if ($LASTEXITCODE -ne 0) { throw "lan-artifact compile check failed with exit code $LASTEXITCODE" }
} finally {
    Pop-Location
}

if (Test-Path -LiteralPath $releaseRoot) {
    Remove-Item -LiteralPath $releaseRoot -Recurse -Force
}
New-Item -ItemType Directory -Force -Path $releaseRoot | Out-Null
Copy-Item -LiteralPath (Join-Path $binDirectory 'lan-chat-linux-amd64') -Destination (Join-Path $releaseRoot 'lan-chat')
Copy-Item -LiteralPath (Join-Path $projectRoot 'deploy\lan-chat.service') -Destination $releaseRoot
Copy-Item -LiteralPath (Join-Path $projectRoot 'deploy\lan-chat.env.example') -Destination $releaseRoot
Copy-Item -LiteralPath (Join-Path $projectRoot 'deploy\pdf-toolbox-worker.service') -Destination $releaseRoot
New-Item -ItemType Directory -Force -Path (Join-Path $releaseRoot 'toolbox-worker') | Out-Null
Copy-Item -LiteralPath (Join-Path $projectRoot 'toolbox-worker\worker.py') -Destination (Join-Path $releaseRoot 'toolbox-worker')
Copy-Item -LiteralPath (Join-Path $projectRoot 'toolbox-worker\README.zh-CN.md') -Destination (Join-Path $releaseRoot 'toolbox-worker')
Copy-Item -LiteralPath (Join-Path $projectRoot 'docs\DEPLOY.zh-CN.md') -Destination $releaseRoot
Copy-Item -LiteralPath (Join-Path $projectRoot 'docs\OPERATIONS.zh-CN.md') -Destination $releaseRoot
Copy-Item -LiteralPath (Join-Path $projectRoot 'docs\ACCEPTANCE.zh-CN.md') -Destination $releaseRoot
Copy-Item -LiteralPath (Join-Path $projectRoot 'docs\UPGRADE-V3.zh-CN.md') -Destination $releaseRoot
Copy-Item -LiteralPath (Join-Path $projectRoot 'docs\V3-TASK-MODE-DESIGN.zh-CN.md') -Destination $releaseRoot
Copy-Item -LiteralPath (Join-Path $projectRoot 'docs\USER-MANUAL.zh-CN.md') -Destination $releaseRoot
Copy-Item -LiteralPath (Join-Path $projectRoot 'docs\V3.1.0-CHANGELOG.zh-CN.md') -Destination $releaseRoot
Copy-Item -LiteralPath (Join-Path $projectRoot 'docs\V3.1.1-CHANGELOG.zh-CN.md') -Destination $releaseRoot
Copy-Item -LiteralPath (Join-Path $projectRoot 'docs\V3.1.2-CHANGELOG.zh-CN.md') -Destination $releaseRoot
Copy-Item -LiteralPath (Join-Path $projectRoot 'docs\V3.2.0-CHANGELOG.zh-CN.md') -Destination $releaseRoot
Copy-Item -LiteralPath (Join-Path $projectRoot 'docs\V3.2.1-CHANGELOG.zh-CN.md') -Destination $releaseRoot
Copy-Item -LiteralPath (Join-Path $projectRoot 'docs\V3.2.2-CHANGELOG.zh-CN.md') -Destination $releaseRoot
Copy-Item -LiteralPath (Join-Path $projectRoot 'docs\V3.3.0-CHANGELOG.zh-CN.md') -Destination $releaseRoot
Copy-Item -LiteralPath (Join-Path $projectRoot 'docs\V3.3.1-CHANGELOG.zh-CN.md') -Destination $releaseRoot
Copy-Item -LiteralPath (Join-Path $projectRoot 'docs\V3.3.2-CHANGELOG.zh-CN.md') -Destination $releaseRoot
Copy-Item -LiteralPath (Join-Path $projectRoot 'docs\V3.3.3-CHANGELOG.zh-CN.md') -Destination $releaseRoot
Copy-Item -LiteralPath (Join-Path $projectRoot 'docs\V3.3.4-CHANGELOG.zh-CN.md') -Destination $releaseRoot
Copy-Item -LiteralPath (Join-Path $projectRoot 'docs\V3.4.0-CHANGELOG.zh-CN.md') -Destination $releaseRoot
Copy-Item -LiteralPath (Join-Path $projectRoot 'docs\V3.4.1-CHANGELOG.zh-CN.md') -Destination $releaseRoot
Copy-Item -LiteralPath (Join-Path $projectRoot 'docs\V3.4.2-CHANGELOG.zh-CN.md') -Destination $releaseRoot
Copy-Item -LiteralPath (Join-Path $projectRoot 'docs\V3.4.3-CHANGELOG.zh-CN.md') -Destination $releaseRoot
Copy-Item -LiteralPath (Join-Path $projectRoot 'docs\V3.4.3.1-CHANGELOG.zh-CN.md') -Destination $releaseRoot
Copy-Item -LiteralPath (Join-Path $projectRoot 'docs\PUBLIC-DOCUMENT-TOOLBOX-INTEGRATION-PLAN-20260727.zh-CN.md') -Destination $releaseRoot
Copy-Item -LiteralPath (Join-Path $projectRoot 'docs\IMPLEMENTATION-STATUS-20260728-V3.3.0-CANDIDATE.zh-CN.md') -Destination $releaseRoot
Copy-Item -LiteralPath (Join-Path $projectRoot 'docs\IMPLEMENTATION-STATUS-20260729-V3.3.1-PRODUCTION.zh-CN.md') -Destination $releaseRoot
Copy-Item -LiteralPath (Join-Path $projectRoot 'docs\IMPLEMENTATION-STATUS-20260730-V3.3.2-CANDIDATE.zh-CN.md') -Destination $releaseRoot
Copy-Item -LiteralPath (Join-Path $projectRoot 'docs\IMPLEMENTATION-STATUS-20260804-V3.3.3-CANDIDATE.zh-CN.md') -Destination $releaseRoot
Copy-Item -LiteralPath (Join-Path $projectRoot 'docs\IMPLEMENTATION-STATUS-20260804-V3.3.4-HOTFIX.zh-CN.md') -Destination $releaseRoot
Copy-Item -LiteralPath (Join-Path $projectRoot 'docs\IMPLEMENTATION-STATUS-20260804-V3.4.0-CANDIDATE.zh-CN.md') -Destination $releaseRoot
Copy-Item -LiteralPath (Join-Path $projectRoot 'docs\IMPLEMENTATION-STATUS-20260804-V3.4.1-CANDIDATE.zh-CN.md') -Destination $releaseRoot
Copy-Item -LiteralPath (Join-Path $projectRoot 'docs\IMPLEMENTATION-STATUS-20260805-V3.4.2-HOTFIX.zh-CN.md') -Destination $releaseRoot
Copy-Item -LiteralPath (Join-Path $projectRoot 'docs\IMPLEMENTATION-STATUS-20260811-V3.4.3-CANDIDATE.zh-CN.md') -Destination $releaseRoot
Copy-Item -LiteralPath (Join-Path $projectRoot 'scripts\verify-server.sh') -Destination $releaseRoot
Copy-Item -LiteralPath (Join-Path $projectRoot 'scripts\apply-lan-chat-v3.4.3.1-root.sh') -Destination $releaseRoot
Copy-Item -LiteralPath (Join-Path $projectRoot 'scripts\lan-chat-account-ui.sh') -Destination $releaseRoot
Copy-Item -LiteralPath (Join-Path $projectRoot 'scripts\lan-user') -Destination $releaseRoot
Copy-Item -LiteralPath (Join-Path $projectRoot 'tools\lan-artifact.py') -Destination (Join-Path $releaseRoot 'lan-artifact')
Copy-Item -LiteralPath (Join-Path $projectRoot 'tools\ARTIFACT-TOOLS.md') -Destination (Join-Path $releaseRoot 'TOOLS.md')
Copy-Item -LiteralPath (Join-Path $projectRoot 'tools\AGENTS-assistant.md') -Destination $releaseRoot
Copy-Item -LiteralPath (Join-Path $projectRoot 'tools\AGENTS-technology.md') -Destination $releaseRoot
Copy-Item -LiteralPath (Join-Path $projectRoot 'tools\AGENTS-business.md') -Destination $releaseRoot
Copy-Item -LiteralPath (Join-Path $projectRoot 'VERSION') -Destination $releaseRoot

if (Test-Path -LiteralPath $archivePath) {
    Remove-Item -LiteralPath $archivePath -Force
}
Compress-Archive -Path (Join-Path $releaseRoot '*') -DestinationPath $archivePath -CompressionLevel Optimal

$binaryHash = Get-FileHash -Algorithm SHA256 -LiteralPath (Join-Path $releaseRoot 'lan-chat')
$archiveHash = Get-FileHash -Algorithm SHA256 -LiteralPath $archivePath
Write-Host "Linux binary SHA256: $($binaryHash.Hash)"
Write-Host "Release archive SHA256: $($archiveHash.Hash)"
Write-Host "Release archive: $archivePath"
