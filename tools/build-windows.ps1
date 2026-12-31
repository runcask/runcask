# Build the Windows x64 Runcask workbench & CLI suite natively on Windows.
# Requires Go 1.25+ in PATH. No CGO or external C compiler is required.
$ErrorActionPreference = "Stop"

$SavedGOOS = $env:GOOS
$SavedGOARCH = $env:GOARCH
$SavedCGO = $env:CGO_ENABLED
$Root = Split-Path -Parent $PSScriptRoot
Push-Location $Root
try {
    # go run executes the icon tool on the host before and after cross-compilation.
    Remove-Item Env:GOOS, Env:GOARCH -ErrorAction SilentlyContinue
    $env:CGO_ENABLED = "0"
    New-Item -ItemType Directory -Force -Path "bin" | Out-Null

    Write-Host "[0/5] Generating Windows x64 icon & manifest resources (.syso) ..."
    go run .\tools\icon --windows-syso setup cmd\setup\resource_windows_amd64.syso
    if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
    go run .\tools\icon --windows-syso studio cmd\studio\resource_windows_amd64.syso
    if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }

    $env:GOOS = "windows"
    $env:GOARCH = "amd64"

    Write-Host "[1/5] Building bin\runcask.exe ..."
    go build -trimpath -buildvcs=false -ldflags="-s -w" -o "bin\runcask.exe" ".\cmd\builder"
    if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }

    Write-Host "[2/5] Building bin\pack.exe ..."
    go build -trimpath -buildvcs=false -ldflags="-s -w" -o "bin\pack.exe" ".\cmd\pack"
    if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }

    Write-Host "[3/5] Building bin\studio.exe (GUI workbench + receiver) ..."
    go build -trimpath -buildvcs=false -ldflags="-s -w -H=windowsgui" -o "bin\studio.exe" ".\cmd\studio"
    if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }

    Write-Host "[4/5] Building bin\setup-stub.exe (Windows installer stub) ..."
    go build -trimpath -buildvcs=false -ldflags="-s -w -H=windowsgui" -o "bin\setup-stub.exe" ".\cmd\setup"
    if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }

    Write-Host "[5/5] Cross-compiling bin\studio-darwin-arm64 (macOS app launcher for macOS export) ..."
    $env:GOOS = "darwin"
    $env:GOARCH = "arm64"
    go build -trimpath -buildvcs=false -ldflags="-s -w" -o "bin\studio-darwin-arm64" ".\cmd\studio"
    if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }

    Remove-Item Env:GOOS -ErrorAction SilentlyContinue
    Remove-Item Env:GOARCH -ErrorAction SilentlyContinue
    go run .\tools\icon --verify-windows bin\setup-stub.exe
    if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
    go run .\tools\icon --verify-windows bin\studio.exe
    if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }

    $ver = & .\bin\runcask.exe version
    if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
    if ([string]::IsNullOrWhiteSpace($ver)) { throw "无法读取构建版本" }
    Write-Host ""
    Write-Host "Runcask $ver Windows x64 构建完成："
    Write-Host "  - 启动图形打包工作台：双击 bin\studio.exe（或在根目录运行 .\bin\studio.exe）"
    Write-Host "  - 准备离线运行库：    .\bin\runcask.exe deps all"
    Write-Host "  - 检查本机环境：      .\bin\runcask.exe doctor -full"
} finally {
    $env:GOOS = $SavedGOOS
    $env:GOARCH = $SavedGOARCH
    $env:CGO_ENABLED = $SavedCGO
    Pop-Location
}
